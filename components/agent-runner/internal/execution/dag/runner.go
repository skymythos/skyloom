package dagrun

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/engine"
)

type Runner struct {
	executor StageExecutor
}

func NewRunner(executor StageExecutor) *Runner {
	return &Runner{executor: executor}
}

func NewSnapshot(taskID string, flow Flow, metadata ...TaskMetadata) Snapshot {
	var taskMetadata TaskMetadata
	if len(metadata) > 0 {
		taskMetadata = metadata[0]
	}
	snapshot := Snapshot{
		TaskID:              taskID,
		CreatedByUserID:     taskMetadata.CreatedByUserID,
		WorkspaceID:         taskMetadata.WorkspaceID,
		ProjectID:           taskMetadata.ProjectID,
		Knowledge:           taskMetadata.Knowledge,
		PersonalMemory:      taskMetadata.PersonalMemory.Clone(),
		ProjectMemory:       taskMetadata.ProjectMemory.Clone(),
		Title:               taskMetadata.Title,
		FlowID:              taskMetadata.FlowID,
		FlowVersion:         taskMetadata.FlowVersion,
		Repository:          taskMetadata.Repository,
		BaseBranch:          taskMetadata.BaseBranch,
		Context:             taskMetadata.Context.Clone(),
		Model:               taskMetadata.Model.Clone(),
		Git:                 taskMetadata.Git,
		Runtime:             taskMetadata.Runtime,
		Status:              TaskRunning,
		RuntimeAvailable:    true,
		RuntimeGeneration:   1,
		ExecutionGeneration: 1,
		WorkNodes:           make([]StageSnapshot, len(flow.WorkNodes)),
	}
	for i, stage := range flow.WorkNodes {
		snapshot.WorkNodes[i] = StageSnapshot{
			ID:         stage.ID,
			Title:      stage.Title,
			DependsOn:  append([]string(nil), stage.DependsOn...),
			Inputs:     append([]string(nil), stage.Inputs...),
			Outputs:    append([]string(nil), stage.Outputs...),
			Status:     StagePending,
			Attempt:    1,
			Generation: 1,
			Git:        taskMetadata.Git,
		}
	}
	return snapshot
}

func (r *Runner) Run(ctx context.Context, request RunRequest) (Snapshot, error) {
	if r.executor == nil {
		return Snapshot{}, errors.New("stage executor is required")
	}
	if request.TaskID == "" {
		return Snapshot{}, errors.New("task ID is required")
	}
	if request.RootDir == "" {
		return Snapshot{}, errors.New("root directory is required")
	}

	snapshot := NewSnapshot(request.TaskID, request.Flow, request.Metadata)
	if request.RuntimeGeneration > 0 {
		snapshot.RuntimeGeneration = request.RuntimeGeneration
	}
	return r.run(ctx, request, snapshot)
}

// Restart reruns one failed Stage as a new immutable attempt and then resumes
// the remaining DAG. Completed independent worknodes and their frozen evidence are
// reused; the failed attempt is retained in StageSnapshot.Attempts.
func (r *Runner) Restart(ctx context.Context, request RunRequest, previous Snapshot, workNodeID string, git GitSelection) (Snapshot, error) {
	previous = previous.Clone()
	if previous.TaskID != request.TaskID || previous.Status != TaskFailed {
		return previous, errors.New("only a failed task can restart a stage")
	}
	found := false
	for index := range previous.WorkNodes {
		stage := &previous.WorkNodes[index]
		if stage.ID != workNodeID {
			continue
		}
		found = true
		if stage.Status != StageFailed {
			return previous, errors.New("only a failed stage can be restarted")
		}
		attempt := stage.Attempt
		if attempt < 1 {
			attempt = 1
		}
		stage.Attempts = append(stage.Attempts, stageAttemptEvidence(*stage, false))
		stage.Attempt = attempt + 1
		stage.Generation = executionGeneration(previous)
		stage.Status = StagePending
		stage.Git = git
		stage.Artifacts = nil
		stage.Result = ""
		stage.Failure = ""
		stage.CodeRevision = ""
		stage.Decision = nil
	}
	if !found {
		return previous, fmt.Errorf("stage %q does not exist", workNodeID)
	}
	previous.Status = TaskRunning
	previous.MergeRequest = nil
	return r.run(ctx, request, previous)
}

