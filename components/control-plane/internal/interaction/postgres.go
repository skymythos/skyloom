package interaction

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_operations.sql
var operationsMigration string

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) (*PostgresStore, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresStore{pool: pool}, nil
}
func (s *PostgresStore) Migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, operationsMigration)
	return err
}

const operationColumns = `id,workspace_id,actor_user_id,idempotency_key,item_id,source_kind,request_version,action_id,inputs,canonical_fingerprint,canonical_version,schema_version,source_payload,source_command_key,state,dispatch_phase,outcome,failure_code,lease_token,lease_until,attempts,accepted_at,updated_at,resolved_at`

func scanOperation(row pgx.Row) (Operation, error) {
	var op Operation
	var inputs []byte
	err := row.Scan(&op.ID, &op.WorkspaceID, &op.ActorUserID, &op.IdempotencyKey, &op.ItemID, &op.SourceKind, &op.RequestVersion, &op.ActionID, &inputs, &op.Fingerprint, &op.CanonicalVersion, &op.SchemaVersion, &op.Payload, &op.SourceCommandKey, &op.State, &op.DispatchPhase, &op.Outcome, &op.FailureCode, &op.LeaseToken, &op.LeaseUntil, &op.Attempts, &op.AcceptedAt, &op.UpdatedAt, &op.ResolvedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Operation{}, ErrNotFound
	}
	if err != nil {
		return Operation{}, err
	}
	if err = json.Unmarshal(inputs, &op.Inputs); err != nil {
		return Operation{}, err
	}
	return op, nil
}

func (s *PostgresStore) Accept(ctx context.Context, op Operation) (Operation, error) {
	fingerprint, err := intentFingerprint(op.SourceKind, op.Intent)
	if err != nil || op.SchemaVersion <= 0 || !validPayload(op.Payload) || op.CanonicalVersion != 1 || op.Fingerprint != fingerprint {
		return Operation{}, ErrInvalid
	}
	inputs := op.Inputs
	if inputs == nil {
		inputs = map[string]string{}
	}
	raw, err := json.Marshal(inputs)
	if err != nil {
		return Operation{}, err
	}
	id := uuid.NewString()
	_, err = s.pool.Exec(ctx, `INSERT INTO interaction_operations(id,workspace_id,actor_user_id,idempotency_key,item_id,source_kind,request_version,action_id,inputs,canonical_fingerprint,canonical_version,schema_version,source_payload,source_command_key)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) ON CONFLICT(workspace_id,actor_user_id,idempotency_key) DO NOTHING`, id, op.WorkspaceID, op.ActorUserID, op.IdempotencyKey, op.ItemID, op.SourceKind, op.RequestVersion, op.ActionID, raw, fingerprint, op.CanonicalVersion, op.SchemaVersion, op.Payload, "interaction:"+id)
	if err != nil {
		return Operation{}, err
	}
	stored, err := s.Lookup(ctx, op.Scope, op.IdempotencyKey)
	if err != nil {
		return Operation{}, err
	}
	if stored.Fingerprint != fingerprint {
		return Operation{}, ErrConflict
	}
	return stored, nil
}
func (s *PostgresStore) Lookup(ctx context.Context, scope Scope, key string) (Operation, error) {
	if !validScope(scope) || !validText(key, 200) {
		return Operation{}, ErrInvalid
	}
	return scanOperation(s.pool.QueryRow(ctx, `SELECT `+operationColumns+` FROM interaction_operations WHERE workspace_id=$1 AND actor_user_id=$2 AND idempotency_key=$3`, scope.WorkspaceID, scope.ActorUserID, key))
}
func (s *PostgresStore) Get(ctx context.Context, scope Scope, id string) (Operation, error) {
	if !validScope(scope) || !validText(id, 200) {
		return Operation{}, ErrInvalid
	}
	return scanOperation(s.pool.QueryRow(ctx, `SELECT `+operationColumns+` FROM interaction_operations WHERE workspace_id=$1 AND actor_user_id=$2 AND id=$3`, scope.WorkspaceID, scope.ActorUserID, id))
}
func (s *PostgresStore) Claim(ctx context.Context, ttl time.Duration) (Operation, error) {
	if ttl <= 0 || ttl > 5*time.Minute {
		return Operation{}, ErrInvalid
	}
	// 子查询锁定与 UPDATE 同语句完成，不存在两个 worker 取得相同有效租约的窗口。
	return scanOperation(s.pool.QueryRow(ctx, `UPDATE interaction_operations SET lease_token=$1,lease_until=now()+$2*interval '1 second',attempts=attempts+1,updated_at=now(),state=CASE WHEN dispatch_phase='unattempted' THEN 'executing' ELSE 'reconciling' END
 WHERE id=(SELECT id FROM interaction_operations WHERE state IN ('accepted','executing','reconciling') AND available_at<=now() AND (lease_until IS NULL OR lease_until<=now()) ORDER BY available_at,accepted_at,id FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING `+operationColumns, uuid.NewString(), ttl.Seconds()))
}
func (s *PostgresStore) MarkDispatched(ctx context.Context, op Operation) (Operation, error) {
	stored, err := scanOperation(s.pool.QueryRow(ctx, `UPDATE interaction_operations SET dispatch_phase='may_have_been_sent',updated_at=now() WHERE id=$1 AND lease_token=$2 AND lease_until>now() AND state IN ('executing','reconciling') RETURNING `+operationColumns, op.ID, op.LeaseToken))
	if errors.Is(err, ErrNotFound) {
		return Operation{}, ErrLeaseLost
	}
	return stored, err
}
func validResolution(r Resolution) bool {
	if r.State == Confirmed {
		return validPayload(r.Outcome) && r.FailureCode == ""
	}
	return r.State == Rejected && validText(r.FailureCode, 100) && (len(r.Outcome) == 0 || validPayload(r.Outcome))
}
func (s *PostgresStore) Finish(ctx context.Context, op Operation, r Resolution) error {
	if !validResolution(r) {
		return ErrInvalid
	}
	tag, err := s.pool.Exec(ctx, `UPDATE interaction_operations SET state=$3,outcome=$4,failure_code=$5,resolved_at=now(),updated_at=now(),lease_token='',lease_until=NULL WHERE id=$1 AND lease_token=$2 AND lease_until>now() AND state IN ('executing','reconciling') AND ($3<>'confirmed' OR dispatch_phase='may_have_been_sent')`, op.ID, op.LeaseToken, r.State, nullableJSON(r.Outcome), r.FailureCode)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}
func (s *PostgresStore) Defer(ctx context.Context, op Operation, code string, delay time.Duration) error {
	if len(code) > 100 || delay < 0 || delay > 24*time.Hour {
		return ErrInvalid
	}
	tag, err := s.pool.Exec(ctx, `UPDATE interaction_operations SET state=CASE WHEN dispatch_phase='unattempted' THEN 'accepted' ELSE 'reconciling' END,failure_code=$3,available_at=now()+$4*interval '1 second',updated_at=now(),lease_token='',lease_until=NULL WHERE id=$1 AND lease_token=$2 AND lease_until>now() AND state IN ('executing','reconciling')`, op.ID, op.LeaseToken, code, delay.Seconds())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}
func nullableJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return raw
}

var _ Store = (*PostgresStore)(nil)
