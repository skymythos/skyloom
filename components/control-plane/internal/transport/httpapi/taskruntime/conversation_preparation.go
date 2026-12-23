package taskruntime

import (
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) getConversationPreparation(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	reader, ok := h.services.Chat.(chatConversationPreparationReader)
	if !ok {
		unavailable(w, r, "chat.preparation_unavailable", "Conversation preparation is unavailable.")
		return
	}
	status, err := reader.GetConversationPreparation(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"))
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, status)
}
