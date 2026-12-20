package managedrunner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	workspacecheckpoint "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/checkpoint/v1"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

// TaskWorkspace resolves the live WorkNode scope on E2B-backed tasks for pre-resume fencing.
func (c *Client) TaskWorkspace(ctx context.Context, req taskworkspace.Request, actor string) (taskworkspace.Response, error) {
	if !req.Valid() || strings.TrimSpace(actor) == "" {
		return taskworkspace.Response{}, runnerport.ErrInvalidRequest
	}
	if req.Operation != "resolve" {
		return taskworkspace.Response{}, &runnerport.TaskWorkspaceError{Code: "unavailable"}
	}
	rec, err := c.cfg.Orchestrator.GetRun(ctx, req.Target.WorkspaceID, req.Target.TaskID)
	if err != nil {
		return taskworkspace.Response{}, mapTaskError(err)
	}
	if !hasSpecNode(rec.Spec, req.Target.WorkNodeID) {
		return taskworkspace.Response{}, runnerport.ErrStageNotResumable
	}
	nodeID := req.Target.WorkNodeID
	scope := taskworkspace.Scope{
		WorkspaceID:         rec.WorkspaceID,
		TaskID:              rec.RunID,
		WorkNodeID:          nodeID,
		Attempt:             max(rec.Result.Nodes[nodeID].Attempt, rec.Result.NodeAttempts[nodeID], 1),
		ExecutionGeneration: clampPositiveInt(rec.EffectiveExecutionGeneration()),
		RuntimeGeneration:   rec.EffectiveRuntimeGeneration(),
		SessionID: firstNonEmptyString(
			rec.Result.NodeSessions[nodeID].ACPSessionID,
			rec.Result.Nodes[nodeID].ACPSessionID,
			rec.ACPSessionID,
		),
	}
	return taskworkspace.Response{
		Target:  scope,
		Area:    req.Area,
		Payload: json.RawMessage(`{}`),
	}, nil
}

// GetCommandResult reads the idempotent outcome of an earlier ResumeStageCommand dispatch.
func (c *Client) GetCommandResult(ctx context.Context, req runnerport.ApplyCommandRequest) (runnerport.CommandResult, error) {
	rec, err := c.cfg.Orchestrator.GetRun(ctx, req.WorkspaceID, req.TaskID)
	if err != nil {
		return runnerport.CommandResult{}, mapTaskError(err)
	}
	if receipt, ok := rec.Result.ResumeReceipts[req.IdempotencyKey]; ok {
		exec := projectExecutionFromReceipt(rec, receipt)
		return runnerport.CommandResult{Status: runnerport.CommandResultCompleted, Execution: &exec}, nil
	}
	if cmd, ok := req.Command.(runnerport.ResumeStageCommand); ok && rec.EffectiveExecutionGeneration() > cmd.ExpectedExecutionGeneration {
		return runnerport.CommandResult{Status: runnerport.CommandResultConflict}, nil
	}
	return runnerport.CommandResult{Status: runnerport.CommandResultNotFound}, nil
}

func (c *Client) applyResumeStage(ctx context.Context, req runnerport.ApplyCommandRequest, cmd runnerport.ResumeStageCommand) (runnerport.Execution, error) {
	return c.applyResumeStageWithSpec(ctx, req, cmd, nil)
}

func (c *Client) RequiresResumeMaterial(ctx context.Context, workspaceID, taskID string) (bool, error) {
	rec, err := c.cfg.Orchestrator.GetRun(ctx, workspaceID, taskID)
	if err != nil {
		return false, mapTaskError(err)
	}
	if rec.Spec.RequiresSecrets || rec.Spec.MaterialDigest != "" {
		return true, nil
	}
	for _, node := range rec.Spec.Nodes {
		if node.TaskRequirementDigest != "" {
			return true, nil
		}
	}
	return false, nil
}

