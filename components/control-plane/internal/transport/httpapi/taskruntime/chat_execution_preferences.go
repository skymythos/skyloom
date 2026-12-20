package taskruntime

import (
	"context"
	"net/http"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type chatExecutionPreferenceService interface {
	GetExecutionPreferences(context.Context, iam.Principal, string) (workspaceagent.ExecutionPreferences, error)
	UpdateExecutionPreferences(context.Context, iam.Principal, workspaceagent.UpdateExecutionPreferencesRequest) (workspaceagent.ExecutionPreferences, error)
}

func (h *Handler) attachChatExecutionPreferences(ctx context.Context, p iam.Principal, workspaceID string, target *chatConfiguration) {
	if target == nil || h == nil || h.services.Chat == nil {
		return
	}
	reader, ok := h.services.Chat.(chatExecutionPreferenceService)
	if !ok {
		return
	}
	prefs, err := reader.GetExecutionPreferences(ctx, p, workspaceID)
	if err != nil {
		return
	}
	target.ExecutionPreferences = &prefs
}

func (h *Handler) updateChatExecutionPreferences(w http.ResponseWriter, r *http.Request) {
	var request workspaceagent.UpdateExecutionPreferencesRequest
	h.chatComposerOperation(w, r, &request, func() string { return request.WorkspaceID }, func(ctx context.Context, p iam.Principal) (any, error) {
		svc, ok := h.services.Chat.(chatExecutionPreferenceService)
		if !ok {
			return nil, workspaceagent.ErrCapabilityUnavailable
		}
		return svc.UpdateExecutionPreferences(ctx, p, request)
	})
}
