package dagrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/engine"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type flowRunState struct {
	request           RunRequest
	snapshot          Snapshot
	stageByID         map[string]Stage
	stateByID         map[string]StageStatus
	resolvedArtifacts map[string]ResolvedArtifact
	schedule          []engine.Node
	nextSnapshot      *Snapshot
	stopErr           error
}

func prepareFlowRun(request RunRequest, snapshot Snapshot) (*flowRunState, error) {
	if err := ValidateFlow(request.Flow); err != nil {
		return nil, err
	}
	stageByID, stateByID, err := indexFlowStages(request.Flow, snapshot)
	if err != nil {
		return nil, err
	}
	if err := publishSnapshot(request.OnSnapshot, snapshot); err != nil {
		return nil, err
	}
	schedule := make([]engine.Node, 0, len(request.Flow.WorkNodes))
	for _, stage := range request.Flow.WorkNodes {
		schedule = append(schedule, engine.Node{ID: stage.ID, DependsOn: stage.DependsOn})
	}
	return &flowRunState{
		request:           request,
		snapshot:          snapshot,
		stageByID:         stageByID,
		stateByID:         stateByID,
		resolvedArtifacts: collectCompletedArtifacts(request.RootDir, snapshot),
		schedule:          schedule,
		stopErr:           errors.New("workflow scheduling stopped for a transition"),
	}, nil
}

func indexFlowStages(flow Flow, snapshot Snapshot) (map[string]Stage, map[string]StageStatus, error) {
	stageByID := make(map[string]Stage, len(flow.WorkNodes))
	stateByID := make(map[string]StageStatus, len(flow.WorkNodes))
	outputProducer := make(map[string]string)
	for _, stage := range flow.WorkNodes {
		if err := indexSingleStage(stage, snapshot, stageByID, stateByID, outputProducer); err != nil {
			return nil, nil, err
		}
	}
	for _, stage := range flow.WorkNodes {
		for _, input := range stage.Inputs {
			if strings.HasPrefix(input, "task.") {
				continue
			}
			if _, exists := outputProducer[input]; !exists {
				return nil, nil, fmt.Errorf("stage %q requires unknown artifact %q", stage.ID, input)
			}
		}
	}
	return stageByID, stateByID, nil
}

func indexSingleStage(stage Stage, snapshot Snapshot, stageByID map[string]Stage, stateByID map[string]StageStatus, outputProducer map[string]string) error {
	if stage.ID == "" {
		return errors.New("stage ID is required")
	}
	if _, exists := stageByID[stage.ID]; exists {
		return fmt.Errorf("duplicate stage ID %q", stage.ID)
	}
	stageByID[stage.ID] = stage
	stageSnapshot := findStage(snapshot.WorkNodes, stage.ID)
	if stageSnapshot == nil {
		return fmt.Errorf("snapshot is missing stage %q", stage.ID)
	}
	stateByID[stage.ID] = stageSnapshot.Status
	for _, output := range stage.Outputs {
		if producer, exists := outputProducer[output]; exists {
			return fmt.Errorf("artifact output %q is declared by both %q and %q", output, producer, stage.ID)
		}
		outputProducer[output] = stage.ID
	}
	return nil
}

func collectCompletedArtifacts(rootDir string, snapshot Snapshot) map[string]ResolvedArtifact {
	resolved := make(map[string]ResolvedArtifact)
	for _, stage := range snapshot.WorkNodes {
		if stage.Status != StageCompleted {
			continue
		}
		attempt := normalizedAttempt(stage.Attempt)
		outputDir := filepath.Join(rootDir, "worknodes", stage.ID, fmt.Sprintf("attempt-%d", attempt), "outputs")
		for _, artifact := range stage.Artifacts {
			resolved[artifact.Name] = ResolvedArtifact{
				Name: artifact.Name, ProducerStage: stage.ID,
				Path: filepath.Join(outputDir, filepath.Clean(artifact.Path)), SHA256: artifact.SHA256,
			}
		}
	}
	return resolved
}

func engineStateForStage(status StageStatus) engine.State {
	switch status {
	case StageCompleted:
		return engine.Succeeded
	case StageRunning:
		return engine.Running
	case StageFailed, StageSuperseded:
		return engine.Failed
	default:
		return engine.Pending
	}
}

func (f *flowRunState) startBatch(ids []string) error {
	candidate := f.snapshot.Clone()
	for _, id := range ids {
		setStageStatus(candidate.WorkNodes, id, StageRunning)
	}
	if err := publishSnapshot(f.request.OnSnapshot, candidate); err != nil {
		return err
	}
	f.snapshot = candidate
	for _, id := range ids {
		f.stateByID[id] = StageRunning
	}
	return nil
}