func (c *Client) ApplyResumeWithTaskMaterial(ctx context.Context, req runnerport.ApplyCommandRequest, start runnerport.StartExecutionRequest, requirement string) (runnerport.Execution, error) {
	if requirement != "" && !c.cfg.Orchestrator.SupportsTaskRequirements() {
		return runnerport.Execution{}, runnerport.ErrInvalidRequest
	}
	cmd, ok := req.Command.(runnerport.ResumeStageCommand)
	if !ok {
		return runnerport.Execution{}, runnerport.ErrInvalidRequest
	}
	spec, _, err := parseTaskManifest(start, c.cfg)
	if err != nil {
		return runnerport.Execution{}, err
	}
	if spec.WorkspaceID != req.WorkspaceID || spec.RunID != req.TaskID {
		return runnerport.Execution{}, runnerport.ErrInvalidRequest
	}
	if err = attachTaskRequirement(&spec, c.cfg, req.WorkspaceID, req.TaskID, requirement); err != nil {
		return runnerport.Execution{}, err
	}
	existing, err := c.cfg.Orchestrator.GetRun(ctx, req.WorkspaceID, req.TaskID)
	if err != nil {
		return runnerport.Execution{}, mapTaskError(err)
	}
	if !sameTaskRequirements(spec.Nodes, existing.Spec.Nodes) {
		return runnerport.Execution{}, runnerport.ErrInvalidRequest
	}
	return c.applyResumeStageWithSpec(ctx, req, cmd, &spec)
}

func (c *Client) applyResumeStageWithSpec(ctx context.Context, req runnerport.ApplyCommandRequest, cmd runnerport.ResumeStageCommand, replacement *managed.RunSpec) (runnerport.Execution, error) {
	directive := strings.TrimSpace(cmd.Instruction)
	if cmd.Directive != nil && strings.TrimSpace(cmd.Directive.Text) != "" {
		directive = strings.TrimSpace(cmd.Directive.Text)
	}
	gitAuth := ""
	if strings.TrimSpace(cmd.Publish.GitToken) != "" {
		gitAuth = gitHTTPAuthorization(cmd.Publish.GitToken, cmd.Publish.Provider)
	}
	rec, receipt, err := c.cfg.Orchestrator.ResumeStage(ctx, managed.ResumeStageParams{
		ReplacementSpec:             replacement,
		WorkspaceID:                 req.WorkspaceID,
		RunID:                       req.TaskID,
		CommandID:                   req.IdempotencyKey,
		SandboxID:                   c.cfg.SandboxID,
		WorkNodeID:                  cmd.WorkNodeID,
		Directive:                   directive,
		ExpectedExecutionGeneration: cmd.ExpectedExecutionGeneration,
		ExpectedAttempt:             cmd.ExpectedAttempt,
		ExpectedSessionID:           cmd.ExpectedSessionID,
		ExpectedRuntimeGeneration:   cmd.ExpectedRuntimeGeneration,
		GitAuthHeader:               gitAuth,
	})
	if err != nil {
		return runnerport.Execution{}, mapResumeTaskError(err)
	}
	return projectExecutionFromReceipt(rec, receipt), nil
}

func projectExecutionFromReceipt(rec managed.RunRecord, receipt managed.ResumeCommandReceipt) runnerport.Execution {
	exec := projectExecution(rec)
	if receipt.RuntimeGeneration > 0 {
		exec.RuntimeGeneration = clampPositiveUint64(receipt.RuntimeGeneration)
	}
	if receipt.ExecutionGeneration > 0 {
		exec.ExecutionGeneration = receipt.ExecutionGeneration
	}
	if receipt.CheckpointID != "" && len(receipt.CheckpointSHA256) == 64 {
		exec.Checkpoint = &workspacecheckpoint.Ref{ID: receipt.CheckpointID, SHA256: receipt.CheckpointSHA256}
	}
	return exec
}

func clampPositiveUint64(v int) uint64 {
	if v < 1 {
		return 1
	}
	return uint64(v)
}

func clampPositiveInt(v uint64) int {
	const maxPositiveInt = uint64(^uint(0) >> 1)
	if v < 1 {
		return 1
	}
	if v > maxPositiveInt {
		return int(maxPositiveInt)
	}
	return int(v)
}

func hasSpecNode(spec managed.RunSpec, nodeID string) bool {
	for _, n := range spec.Nodes {
		if n.ID == nodeID {
			return true
		}
	}
	return false
}

func mapResumeTaskError(err error) error {
	switch {
	case errors.Is(err, managed.ErrRunBusy):
		return runnerport.ErrResumeBlocked
	case errors.Is(err, managed.ErrUnknownNode), errors.Is(err, managed.ErrStageFenceMismatch):
		return runnerport.ErrStageNotResumable
	default:
		return mapTaskError(err)
	}
}