// Resume starts a new execution generation from a Stage while its Runtime is
// still available. The selected Stage and every dependent Stage with prior
// execution evidence are superseded and run again; completed independent
// branches remain reusable. interruptedWorkNodeIDs identify concurrently stopped
// attempts that must also be recreated in this generation.
func (r *Runner) Resume(
	ctx context.Context,
	request RunRequest,
	previous Snapshot,
	workNodeID string,
	directive *ResumeDirective,
	git GitSelection,
	interruptedWorkNodeIDs ...string,
) (Snapshot, error) {
	previous = previous.Clone()
	if previous.TaskID != request.TaskID {
		return previous, errors.New("resume snapshot does not belong to task")
	}
	if r.executor == nil {
		return previous, errors.New("stage executor is required")
	}
	if request.RootDir == "" {
		return previous, errors.New("root directory is required")
	}

	flowStages := make(map[string]Stage, len(request.Flow.WorkNodes))
	for _, stage := range request.Flow.WorkNodes {
		flowStages[stage.ID] = stage
	}
	target := findStage(previous.WorkNodes, workNodeID)
	if target == nil || flowStages[workNodeID].ID == "" {
		return previous, fmt.Errorf("stage %q does not exist", workNodeID)
	}
	if target.Status == StagePending {
		return previous, errors.New("a pending stage cannot be resumed")
	}
	if target.Status == StageSuperseded {
		return previous, errors.New("a superseded stage cannot be resumed")
	}
	if directive != nil {
		if err := directive.Validate(workNodeID); err != nil {
			return previous, err
		}
		directiveCopy := directive.Clone()
		directive = &directiveCopy
	}

	for _, interruptedWorkNodeID := range interruptedWorkNodeIDs {
		if _, exists := flowStages[interruptedWorkNodeID]; !exists {
			return previous, fmt.Errorf("interrupted stage %q does not exist", interruptedWorkNodeID)
		}
		interrupted := findStage(previous.WorkNodes, interruptedWorkNodeID)
		if interrupted == nil {
			return previous, fmt.Errorf("snapshot is missing interrupted stage %q", interruptedWorkNodeID)
		}
		if interrupted.Status != StageRunning && interruptedWorkNodeID != workNodeID {
			return previous, fmt.Errorf("interrupted stage %q is not running", interruptedWorkNodeID)
		}
	}
	next, applied, err := applyTransition(request.Flow, previous, transitionRequest{
		ID:   fmt.Sprintf("manual:%s:%d:%d", workNodeID, normalizedAttempt(target.Attempt), executionGeneration(previous)),
		Kind: "manual_resume", SourceWorkNodeID: workNodeID, SourceAttempt: normalizedAttempt(target.Attempt),
		TargetWorkNodeID: workNodeID, Git: git, Directive: directive, Interrupted: interruptedWorkNodeIDs,
	})
	if err != nil {
		return previous, err
	}
	if !applied {
		return next, nil
	}
	return r.run(ctx, request, next)
}

func executionGeneration(snapshot Snapshot) int {
	if snapshot.ExecutionGeneration < 1 {
		return 1
	}
	return snapshot.ExecutionGeneration
}

func normalizedAttempt(attempt int) int {
	if attempt < 1 {
		return 1
	}
	return attempt
}

