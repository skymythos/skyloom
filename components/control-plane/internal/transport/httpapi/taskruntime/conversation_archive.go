package taskruntime

import (
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) getConversationArchive(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "taskId", Required: true}, decode.Field{Name: "metadataOnly"})
	if !ok {
		return
	}
	if _, ok = workspace(w, r, values.String("workspaceId")); !ok {
		return
	}
	metadataOnly := values.String("metadataOnly")
	if metadataOnly != "" && metadataOnly != "true" && metadataOnly != "false" {
		invalid(w, r)
		return
	}
	if h.services.Tasks.ConversationArchive == nil {
		unavailable(w, r, "task.archive_unavailable", "Task conversation archive is unavailable.")
		return
	}
	value, err := h.services.Tasks.ConversationArchive.GetConversationArchive(r.Context(), values.String("workspaceId"), values.String("taskId"))
	if err != nil {
		taskReadFailure(w, r, err, "task.archive_read_failed", "The conversation archive could not be read.")
		return
	}
	if metadataOnly == "true" {
		value.Document = nil
	}
	w.Header().Set("Cache-Control", "no-store")
	response.OK(w, r, value)
}
