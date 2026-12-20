package agentsservice

import (
	"context"
	"encoding/json"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

type resourceResolutionStore interface {
	ResolveRunResources(context.Context, string, string, uint64, string) (automation.Run, error)
}

// ResolveRunResources 供管理员在 Run 终态后明确记录核对事实，同一代次重复调用幂等。
func (s *Service) ResolveRunResources(ctx context.Context, p iam.Principal, workspace, id string, generation uint64) (automation.Run, error) {
	if !allowed(p, workspace, true) || (!p.CanManageWorkspace(workspace) && !p.HasRole(iam.RoleSystemAdmin)) {
		return automation.Run{}, ErrForbidden
	}
	store, ok := s.Store.(resourceResolutionStore)
	if !ok {
		return automation.Run{}, ErrUnavailable
	}
	return store.ResolveRunResources(ctx, workspace, id, generation, p.SubjectID)
}

func (s PostgresStore) ResolveRunResources(ctx context.Context, workspace, id string, generation uint64, user string) (automation.Run, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return automation.Run{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	run, err := readJSON[automation.Run](tx.QueryRow(ctx, `SELECT body FROM cowork_dag_runs WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, workspace, id))
	if err != nil {
		return run, err
	}
	if generation == 0 || runGeneration(run) != generation || !terminalRunStatus(run.Status) {
		return run, ErrConflict
	}
	for _, resolution := range run.ResourceResolutions {
		if resolution.Generation == generation {
			return run, tx.Commit(ctx)
		}
	}
	return finalizeResourceResolution(ctx, tx, run, generation, user)
}

func finalizeResourceResolution(ctx context.Context, tx pgx.Tx, run automation.Run, generation uint64, user string) (automation.Run, error) {
	run.ResourceResolutions = append(run.ResourceResolutions, automation.ResourceResolution{Generation: generation, UserID: user, ResolvedAt: time.Now().UTC()})
	if err := writeRunBody(ctx, tx, run); err != nil {
		return run, err
	}
	return run, tx.Commit(ctx)
}

// writeRunBody 写入 Run 投影和状态列。
func writeRunBody(ctx context.Context, tx pgx.Tx, run automation.Run) error {
	raw, err := json.Marshal(run)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE cowork_dag_runs SET status=$3,body=$4 WHERE workspace_id=$1 AND id=$2`, run.WorkspaceID, run.ID, run.Status, raw)
	return err
}
