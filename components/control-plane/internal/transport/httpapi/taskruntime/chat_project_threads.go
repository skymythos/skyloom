package taskruntime

import (
	"encoding/json"
	"net/http"
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectThreadTarget struct {
	WorkspaceID string `json:"workspaceId"`
	ProjectID   string `json:"projectId"`
}

type projectThreadCreate struct {
	projectThreadTarget
	ParentConversationID string              `json:"parentConversationId"`
	Title                string              `json:"title"`
	Objective            string              `json:"objective"`
	Repositories         []string            `json:"repositories"`
	RuntimeID            string              `json:"runtimeId,omitempty"`
	ModelRef             *api.ThreadModelRef `json:"modelRef,omitempty"`
}

type projectThreadReview struct {
	projectThreadTarget
	DeliveryID           string `json:"deliveryId,omitempty"`
	DeliveryDigest       string `json:"deliveryDigest,omitempty"`
	RequirementsRevision uint64 `json:"requirementsRevision,omitempty"`
	ExecutionGeneration  uint64 `json:"executionGeneration,omitempty"`
	ConversationID       string `json:"conversationId"`
	Status               string `json:"status"`
	Note                 string `json:"note"`
	ExpectedRevision     uint64 `json:"expectedRevision"`
}

type projectThreadCleanup struct {
	projectThreadTarget
	ConversationID   string `json:"conversationId"`
	DiscardChanges   bool   `json:"discardChanges"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type projectMainBinding struct {
	projectThreadTarget
	ConversationID string `json:"conversationId"`
}

func validChatProjectKind(kind string) bool {
	return kind == "" || kind == "project" || kind == "repository"
}

func (h *Handler) listChatProjectThreads(w http.ResponseWriter, r *http.Request) {
	h.queryChatProjectThread(w, r, false)
}

func (h *Handler) getChatProjectThread(w http.ResponseWriter, r *http.Request) {
	h.queryChatProjectThread(w, r, true)
}

func (h *Handler) queryChatProjectThread(w http.ResponseWriter, r *http.Request, detail bool) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "projectId", Required: true}, decode.Field{Name: "conversationId", Required: detail})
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
	operation := "project.thread.list"
	if detail {
		operation = "project.thread.get"
	}
	raw, err := service.ProjectOperation(r.Context(), principal, api.Request{Operation: operation, WorkspaceID: values.String("workspaceId"), ProjectID: values.String("projectId"), ConversationID: values.String("conversationId")})
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	if detail {
		response.OK(w, r, raw)
		return
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		chatFailure(w, r, workspaceagent.ErrAgentServerUnavailable)
		return
	}
	if items == nil {
		items = []json.RawMessage{}
	}
	response.List(w, r, http.StatusOK, items, len(items))
}

func (h *Handler) createChatProjectThread(w http.ResponseWriter, r *http.Request) {
	var input projectThreadCreate
	if !body(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.ParentConversationID) == "" || strings.TrimSpace(input.Title) == "" || strings.TrimSpace(input.Objective) == "" || len([]rune(input.Title)) > 160 || len(input.Objective) > 32<<10 || input.Repositories == nil || len(input.Repositories) > 20 {
		invalid(w, r)
		return
	}
	value, _ := json.Marshal(api.ThreadCreate{
		ParentConversationID: input.ParentConversationID, Title: input.Title,
		Objective: input.Objective, Repositories: input.Repositories,
		RuntimeID: input.RuntimeID, ModelRef: input.ModelRef,
	})
	h.mutateChatProjectThread(w, r, api.Request{Operation: "project.thread.create", WorkspaceID: input.WorkspaceID, ProjectID: input.ProjectID, Value: value})
}

func (h *Handler) reviewChatProjectThread(w http.ResponseWriter, r *http.Request) {
	var input projectThreadReview
	if !body(w, r, &input) {
		return
	}
	if input.ConversationID == "" || input.ExpectedRevision == 0 || input.Status != "accepted" && input.Status != "rejected" || (input.Status == "rejected" && strings.TrimSpace(input.Note) == "") || len(input.Note) > 8000 {
		invalid(w, r)
		return
	}
	value, _ := json.Marshal(api.ThreadReview{
		Status: api.ThreadReviewStatus(input.Status), Note: input.Note, ExpectedRevision: input.ExpectedRevision,
		DeliveryID: input.DeliveryID, DeliveryDigest: input.DeliveryDigest,
		RequirementsRevision: input.RequirementsRevision, ExecutionGeneration: input.ExecutionGeneration,
	})
	h.mutateChatProjectThread(w, r, api.Request{Operation: "project.thread.review", WorkspaceID: input.WorkspaceID, ProjectID: input.ProjectID, ConversationID: input.ConversationID, ExpectedRevision: input.ExpectedRevision, Value: value})
}

func (h *Handler) cleanupChatProjectThread(w http.ResponseWriter, r *http.Request) {
	var input projectThreadCleanup
	if !body(w, r, &input) {
		return
	}
	if input.ConversationID == "" || input.ExpectedRevision == 0 {
		invalid(w, r)
		return
	}
	value, _ := json.Marshal(struct {
		DiscardChanges   bool   `json:"discardChanges"`
		ExpectedRevision uint64 `json:"expectedRevision"`
	}{input.DiscardChanges, input.ExpectedRevision})
	h.mutateChatProjectThread(w, r, api.Request{Operation: "project.thread.cleanup", WorkspaceID: input.WorkspaceID, ProjectID: input.ProjectID, ConversationID: input.ConversationID, ExpectedRevision: input.ExpectedRevision, Value: value})
}

func (h *Handler) bindChatProjectMain(w http.ResponseWriter, r *http.Request) {
	var input projectMainBinding
	if !body(w, r, &input) {
		return
	}
	if input.ConversationID == "" {
		invalid(w, r)
		return
	}
	value, _ := json.Marshal(struct {
		ConversationID string `json:"conversationId"`
	}{input.ConversationID})
	h.mutateChatProjectThread(w, r, api.Request{Operation: "project.main.bind", WorkspaceID: input.WorkspaceID, ProjectID: input.ProjectID, ConversationID: input.ConversationID, Value: value})
}

func (h *Handler) mutateChatProjectThread(w http.ResponseWriter, r *http.Request, request api.Request) {
	if strings.TrimSpace(request.ProjectID) == "" {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	service, ok := h.services.Chat.(chatProjectService)
	if !ok {
		unavailable(w, r, "chat.projects_unavailable", "项目服务不可用。")
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	request.IdempotencyKey = key
	if request.Operation == "project.thread.create" {
		request.ConversationID = workspaceagent.ThreadResourceID(principal.SubjectID, request.WorkspaceID, request.ProjectID, key)
	}
	result, err := service.ProjectOperation(r.Context(), principal, request)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}
