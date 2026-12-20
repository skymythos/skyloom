package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	run "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
)

type CommandReceipt struct{ Scope, Key, Fingerprint string }
type commandReceiptKey struct{}

func WithCommandReceipt(ctx context.Context, receipt CommandReceipt) context.Context {
	return context.WithValue(ctx, commandReceiptKey{}, receipt)
}
func CommandReceiptFromContext(ctx context.Context) (CommandReceipt, bool) {
	receipt, ok := ctx.Value(commandReceiptKey{}).(CommandReceipt)
	return receipt, ok
}

// RecordSnapshotFenced 同事务提交Workflow快照、Attempt事实、公共journal、原有outbox和命令应用回执。
// 只有当前writer可以提交；显式恢复允许推进恰好下一执行代次，返回新的Fence供后续回调使用。
func (s *Store) RecordSnapshotFenced(ctx context.Context, fence run.Fence, snapshot dagrun.Snapshot, requestJSON []byte, running bool, events []dagrun.Event) ([]dagrun.Event, run.Fence, error) {
	return s.recordSnapshot(ctx, snapshot, requestJSON, int(fence.RuntimeGeneration), running, events, &fence)
}

func workflowJournalCheckpoint(ctx context.Context, tx *sql.Tx, fence run.Fence, snapshot dagrun.Snapshot, snapshotJSON []byte) (run.Fence, error) {
	value, err := loadJournalRun(ctx, tx, snapshot.TaskID)
	if err != nil {
		return run.Fence{}, err
	}
	if err = checkFence(value, fence); err != nil {
		return run.Fence{}, err
	}
	generation := uint64(max(snapshot.ExecutionGeneration, 1))
	if generation != fence.ExecutionGeneration && generation != fence.ExecutionGeneration+1 {
		return run.Fence{}, ErrStaleWriter
	}
	value.ExecutionGeneration = generation
	value.Status = string(snapshot.Status)
	if value.Status == "completed" {
		value.Status = "succeeded"
	}
	type attemptChange struct{ id, status string }
	var changes []attemptChange
	previous := map[string]run.Attempt{}
	for _, attempt := range value.Attempts {
		previous[attempt.ID] = attempt
	}
	merge := func(node string, number, generation int, status string, output json.RawMessage, superseded bool) {
		if status == "pending" {
			return
		}
		number = max(number, 1)
		generation = max(generation, 1)
		id := AttemptID(value.RunID, node, number)
		attempt, known := previous[id]
		oldStatus, oldSuperseded := attempt.Status, attempt.Superseded
		if !known {
			attempt = run.Attempt{RunID: value.RunID, ID: id, NodeID: node, Number: number, Generation: uint64(generation), StartedAt: time.Now().UTC()}
		}
		if status == "superseded" {
			superseded = true
			if known {
				status = attempt.Status
			} else {
				status = "unknown"
			}
		}
		attempt.Superseded = attempt.Superseded || superseded
		attempt.Status = status
		if len(output) > 0 {
			attempt.Output = output
		}
		if status == "completed" {
			attempt.Status = "succeeded"
		}
		if status != "running" && status != "unknown" && attempt.FinishedAt.IsZero() {
			attempt.FinishedAt = time.Now().UTC()
		}
		previous[id] = attempt
		if !known || oldStatus != attempt.Status {
			eventStatus := attempt.Status
			if eventStatus == "running" {
				eventStatus = "started"
			}
			changes = append(changes, attemptChange{id: id, status: eventStatus})
		}
		if !oldSuperseded && attempt.Superseded {
			changes = append(changes, attemptChange{id: id, status: "superseded"})
		}
	}
	for _, stage := range snapshot.WorkNodes {
		for _, attempt := range stage.Attempts {
			merge(stage.ID, attempt.Attempt, attempt.Generation, string(attempt.Status), workflowAttemptOutput(attempt.Artifacts, attempt.Result, attempt.CodeRevision, attempt.Decision), attempt.Superseded)
		}
		status := string(stage.Status)
		if stage.Failure == "Runner process restarted while the Agent Session was active" {
			status = "unknown"
		}
		merge(stage.ID, stage.Attempt, stage.Generation, status, workflowAttemptOutput(stage.Artifacts, stage.Result, stage.CodeRevision, stage.Decision), false)
	}
	value.Attempts = nil
	for _, stage := range snapshot.WorkNodes {
		for n := 1; n <= max(stage.Attempt, 1); n++ {
			if attempt, ok := previous[AttemptID(value.RunID, stage.ID, n)]; ok {
				value.Attempts = append(value.Attempts, attempt)
			}
		}
	}
	value.Projection = snapshotJSON
	for _, change := range changes {
		if err = saveJournalRun(ctx, tx, &value, "attempt."+change.status, change.id, nil); err != nil {
			return run.Fence{}, err
		}
	}
	if err = saveJournalRun(ctx, tx, &value, "workflow.checkpoint", "", nil); err != nil {
		return run.Fence{}, err
	}
	if receipt, ok := CommandReceiptFromContext(ctx); ok {
		if receipt.Scope == "" || receipt.Key == "" || receipt.Fingerprint == "" {
			return run.Fence{}, ErrRunConflict
		}
		var fingerprint string
		if err = tx.QueryRowContext(ctx, "SELECT fingerprint FROM command_inbox WHERE scope=? AND idempotency_key=?", receipt.Scope, receipt.Key).Scan(&fingerprint); err != nil {
			return run.Fence{}, err
		}
		if fingerprint != receipt.Fingerprint {
			return run.Fence{}, ErrRunConflict
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO command_receipts(scope,idempotency_key,fingerprint,snapshot_json,generation) VALUES(?,?,?,?,?) ON CONFLICT(scope,idempotency_key) DO NOTHING`, receipt.Scope, receipt.Key, receipt.Fingerprint, snapshotJSON, generation); err != nil {
			return run.Fence{}, err
		}
	}
	return value.Fence, nil
}

func (s *Store) AppendEventFenced(ctx context.Context, fence run.Fence, event dagrun.Event) (dagrun.Event, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return dagrun.Event{}, err
	}
	defer tx.Rollback()
	value, err := loadJournalRun(ctx, tx, fence.RunID)
	if err != nil {
		return dagrun.Event{}, err
	}
	if err = checkFence(value, fence); err != nil {
		return dagrun.Event{}, err
	}
	if event.TaskID != fence.RunID {
		return dagrun.Event{}, fmt.Errorf("event belongs to another run")
	}
	stored, err := appendEvents(ctx, tx, event.TaskID, []dagrun.Event{event})
	if err != nil {
		return dagrun.Event{}, err
	}
	if err = saveJournalRun(ctx, tx, &value, event.Type, "", nil); err != nil {
		return dagrun.Event{}, err
	}
	if err = tx.Commit(); err != nil {
		return dagrun.Event{}, err
	}
	return stored[0], nil
}

func workflowAttemptOutput(artifacts []dagrun.ArtifactSnapshot, result, revision string, decision *dagrun.GateDecision) json.RawMessage {
	if len(artifacts) == 0 && result == "" && revision == "" && decision == nil {
		return nil
	}
	raw, _ := json.Marshal(struct {
		Artifacts    []dagrun.ArtifactSnapshot `json:"artifacts,omitempty"`
		Result       string                    `json:"result,omitempty"`
		CodeRevision string                    `json:"codeRevision,omitempty"`
		Decision     *dagrun.GateDecision      `json:"decision,omitempty"`
	}{artifacts, result, revision, decision})
	return raw
}
