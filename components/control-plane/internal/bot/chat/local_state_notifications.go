package workspaceagent

import (
	"context"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// WatchLocalStateChanges 从开发机权威水位读取或等待一个 Workspace 的变化。
// after=nil → 完整基线；有 after → 最长 25 秒等待，空闲正常返回相同向量。
// 调用方按 user/workspace 共用一个 watch；初次/重连必须发送完整基线失效，代次或
// source epoch 变化同样粗失效。返回只说明本地事实，不代表 CP 通知已经持久确认。
// 传输层在返回后复核当前 runtime generation；不可用时上层必须撤销通知模式。
func (r *LocalConversationRepository) WatchLocalStateChanges(ctx context.Context, user, workspace string, after *api.StateChangeSnapshot) (api.StateChangeSnapshot, error) {
	request := api.Request{Operation: api.OperationStateSnapshot, WorkspaceID: workspace}
	if after != nil {
		value, err := json.Marshal(after)
		if err != nil {
			return api.StateChangeSnapshot{}, err
		}
		request.Operation, request.Value = api.OperationStateWatch, value
	}
	var out api.StateChangeSnapshot
	if err := r.call(ctx, user, request, &out); err != nil {
		return api.StateChangeSnapshot{}, err
	}
	if !validLocalStateSnapshot(out, workspace) {
		return api.StateChangeSnapshot{}, ErrAgentServerUnavailable
	}
	return out, nil
}

func validLocalStateSnapshot(snapshot api.StateChangeSnapshot, workspace string) bool {
	if snapshot.SourceEpoch == "" || snapshot.RuntimeGeneration == 0 || snapshot.WorkspaceID != workspace || len(snapshot.Versions) != 4 {
		return false
	}
	allowed := map[string]bool{"chat.projects": true, "chat.conversations": true, "chat.threads": true, "chat.roles": true}
	for _, version := range snapshot.Versions {
		if !allowed[version.Topic] {
			return false
		}
		delete(allowed, version.Topic)
	}
	return len(allowed) == 0
}
