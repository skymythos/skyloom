package managed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ResumeStageParams holds validated inputs for resuming a managed run from a DAG stage.
type ResumeStageParams struct {
	ReplacementSpec             *RunSpec
	WorkspaceID                 string
	RunID                       string
	CommandID                   string
	SandboxID                   string
	WorkNodeID                  string
	Directive                   string
	ExpectedExecutionGeneration uint64
	ExpectedAttempt             int
	ExpectedSessionID           string
	ExpectedRuntimeGeneration   int
	GitAuthHeader               string
}

// BindRestoredSandbox attaches a restored E2B sandbox to rec and bumps generation counters.
func (o *Orchestrator) BindRestoredSandbox(
	ctx context.Context,
	workspaceID, runID, sandboxID string,
	runtimeGeneration int,
	executionGeneration uint64,
) (RunRecord, error) {
	return o.cfg.Store.BindRestoredSandbox(ctx, workspaceID, runID, sandboxID, runtimeGeneration, executionGeneration)
}

// ResumeStage validates the stage fence, resets WorkNodeID and its downstream closure,
// updates execution generation + checkpoint receipt, and wakes workers for re-execution.
func (o *Orchestrator) ResumeStage(ctx context.Context, params ResumeStageParams) (RunRecord, ResumeCommandReceipt, error) {
	rec, err := o.cfg.Store.GetRun(ctx, params.WorkspaceID, params.RunID)
	if err != nil {
		return RunRecord{}, ResumeCommandReceipt{}, err
	}
	if receipt, exists := rec.Result.ResumeReceipts[params.CommandID]; exists {
		return rec, receipt, nil
	}
	if rec.State == StateRunning || rec.State == StateQueued {
		return RunRecord{}, ResumeCommandReceipt{}, ErrRunBusy
	}
	_, nodeByID := buildDAGInputs(rec.Spec)
	if _, known := nodeByID[params.WorkNodeID]; !known {
		return RunRecord{}, ResumeCommandReceipt{}, ErrUnknownNode
	}
	if !stageResumeFenceMatches(rec, params) {
		return RunRecord{}, ResumeCommandReceipt{}, ErrStageFenceMismatch
	}

	resetNodes := downstreamClosure(params.WorkNodeID, nodeByID)
	nextAttempts := nextStageAttempts(rec, resetNodes)
	rtGen := rec.EffectiveRuntimeGeneration()
	nextExecGen := rec.EffectiveExecutionGeneration() + 1
	cpID, cpSHA := computeResumeCheckpoint(rec.WorkspaceID, rec.RunID, params.WorkNodeID, rtGen, nextExecGen, resetNodes)
	receipt := ResumeCommandReceipt{
		CommandID:           params.CommandID,
		WorkNodeID:          params.WorkNodeID,
		ExecutionGeneration: nextExecGen,
		RuntimeGeneration:   rtGen,
		CheckpointID:        cpID,
		CheckpointSHA256:    cpSHA,
	}
	updated, err := o.commitStageResume(ctx, rec, params, StageResumeUpdate{
		SandboxID:           params.SandboxID,
		WorkNodeID:          params.WorkNodeID,
		ResetNodes:          resetNodes,
		NextAttempts:        nextAttempts,
		Directive:           params.Directive,
		RuntimeGeneration:   rtGen,
		ExecutionGeneration: nextExecGen,
		CheckpointID:        cpID,
		CheckpointSHA256:    cpSHA,
		Receipt:             receipt,
	})
	if err != nil {
		return RunRecord{}, ResumeCommandReceipt{}, err
	}
	o.notifyWorker()
	return updated, updated.Result.ResumeReceipts[params.CommandID], nil
}

