package workspaceagent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const repositoryCloneColumns = `id::text,workspace_id,coalesce(conversation_id,''),project_id,machine_id,user_id::text,request_id,request_sha256,repository_url,branch,directory,connector_id,destination_key,state,path,error_code,lease_owner,lease_until,created_at,updated_at`

func repositoryCloneScanTargets(record *repositoryCloneRecord) []any {
	return []any{&record.ID, &record.WorkspaceID, &record.ConversationID, &record.ProjectID, &record.MachineID, &record.UserID, &record.RequestID, &record.RequestSHA256, &record.URL, &record.Branch, &record.Directory, &record.ConnectorID, &record.DestinationKey, &record.State, &record.Path, &record.ErrorCode, &record.LeaseOwner, &record.LeaseUntil, &record.CreatedAt, &record.UpdatedAt}
}

func scanRepositoryClone(row scanner) (repositoryCloneRecord, error) {
	var record repositoryCloneRecord
	if err := row.Scan(repositoryCloneScanTargets(&record)...); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return repositoryCloneRecord{}, ErrJobUnavailable
		}
		return repositoryCloneRecord{}, err
	}
	return record, nil
}

func (r *PostgresRepository) CreateRepositoryClone(ctx context.Context, value repositoryCloneRecord, activeLimit int) (repositoryCloneRecord, error) {
	if r == nil || r.pool == nil || activeLimit < 1 {
		return repositoryCloneRecord{}, ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return repositoryCloneRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if value.ProjectID != "" {
		if err = checkProjectWriteTx(ctx, tx, projectScope(value.UserID, value.WorkspaceID, value.ProjectID)); err != nil {
			return repositoryCloneRecord{}, err
		}
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('fusion:repository-clone:' || $1))`, value.UserID); err != nil {
		return repositoryCloneRecord{}, err
	}
	if (value.ConversationID == "") == (value.ProjectID == "") {
		return repositoryCloneRecord{}, ErrInvalid
	}
	var existing repositoryCloneRecord
	var findErr error
	if value.ProjectID != "" {
		existing, findErr = scanRepositoryClone(tx.QueryRow(ctx, `SELECT `+repositoryCloneColumns+` FROM workspace_agent_repository_clone_jobs WHERE user_id=$1 AND workspace_id=$2 AND project_id=$3 AND machine_id=$4 AND request_id=$5`, value.UserID, value.WorkspaceID, value.ProjectID, value.MachineID, value.RequestID))
	} else {
		var conversationID string
		if err = tx.QueryRow(ctx, `SELECT id FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL FOR UPDATE`, value.ConversationID, value.UserID, value.WorkspaceID).Scan(&conversationID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return repositoryCloneRecord{}, ErrNotFound
			}
			return repositoryCloneRecord{}, err
		}
		existing, findErr = scanRepositoryClone(tx.QueryRow(ctx, `SELECT `+repositoryCloneColumns+` FROM workspace_agent_repository_clone_jobs WHERE user_id=$1 AND conversation_id=$2 AND request_id=$3`, value.UserID, value.ConversationID, value.RequestID))
	}
	if findErr == nil {
		if existing.RequestSHA256 != value.RequestSHA256 {
			return repositoryCloneRecord{}, ErrConflict
		}
		return existing, tx.Commit(ctx)
	}
	if !errors.Is(findErr, ErrJobUnavailable) {
		return repositoryCloneRecord{}, findErr
	}
	var active int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM workspace_agent_repository_clone_jobs WHERE user_id=$1 AND state IN ('queued','running')`, value.UserID).Scan(&active); err != nil {
		return repositoryCloneRecord{}, err
	}
	if active >= activeLimit {
		return repositoryCloneRecord{}, ErrConflict
	}
	var conversationID any
	if value.ConversationID != "" {
		conversationID = value.ConversationID
	}
	record, err := scanRepositoryClone(tx.QueryRow(ctx, `INSERT INTO workspace_agent_repository_clone_jobs(id,workspace_id,conversation_id,project_id,machine_id,user_id,request_id,request_sha256,repository_url,branch,directory,connector_id,destination_key,state,path,error_code,lease_owner,lease_until,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,'queued',$14,'','',NULL,$15,$15) RETURNING `+repositoryCloneColumns, value.ID, value.WorkspaceID, conversationID, value.ProjectID, value.MachineID, value.UserID, value.RequestID, value.RequestSHA256, value.URL, value.Branch, value.Directory, value.ConnectorID, value.DestinationKey, value.Path, value.CreatedAt))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return repositoryCloneRecord{}, ErrConflict
		}
		return repositoryCloneRecord{}, err
	}
	return record, tx.Commit(ctx)
}

