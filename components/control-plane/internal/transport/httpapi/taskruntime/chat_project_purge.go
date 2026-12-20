package taskruntime

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (h *Handler) purgeChatProject(w http.ResponseWriter, r *http.Request) {
	var input struct {
		WorkspaceID      string `json:"workspaceId"`
		ProjectID        string `json:"projectId"`
		ConfirmName      string `json:"confirmName"`
		ExpectedRevision uint64 `json:"expectedRevision"`
	}
	if !body(w, r, &input) {
		return
	}
	if !validPurgeInput(input.ProjectID, input.ConfirmName, input.ExpectedRevision) {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, input.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	service, ok := h.services.Chat.(chatProjectService)
	if !ok {
		unavailable(w, r, "chat.projects_unavailable", "项目服务不可用。")
		return
	}
	value, _ := json.Marshal(api.ProjectPurgeRequest{ConfirmName: input.ConfirmName})
	result, err := service.ProjectOperation(r.Context(), principal, api.Request{Operation: "project.purge", WorkspaceID: input.WorkspaceID, ProjectID: input.ProjectID, ExpectedRevision: input.ExpectedRevision, IdempotencyKey: key, Value: value})
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func validPurgeInput(project, name string, revision uint64) bool {
	return strings.TrimSpace(project) != "" && strings.TrimSpace(name) != "" && utf8.RuneCountInString(name) <= 160 && revision > 0
}
