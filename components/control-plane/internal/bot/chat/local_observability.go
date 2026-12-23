package workspaceagent

import (
	"context"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// PendingObservability 只向已解析的 owner 所在现有 PDE 请求待确认元数据，不启动机器。
func (r *LocalConversationRepository) PendingObservability(ctx context.Context, user string) ([]api.ObservabilitySnapshot, error) {
	var values []api.ObservabilitySnapshot
	err := r.call(ctx, user, api.Request{Operation: api.OperationObservabilityPending}, &values)
	return values, err
}

// AckObservability 在 PG 成功写入后以来源版本确认；PDE 仅清除不高于该版本的待办。
func (r *LocalConversationRepository) AckObservability(ctx context.Context, user string, snapshot api.ObservabilitySnapshot) error {
	value, err := json.Marshal(api.ObservabilityAck{SourceEpoch: snapshot.SourceEpoch, Revision: snapshot.Revision})
	if err != nil {
		return err
	}
	return r.call(ctx, user, api.Request{Operation: api.OperationObservabilityAck, WorkspaceID: snapshot.WorkspaceID,
		ConversationID: snapshot.ConversationID, TurnID: snapshot.TurnID, Value: value}, nil)
}

// GetObservabilityBinding 只读已受 owner/generation 保护的来源元数据，包含软删会话。
// 普通聊天读取仍拒绝软删；此入口只用于让已结束 Turn 的索引在删除后完成收敛。
func (r *LocalConversationRepository) GetObservabilityBinding(ctx context.Context, user, workspace, conversation string) (api.ObservabilityBinding, error) {
	var value api.ObservabilityBinding
	err := r.call(ctx, user, api.Request{Operation: api.OperationObservabilityBinding, WorkspaceID: workspace, ConversationID: conversation}, &value)
	return value, err
}
