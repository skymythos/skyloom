package workspaceagent

import (
	"context"
	"errors"
	"time"
)

// ProjectThreadDispatchStopScope 由协调器持久root派生，只能用于关闭既有意图。
// 该端口不注册HTTP/模型工具，不恢复用户权限，也不授予任何Runner执行权限。
type ProjectThreadDispatchStopScope struct {
	RootID, UserID, OrganizationID, WorkspaceID, ProjectID, ParentConversationID string
}

type ProjectThreadDispatchStopAuthority interface {
	AuthorizeProjectThreadDispatchStop(context.Context, ProjectThreadDispatchStopScope, string) error
}

// CancelStoppedRootProjectThreadDispatches 使用持久root/source证明收敛取消；当前用户失权不阻止关闭旧outbox。
func (a *Application) CancelStoppedRootProjectThreadDispatches(ctx context.Context, scope ProjectThreadDispatchStopScope, authority ProjectThreadDispatchStopAuthority) error {
	if a == nil || a.dispatches == nil {
		return nil
	}
	if authority == nil || !validDispatchStopScope(scope) {
		return ErrInvalid
	}
	if handled, err := a.stopRunnerDispatchSources(ctx, scope, authority); handled {
		return err
	}
	records, err := a.dispatches.ListDispatches(ctx, scope.UserID, scope.WorkspaceID, scope.ProjectID, scope.ParentConversationID)
	if err != nil {
		return err
	}
	var result error
	for _, record := range records {
		result = errors.Join(result, a.cancelStoppedRootDispatch(ctx, scope, authority, record))
	}

	return result
}

func stoppedDispatchPhase(phase string) string {
	switch phase {
	case "pending_capacity", "preparing_thread", "thread_ready", "awaiting_approval":
		// worker在这些阶段没有发出Accept，fence清租约后迟到准备结果不能继续提交。
		return "cancelled"
	default:
		// 提交、已受理、blocked未知恢复点及未来阶段均保守等待真实停止证明。
		return "cancel_requested"
	}
}

func validDispatchStopScope(scope ProjectThreadDispatchStopScope) bool {
	return scope.RootID != "" && scope.UserID != "" && scope.OrganizationID != "" && validDispatchIDs(ProjectThreadDispatchRequest{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, ParentConversationID: scope.ParentConversationID, WorkItemID: "scope"})
}
func (a *Application) cancelStoppedRootDispatch(ctx context.Context, scope ProjectThreadDispatchStopScope, authority ProjectThreadDispatchStopAuthority, record dispatchRecord) error {
	if record.Operation.OrganizationID != scope.OrganizationID || dispatchTerminal(record.Operation.Phase) || record.Operation.Phase == "planned" || record.Operation.CancelRequested {
		return nil
	}
	err := authority.AuthorizeProjectThreadDispatchStop(ctx, scope, record.SourceTurn)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	revision := record.Operation.Revision
	record.Operation.CancelRequested = true
	phase := record.Operation.Phase
	if phase == "blocked" {
		phase = record.ResumePhase
	}
	if record.Submission != nil {
		// 容量或依赖等待可能暂时把已生成稳定提交键的动作标记为 pending_capacity/blocked。
		// 必须先关闭 Runner 准入并核对迟到受理，不能仅凭当前展示阶段宣布取消。
		phase = "submitting"
	}
	record.Operation.Phase = stoppedDispatchPhase(phase)
	record.AvailableAt = time.Now().UTC()
	_, err = a.dispatches.SaveDispatch(ctx, record, revision, 0, true)
	return err
}
