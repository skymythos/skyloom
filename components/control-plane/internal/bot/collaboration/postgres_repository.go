package collaboration

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	paths, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("list Role Agent migrations: %w", err)
	}
	sort.Strings(paths)
	for _, path := range paths {
		body, readErr := migrationFiles.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("read Role Agent migration %s: %w", path, readErr)
		}
		if _, err = r.pool.Exec(ctx, string(body)); err != nil {
			return fmt.Errorf("migrate Role Agent %s: %w", path, err)
		}
	}
	return nil
}

const recommendationColumns = `id::text,conversation_id,workspace_id,user_id::text,COALESCE(turn_id,''),source,reason,agent_lock,status,revision,idempotency_key,created_at,updated_at,decided_at`
const sessionColumns = `id::text,recommendation_id::text,conversation_id,workspace_id,user_id::text,agent_lock,status,revision,remote_context_id,remote_task_id,last_invocation_id,last_invocation_turn_id,last_instruction,execution_id,last_output,last_failure_code,execution_binding,memory_intent,execution_target,created_at,updated_at,left_at,capability_allowance,last_content`
const eventColumns = `id::text,conversation_id,COALESCE(recommendation_id::text,''),COALESCE(session_id::text,''),COALESCE(turn_id,''),type,actor_user_id::text,data,occurred_at`

type scanner interface{ Scan(...any) error }

func scanRecommendation(row scanner) (Recommendation, error) {
	var value Recommendation
	var agent []byte
	if err := row.Scan(&value.ID, &value.ConversationID, &value.WorkspaceID, &value.UserID, &value.TurnID, &value.Source, &value.Reason, &agent, &value.Status, &value.Revision, &value.IdempotencyKey, &value.CreatedAt, &value.UpdatedAt, &value.DecidedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Recommendation{}, ErrNotFound
		}
		return Recommendation{}, err
	}
	if json.Unmarshal(agent, &value.Agent) != nil {
		return Recommendation{}, ErrInvalid
	}
	return value, nil
}

func scanSession(row scanner) (Session, error) {
	var value Session
	var agent, binding, intent, target, allowance, content []byte
	if err := row.Scan(&value.ID, &value.RecommendationID, &value.ConversationID, &value.WorkspaceID, &value.UserID, &agent, &value.Status, &value.Revision, &value.RemoteContextID, &value.RemoteTaskID, &value.LastInvocationID, &value.LastInvocationTurnID, &value.LastInstruction, &value.ExecutionID, &value.LastOutput, &value.LastFailureCode, &binding, &intent, &target, &value.CreatedAt, &value.UpdatedAt, &value.LeftAt, &allowance, &content); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, ErrNotFound
		}
		return Session{}, err
	}
	if json.Unmarshal(agent, &value.Agent) != nil {
		return Session{}, ErrInvalid
	}
	if len(binding) > 0 && json.Unmarshal(binding, &value.ExecutionBinding) != nil {
		return Session{}, ErrInvalid
	}
	if len(intent) > 0 && string(intent) != "null" && json.Unmarshal(intent, &value.MemoryIntent) != nil {
		return Session{}, ErrInvalid
	}
	if len(target) > 0 && string(target) != "null" && json.Unmarshal(target, &value.ExecutionTarget) != nil {
		return Session{}, ErrInvalid
	}
	if len(allowance) > 0 && string(allowance) != "null" && json.Unmarshal(allowance, &value.CapabilityAllowance) != nil {
		return Session{}, ErrInvalid
	}
	if len(content) > 0 && string(content) != "null" && json.Unmarshal(content, &value.LastContent) != nil {
		return Session{}, ErrInvalid
	}
	return value, nil
}

func scanEvent(row scanner) (Event, error) {
	var value Event
	var data []byte
	if err := row.Scan(&value.ID, &value.ConversationID, &value.RecommendationID, &value.SessionID, &value.TurnID, &value.Type, &value.ActorUserID, &data, &value.OccurredAt); err != nil {
		return Event{}, err
	}
	value.Data = append(json.RawMessage(nil), data...)
	return value, nil
}

