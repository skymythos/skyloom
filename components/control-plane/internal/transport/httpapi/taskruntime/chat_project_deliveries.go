package taskruntime

import (
	"encoding/json"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (h *Handler) getChatProjectDelivery(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "projectId", Required: true}, decode.Field{Name: "conversationId", Required: true}, decode.Field{Name: "deliveryId"})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	service, ok := h.services.Chat.(chatProjectService)
	if !ok {
		unavailable(w, r, "chat.projects_unavailable", "项目服务不可用。")
		return
	}
	value, _ := json.Marshal(struct {
		DeliveryID string `json:"deliveryId"`
	}{values.String("deliveryId")})
	result, err := service.ProjectOperation(r.Context(), principal, api.Request{Operation: "project.thread.delivery.get", WorkspaceID: values.String("workspaceId"), ProjectID: values.String("projectId"), ConversationID: values.String("conversationId"), Value: value})
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func (h *Handler) archiveChatProjectThread(w http.ResponseWriter, r *http.Request) {
	var input struct {
		projectThreadTarget
		ConversationID   string `json:"conversationId"`
		Archived         bool   `json:"archived"`
		ExpectedRevision uint64 `json:"expectedRevision"`
	}
	if !body(w, r, &input) {
		return
	}
	if input.ConversationID == "" || input.ExpectedRevision == 0 {
		invalid(w, r)
		return
	}
	value, _ := json.Marshal(struct {
		Archived         bool   `json:"archived"`
		ExpectedRevision uint64 `json:"expectedRevision"`
	}{input.Archived, input.ExpectedRevision})
	h.mutateChatProjectThread(w, r, api.Request{Operation: "project.thread.archive", WorkspaceID: input.WorkspaceID, ProjectID: input.ProjectID, ConversationID: input.ConversationID, ExpectedRevision: input.ExpectedRevision, Value: value})
}

// captureChatProjectDelivery 显式采集新证据版本；读取接口不会扫描或修改工作区。
func (h *Handler) captureChatProjectDelivery(w http.ResponseWriter, r *http.Request) {
	var input struct {
		projectThreadTarget
		ConversationID string `json:"conversationId"`
		DeliveryID     string `json:"deliveryId"`
	}
	if !body(w, r, &input) {
		return
	}
	if input.ConversationID == "" || input.DeliveryID == "" {
		invalid(w, r)
		return
	}
	value, _ := json.Marshal(struct {
		DeliveryID string `json:"deliveryId"`
	}{input.DeliveryID})
	h.mutateChatProjectThread(w, r, api.Request{Operation: "project.thread.delivery.capture", WorkspaceID: input.WorkspaceID, ProjectID: input.ProjectID, ConversationID: input.ConversationID, Value: value})
}
