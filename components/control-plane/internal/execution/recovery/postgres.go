package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ Pool *pgxpool.Pool }

func (s PostgresStore) Migrate(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS execution_recovery_commands (
 workspace_id text NOT NULL,kind text NOT NULL,run_id text NOT NULL,command_id text NOT NULL,
 actor_id text NOT NULL,expected_generation bigint NOT NULL CHECK(expected_generation>0),
 payload jsonb NOT NULL,fingerprint text NOT NULL,status text NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','applied','rejected')),
 receipt jsonb,failure text NOT NULL DEFAULT '',lease_token text NOT NULL DEFAULT '',lease_until timestamptz,
 next_attempt_at timestamptz NOT NULL DEFAULT now(),created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(workspace_id,kind,run_id,command_id));
 CREATE UNIQUE INDEX IF NOT EXISTS execution_recovery_active ON execution_recovery_commands(workspace_id,kind,run_id) WHERE status='pending';`)
	return err
}

const commandColumns = `workspace_id,kind,run_id,command_id,actor_id,expected_generation,payload,fingerprint,status,COALESCE(receipt,'null'::jsonb),failure,lease_token`

func scanCommand(row pgx.Row) (Command, error) {
	var c Command
	err := row.Scan(&c.WorkspaceID, &c.Kind, &c.RunID, &c.CommandID, &c.ActorID, &c.ExpectedGeneration, &c.Payload, &c.Fingerprint, &c.Status, &c.Receipt, &c.Failure, &c.LeaseToken)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

func valid(c Command) bool {
	return c.WorkspaceID != "" && c.Kind != "" && c.RunID != "" && c.CommandID != "" && len(c.CommandID) <= 200 && c.ActorID != "" && c.ExpectedGeneration > 0 && json.Valid(c.Payload)
}

func (s PostgresStore) Accept(ctx context.Context, c Command) (Command, error) {
	if !valid(c) {
		return Command{}, ErrConflict
	}
	c.Fingerprint = Fingerprint(c.ActorID, c.Payload)
	_, err := s.Pool.Exec(ctx, `INSERT INTO execution_recovery_commands(workspace_id,kind,run_id,command_id,actor_id,expected_generation,payload,fingerprint) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`, c.WorkspaceID, c.Kind, c.RunID, c.CommandID, c.ActorID, c.ExpectedGeneration, c.Payload, c.Fingerprint)
	if err != nil {
		return Command{}, err
	}
	stored, err := s.Get(ctx, c.Key)
	if errors.Is(err, ErrNotFound) {
		return Command{}, ErrConflict
	}
	if err != nil {
		return Command{}, err
	}
	if stored.Fingerprint != c.Fingerprint {
		return Command{}, ErrConflict
	}
	return stored, nil
}

func (s PostgresStore) Get(ctx context.Context, k Key) (Command, error) {
	return scanCommand(s.Pool.QueryRow(ctx, `SELECT `+commandColumns+` FROM execution_recovery_commands WHERE workspace_id=$1 AND kind=$2 AND run_id=$3 AND command_id=$4`, k.WorkspaceID, k.Kind, k.RunID, k.CommandID))
}

func (s PostgresStore) Pending(ctx context.Context, kind string, limit int) ([]Command, error) {
	if limit < 1 || limit > 100 {
		limit = 20
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+commandColumns+` FROM execution_recovery_commands WHERE kind=$1 AND status='pending' AND next_attempt_at<=now() AND (lease_until IS NULL OR lease_until<now()) ORDER BY next_attempt_at,created_at LIMIT $2`, kind, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Command
	for rows.Next() {
		c, err := scanCommand(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

func (s PostgresStore) Claim(ctx context.Context, k Key, ttl time.Duration) (Command, error) {
	c, err := scanCommand(s.Pool.QueryRow(ctx, `UPDATE execution_recovery_commands SET lease_token=$5,lease_until=now()+$6*interval '1 second',updated_at=now() WHERE workspace_id=$1 AND kind=$2 AND run_id=$3 AND command_id=$4 AND status='pending' AND (lease_until IS NULL OR lease_until<now()) RETURNING `+commandColumns, k.WorkspaceID, k.Kind, k.RunID, k.CommandID, uuid.NewString(), ttl.Seconds()))
	if !errors.Is(err, ErrNotFound) {
		return c, err
	}
	c, err = s.Get(ctx, k)
	if err != nil {
		return c, err
	}
	if c.Status == "pending" {
		return c, ErrPending
	}
	return c, nil
}

func (s PostgresStore) Complete(ctx context.Context, c Command, receipt json.RawMessage, failure string) error {
	status := "applied"
	if failure != "" {
		status = "rejected"
	}
	if len(receipt) == 0 {
		receipt = json.RawMessage(`null`)
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE execution_recovery_commands SET status=$6,receipt=$7,failure=$8,lease_token='',lease_until=NULL,updated_at=now() WHERE workspace_id=$1 AND kind=$2 AND run_id=$3 AND command_id=$4 AND status='pending' AND lease_token=$5 AND lease_until>now()`, c.WorkspaceID, c.Kind, c.RunID, c.CommandID, c.LeaseToken, status, receipt, failure)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (s PostgresStore) Retry(ctx context.Context, c Command) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE execution_recovery_commands SET lease_token='',lease_until=NULL,next_attempt_at=now()+interval '2 seconds',updated_at=now() WHERE workspace_id=$1 AND kind=$2 AND run_id=$3 AND command_id=$4 AND status='pending' AND lease_token=$5 AND lease_until>now()`, c.WorkspaceID, c.Kind, c.RunID, c.CommandID, c.LeaseToken)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

// Active 包含已领取或退避中的意图，用于产品命令冲突检查。
func (s PostgresStore) Active(ctx context.Context, k Key) (bool, error) {
	var active bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM execution_recovery_commands WHERE workspace_id=$1 AND kind=$2 AND run_id=$3 AND status='pending')`, k.WorkspaceID, k.Kind, k.RunID).Scan(&active)
	return active, err
}