func executeStageAttempt(ctx context.Context, executor StageExecutor, f *flowRunState, stage Stage, attempt int) stageResult {
	stageCtx, budget := newActiveBudget(ctx, stage.Timeout)
	publishEvent(f.request.OnEvent, Event{TaskID: f.request.TaskID, Type: "stage.attempt.started", WorkNodeID: stage.ID, Attempt: attempt})
	defer budget.close()

	attemptDir := filepath.Join(f.request.RootDir, "worknodes", stage.ID, fmt.Sprintf("attempt-%d", attempt))
	outputDir := filepath.Join(attemptDir, "outputs")
	if err := os.MkdirAll(outputDir, 0o750); err != nil {
		return stageResult{id: stage.ID, err: err}
	}
	stageRequest, err := buildStageRequest(stageCtx, budget, f, stage, attempt, attemptDir, outputDir)
	if err == nil {
		err = executor.Execute(stageCtx, stageRequest)
	}
	summary, revision, err := finalizeStageAttempt(stageCtx, f.request, stage, attempt, stageRequest, err)
	emitAttemptOutcome(stageCtx, f.request, stage, attempt, err)
	return stageResult{id: stage.ID, outputDir: outputDir, summary: summary, revision: revision, decision: summary.decision, err: err}
}

func buildStageRequest(stageCtx context.Context, budget *activeBudget, f *flowRunState, stage Stage, attempt int, attemptDir, outputDir string) (StageRequest, error) {
	inputArtifacts, err := resolveInputArtifacts(stage, f.resolvedArtifacts)
	stageModel := f.request.Metadata.Model
	if stage.ModelSelection.Profile != "" {
		stageModel = stage.ModelSelection
	}
	req := StageRequest{
		TaskID: f.request.TaskID, Attempt: attempt, RuntimeGeneration: f.request.RuntimeGeneration,
		ExecutionGeneration: f.snapshot.ExecutionGeneration, Stage: stage,
		TaskContext: f.request.Metadata.Context.Clone(), Model: stageModel.Clone(),
		InputArtifacts: inputArtifacts, WorkDir: f.request.WorkDir,
		RuntimeDir: f.request.RootDir, AttemptDir: attemptDir, OutputDir: outputDir,
	}
	if f.request.AskQuestion != nil {
		scope := uq.TaskScope{TaskID: f.request.TaskID, WorkNodeID: stage.ID, Attempt: attempt, ExecutionGeneration: f.snapshot.ExecutionGeneration}
		req.AskQuestion = func(callCtx context.Context, callID, message string, schema json.RawMessage) (uq.Question, error) {
			resume := budget.pause()
			defer resume()
			awaitCtx, cancel := context.WithCancel(callCtx)
			stop := context.AfterFunc(stageCtx, cancel)
			defer func() { stop(); cancel() }()
			return f.request.AskQuestion(awaitCtx, scope, callID, message, schema)
		}
	}
	if stageSnapshot := findStage(f.snapshot.WorkNodes, stage.ID); stageSnapshot != nil && stageSnapshot.Directive != nil {
		directive := stageSnapshot.Directive.Clone()
		req.ResumeDirective = &directive
	}
	if err == nil && f.request.PrepareWorkDir != nil {
		req.WorkDir, err = f.request.PrepareWorkDir(stageCtx, req)
	}
	return req, err
}

func finalizeStageAttempt(stageCtx context.Context, request RunRequest, stage Stage, attempt int, stageRequest StageRequest, execErr error) (attemptSummary, string, error) {
	if execErr != nil {
		return attemptSummary{}, "", execErr
	}
	if stage.UnitGate != nil {
		if err := runStageUnitGate(stageCtx, request, stage, attempt, stageRequest.WorkDir); err != nil {
			return attemptSummary{}, "", err
		}
	}
	summary, err := validateAttempt(stageRequest)
	if err != nil {
		return attemptSummary{}, "", err
	}
	revision, err := freezeStageOutputs(stageCtx, request, stage, stageRequest, summary.artifacts)
	return summary, revision, err
}

func freezeStageOutputs(stageCtx context.Context, request RunRequest, stage Stage, stageRequest StageRequest, artifacts []ArtifactSnapshot) (string, error) {
	if request.FreezeArtifacts != nil {
		if err := request.FreezeArtifacts(stageCtx, stageRequest, artifacts); err != nil {
			return "", err
		}
	}
	var revision string
	if request.FreezeWorkDir != nil {
		var err error
		revision, err = request.FreezeWorkDir(stageCtx, stageRequest)
		if err != nil {
			return "", err
		}
	}
	if stage.PromoteChanges && request.CompleteWorkDir != nil {
		if err := request.CompleteWorkDir(stageCtx, stageRequest); err != nil {
			return revision, err
		}
	}
	return revision, nil
}

