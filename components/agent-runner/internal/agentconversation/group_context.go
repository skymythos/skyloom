package agentconversation

import (
	"context"
	"strconv"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// groupContextOperation 在正式认证 RPC 后验证 owner/实例和本地会话归属；只应用或冻结，不启动执行。
func (s *Server) groupContextOperation(ctx context.Context, q api.Request) (any, error) {
	r := q.GroupContext
	if r == nil || r.Binding.OwnerID != s.store.owner || r.Binding.RuntimeGeneration != strconv.FormatUint(s.generation, 10) || r.Binding.ConsumerID != q.ConversationID {
		return nil, ErrForbidden
	}
	if _, e := s.store.conversation(ctx, s.store.db, q.WorkspaceID, q.ConversationID); e != nil {
		return nil, e
	}
	if e := s.groupContexts.Activate(ctx, r.Binding); e != nil {
		return nil, e
	}
	switch q.Operation {
	case "group-context.apply":
		if r.Snapshot == nil {
			return nil, ErrInvalid
		}
		return s.groupContexts.Apply(ctx, *r.Snapshot, r.Binding)
	case "group-context.freeze":
		return s.groupContexts.Freeze(ctx, q.TurnID, r.Binding, r.SnapshotID)
	case "group-context.invalidate":
		return map[string]bool{"invalidated": true}, s.groupContexts.Invalidate(ctx, r.Binding, r.GroupChatID)
	default:
		return nil, ErrInvalid
	}
}
