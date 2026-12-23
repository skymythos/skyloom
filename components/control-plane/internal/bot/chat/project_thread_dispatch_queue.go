package workspaceagent

import (
	"context"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// dispatchPredecessorsReady 将同一 Open Thread 的后续版本当作持久排队意图，
// 不能在前序执行或副作用仍未知时绑定新代次。operation=2 遇到运行中的 1
// 返回 false；所有更早操作 settled/cancelled/rejected 后才允许继续准入。
// 阻塞只记录原因，不启动或取消执行；实际 Thread 换代仍由 Runner 的 idle 校验保护。
func (a *Application) dispatchPredecessorsReady(ctx context.Context, p iam.Principal, r *dispatchRecord) (bool, error) {
	o := r.Operation
	records, err := a.dispatchRecordsForScope(ctx, p, o.WorkspaceID, o.ProjectID, o.ParentConversationID)
	if err != nil {
		return false, err
	}
	for _, previous := range records {
		prior := previous.Operation
		if dispatchWorkKey(prior) != dispatchWorkKey(o) || prior.OperationRevision >= o.OperationRevision {
			continue
		}
		if !dispatchTerminal(prior.Phase) {
			r.Operation.FailureCode = "prior_operation_waiting"
			r.Operation.FailureMessage = "已追加到原 Thread，等待前序执行结束；尚未启动新执行"
			return false, nil
		}
	}
	if r.Operation.FailureCode == "prior_operation_waiting" {
		r.Operation.FailureCode, r.Operation.FailureMessage = "", ""
	}
	return true, nil
}
