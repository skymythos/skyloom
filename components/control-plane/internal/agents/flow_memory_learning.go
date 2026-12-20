package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

const flowMemorySchema = `
CREATE TABLE IF NOT EXISTS cowork_flow_memory_settings (
 workspace_id text NOT NULL, definition_id text NOT NULL, enabled bool NOT NULL,
 PRIMARY KEY(workspace_id,definition_id));
CREATE TABLE IF NOT EXISTS cowork_flow_memory_queue (
 workspace_id text NOT NULL, run_id text NOT NULL, next_at timestamptz NOT NULL DEFAULT now(),
 failures integer NOT NULL DEFAULT 0, PRIMARY KEY(workspace_id,run_id));
CREATE INDEX IF NOT EXISTS cowork_flow_memory_queue_next ON cowork_flow_memory_queue(next_at);`

func (s PostgresStore) flowMemoryEnabled(ctx context.Context, workspace, definition string) (bool, error) {
	var enabled bool
	err := s.Pool.QueryRow(ctx, `SELECT m.enabled FROM cowork_flow_memory_settings m JOIN cowork_dag_definitions d
 ON d.workspace_id=m.workspace_id AND d.id=m.definition_id
 WHERE m.workspace_id=$1 AND m.definition_id=$2 AND d.deleted_at IS NULL`, workspace, definition).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return enabled, err
}

func (s PostgresStore) setFlowMemory(ctx context.Context, workspace, definition string, enabled bool) error {
	tag, err := s.Pool.Exec(ctx, `INSERT INTO cowork_flow_memory_settings(workspace_id,definition_id,enabled)
 SELECT workspace_id,id,$3 FROM cowork_dag_definitions WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL
 ON CONFLICT(workspace_id,definition_id) DO UPDATE SET enabled=excluded.enabled`, workspace, definition, enabled)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func enqueueFlowMemory(ctx context.Context, tx pgx.Tx, run automation.Run) error {
	if !canLearnFlowRun(run) {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO cowork_flow_memory_queue(workspace_id,run_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, run.WorkspaceID, run.ID)
	return err
}

func canLearnFlowRun(run automation.Run) bool {
	return !run.Trial && run.Memory != nil && run.Status == "succeeded"
}

func (s *Service) memoryWorker(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.processFlowMemory(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("Automation memory extraction will retry", "error", err)
			}
		}
	}
}

func (s *Service) processFlowMemory(ctx context.Context) error {
	tx, err := s.Memory.Store.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var workspace, id string
	var failures int
	err = tx.QueryRow(ctx, `SELECT workspace_id,run_id,failures FROM cowork_flow_memory_queue
 WHERE next_at<=now() ORDER BY next_at LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&workspace, &id, &failures)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	work, cancel := context.WithTimeout(ctx, 95*time.Second)
	learnErr := s.learnFlowMemory(work, workspace, id)
	cancel()
	if learnErr == nil {
		_, err = tx.Exec(ctx, `DELETE FROM cowork_flow_memory_queue WHERE workspace_id=$1 AND run_id=$2`, workspace, id)
	} else {
		delay := 5 << min(failures, 6)
		_, err = tx.Exec(ctx, `UPDATE cowork_flow_memory_queue SET failures=failures+1,next_at=now()+make_interval(secs => $3) WHERE workspace_id=$1 AND run_id=$2`, workspace, id, float64(delay))
	}
	if err != nil {
		return errors.Join(learnErr, err)
	}
	return errors.Join(learnErr, tx.Commit(ctx))
}

func (s *Service) learnFlowMemory(ctx context.Context, workspace, id string) error {
	run, err := s.Store.GetRun(ctx, workspace, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil || !canLearnFlowRun(run) {
		return err
	}
	on, err := s.Memory.Store.flowMemoryEnabled(ctx, workspace, run.DefinitionID)
	if err != nil || !on {
		return err
	}
	if _, err := s.writablePrincipal(ctx, run.RunAs, workspace); err != nil {
		if errors.Is(err, ErrForbidden) || errors.Is(err, iam.ErrAuthenticationFailed) {
			return nil
		}
		return err
	}
	return s.Memory.distillRun(ctx, run)
}

func (m *FlowMemory) distillRun(ctx context.Context, run automation.Run) error {
	for _, node := range run.Nodes {
		request, ok := flowMemoryEvidence(run, node)
		if !ok {
			continue
		}
		if _, err := m.Distiller.Distill(ctx, request); err != nil {
			if errors.Is(err, personalmemory.ErrInvalid) {
				continue
			}
			return err
		}
	}
	return nil
}

func flowMemoryEvidence(run automation.Run, node automation.NodeResult) (personalmemory.DistillationRequest, bool) {
	if node.Status != "succeeded" || node.AttemptID == "" || node.Generation == 0 || node.FinishedAt.IsZero() || len(node.Output) == 0 {
		return personalmemory.DistillationRequest{}, false
	}
	output, err := json.Marshal(node.Output)
	if err != nil || len(output) > 12<<10 || personalmemory.ValidateMemoryContent("Automation", string(output)) != nil {
		return personalmemory.DistillationRequest{}, false
	}
	target := flowMemoryScope(run.WorkspaceID, run.DefinitionID)
	id := runEventID(run, "flow-memory:"+node.ID+":"+node.AttemptID)
	return personalmemory.DistillationRequest{
		AutomationExecution: true, Target: &target,
		Job:      personalmemory.DistillationJob{ID: id, UserID: target.Owner, WorkspaceID: run.WorkspaceID, EvidenceIDs: []string{id}},
		Evidence: []personalmemory.MemoryEvidence{{ID: id, UserID: target.Owner, Title: "Successful Automation step output", Content: string(output)}},
		Metadata: map[string]any{"review_state": flowMemoryCandidate, "source_run_id": run.ID, "source_node_id": node.ID,
			"source_attempt_id": node.AttemptID, "source_generation": node.Generation},
	}, true
}