func stageResumeFenceMatches(rec RunRecord, params ResumeStageParams) bool {
	if params.ExpectedExecutionGeneration > 0 && params.ExpectedExecutionGeneration != rec.EffectiveExecutionGeneration() {
		return false
	}
	if params.ExpectedRuntimeGeneration > 0 && params.ExpectedRuntimeGeneration != rec.EffectiveRuntimeGeneration() {
		return false
	}
	if params.ExpectedAttempt > 0 {
		currentAttempt := max(rec.Result.Nodes[params.WorkNodeID].Attempt, rec.Result.NodeAttempts[params.WorkNodeID], 1)
		if params.ExpectedAttempt != currentAttempt {
			return false
		}
		currentSession := firstNonEmpty(
			rec.Result.NodeSessions[params.WorkNodeID].ACPSessionID,
			rec.Result.Nodes[params.WorkNodeID].ACPSessionID,
			rec.ACPSessionID,
		)
		if params.ExpectedSessionID != "" && params.ExpectedSessionID != currentSession {
			return false
		}
	}
	return true
}

func nextStageAttempts(rec RunRecord, resetNodes []string) map[string]int {
	next := make(map[string]int, len(resetNodes))
	for _, id := range resetNodes {
		prev := max(rec.Result.Nodes[id].Attempt, rec.Result.NodeAttempts[id], 1)
		next[id] = prev + 1
	}
	return next
}

func computeResumeCheckpoint(
	workspaceID, runID, workNodeID string,
	runtimeGeneration int,
	executionGeneration uint64,
	resetNodes []string,
) (string, string) {
	id := fmt.Sprintf("cp-%s-g%d", runID, executionGeneration)
	payload, _ := json.Marshal(struct {
		ID                  string   `json:"id"`
		WorkspaceID         string   `json:"workspaceId"`
		RunID               string   `json:"runId"`
		WorkNodeID          string   `json:"workNodeId"`
		RuntimeGeneration   int      `json:"runtimeGeneration"`
		ExecutionGeneration uint64   `json:"executionGeneration"`
		ResetNodes          []string `json:"resetNodes"`
	}{id, workspaceID, runID, workNodeID, runtimeGeneration, executionGeneration, resetNodes})
	sum := sha256.Sum256(payload)
	return id, hex.EncodeToString(sum[:])
}

func (o *Orchestrator) commitStageResume(ctx context.Context, rec RunRecord, params ResumeStageParams, update StageResumeUpdate) (RunRecord, error) {
	spec, err := o.rebuildResumeSpec(ctx, rec, params)
	if err != nil {
		return RunRecord{}, err
	}
	switch db := o.cfg.Store.(type) {
	case *PostgresStore:
		return db.resumeWithMaterial(ctx, rec, update, spec, o.cfg.Secrets)
	case *MemoryStore:
		return db.resumePrepared(ctx, rec.WorkspaceID, rec.RunID, update, func(current RunRecord) error {
			if !sameResumeVersion(current, rec) {
				return ErrStageFenceMismatch
			}
			if o.cfg.Secrets != nil {
				if err := o.cfg.Secrets.SaveRunSecrets(ctx, spec); err != nil {
					return err
				}
			}
			o.mu.Lock()
			o.specs[runMapKey(rec.WorkspaceID, rec.RunID)] = spec
			o.mu.Unlock()
			return nil
		})
	default:
		if _, required := extractRunSecrets(spec); required {
			return RunRecord{}, ErrInvalidSpec
		}
		return db.ResumeStageRun(ctx, rec.WorkspaceID, rec.RunID, update)
	}
}

func sameResumeVersion(a, b RunRecord) bool {
	return a.WriterEpoch == b.WriterEpoch && a.WaitRevision == b.WaitRevision && a.SandboxIncarnation == b.SandboxIncarnation && a.EffectiveExecutionGeneration() == b.EffectiveExecutionGeneration() && a.EffectiveRuntimeGeneration() == b.EffectiveRuntimeGeneration()
}