func stageAttemptEvidence(stage StageSnapshot, superseded bool) StageAttemptSnapshot {
	var directive *ResumeDirective
	if stage.Directive != nil {
		copy := stage.Directive.Clone()
		directive = &copy
	}
	status := stage.Status
	if superseded {
		status = StageSuperseded
	}
	return StageAttemptSnapshot{
		Attempt: normalizedAttempt(stage.Attempt), Generation: normalizedGeneration(stage.Generation),
		Status: status, Superseded: superseded, Git: stage.Git, Directive: directive,
		Artifacts: append([]ArtifactSnapshot(nil), stage.Artifacts...), Result: stage.Result,
		Failure: stage.Failure, CodeRevision: stage.CodeRevision, Decision: stage.Decision.Clone(),
	}
}

func normalizedGeneration(generation int) int {
	if generation < 1 {
		return 1
	}
	return generation
}

func (r *Runner) run(ctx context.Context, request RunRequest, snapshot Snapshot) (Snapshot, error) {
	if r.executor == nil {
		return Snapshot{}, errors.New("stage executor is required")
	}
	if request.TaskID == "" {
		return Snapshot{}, errors.New("task ID is required")
	}
	if request.RootDir == "" {
		return Snapshot{}, errors.New("root directory is required")
	}
	state, err := prepareFlowRun(request, snapshot)
	if err != nil {
		return snapshot, err
	}
	// Snapshot/Attempt 与选择性恢复仍由 Workflow 管理，共享内核只读取状态投影。
	// 批次屏障保护共享目录及批次审批/返工判定；不得因共用内核提前放开代码交付。
	runErr := engine.Run(ctx, state.schedule, engine.Policy{Parallelism: len(state.schedule), BatchBarrier: true}, engine.Hooks[stageResult]{
		State: func(id string) engine.State { return engineStateForStage(state.stateByID[id]) },
		Start: state.startBatch,
		Prepare: func(id string) (func(context.Context) stageResult, error) {
			stage := state.stageByID[id]
			stage.ModelSelection = stage.ModelSelection.Clone()
			attempt := normalizedAttempt(findStage(state.snapshot.WorkNodes, stage.ID).Attempt)
			return func(execCtx context.Context) stageResult {
				return executeStageAttempt(execCtx, r.executor, state, stage, attempt)
			}, nil
		},
		Complete: func(results []stageResult) error { return state.completeBatch(ctx, results) },
	})
	if errors.Is(runErr, state.stopErr) {
		if state.nextSnapshot != nil {
			return r.run(ctx, request, *state.nextSnapshot)
		}
		return state.snapshot, nil
	}
	return finishFlowRun(ctx, state.snapshot, request.OnSnapshot, runErr)
}

func finishFlowRun(ctx context.Context, snapshot Snapshot, onSnapshot func(Snapshot) error, runErr error) (Snapshot, error) {
	completed := true
	for _, stage := range snapshot.WorkNodes {
		if stage.Status != StageCompleted {
			completed = false
			break
		}
	}
	// 已完成最后一批的结果仍是成功事实；晚到取消不撤销已有完成状态。
	if runErr != nil && !(completed && errors.Is(runErr, ctx.Err())) {
		snapshot.Status = TaskFailed
		return snapshot, runErr
	}
	if !completed {
		snapshot.Status = TaskFailed
		return snapshot, errors.New("flow cannot make progress")
	}
	snapshot.Status = TaskCompleted
	return snapshot, publishSnapshot(onSnapshot, snapshot)
}

func runUnitGate(ctx context.Context, gate *UnitGate, workDir string) error {
	if gate == nil {
		return nil
	}
	if strings.TrimSpace(gate.Command) == "" {
		return errors.New("unit gate command is required")
	}
	if workDir == "" {
		return errors.New("unit gate requires a Git worktree")
	}
	command := exec.CommandContext(ctx, gate.Command, gate.Args...)
	command.Dir = workDir
	output := &boundedOutput{max: 64 << 10}
	command.Stdout = output
	command.Stderr = output
	if err := command.Run(); err != nil {
		return fmt.Errorf("unit gate %q failed: %w: %s", gate.Command, err, strings.TrimSpace(output.String()))
	}
	return nil
}
