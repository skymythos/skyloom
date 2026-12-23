package remotetask

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	workspacecheckpoint "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/checkpoint/v1"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

// freezeResumeScope 只在首次接受前读取 Runner 当前 attempt 会话；重试不再绑定新现场。
func (m *Manager) freezeResumeScope(ctx context.Context, input ResumeStageInput, runtimeGeneration int) (taskworkspace.Scope, error) {
	value, err := m.route(input.WorkspaceID, input.TaskID)
	if err != nil {
		return taskworkspace.Scope{}, err
	}
	resolver, ok := value.runner.(runnerport.TaskWorkspaceClient)
	if !ok {
		return taskworkspace.Scope{}, taskpolicy.ErrUnavailable
	}
	response, err := resolver.TaskWorkspace(ctx, taskworkspace.Request{
		Target: taskworkspace.Scope{WorkspaceID: input.WorkspaceID, TaskID: input.TaskID, WorkNodeID: input.WorkNodeID},
		Area:   "code", Operation: "resolve", Payload: json.RawMessage(`{}`),
	}, input.CreatedByUserID)
	if err != nil {
		return taskworkspace.Scope{}, mapRunnerPortError(err)
	}
	scope := response.Target
	if !scope.Valid() || scope.WorkspaceID != input.WorkspaceID || scope.TaskID != input.TaskID || scope.WorkNodeID != input.WorkNodeID || scope.RuntimeGeneration != max(runtimeGeneration, 1) {
		return taskworkspace.Scope{}, ErrStageNotResumable
	}
	if !resumeExpectationMatches(input, scope) {
		return taskworkspace.Scope{}, ErrStageNotResumable
	}
	return scope, nil
}

func resumeExpectationMatches(input ResumeStageInput, scope taskworkspace.Scope) bool {
	// 旧客户端可以不传 fence，但服务端仍冻结完整当前 scope；部分 fence 从不视为通配符。
	if input.ExpectedExecutionGeneration == 0 && input.ExpectedAttempt == 0 && input.ExpectedRuntimeGeneration == 0 && input.ExpectedSessionID == "" {
		return true
	}
	return input.ExpectedExecutionGeneration == resumeGeneration(scope.ExecutionGeneration) && input.ExpectedAttempt == scope.Attempt && input.ExpectedRuntimeGeneration == scope.RuntimeGeneration && input.ExpectedSessionID == scope.SessionID
}

func validStoredResumeScope(payload resumePayload, command recovery.Command) bool {
	scope := payload.Scope
	if scope == nil || !scope.Valid() {
		return false
	}
	return scope.WorkspaceID == command.WorkspaceID && scope.TaskID == command.RunID && scope.WorkspaceID == payload.Input.WorkspaceID && scope.TaskID == payload.Input.TaskID && scope.WorkNodeID == payload.Input.WorkNodeID && resumeGeneration(scope.ExecutionGeneration) == command.ExpectedGeneration
}

// resumeCheckpointReceipt 不把旧 Runner 的纯代次回执升级为完整内容检查点成功。
func resumeCheckpointReceipt(observed runnerport.Execution, scope taskworkspace.Scope) (json.RawMessage, error) {
	if observed.ExecutionGeneration > math.MaxInt {
		return nil, fmt.Errorf("runner resume generation overflows")
	}
	ref := observed.Checkpoint
	if ref == nil || ref.ID == "" || len(ref.SHA256) != 64 {
		return nil, fmt.Errorf("runner resume checkpoint receipt unavailable")
	}
	if _, err := hex.DecodeString(ref.SHA256); err != nil {
		return nil, fmt.Errorf("runner resume checkpoint digest invalid: %w", err)
	}
	if observed.RuntimeGeneration != resumeGeneration(scope.RuntimeGeneration) {
		return nil, fmt.Errorf("runner resume runtime generation differs")
	}
	return json.Marshal(struct {
		Generation uint64                   `json:"generation"`
		Checkpoint *workspacecheckpoint.Ref `json:"checkpoint"`
	}{Generation: observed.ExecutionGeneration, Checkpoint: ref})
}

func clearResumeRetention(record *persistedRecord) {
	record.TerminalAt = nil
	record.RetainUntil = nil
	record.RetentionExecutionGeneration = 0
	record.SnapshotID = ""
	record.SnapshotStatus = ""
	record.SnapshotManifestSHA256 = ""
	record.SnapshotRetryCount = 0
	record.SnapshotRetryAt = nil
	record.SnapshotFailure = ""
	record.FinalSnapshot = nil
	record.DeletionPending = false
}

func resumeGeneration(value int) uint64 {
	if value < 0 {
		return 0
	}
	return uint64(value)
}