func (r *PostgresRepository) ListProjectRepositoryClones(ctx context.Context, userID, workspaceID, projectID, machineID string) ([]repositoryCloneRecord, error) {
	if r == nil || r.pool == nil || userID == "" || workspaceID == "" || projectID == "" {
		return nil, ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `SELECT `+repositoryCloneColumns+` FROM workspace_agent_repository_clone_jobs WHERE user_id=$1 AND workspace_id=$2 AND project_id=$3 AND machine_id=$4 ORDER BY (state IN ('queued','running')) DESC,created_at DESC,id DESC LIMIT 100`, userID, workspaceID, projectID, machineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []repositoryCloneRecord{}
	for rows.Next() {
		value, scanErr := scanRepositoryClone(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) ListRepositoryClones(ctx context.Context, userID, workspaceID, conversationID string) ([]repositoryCloneRecord, error) {
	if r == nil || r.pool == nil || userID == "" || workspaceID == "" || conversationID == "" {
		return nil, ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `SELECT `+repositoryCloneColumns+` FROM workspace_agent_repository_clone_jobs WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 ORDER BY (state IN ('queued','running')) DESC,created_at DESC,id DESC LIMIT 100`, userID, workspaceID, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []repositoryCloneRecord{}
	for rows.Next() {
		value, scanErr := scanRepositoryClone(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) ClaimRepositoryClone(ctx context.Context, owner string, ttl time.Duration, now time.Time) (repositoryCloneRecord, error) {
	if r == nil || r.pool == nil || owner == "" || ttl <= 0 {
		return repositoryCloneRecord{}, ErrInvalid
	}
	return scanRepositoryClone(r.pool.QueryRow(ctx, `WITH candidate AS (SELECT id FROM workspace_agent_repository_clone_jobs WHERE state='queued' ORDER BY created_at,id FOR UPDATE SKIP LOCKED LIMIT 1) UPDATE workspace_agent_repository_clone_jobs AS job SET state='running',lease_owner=$1,lease_until=$2,updated_at=$3 FROM candidate WHERE job.id=candidate.id RETURNING `+prefixedRepositoryCloneColumns("job"), owner, now.Add(ttl), now))
}

func prefixedRepositoryCloneColumns(alias string) string {
	return fmt.Sprintf(`%s.id::text,%s.workspace_id,coalesce(%s.conversation_id,''),%s.project_id,%s.machine_id,%s.user_id::text,%s.request_id,%s.request_sha256,%s.repository_url,%s.branch,%s.directory,%s.connector_id,%s.destination_key,%s.state,%s.path,%s.error_code,%s.lease_owner,%s.lease_until,%s.created_at,%s.updated_at`, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias)
}

func (r *PostgresRepository) CompleteRepositoryClone(ctx context.Context, id, owner, state, resultPath, errorCode string, now time.Time) error {
	if r == nil || r.pool == nil || id == "" || owner == "" || (state != RepositoryCloneSucceeded && state != RepositoryCloneFailed && state != RepositoryCloneInterrupted) {
		return ErrInvalid
	}
	command, err := r.pool.Exec(ctx, `UPDATE workspace_agent_repository_clone_jobs SET state=$3,path=$4,error_code=$5,lease_owner='',lease_until=NULL,updated_at=$6 WHERE id=$1 AND lease_owner=$2 AND state='running'`, id, owner, state, resultPath, errorCode, now)
	if err != nil {
		return err
	}
	if command.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (r *PostgresRepository) InterruptExpiredRepositoryClones(ctx context.Context, now time.Time) error {
	if r == nil || r.pool == nil {
		return ErrInvalid
	}
	_, err := r.pool.Exec(ctx, `UPDATE workspace_agent_repository_clone_jobs SET state='interrupted',error_code='chat.repository_clone_interrupted',lease_owner='',lease_until=NULL,updated_at=$1 WHERE state='running' AND lease_until <= $1`, now)
	return err
}

// ProjectRepositoryCloneQueue 只消费 Project 命令；会话专用 clone 仍由本地存储调度。
type ProjectRepositoryCloneQueue struct{ *PostgresRepository }

func (r ProjectRepositoryCloneQueue) ClaimRepositoryClone(ctx context.Context, owner string, ttl time.Duration, now time.Time) (repositoryCloneRecord, error) {
	if r.PostgresRepository == nil || r.pool == nil || owner == "" || ttl <= 0 {
		return repositoryCloneRecord{}, ErrInvalid
	}
	return scanRepositoryClone(r.pool.QueryRow(ctx, `WITH candidate AS (SELECT id FROM workspace_agent_repository_clone_jobs WHERE project_id<>'' AND state='queued' ORDER BY created_at,id FOR UPDATE SKIP LOCKED LIMIT 1) UPDATE workspace_agent_repository_clone_jobs AS job SET state='running',lease_owner=$1,lease_until=$2,updated_at=$3 FROM candidate WHERE job.id=candidate.id RETURNING `+prefixedRepositoryCloneColumns("job"), owner, now.Add(ttl), now))
}

func (r ProjectRepositoryCloneQueue) InterruptExpiredRepositoryClones(ctx context.Context, now time.Time) error {
	if r.PostgresRepository == nil || r.pool == nil {
		return ErrInvalid
	}
	_, err := r.pool.Exec(ctx, `UPDATE workspace_agent_repository_clone_jobs SET state='interrupted',error_code='chat.repository_clone_interrupted',lease_owner='',lease_until=NULL,updated_at=$1 WHERE project_id<>'' AND state='running' AND lease_until <= $1`, now)
	return err
}
