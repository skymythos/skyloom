package taskruntime

import (
	"context"
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type chatFileEditor interface {
	EditConversationFile(context.Context, iam.Principal, conversationworkspace.FileEditRequest) (conversationworkspace.FileEditResult, error)
}

func (h *Handler) editConversationFile(w http.ResponseWriter, r *http.Request) {
	var value conversationworkspace.FileEditRequest
	if err := decode.JSONBody(r, &value, conversationworkspace.MaxFileUploadRequestBytes); err != nil {
		invalid(w, r)
		return
	}
	if strings.TrimSpace(value.ClientID) == "" || strings.TrimSpace(value.RequestID) == "" || value.Generation == 0 || strings.TrimSpace(value.SourceFence) == "" {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, value.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	editor, ok := h.services.Chat.(chatFileEditor)
	if !ok {
		conversationFileFailure(w, r, conversationworkspace.ErrUnavailable)
		return
	}
	result, err := editor.EditConversationFile(r.Context(), principal, value)
	if err != nil {
		conversationFileFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}
