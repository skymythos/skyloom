package planningstore

import (
	"context"
	"encoding/json"
	"time"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstate "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/state"
)

func beginPlanning(current *planningstate.Request, input planningstate.BeginRequest) error {
	if input.WorkspaceID == "" || input.RequestID == "" || input.TaskID == "" || input.OwnerID == "" || !validSHA(input.InputSHA256) {
		return ErrInvalid
	}
	if current.RequestID == "" {
		if input.ExpectedGeneration != 0 {
			return planningstate.ErrFenced
		}
		*current = planningstate.Request{WorkspaceID: input.WorkspaceID, RequestID: input.RequestID, TaskID: input.TaskID, OwnerID: input.OwnerID, InputSHA256: input.InputSHA256, State: "constructing", Operations: map[string]planningstate.Operation{}}
	} else if current.InputSHA256 != input.InputSHA256 || current.TaskID != input.TaskID || current.OwnerID != input.OwnerID {
		return planningstate.ErrConflict
	}
	if current.Receipt != nil {
		return nil
	}
	if current.State == "canceled" {
		return planningstate.ErrCanceled
	}
	if current.Generation != input.ExpectedGeneration {
		return planningstate.ErrFenced
	}
	if current.Generation > 0 && current.State != "blocked_no_progress" && current.State != "blocked_provider" && current.State != "failed" {
		return planningstate.ErrFenced
	}
	current.Generation++
	current.State = "constructing"
	return nil
}

func writablePlanning(current *planningstate.Request, generation uint64) error {
	if current.Generation != generation {
		return planningstate.ErrFenced
	}
	if current.State == "canceled" {
		return planningstate.ErrCanceled
	}
	if current.Receipt != nil {
		return planningstate.ErrCommitted
	}
	return nil
}