func runStageUnitGate(stageCtx context.Context, request RunRequest, stage Stage, attempt int, workDir string) error {
	publishEvent(request.OnEvent, Event{TaskID: request.TaskID, Type: "unit_gate.started", WorkNodeID: stage.ID, Attempt: attempt})
	err := runUnitGate(stageCtx, stage.UnitGate, workDir)
	if err != nil {
		publishEvent(request.OnEvent, Event{TaskID: request.TaskID, Type: "unit_gate.failed", WorkNodeID: stage.ID, Attempt: attempt, Summary: err.Error()})
		return err
	}
	publishEvent(request.OnEvent, Event{TaskID: request.TaskID, Type: "unit_gate.completed", WorkNodeID: stage.ID, Attempt: attempt})
	return nil
}

func emitAttemptOutcome(stageCtx context.Context, request RunRequest, stage Stage, attempt int, err error) {
	attemptType, phase := "stage.attempt.completed", "worknode.complete"
	if err != nil {
		attemptType, phase = "stage.attempt.failed", "worknode.error"
	}
	dispatchStageHooks(stageCtx, request, stage.ID, attempt, phase, stage.Hooks)
	publishEvent(request.OnEvent, Event{TaskID: request.TaskID, Type: attemptType, WorkNodeID: stage.ID, Attempt: attempt, Summary: errorSummary(err)})
}

func (f *flowRunState) completeBatch(ctx context.Context, results []stageResult) error {
	var runErr error
	var requestedTransition *transitionRequest
	var requestedApproval *PendingApproval
	for _, result := range results {
		if result.err != nil {
			if err := f.handleFailedStage(ctx, result); err != nil {
				runErr = errors.Join(runErr, err)
			}
			continue
		}
		f.recordCompletedStage(result)
		if result.decision != nil && result.decision.Decision != "pass" {
			t, err := f.handleNonPassDecision(result, requestedTransition)
			requestedTransition = t
			runErr = errors.Join(runErr, err)
			continue
		}
		approval, err := f.collectCompletionApproval(result, requestedApproval)
		requestedApproval = approval
		runErr = errors.Join(runErr, err)
	}
	return f.finishBatchOutcome(runErr, requestedApproval, requestedTransition)
}

func (f *flowRunState) handleFailedStage(ctx context.Context, result stageResult) error {
	stage := findStage(f.snapshot.WorkNodes, result.id)
	maxAttempts := max(f.stageByID[result.id].MaxAttempts, 1)
	if stage != nil && stage.Attempt < maxAttempts && ctx.Err() == nil {
		stage.Status = StageFailed
		stage.Failure = result.err.Error()
		stage.Attempts = append(stage.Attempts, stageAttemptEvidence(*stage, false))
		stage.Attempt++
		stage.Status = StagePending
		stage.Artifacts, stage.Result, stage.Failure, stage.CodeRevision, stage.Decision = nil, "", "", "", nil
		f.stateByID[result.id] = StagePending
		publishEvent(f.request.OnEvent, Event{TaskID: f.request.TaskID, Type: "stage.attempt.retrying", WorkNodeID: result.id, Attempt: stage.Attempt, Summary: result.err.Error()})
		return nil
	}
	f.stateByID[result.id] = StageFailed
	setStageStatus(f.snapshot.WorkNodes, result.id, StageFailed)
	setStageFailure(f.snapshot.WorkNodes, result.id, result.err.Error())
	return fmt.Errorf("stage %s: %w", result.id, result.err)
}

func (f *flowRunState) recordCompletedStage(result stageResult) {
	f.stateByID[result.id] = StageCompleted
	setStageStatus(f.snapshot.WorkNodes, result.id, StageCompleted)
	setStageSummary(f.snapshot.WorkNodes, result.id, result.summary)
	setStageDecision(f.snapshot.WorkNodes, result.id, result.decision)
	setStageCodeRevision(f.snapshot.WorkNodes, result.id, result.revision)
	for _, artifact := range result.summary.artifacts {
		f.resolvedArtifacts[artifact.Name] = ResolvedArtifact{
			Name: artifact.Name, ProducerStage: result.id,
			Path: filepath.Join(result.outputDir, filepath.Clean(artifact.Path)), SHA256: artifact.SHA256,
		}
	}
}

