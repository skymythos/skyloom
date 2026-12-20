package conversationworkspace

import (
	"context"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// RevokeRegisteredContinuation 关闭已登记协调批次的准入，不把网络超时或 Turn 不存在当作停止证明。
// 每次复验 cancelling Root、原用户/会话/目标代次和批次绑定；Runner 在接受同一批次的事务内争用确认栅栏。
// 已受理批次会冲突，撤销回执丢失可用同 receiver/receipt 集合幂等重试。
func (r *ExecutionReclaimer) RevokeRegisteredContinuation(ctx context.Context, ref RegisteredTurn, receiptIDs []string) error {
	if ref.Kind != ReclaimCoordinator || ref.ContinuationID == "" || len(receiptIDs) == 0 || len(receiptIDs) > 3 {
		return ErrForbidden
	}
	binding, access, err := r.authorizedRuntime(ctx, ref)
	if err != nil {
		return err
	}
	ack := api.CollaborationAcknowledgement{BatchID: binding.ContinuationID, ReceiverID: "cancelled-continuation-" + binding.RegistrationID, ReceiptIDs: receiptIDs}
	value, err := json.Marshal(ack)
	if err != nil {
		return ErrInvalid
	}
	response, err := callReclamationRuntime(ctx, access, binding, api.Request{Operation: "collaboration.acknowledge", WorkspaceID: binding.WorkspaceID, ConversationID: binding.ConversationID, Value: value})
	if err != nil {
		return err
	}
	return reclamationResponseError(response.Error)
}
