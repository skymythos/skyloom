package workspaceagent

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const authorizationWaitColumns = `wait_id,user_id,workspace_id,conversation_id,conversation_type,turn_id,native_session_id,work_mode,agent_bot_id,runtime_id,connector_kind,connector_id,provider,reason,credential_revision_before,credential_revision_after,state,continuation_turn_id,revision,expires_at,created_at,updated_at,authorized_at`

// PostgresAuthorizationWaitStore persists connector authorization waits in PostgreSQL.
type PostgresAuthorizationWaitStore struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// NewPostgresAuthorizationWaitStore constructs a PostgreSQL-backed AuthorizationWaitStore.
func NewPostgresAuthorizationWaitStore(pool *pgxpool.Pool) (*PostgresAuthorizationWaitStore, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresAuthorizationWaitStore{
		pool: pool,
		now:  func() time.Time { return time.Now().UTC() },
	}, nil
}

func scanAuthorizationWaitRow(row scanner) (AuthorizationWaitRecord, error) {
	var record AuthorizationWaitRecord
	var convType, workMode string
	err := row.Scan(
		&record.WaitID, &record.UserID, &record.WorkspaceID, &record.ConversationID, &convType,
		&record.TurnID, &record.NativeSessionID, &workMode, &record.AgentBotID, &record.RuntimeID,
		&record.ConnectorKind, &record.ConnectorID, &record.Provider, &record.Reason,
		&record.CredentialRevisionBefore, &record.CredentialRevisionAfter, &record.State,
		&record.ContinuationTurnID, &record.Revision, &record.ExpiresAt, &record.CreatedAt,
		&record.UpdatedAt, &record.AuthorizedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AuthorizationWaitRecord{}, ErrNotFound
		}
		return AuthorizationWaitRecord{}, err
	}
	record.ConversationType = ConversationType(convType)
	record.WorkMode = WorkMode(workMode)
	return record, nil
}