func (o *Orchestrator) rebuildResumeSpec(ctx context.Context, rec RunRecord, p ResumeStageParams) (RunSpec, error) {
	spec := rec.Spec.RedactedCopy()
	if p.ReplacementSpec != nil {
		if err := restoreTaskMaterial(&spec, *p.ReplacementSpec); err != nil {
			return RunSpec{}, err
		}
	} else if spec.RequiresSecrets {
		return RunSpec{}, fmt.Errorf("%w: resume requires fresh task material", ErrInvalidSpec)
	}
	if spec.Git != nil && strings.TrimSpace(p.GitAuthHeader) != "" {
		spec.Git.AuthHeader = strings.TrimSpace(p.GitAuthHeader)
	}
	if o.cfg.AttachPlatformCLI != nil {
		if err := o.cfg.AttachPlatformCLI(ctx, &spec); err != nil {
			return RunSpec{}, err
		}
	}
	if _, ok := extractRunSecrets(spec); spec.RequiresSecrets && !ok {
		return RunSpec{}, ErrInvalidSpec
	}
	return spec, spec.validateMaterial()
}

func restoreTaskMaterial(spec *RunSpec, replacement RunSpec) error {
	if spec.Domain != DomainTask || replacement.Domain != spec.Domain || replacement.WorkspaceID != spec.WorkspaceID || replacement.RunID != spec.RunID || len(replacement.Nodes) != len(spec.Nodes) {
		return ErrInvalidSpec
	}
	_, nodes := buildDAGInputs(replacement)
	env, _ := extractRunSecrets(replacement)
	applyRunSecrets(spec, env)
	for _, node := range spec.Nodes {
		other, ok := nodes[node.ID]
		if !ok || other.TaskRequirementDigest != node.TaskRequirementDigest {
			return ErrInvalidSpec
		}
		if err := validateTaskRequirement(node); err != nil {
			return err
		}
	}
	return nil
}

func (s *PostgresStore) resumeWithMaterial(ctx context.Context, original RunRecord, update StageResumeUpdate, spec RunSpec, secrets SecretStore) (RunRecord, error) {
	pool, ok := s.query.(*pgxpool.Pool)
	if !ok {
		return RunRecord{}, ErrInvalidSpec
	}
	var out RunRecord
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		const query = "SELECT " + managedRunColumns + " FROM managed_runs WHERE workspace_id=$1 AND run_id=$2 FOR UPDATE"
		current, err := scanRun(tx.QueryRow(ctx, query, original.WorkspaceID, original.RunID))
		if err != nil {
			return err
		}
		if resolved, done, err := classifyResumeRunState(current, update.Receipt.CommandID); done || err != nil {
			out = resolved
			return err
		}
		if !sameResumeVersion(original, current) {
			return ErrStageFenceMismatch
		}
		bound := PostgresStore{query: tx}
		out, err = bound.ResumeStageRun(ctx, spec.WorkspaceID, spec.RunID, update)
		if err != nil {
			return err
		}
		return saveResumeSecrets(ctx, tx, pool, secrets, spec)
	})
	if err != nil {
		return RunRecord{}, err
	}
	return out, nil
}

func saveResumeSecrets(ctx context.Context, tx pgx.Tx, pool *pgxpool.Pool, secrets SecretStore, spec RunSpec) error {
	if _, has := extractRunSecrets(spec); !has {
		return nil
	}
	pg, ok := secrets.(*PostgresSecretStore)
	if !ok || pg.query != pool {
		return ErrInvalidSpec
	}
	bound := PostgresSecretStore{query: tx, cipher: pg.cipher}
	if err := bound.SaveRunSecrets(ctx, spec); err != nil {
		return err
	}
	if spec.RequiresSecrets {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE managed_runs SET spec_json=spec_json || '{"requiresSecrets":true}'::jsonb WHERE workspace_id=$1 AND run_id=$2`, spec.WorkspaceID, spec.RunID)
	return err
}

func (s *PostgresSecretStore) purgeTerminal(ctx context.Context, workspaceID, runID string) {
	const sql = `WITH stopped AS (
    SELECT workspace_id,run_id FROM managed_runs
    WHERE workspace_id=$1 AND run_id=$2 AND state IN ('completed','failed','canceled')
      AND COALESCE((result_json->>'reconciliationRequired')::boolean,false)=false FOR UPDATE
 )
 DELETE FROM managed_run_secrets sec USING stopped
 WHERE sec.workspace_id=stopped.workspace_id AND sec.run_id=stopped.run_id`
	_, _ = s.query.Exec(ctx, sql, workspaceID, runID)
}
