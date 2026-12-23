package dagrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func dispatchStageHooks(ctx context.Context, request RunRequest, workNodeID string, attempt int, phase string, hooks []executionmanifest.RuntimeHook) {
	if request.HookDispatcher == nil || len(hooks) == 0 {
		return
	}
	for _, receipt := range request.HookDispatcher.Dispatch(ctx, HookDispatchRequest{TaskID: request.TaskID, WorkNodeID: workNodeID, Attempt: attempt, Phase: phase, Hooks: hooks}) {
		data, _ := json.Marshal(receipt)
		eventType := "hook.completed"
		if receipt.Outcome == "skipped" {
			eventType = "hook.skipped"
		} else if receipt.Outcome != "completed" {
			eventType = "hook.failed"
		}
		publishEvent(request.OnEvent, Event{TaskID: request.TaskID, Type: eventType, WorkNodeID: workNodeID, Attempt: attempt, Summary: receipt.Error, Data: data})
	}
}

func findStage(worknodes []StageSnapshot, id string) *StageSnapshot {
	for index := range worknodes {
		if worknodes[index].ID == id {
			return &worknodes[index]
		}
	}
	return nil
}

func publishEvent(publish func(Event), event Event) {
	if publish != nil {
		publish(event)
	}
}

func errorSummary(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

type boundedOutput struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (output *boundedOutput) Write(value []byte) (int, error) {
	output.mu.Lock()
	defer output.mu.Unlock()
	remaining := output.max - output.buf.Len()
	if remaining > 0 {
		if remaining > len(value) {
			remaining = len(value)
		}
		_, _ = output.buf.Write(value[:remaining])
	}
	return len(value), nil
}

func (output *boundedOutput) String() string {
	output.mu.Lock()
	defer output.mu.Unlock()
	return output.buf.String()
}

func readyStages(worknodes []Stage, states map[string]StageStatus) ([]Stage, error) {
	ready := make([]Stage, 0)
	for _, stage := range worknodes {
		if states[stage.ID] != StagePending {
			continue
		}
		dependenciesReady := true
		for _, dependency := range stage.DependsOn {
			status, exists := states[dependency]
			if !exists {
				return nil, fmt.Errorf("stage %q depends on unknown stage %q", stage.ID, dependency)
			}
			if status != StageCompleted {
				dependenciesReady = false
				break
			}
		}
		if dependenciesReady {
			ready = append(ready, stage)
		}
	}
	return ready, nil
}

func setStageStatus(worknodes []StageSnapshot, id string, status StageStatus) {
	for i := range worknodes {
		if worknodes[i].ID == id {
			worknodes[i].Status = status
			return
		}
	}
}

func setStageSummary(worknodes []StageSnapshot, id string, summary attemptSummary) {
	for i := range worknodes {
		if worknodes[i].ID != id {
			continue
		}
		worknodes[i].Artifacts = append([]ArtifactSnapshot(nil), summary.artifacts...)
		worknodes[i].Result = summary.result
		return
	}
}

func setStageFailure(worknodes []StageSnapshot, id, failure string) {
	for i := range worknodes {
		if worknodes[i].ID == id {
			worknodes[i].Failure = failure
			return
		}
	}
}

func setStageCodeRevision(worknodes []StageSnapshot, id, revision string) {
	for i := range worknodes {
		if worknodes[i].ID == id {
			worknodes[i].CodeRevision = revision
			return
		}
	}
}

func setStageDecision(worknodes []StageSnapshot, id string, decision *GateDecision) {
	for i := range worknodes {
		if worknodes[i].ID == id {
			worknodes[i].Decision = decision.Clone()
			return
		}
	}
}

func gateDecisionEvidence(stage Stage, artifacts []ArtifactSnapshot) (*ArtifactSnapshot, error) {
	for index := range artifacts {
		artifact := &artifacts[index]
		contract, exists := stage.OutputContracts[artifact.Name]
		if !exists {
			continue
		}
		if contract.GateKind == "review-gate" || contract.GateKind == "backend-e2e-gate" {
			return artifact, nil
		}
	}
	return nil, errors.New("validated gate decision has no frozen gate evidence")
}

// publishSnapshot 是调度提交屏障；持久失败时调用者必须停止，不能启动下一批。
func publishSnapshot(callback func(Snapshot) error, snapshot Snapshot) error {
	if callback == nil {
		return nil
	}
	if err := callback(snapshot.Clone()); err != nil {
		return fmt.Errorf("commit workflow checkpoint: %w", err)
	}
	return nil
}