func (s *PostgresAuthorizationWaitStore) RecordPending(ctx context.Context, record AuthorizationWaitRecord) (AuthorizationWaitRecord, error) {
	now := s.now().UTC()
	normalized, err := normalizeWaitRecordForInsert(record, now)
	if err != nil {
		return AuthorizationWaitRecord{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AuthorizationWaitRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx,
		`UPDATE chat_authorization_waits SET state='cancelled', revision=revision+1, updated_at=$5
WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND connector_kind=$4 AND turn_id<>$6 AND state='pending'`,
		normalized.UserID, normalized.WorkspaceID, normalized.ConversationID, normalized.ConnectorKind, now, normalized.TurnID,
	); err != nil {
		return AuthorizationWaitRecord{}, err
	}
	const query = `
INSERT INTO chat_authorization_waits (
	wait_id, user_id, workspace_id, conversation_id, conversation_type, turn_id,
	native_session_id, work_mode, agent_bot_id, runtime_id, connector_kind,
	connector_id, provider, reason, credential_revision_before, state, expires_at,
	created_at, updated_at
) VALUES (
	$1, $2, $3, $4, $5, $6,
	$7, $8, $9, $10, $11,
	$12, $13, $14, $15, 'pending', $16,
	$17, $18
)
ON CONFLICT (user_id, workspace_id, conversation_id, turn_id, connector_kind, connector_id, provider)
DO UPDATE SET wait_id = chat_authorization_waits.wait_id
RETURNING ` + authorizationWaitColumns
	row := tx.QueryRow(ctx, query,
		normalized.WaitID, normalized.UserID, normalized.WorkspaceID, normalized.ConversationID,
		string(normalized.ConversationType), normalized.TurnID, normalized.NativeSessionID,
		string(normalized.WorkMode), normalized.AgentBotID, normalized.RuntimeID,
		normalized.ConnectorKind, normalized.ConnectorID, normalized.Provider, normalized.Reason,
		normalized.CredentialRevisionBefore, normalized.ExpiresAt, normalized.CreatedAt, normalized.UpdatedAt,
	)
	saved, err := scanAuthorizationWaitRow(row)
	if err != nil {
		return AuthorizationWaitRecord{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return AuthorizationWaitRecord{}, err
	}
	return saved, nil
}

func (s *PostgresAuthorizationWaitStore) MatchAndAuthorize(ctx context.Context, grant ConnectorAuthorizationGrant) ([]AuthorizationWaitRecord, error) {
	now := s.now().UTC()
	normalized, err := normalizeGrant(grant, now)
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx,
		`UPDATE chat_authorization_waits SET state='expired', revision=revision+1, updated_at=$1 WHERE state='pending' AND expires_at<=$1`,
		now,
	); err != nil {
		return nil, err
	}
	candidates, err := selectPendingWaitCandidates(ctx, tx, normalized, now)
	if err != nil {
		return nil, err
	}
	matched, err := authorizeMatchedCandidates(ctx, tx, candidates, normalized, now)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return matched, nil
}

func selectPendingWaitCandidates(ctx context.Context, tx pgx.Tx, grant ConnectorAuthorizationGrant, now time.Time) ([]AuthorizationWaitRecord, error) {
	rows, err := tx.Query(ctx,
		`SELECT `+authorizationWaitColumns+` FROM chat_authorization_waits WHERE user_id=$1 AND connector_kind=$2 AND state='pending' AND expires_at>$3 ORDER BY created_at ASC FOR UPDATE`,
		grant.UserID, grant.ConnectorKind, now,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []AuthorizationWaitRecord
	for rows.Next() {
		item, scanErr := scanAuthorizationWaitRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		if grantMatchesWait(item, grant, now) {
			items = append(items, item)
		}
	}
	return items, rows.Err()
}

func authorizeMatchedCandidates(ctx context.Context, tx pgx.Tx, candidates []AuthorizationWaitRecord, grant ConnectorAuthorizationGrant, now time.Time) ([]AuthorizationWaitRecord, error) {
	const query = `
UPDATE chat_authorization_waits
SET state='authorized', credential_revision_after=$3, revision=revision+1, updated_at=$4, authorized_at=$5
WHERE wait_id=$1 AND revision=$2 AND state='pending'
RETURNING ` + authorizationWaitColumns
	authorized := make([]AuthorizationWaitRecord, 0, len(candidates))
	afterRev := clampRevisionInt64(grant.CredentialRevision)
	for _, item := range candidates {
		updated, err := scanAuthorizationWaitRow(tx.QueryRow(ctx, query, item.WaitID, item.Revision, afterRev, now, grant.GrantedAt))
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		authorized = append(authorized, updated)
	}
	return authorized, nil
}

func (s *PostgresAuthorizationWaitStore) ListByConversation(ctx context.Context, userID, workspaceID, conversationID string) ([]AuthorizationWaitRecord, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+authorizationWaitColumns+` FROM chat_authorization_waits WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 ORDER BY created_at ASC`,
		userID, workspaceID, conversationID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []AuthorizationWaitRecord
	for rows.Next() {
		item, scanErr := scanAuthorizationWaitRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *PostgresAuthorizationWaitStore) CancelByTurn(ctx context.Context, userID, workspaceID, conversationID, turnID string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE chat_authorization_waits SET state='cancelled', revision=revision+1, updated_at=$5 WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND turn_id=$4 AND state='pending'`,
		userID, workspaceID, conversationID, turnID, s.now().UTC(),
	)
	return err
}

func (s *PostgresAuthorizationWaitStore) CancelByConversation(ctx context.Context, userID, workspaceID, conversationID string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE chat_authorization_waits SET state='cancelled', revision=revision+1, updated_at=$4 WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND state='pending'`,
		userID, workspaceID, conversationID, s.now().UTC(),
	)
	return err
}

func (s *PostgresAuthorizationWaitStore) CancelWait(ctx context.Context, waitID string, expectedRevision int64) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE chat_authorization_waits SET state='cancelled', revision=revision+1, updated_at=$3 WHERE wait_id=$1 AND revision=$2 AND state='pending'`,
		waitID, expectedRevision, s.now().UTC(),
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

func (s *PostgresAuthorizationWaitStore) SetContinuationTurn(ctx context.Context, waitID string, expectedRevision int64, turnID string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE chat_authorization_waits SET continuation_turn_id=$3, revision=revision+1, updated_at=$4 WHERE wait_id=$1 AND revision=$2`,
		waitID, expectedRevision, turnID, s.now().UTC(),
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}