func checkpointPlanning(current *planningstate.Request, input planningstate.CheckpointRequest) error {
	if err := writablePlanning(current, input.Generation); err != nil {
		return err
	}
	if input.OperationID == "" || input.CandidateID == "" || !json.Valid(input.Payload) {
		return ErrInvalid
	}
	switch input.Stage {
	case "constructing", "validating", "ready", "blocked_no_progress", "blocked_provider", "failed":
	default:
		return ErrInvalid
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	digest := planningstate.Digest(raw)
	if operation, ok := current.Operations[input.OperationID]; ok {
		if operation.SHA256 != digest {
			return planningstate.ErrConflict
		}
		return nil
	}
	revision := uint64(0)
	if current.Checkpoint != nil {
		revision = current.Checkpoint.Revision
	}
	if input.ExpectedRevision != revision {
		return ErrRevisionConflict
	}
	current.Checkpoint = &planningstate.Checkpoint{Revision: revision + 1, CandidateID: input.CandidateID, Stage: input.Stage, Payload: input.Payload, SHA256: planningstate.Digest(input.Payload)}
	current.State = input.Stage
	current.Operations[input.OperationID] = planningstate.Operation{SHA256: digest, Revision: revision + 1}
	return nil
}

func commitPlanning(current *planningstate.Request, input planningstate.CommitRequest, snapshot flowplanner.Snapshot, now time.Time) error {
	if input.OperationID == "" || !json.Valid(input.QualityReport) || string(input.QualityReport) == "null" || !validGenerated(snapshot) {
		return ErrInvalid
	}
	raw, err := json.Marshal(struct {
		Request        planningstate.CommitRequest
		SnapshotSHA256 string
	}{input, snapshot.SHA256})
	if err != nil {
		return err
	}
	digest := planningstate.Digest(raw)
	if operation, ok := current.Operations[input.OperationID]; ok && operation.SHA256 != digest {
		return planningstate.ErrConflict
	}
	if current.Receipt != nil {
		if current.Receipt.SnapshotSHA256 != snapshot.SHA256 || current.Receipt.SnapshotRevision != snapshot.Revision || current.Receipt.WorkspaceID != snapshot.WorkspaceID || current.Receipt.TaskID != snapshot.TaskID {
			return planningstate.ErrConflict
		}
		return nil
	}
	if err := writablePlanning(current, input.Generation); err != nil {
		return err
	}
	if current.Checkpoint == nil || current.Checkpoint.Revision != input.CandidateRevision || current.Checkpoint.Stage != "ready" {
		return ErrRevisionConflict
	}
	if snapshot.WorkspaceID != current.WorkspaceID || snapshot.TaskID != current.TaskID {
		return ErrInvalid
	}
	var report struct {
		ValidatorVersion  string `json:"validatorVersion"`
		CandidateDigest   string `json:"candidateDigest"`
		SnapshotDigest    string `json:"snapshotDigest"`
		RequirementDigest string `json:"requirementDigest"`
		StructuralStatus  string `json:"structuralStatus"`
		SemanticStatus    string `json:"semanticStatus"`
	}
	if err := json.Unmarshal(input.QualityReport, &report); err != nil {
		return ErrInvalid
	}
	if report.ValidatorVersion == "" || report.CandidateDigest != current.Checkpoint.SHA256 || report.SnapshotDigest != snapshot.SHA256 || report.RequirementDigest != current.InputSHA256 || report.StructuralStatus != "passed" || report.SemanticStatus == "" {
		return ErrInvalid
	}
	current.Receipt = &planningstate.Receipt{RequestID: current.RequestID, WorkspaceID: current.WorkspaceID, TaskID: current.TaskID, SnapshotRevision: snapshot.Revision, SnapshotSHA256: snapshot.SHA256, CandidateSHA256: current.Checkpoint.SHA256, QualitySHA256: planningstate.Digest(input.QualityReport), QualityReport: input.QualityReport, CommittedAt: now.UTC().Format(time.RFC3339Nano), EventID: "planning:" + planningstate.Digest([]byte(current.WorkspaceID+"\x00"+current.RequestID))}
	current.Operations[input.OperationID] = planningstate.Operation{SHA256: digest, Revision: input.CandidateRevision}
	current.State = "committed"
	return nil
}

func cancelPlanning(current *planningstate.Request) error {
	if current.Receipt != nil {
		return nil
	}
	current.State = "canceled"
	return nil
}

func clonePlanning(value planningstate.Request) planningstate.Request {
	raw, _ := json.Marshal(value)
	var result planningstate.Request
	_ = json.Unmarshal(raw, &result)
	return result
}

// BeginPlanning 建立写入代次；例如 generation=1 的恢复 CAS 返回 2，旧代次此后写入被隔离。
func (r *Registry) BeginPlanning(ctx context.Context, input planningstate.BeginRequest) (planningstate.Request, error) {
	return r.mutatePlanning(ctx, input.WorkspaceID, input.RequestID, true, func(value *planningstate.Request) error { return beginPlanning(value, input) }, nil)
}
func (r *Registry) SavePlanningCheckpoint(ctx context.Context, input planningstate.CheckpointRequest) (planningstate.Request, error) {
	return r.mutatePlanning(ctx, input.WorkspaceID, input.RequestID, false, func(value *planningstate.Request) error { return checkpointPlanning(value, input) }, nil)
}
func (r *Registry) CancelPlanning(ctx context.Context, workspaceID, requestID string) (planningstate.Request, error) {
	return r.mutatePlanning(ctx, workspaceID, requestID, false, cancelPlanning, nil)
}

// CommitPlanning 在同一锁中保存 Snapshot 和回执；取消先获得锁则提交失败，提交先完成则取消返回原回执。
func (r *Registry) CommitPlanning(ctx context.Context, input planningstate.CommitRequest, snapshot flowplanner.Snapshot) (planningstate.Receipt, error) {
	value, err := r.mutatePlanning(ctx, input.WorkspaceID, input.RequestID, false, func(value *planningstate.Request) error { return commitPlanning(value, input, snapshot, r.now()) }, &snapshot)
	if err != nil {
		return planningstate.Receipt{}, err
	}
	return *value.Receipt, nil
}
func (r *Registry) GetPlanning(ctx context.Context, workspaceID, requestID string) (planningstate.Request, error) {
	if err := ctx.Err(); err != nil {
		return planningstate.Request{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.planning[workspaceID][requestID]
	if !ok {
		return planningstate.Request{}, ErrNotFound
	}
	return clonePlanning(value), nil
}
func (r *Registry) mutatePlanning(ctx context.Context, workspaceID, requestID string, create bool, mutate func(*planningstate.Request) error, snapshot *flowplanner.Snapshot) (planningstate.Request, error) {
	if err := ctx.Err(); err != nil {
		return planningstate.Request{}, err
	}
	if workspaceID == "" || requestID == "" {
		return planningstate.Request{}, ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.planning[workspaceID][requestID]
	if !exists && !create {
		return planningstate.Request{}, ErrNotFound
	}
	current = clonePlanning(current)
	alreadyCommitted := current.Receipt != nil
	if err := mutate(&current); err != nil {
		return planningstate.Request{}, err
	}
	if snapshot != nil && !alreadyCommitted {
		if existing := r.generated[snapshot.WorkspaceID][snapshot.TaskID][snapshot.Revision]; existing != nil && existing.Snapshot.SHA256 != snapshot.SHA256 {
			return planningstate.Request{}, ErrRevisionConflict
		}
		r.ensureGenerated(snapshot.WorkspaceID, snapshot.TaskID)
		if r.generated[snapshot.WorkspaceID][snapshot.TaskID][snapshot.Revision] == nil {
			r.generated[snapshot.WorkspaceID][snapshot.TaskID][snapshot.Revision] = &GeneratedSnapshot{Scope: ScopeWorkspace, Snapshot: cloneSnapshot(*snapshot), Approved: !snapshot.ApprovalRequired, CreatedAt: current.Receipt.CommittedAt}
		}
	}
	if r.planning == nil {
		r.planning = map[string]map[string]planningstate.Request{}
	}
	if r.planning[workspaceID] == nil {
		r.planning[workspaceID] = map[string]planningstate.Request{}
	}
	r.planning[workspaceID][requestID] = clonePlanning(current)
	return clonePlanning(current), nil
}
