package agentconversation

import (
	"context"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// stateChangeOperation 只在 Server.Call 完成 owner/generation 校验后执行。
// 旧运行代次或 epoch 的向量立即返回当前基线，不能等待下一次业务变化才恢复。
func (s *Server) stateChangeOperation(ctx context.Context, request api.Request) (api.StateChangeSnapshot, error) {
	var after, current api.StateChangeSnapshot
	var err error
	if request.Operation == api.OperationStateWatch {
		if json.Unmarshal(request.Value, &after) != nil || after.WorkspaceID != request.WorkspaceID || len(after.Versions) != len(localStateTopics) {
			return current, ErrInvalid
		}
	}
	if request.Operation == api.OperationStateSnapshot || after.RuntimeGeneration != s.generation {
		current, err = s.store.StateChanges(ctx, request.WorkspaceID)
	} else {
		current, err = s.store.WatchStateChanges(ctx, request.WorkspaceID, after)
	}
	current.RuntimeGeneration = s.generation
	return current, err
}
