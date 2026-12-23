package workspaceagent

import (
	"context"
	"errors"

	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	"github.com/jackc/pgx/v5"
)

func lockProjectMutation(ctx context.Context, tx pgx.Tx, scope projectMutationScope) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, environment.ProjectMutationLockKey(scope))
	return err
}

func checkProjectWriteTx(ctx context.Context, tx pgx.Tx, scope projectMutationScope) error {
	if err := lockProjectMutation(ctx, tx, scope); err != nil {
		return err
	}
	var blocked bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_agent_project_purges WHERE user_id=$1 AND workspace_id=$2 AND project_id=$3)`, scope.User, scope.Workspace, scope.Project).Scan(&blocked)
	if err == nil && blocked {
		return ErrConflict
	}
	return err
}

// projectPurgeReceipt 只重放已完成墓碑；旧未完成记录不能替代 Runner 本地准入。
func (r *PostgresRepository) projectPurgeReceipt(ctx context.Context, scope projectMutationScope, digest string) (bool, error) {
	complete, err := readProjectPurge(ctx, r.pool, scope, digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return complete, err
}

func readProjectPurge(ctx context.Context, q dispatchQuery, scope projectMutationScope, digest string) (bool, error) {
	var current, state string
	err := q.QueryRow(ctx, `SELECT request_sha256,state FROM workspace_agent_project_purges WHERE user_id=$1 AND workspace_id=$2 AND project_id=$3`, scope.User, scope.Workspace, scope.Project).Scan(&current, &state)
	if err != nil {
		return false, err
	}
	if state != "completed" {
		return false, nil
	}
	if current != digest {
		return false, ErrIdempotencyConflict
	}
	return true, nil
}

func ensureProjectPurgeTombstone(ctx context.Context, tx pgx.Tx, scope projectMutationScope, digest string) (bool, error) {
	complete, err := readProjectPurge(ctx, tx, scope, digest)
	if complete || (err != nil && !errors.Is(err, pgx.ErrNoRows)) {
		return complete, err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, `INSERT INTO workspace_agent_project_purges(user_id,workspace_id,project_id,request_sha256,state) VALUES($1,$2,$3,$4,'purging')`, scope.User, scope.Workspace, scope.Project, digest)
	} else {
		_, err = tx.Exec(ctx, `UPDATE workspace_agent_project_purges SET request_sha256=$4,state='purging',failure_code='',conversation_ids='{}',updated_at=now() WHERE user_id=$1 AND workspace_id=$2 AND project_id=$3`, scope.User, scope.Workspace, scope.Project, digest)
	}
	return false, err
}

// finishProjectPurge 仅在 Runner 已持久确认成功后，原子提交中心墓碑和索引清理。
func (r *PostgresRepository) finishProjectPurge(ctx context.Context, s projectMutationScope, digest string, conversations []string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockProjectMutation(ctx, tx, s); err != nil {
		return err
	}
	complete, err := ensureProjectPurgeTombstone(ctx, tx, s, digest)
	if err != nil || complete {
		return err
	}
	if err = deleteProjectControlIndexes(ctx, tx, s); err != nil {
		return err
	}
	if err = deleteProjectSourceBindings(ctx, tx, s, conversations); err != nil {
		return err
	}
	if conversations == nil {
		conversations = []string{}
	}
	_, err = tx.Exec(ctx, `UPDATE workspace_agent_project_purges SET state='completed',failure_code='',conversation_ids=$4,updated_at=now() WHERE user_id=$1 AND workspace_id=$2 AND project_id=$3`, s.User, s.Workspace, s.Project, conversations)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
