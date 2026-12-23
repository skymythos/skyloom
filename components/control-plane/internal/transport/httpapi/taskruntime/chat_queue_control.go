package taskruntime

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"net/http"
)

type chatQueueController interface {
	ControlQueue(context.Context, iam.Principal, workspaceagent.QueueControlRequest) (workspaceagent.ConversationDetail, error)
}

func (h *Handler) controlChatQueue(w http.ResponseWriter, r *http.Request) {
	var q workspaceagent.QueueControlRequest
	h.chatComposerOperation(w, r, &q, func() string { return q.WorkspaceID }, func(ctx context.Context, p iam.Principal) (any, error) {
		service, ok := h.services.Chat.(chatQueueController)
		if !ok {
			return nil, workspaceagent.ErrCapabilityUnavailable
		}
		return service.ControlQueue(ctx, p, q)
	})
}