func (f *flowRunState) handleNonPassDecision(result stageResult, current *transitionRequest) (*transitionRequest, error) {
	switch result.decision.Decision {
	case "fail":
		failure := fmt.Sprintf("gate decision failed: %s", result.decision.Reason)
		f.stateByID[result.id] = StageFailed
		setStageStatus(f.snapshot.WorkNodes, result.id, StageFailed)
		setStageFailure(f.snapshot.WorkNodes, result.id, failure)
		return current, fmt.Errorf("stage %s: %s", result.id, failure)
	case "rework":
		if current != nil {
			return current, errors.New("multiple rework decisions completed in one scheduler batch")
		}
		evidence, evidenceErr := gateDecisionEvidence(f.stageByID[result.id], result.summary.artifacts)
		if evidenceErr != nil {
			return current, fmt.Errorf("stage %s: %w", result.id, evidenceErr)
		}
		source := findStage(f.snapshot.WorkNodes, result.id)
		return &transitionRequest{
			ID:   fmt.Sprintf("gate:%s:%d:%s", result.id, normalizedAttempt(source.Attempt), evidence.SHA256),
			Kind: "semantic_rework", SourceWorkNodeID: result.id, SourceAttempt: normalizedAttempt(source.Attempt),
			TargetWorkNodeID: result.decision.TargetWorkNodeID, Reason: result.decision.Reason,
			EvidenceSHA256: evidence.SHA256, Git: f.snapshot.Git,
		}, nil
	}
	return current, nil
}

func (f *flowRunState) collectCompletionApproval(result stageResult, current *PendingApproval) (*PendingApproval, error) {
	approval := f.stageByID[result.id].CompletionApproval
	if approval == nil {
		return current, nil
	}
	evidence := findApprovalEvidence(result.summary.artifacts, approval.Artifact)
	if evidence == nil {
		return current, fmt.Errorf("stage %s approval artifact %q was not produced", result.id, approval.Artifact)
	}
	source := findStage(f.snapshot.WorkNodes, result.id)
	approvalID := fmt.Sprintf("approval:%s:%d:%s", result.id, normalizedAttempt(source.Attempt), evidence.SHA256)
	if approvalAlreadyGranted(f.snapshot, approvalID) {
		return current, nil
	}
	if current != nil {
		return current, errors.New("multiple approvals completed in one scheduler batch")
	}
	now := time.Now().UTC()
	return &PendingApproval{
		ID: approvalID, WorkNodeID: result.id, Attempt: normalizedAttempt(source.Attempt),
		Generation: executionGeneration(f.snapshot), Artifact: *evidence,
		RequestedAt: now, ExpiresAt: now.Add(approval.Timeout),
	}, nil
}

func findApprovalEvidence(artifacts []ArtifactSnapshot, target string) *ArtifactSnapshot {
	for index := range artifacts {
		if artifacts[index].Name == target || artifacts[index].Path == target {
			return &artifacts[index]
		}
	}
	return nil
}

func (f *flowRunState) finishBatchOutcome(runErr error, requestedApproval *PendingApproval, requestedTransition *transitionRequest) error {
	if runErr != nil {
		f.snapshot.Status = TaskFailed
		return errors.Join(runErr, publishSnapshot(f.request.OnSnapshot, f.snapshot))
	}
	if requestedApproval != nil && requestedTransition != nil {
		f.snapshot.Status = TaskFailed
		return errors.Join(errors.New("approval and rework transitions cannot be requested in one scheduler batch"), publishSnapshot(f.request.OnSnapshot, f.snapshot))
	}
	if requestedApproval != nil {
		f.snapshot.Status = TaskPaused
		f.snapshot.PendingApproval = requestedApproval
		publishEvent(f.request.OnEvent, Event{TaskID: f.request.TaskID, Type: "approval.required", WorkNodeID: requestedApproval.WorkNodeID, Attempt: requestedApproval.Attempt})
		if err := publishSnapshot(f.request.OnSnapshot, f.snapshot); err != nil {
			return err
		}
		return f.stopErr
	}
	if requestedTransition != nil {
		next, applied, err := applyTransition(f.request.Flow, f.snapshot, *requestedTransition)
		if err != nil {
			f.snapshot.Status = TaskFailed
			return errors.Join(err, publishSnapshot(f.request.OnSnapshot, f.snapshot))
		}
		if !applied {
			f.snapshot.Status = TaskFailed
			return errors.Join(errors.New("duplicate rework transition cannot make progress"), publishSnapshot(f.request.OnSnapshot, f.snapshot))
		}
		if err := publishSnapshot(f.request.OnSnapshot, next); err != nil {
			return err
		}
		f.nextSnapshot = &next
		return f.stopErr
	}
	return publishSnapshot(f.request.OnSnapshot, f.snapshot)
}
