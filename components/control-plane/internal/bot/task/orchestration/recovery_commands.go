package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
)

const workflowRecoveryKind = "workflow"

type resumePayload struct {
	Scope     *taskworkspace.Scope `json:"scope,omitempty"`
	Git       GitSelection         `json:"git"`
	Input     ResumeStageInput     `json:"input"`
	Directive *ResumeDirective     `json:"directive,omitempty"`
}

// ResumeStage 先持久接受精确恢复意图，再请求 Runner；RPC 超时由同一持久命令收敛。
func (m *Manager) ResumeStage(ctx context.Context, input ResumeStageInput) error {
	if !validResumeInput(input) {
		return ErrStageNotResumable
	}
	m.mu.RLock()
	record, recorded := m.records[input.TaskID]
	m.mu.RUnlock()
	if recorded && record.WorkspaceID == input.WorkspaceID && retiredLocalRecord(record) {
		return executioncore.ErrTargetUnavailable
	}
	if m.recoveries == nil {
		return ErrStageNotResumable
	}
	if input.CommandID == "" {
		input.CommandID = operationKey("resume", input.TaskID)
	}
	key := recovery.Key{WorkspaceID: input.WorkspaceID, Kind: workflowRecoveryKind, RunID: input.TaskID, CommandID: input.CommandID}
	command, err := m.acceptResumeCommand(ctx, key, input)
	if err != nil {
		return err
	}
	if !sameResumeInput(command, input) {
		return ErrStageNotResumable
	}
	result, err := recovery.Execute(ctx, m.recoveries, key, m.applyResumeRecovery)
	if errors.Is(err, recovery.ErrRejected) {
		return resumeFailure(result.Failure)
	}
	// 意图已持久接受；临时错误保留 pending，由后台使用原命令继续核对。
	return nil
}

func validResumeInput(input ResumeStageInput) bool {
	return input.WorkspaceID != "" && input.TaskID != "" && input.WorkNodeID != "" && input.CreatedByUserID != "" && len(input.CommandID) <= 200
}

func sameResumeInput(command recovery.Command, input ResumeStageInput) bool {
	var stored resumePayload
	if json.Unmarshal(command.Payload, &stored) != nil {
		return false
	}
	want, _ := json.Marshal(input)
	got, _ := json.Marshal(stored.Input)
	return command.ActorID == input.CreatedByUserID && string(want) == string(got)
}

func resumeFailure(failure string) error {
	switch failure {
	case "side_effect_confirmation_required":
		return ErrSideEffectConfirmationRequired
	case "resume_blocked":
		return ErrResumeBlocked
	case "forbidden":
		return taskpolicy.ErrForbidden
	case "not_found":
		return ErrTaskNotFound
	default:
		return ErrStageNotResumable
	}
}

func (m *Manager) runRecoveryCommands() {
	defer m.wg.Done()
	backoff := pollbackoff.NewIdle(time.Second)
	for {
		if _, stopped := backoff.Wait(m.ctx, nil); stopped {
			return
		}
		commands, err := m.recoveries.Pending(m.ctx, workflowRecoveryKind, 20)
		if err != nil || len(commands) == 0 {
			continue
		}
		backoff.Reset()
		for _, command := range commands {
			if m.ctx.Err() != nil {
				return
			}
			_, _ = recovery.Execute(m.ctx, m.recoveries, command.Key, m.applyResumeRecovery)
		}
	}
}

func (m *Manager) RecoveryStatus(ctx context.Context, workspace, taskID, commandID string) (taskcontract.RecoveryOperation, error) {
	if m.recoveries == nil {
		return taskcontract.RecoveryOperation{}, taskpolicy.ErrUnavailable
	}
	c, err := m.recoveries.Get(ctx, recovery.Key{WorkspaceID: workspace, Kind: workflowRecoveryKind, RunID: taskID, CommandID: commandID})
	if errors.Is(err, recovery.ErrNotFound) {
		return taskcontract.RecoveryOperation{}, ErrTaskNotFound
	}
	return taskcontract.RecoveryOperation{CommandID: c.CommandID, TaskID: c.RunID, Status: c.Status, ExpectedGeneration: c.ExpectedGeneration, Failure: c.Failure, Receipt: c.Receipt}, err
}