func (r *PostgresRepository) CreateRecommendation(ctx context.Context, value Recommendation, event Event) (Recommendation, error) {
	agent, err := json.Marshal(value.Agent)
	if err != nil {
		return Recommendation{}, ErrInvalid
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Recommendation{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `INSERT INTO role_agent_recommendations(id,conversation_id,workspace_id,user_id,turn_id,source,reason,agent_lock,status,revision,idempotency_key,created_at,updated_at) VALUES($1,$2,$3,$4,NULLIF($5,''),$6,$7,$8,$9,$10,$11,$12,$13)`, value.ID, value.ConversationID, value.WorkspaceID, value.UserID, value.TurnID, value.Source, value.Reason, agent, value.Status, value.Revision, value.IdempotencyKey, value.CreatedAt, value.UpdatedAt)
	if err != nil {
		mapped := mapPostgresError(err)
		if errors.Is(mapped, ErrConflict) {
			existing, findErr := scanRecommendation(tx.QueryRow(ctx, `SELECT `+recommendationColumns+` FROM role_agent_recommendations WHERE workspace_id=$1 AND user_id=$2 AND idempotency_key=$3`, value.WorkspaceID, value.UserID, value.IdempotencyKey))
			if findErr == nil && sameRecommendationRequest(existing, value) {
				return existing, nil
			}
		}
		return Recommendation{}, mapped
	}
	if err = insertEvent(ctx, tx, event); err != nil {
		return Recommendation{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Recommendation{}, err
	}
	return cloneRecommendation(value), nil
}

func (r *PostgresRepository) FindRecommendationByKey(ctx context.Context, userID, workspaceID, key string) (Recommendation, error) {
	return scanRecommendation(r.pool.QueryRow(ctx, `SELECT `+recommendationColumns+` FROM role_agent_recommendations WHERE user_id=$1 AND workspace_id=$2 AND idempotency_key=$3`, userID, workspaceID, key))
}

func (r *PostgresRepository) GetRecommendation(ctx context.Context, id string) (Recommendation, error) {
	return scanRecommendation(r.pool.QueryRow(ctx, `SELECT `+recommendationColumns+` FROM role_agent_recommendations WHERE id=$1`, id))
}

func (r *PostgresRepository) DecideRecommendation(ctx context.Context, id, userID string, expected uint64, status RecommendationStatus, session Session, event Event) (Recommendation, *Session, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Recommendation{}, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	command, err := tx.Exec(ctx, `UPDATE role_agent_recommendations SET status=$3,revision=revision+1,updated_at=$4,decided_at=$4 WHERE id=$1 AND user_id=$2 AND revision=$5 AND status='pending'`, id, userID, status, event.OccurredAt, expected)
	if err != nil {
		return Recommendation{}, nil, mapPostgresError(err)
	}
	if command.RowsAffected() != 1 {
		return Recommendation{}, nil, ErrConflict
	}
	var created *Session
	if status == RecommendationConfirmed {
		agent, marshalErr := json.Marshal(session.Agent)
		if marshalErr != nil {
			return Recommendation{}, nil, ErrInvalid
		}
		binding, marshalErr := json.Marshal(session.ExecutionBinding)
		if marshalErr != nil {
			return Recommendation{}, nil, ErrInvalid
		}
		_, err = tx.Exec(ctx, `INSERT INTO role_agent_sessions(id,recommendation_id,conversation_id,workspace_id,user_id,agent_lock,status,revision,created_at,updated_at,execution_binding) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, session.ID, session.RecommendationID, session.ConversationID, session.WorkspaceID, session.UserID, agent, session.Status, session.Revision, session.CreatedAt, session.UpdatedAt, binding)
		if err != nil {
			return Recommendation{}, nil, mapPostgresError(err)
		}
		cloned := cloneSession(session)
		created = &cloned
	}
	if err = insertEvent(ctx, tx, event); err != nil {
		return Recommendation{}, nil, err
	}
	value, err := scanRecommendation(tx.QueryRow(ctx, `SELECT `+recommendationColumns+` FROM role_agent_recommendations WHERE id=$1`, id))
	if err != nil {
		return Recommendation{}, nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Recommendation{}, nil, err
	}
	return value, created, nil
}

func (r *PostgresRepository) GetSession(ctx context.Context, id string) (Session, error) {
	return scanSession(r.pool.QueryRow(ctx, `SELECT `+sessionColumns+` FROM role_agent_sessions WHERE id=$1`, id))
}

func (r *PostgresRepository) ListWorkingManagedSessions(ctx context.Context, afterID string, limit int) ([]Session, error) {
	if limit <= 0 {
		return []Session{}, nil
	}
	query := `SELECT ` + sessionColumns + ` FROM role_agent_sessions WHERE status=$1 AND agent_lock->>'executionKind'=$2 AND last_invocation_id<>'' AND last_invocation_turn_id<>''`
	arguments := []any{SessionWorking, assetlibrary.AgentExecutionManagedRole}
	if afterID != "" {
		query += ` AND id>$3::uuid`
		arguments = append(arguments, afterID)
	}
	query += ` ORDER BY id LIMIT $` + fmt.Sprint(len(arguments)+1)
	arguments = append(arguments, limit)
	rows, err := r.pool.Query(ctx, query, arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Session{}
	for rows.Next() {
		value, scanErr := scanSession(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) ListConversation(ctx context.Context, userID, workspaceID, conversationID string) (ConversationState, error) {
	state := ConversationState{Recommendations: []Recommendation{}, Sessions: []Session{}, Events: []Event{}}
	rows, err := r.pool.Query(ctx, `SELECT `+recommendationColumns+` FROM role_agent_recommendations WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 ORDER BY created_at,id`, userID, workspaceID, conversationID)
	if err != nil {
		return ConversationState{}, err
	}
	for rows.Next() {
		value, scanErr := scanRecommendation(rows)
		if scanErr != nil {
			rows.Close()
			return ConversationState{}, scanErr
		}
		state.Recommendations = append(state.Recommendations, value)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return ConversationState{}, err
	}
	rows, err = r.pool.Query(ctx, `SELECT `+sessionColumns+` FROM role_agent_sessions WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 ORDER BY created_at,id`, userID, workspaceID, conversationID)
	if err != nil {
		return ConversationState{}, err
	}
	for rows.Next() {
		value, scanErr := scanSession(rows)
		if scanErr != nil {
			rows.Close()
			return ConversationState{}, scanErr
		}
		state.Sessions = append(state.Sessions, value)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return ConversationState{}, err
	}
	rows, err = r.pool.Query(ctx, `SELECT `+eventColumns+` FROM role_agent_events WHERE conversation_id=$1 ORDER BY occurred_at,id`, conversationID)
	if err != nil {
		return ConversationState{}, err
	}
	defer rows.Close()
	for rows.Next() {
		value, scanErr := scanEvent(rows)
		if scanErr != nil {
			return ConversationState{}, scanErr
		}
		state.Events = append(state.Events, value)
	}
	return state, rows.Err()
}

func (r *PostgresRepository) UpdateSession(ctx context.Context, value Session, expected uint64, event Event) (Session, error) {
	agent, err := json.Marshal(value.Agent)
	if err != nil {
		return Session{}, ErrInvalid
	}
	var intent []byte
	if value.MemoryIntent != nil {
		if intent, err = json.Marshal(value.MemoryIntent); err != nil {
			return Session{}, ErrInvalid
		}
	}
	var target []byte
	if value.ExecutionTarget != nil {
		if target, err = json.Marshal(value.ExecutionTarget); err != nil {
			return Session{}, ErrInvalid
		}
	}
	var allowance []byte
	if value.CapabilityAllowance != nil {
		if allowance, err = json.Marshal(value.CapabilityAllowance); err != nil {
			return Session{}, ErrInvalid
		}
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Session{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// 与会话删除使用同一行锁，避免授权后会话被删除而异步执行仍然启动。
	if value.Status == SessionWorking {
		var conversationID string
		if err = tx.QueryRow(ctx, `SELECT id FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL FOR UPDATE`, value.ConversationID, value.UserID, value.WorkspaceID).Scan(&conversationID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Session{}, ErrNotFound
			}
			return Session{}, err
		}
	}
	content, err := json.Marshal(value.LastContent)
	if err != nil {
		return Session{}, ErrInvalid
	}
	command, err := tx.Exec(ctx, `UPDATE role_agent_sessions SET agent_lock=$2,status=$3,revision=$4,remote_context_id=$5,remote_task_id=$6,last_invocation_id=$7,last_invocation_turn_id=$8,last_instruction=$9,execution_id=$10,last_output=$11,last_failure_code=$12,updated_at=$13,left_at=$14,memory_intent=$19,execution_target=$20,capability_allowance=$21,last_content=$22 WHERE id=$1 AND revision=$15 AND user_id=$16 AND workspace_id=$17 AND conversation_id=$18`, value.ID, agent, value.Status, value.Revision, value.RemoteContextID, value.RemoteTaskID, value.LastInvocationID, value.LastInvocationTurnID, value.LastInstruction, value.ExecutionID, value.LastOutput, value.LastFailureCode, value.UpdatedAt, value.LeftAt, expected, value.UserID, value.WorkspaceID, value.ConversationID, intent, target, allowance, content)
	if err != nil {
		return Session{}, mapPostgresError(err)
	}
	if command.RowsAffected() != 1 || value.Revision != expected+1 {
		return Session{}, ErrConflict
	}
	if err = insertEvent(ctx, tx, event); err != nil {
		return Session{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Session{}, err
	}
	return cloneSession(value), nil
}

const credentialColumns = `user_id::text,workspace_id,agent_asset_id::text,scheme,kind,header_name,true,revision,updated_at,ciphertext,key_version`

func scanCredential(row scanner) (credentialRecord, error) {
	var value credentialRecord
	if err := row.Scan(&value.UserID, &value.WorkspaceID, &value.AgentAssetID, &value.Scheme, &value.Kind, &value.HeaderName, &value.Configured, &value.Revision, &value.UpdatedAt, &value.Ciphertext, &value.KeyVersion); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return credentialRecord{}, ErrNotFound
		}
		return credentialRecord{}, err
	}
	return value, nil
}

func (r *PostgresRepository) ListCredentials(ctx context.Context, userID, workspaceID, assetID string) ([]credentialRecord, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+credentialColumns+` FROM role_agent_credentials WHERE user_id=$1 AND workspace_id=$2 AND agent_asset_id=$3 ORDER BY scheme`, userID, workspaceID, assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []credentialRecord{}
	for rows.Next() {
		value, scanErr := scanCredential(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) GetCredential(ctx context.Context, userID, workspaceID, assetID, scheme string) (credentialRecord, error) {
	return scanCredential(r.pool.QueryRow(ctx, `SELECT `+credentialColumns+` FROM role_agent_credentials WHERE user_id=$1 AND workspace_id=$2 AND agent_asset_id=$3 AND scheme=$4`, userID, workspaceID, assetID, scheme))
}

func (r *PostgresRepository) SaveCredential(ctx context.Context, value credentialRecord, expected uint64) (credentialRecord, error) {
	var command pgconn.CommandTag
	var err error
	if expected == 0 {
		command, err = r.pool.Exec(ctx, `INSERT INTO role_agent_credentials(user_id,workspace_id,agent_asset_id,scheme,kind,header_name,ciphertext,key_version,revision,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,1,$9) ON CONFLICT DO NOTHING`, value.UserID, value.WorkspaceID, value.AgentAssetID, value.Scheme, value.Kind, value.HeaderName, value.Ciphertext, value.KeyVersion, value.UpdatedAt)
	} else {
		command, err = r.pool.Exec(ctx, `UPDATE role_agent_credentials SET kind=$5,header_name=$6,ciphertext=$7,key_version=$8,revision=revision+1,updated_at=$9 WHERE user_id=$1 AND workspace_id=$2 AND agent_asset_id=$3 AND scheme=$4 AND revision=$10`, value.UserID, value.WorkspaceID, value.AgentAssetID, value.Scheme, value.Kind, value.HeaderName, value.Ciphertext, value.KeyVersion, value.UpdatedAt, expected)
	}
	if err != nil {
		return credentialRecord{}, mapPostgresError(err)
	}
	if command.RowsAffected() != 1 {
		return credentialRecord{}, ErrConflict
	}
	return r.GetCredential(ctx, value.UserID, value.WorkspaceID, value.AgentAssetID, value.Scheme)
}

func (r *PostgresRepository) DeleteCredential(ctx context.Context, userID, workspaceID, assetID, scheme string, expected uint64) error {
	command, err := r.pool.Exec(ctx, `DELETE FROM role_agent_credentials WHERE user_id=$1 AND workspace_id=$2 AND agent_asset_id=$3 AND scheme=$4 AND revision=$5`, userID, workspaceID, assetID, scheme, expected)
	if err != nil {
		return mapPostgresError(err)
	}
	if command.RowsAffected() != 1 {
		if _, getErr := r.GetCredential(ctx, userID, workspaceID, assetID, scheme); errors.Is(getErr, ErrNotFound) {
			return ErrNotFound
		}
		return ErrConflict
	}
	return nil
}

type eventExecutor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func insertEvent(ctx context.Context, executor eventExecutor, event Event) error {
	_, err := executor.Exec(ctx, `INSERT INTO role_agent_events(id,conversation_id,recommendation_id,session_id,turn_id,type,actor_user_id,data,occurred_at) VALUES($1,$2,NULLIF($3,'')::uuid,NULLIF($4,'')::uuid,NULLIF($5,''),$6,$7,$8,$9)`, event.ID, event.ConversationID, event.RecommendationID, event.SessionID, event.TurnID, event.Type, event.ActorUserID, event.Data, event.OccurredAt)
	return mapPostgresError(err)
}

func mapPostgresError(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23503":
			return ErrNotFound
		case "23505":
			return ErrConflict
		case "23514", "22P02":
			return ErrInvalid
		}
	}
	return err
}

// FindEmployeeSnapshot 只恢复本人的执行推荐中已经保存的配置快照。
func (r *PostgresRepository) FindEmployeeSnapshot(ctx context.Context, owner, workspace, id, snapshot string) (AgentLock, error) {
	var raw []byte
	err := r.pool.QueryRow(ctx, `SELECT agent_lock FROM role_agent_recommendations WHERE user_id=$1 AND workspace_id=$2 AND agent_lock->>'identitySource'='employee' AND agent_lock->>'assetId'=$3 AND agent_lock->>'releaseId'=$4 ORDER BY created_at DESC LIMIT 1`, owner, workspace, id, snapshot).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentLock{}, ErrNotFound
	}
	if err != nil {
		return AgentLock{}, err
	}
	var lock AgentLock
	err = json.Unmarshal(raw, &lock)
	return lock, err
}
