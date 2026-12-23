package taskruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/memoryquery"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

type chatProjectService interface {
	ProjectOperation(context.Context, iam.Principal, api.Request) (json.RawMessage, error)
}

type chatProjectCommand struct {
	Repositories     []api.RepositoryBinding      `json:"repositories,omitempty"`
	LocalDirectories *[]api.LocalDirectoryBinding `json:"localDirectories,omitempty"`
	WorkspaceID      string                       `json:"workspaceId"`
	ProjectID        string                       `json:"projectId,omitempty"`
	ID               string                       `json:"id,omitempty"`
	Name             string                       `json:"name,omitempty"`
	Kind             string                       `json:"kind,omitempty"`
	RootPath         string                       `json:"rootPath,omitempty"`
	Instructions     string                       `json:"instructions,omitempty"`
	Archived         bool                         `json:"archived,omitempty"`
	Title            string                       `json:"title,omitempty"`
	Content          string                       `json:"content,omitempty"`
	Disabled         bool                         `json:"disabled,omitempty"`
	Revision         uint64                       `json:"revision,omitempty"`
	ExpectedRevision uint64                       `json:"expectedRevision,omitempty"`
}

func (h *Handler) listChatProjects(w http.ResponseWriter, r *http.Request) {
	h.queryChatProject(w, r, "project.list")
}
func (h *Handler) listChatProjectMemories(w http.ResponseWriter, r *http.Request) {
	query, values, err := memoryquery.Decode(r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "projectId", Required: true})
	if err != nil {
		chatFailure(w, r, workspaceagent.ErrInvalid)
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
	value, _ := json.Marshal(query)
	raw, err := service.ProjectOperation(r.Context(), principal, api.Request{Operation: "project.memory.page", WorkspaceID: values.String("workspaceId"), ProjectID: values.String("projectId"), Value: value})
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	var page projectmemory.Page
	if json.Unmarshal(raw, &page) != nil || page.Items == nil {
		chatFailure(w, r, workspaceagent.ErrAgentServerUnavailable)
		return
	}
	response.OK(w, r, page)
}
func (h *Handler) queryChatProject(w http.ResponseWriter, r *http.Request, operation string) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "projectId", Required: operation == "project.memory.list"})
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
	raw, err := service.ProjectOperation(r.Context(), principal, api.Request{Operation: operation, WorkspaceID: values.String("workspaceId"), ProjectID: values.String("projectId"), Status: "all"})
	if err != nil {
		chatFailure(w, r, err)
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
func (h *Handler) createChatProject(w http.ResponseWriter, r *http.Request) {
	h.mutateChatProject(w, r, "project.create")
}
func (h *Handler) updateChatProject(w http.ResponseWriter, r *http.Request) {
	h.mutateChatProject(w, r, "project.update")
}
func (h *Handler) upsertChatProjectMemory(w http.ResponseWriter, r *http.Request) {
	h.mutateChatProject(w, r, "project.memory.upsert")
}
func (h *Handler) deleteChatProjectMemory(w http.ResponseWriter, r *http.Request) {
	h.mutateChatProject(w, r, "project.memory.delete")
}

func (h *Handler) historyChatProjectMemory(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "projectId", Required: true}, decode.Field{Name: "memoryId", Required: true}, decode.Field{Name: "cursor"}, decode.Field{Name: "size"})
	if !ok {
		return
	}
	size := 20
	if raw := values.String("size"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 32 {
			invalid(w, r)
			return
		}
		size = parsed
	}
	workspaceID, projectID := values.String("workspaceId"), values.String("projectId")
	principal, ok := workspace(w, r, workspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	if _, ok := h.authorizeChatProject(w, r, principal, workspaceID, projectID, false); !ok {
		return
	}
	page, err := h.services.ProjectMemoryHistory.HistoryProjectMemory(r.Context(), projectmemory.Scope{UserID: principal.SubjectID, WorkspaceID: workspaceID, ProjectID: projectID}, values.String("memoryId"), values.String("cursor"), size)
	if err != nil {
		projectMemoryFailure(w, r, err)
		return
	}
	response.OK(w, r, page)
}

func (h *Handler) restoreChatProjectMemory(w http.ResponseWriter, r *http.Request) {
	input, principal, key, ok := h.prepareRestoreInput(w, r)
	if !ok {
		return
	}
	if _, ok := h.authorizeChatProject(w, r, principal, input.WorkspaceID, input.ProjectID, true); !ok {
		return
	}
	restored, err := h.services.ProjectMemoryHistory.RestoreProjectMemory(r.Context(), projectmemory.Scope{UserID: principal.SubjectID, WorkspaceID: input.WorkspaceID, ProjectID: input.ProjectID}, input.ID, input.Revision, input.ExpectedRevision, key)
	if err != nil {
		projectMemoryFailure(w, r, err)
		return
	}
	response.OK(w, r, restored)
}

func (h *Handler) prepareRestoreInput(w http.ResponseWriter, r *http.Request) (chatProjectCommand, iam.Principal, string, bool) {
	var input chatProjectCommand
	if !body(w, r, &input) {
		return input, iam.Principal{}, "", false
	}
	principal, ok := workspace(w, r, input.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return input, iam.Principal{}, "", false
	}
	key, valid := idempotencyKey(w, r)
	if !valid {
		return input, iam.Principal{}, "", false
	}
	if input.ProjectID == "" || input.ID == "" || input.Revision == 0 || input.ExpectedRevision == 0 {
		invalid(w, r)
		return input, iam.Principal{}, "", false
	}
	return input, principal, key, true
}

func (h *Handler) authorizeChatProject(w http.ResponseWriter, r *http.Request, principal iam.Principal, workspaceID, projectID string, rejectArchived bool) (api.Project, bool) {
	service, ok := h.services.Chat.(chatProjectService)
	if !ok || h.services.ProjectMemoryHistory == nil {
		unavailable(w, r, "chat.projects_unavailable", "项目服务不可用。")
		return api.Project{}, false
	}
	raw, err := service.ProjectOperation(r.Context(), principal, api.Request{Operation: "project.get", WorkspaceID: workspaceID, ProjectID: projectID})
	if err != nil {
		chatFailure(w, r, err)
		return api.Project{}, false
	}
	var project api.Project
	if json.Unmarshal(raw, &project) != nil || project.ID != projectID || project.WorkspaceID != workspaceID || project.UserID != principal.SubjectID {
		chatFailure(w, r, workspaceagent.ErrForbidden)
		return api.Project{}, false
	}
	if rejectArchived && project.Archived {
		chatFailure(w, r, workspaceagent.ErrConflict)
		return api.Project{}, false
	}
	return project, true
}

func projectMemoryFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, projectmemory.ErrInvalid):
		chatFailure(w, r, workspaceagent.ErrInvalid)
	case errors.Is(err, projectmemory.ErrForbidden):
		chatFailure(w, r, workspaceagent.ErrForbidden)
	case errors.Is(err, projectmemory.ErrNotFound):
		chatFailure(w, r, workspaceagent.ErrNotFound)
	case errors.Is(err, projectmemory.ErrConflict):
		chatFailure(w, r, workspaceagent.ErrConflict)
	default:
		chatFailure(w, r, workspaceagent.ErrAgentServerUnavailable)
	}
}
func (h *Handler) mutateChatProject(w http.ResponseWriter, r *http.Request, operation string) {
	var input chatProjectCommand
	if !body(w, r, &input) {
		return
	}
	principal, ok := workspace(w, r, input.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	service, ok := h.services.Chat.(chatProjectService)
	if !ok {
		unavailable(w, r, "chat.projects_unavailable", "项目服务不可用。")
		return
	}
	request := api.Request{Operation: operation, WorkspaceID: input.WorkspaceID, ProjectID: input.ProjectID, ExpectedRevision: input.ExpectedRevision}
	{
		key, valid := idempotencyKey(w, r)
		if !valid {
			return
		}
		request.IdempotencyKey = key
	}
	if operation != "project.create" && input.ProjectID == "" {
		invalid(w, r)
		return
	}
	switch operation {
	case "project.create":
		if input.ProjectID != "" || input.ID != "" || input.Archived || input.ExpectedRevision != 0 || input.RootPath != "" || !validChatProjectKind(input.Kind) {
			invalid(w, r)
			return
		}
		if input.Kind == "" {
			input.Kind = "project"
		}
		var localDirs []api.LocalDirectoryBinding
		if input.LocalDirectories != nil {
			localDirs = *input.LocalDirectories
		}
		request.ProjectID = workspaceagent.ProjectResourceID(principal.SubjectID, input.WorkspaceID, "", request.IdempotencyKey)
		request.Value, _ = json.Marshal(api.Project{ID: request.ProjectID, UserID: principal.SubjectID, WorkspaceID: input.WorkspaceID, Name: input.Name, Kind: input.Kind, Repositories: input.Repositories, LocalDirectories: localDirs, RootPath: input.RootPath, Instructions: input.Instructions})
	case "project.update":
		if input.ExpectedRevision == 0 || input.RootPath != "" || input.Kind != "" {
			invalid(w, r)
			return
		}
		type projectUpdatePayload struct {
			ID               string                       `json:"id"`
			UserID           string                       `json:"userId"`
			WorkspaceID      string                       `json:"workspaceId"`
			Name             string                       `json:"name"`
			Instructions     string                       `json:"instructions"`
			Archived         bool                         `json:"archived"`
			LocalDirectories *[]api.LocalDirectoryBinding `json:"localDirectories,omitempty"`
		}
		payload := projectUpdatePayload{
			ID:               input.ProjectID,
			UserID:           principal.SubjectID,
			WorkspaceID:      input.WorkspaceID,
			Name:             input.Name,
			Instructions:     input.Instructions,
			Archived:         input.Archived,
			LocalDirectories: input.LocalDirectories,
		}
		request.Value, _ = json.Marshal(payload)
	case "project.memory.upsert":
		if input.ID == "" {
			if input.ExpectedRevision != 0 {
				invalid(w, r)
				return
			}
			input.ID = workspaceagent.ProjectResourceID(principal.SubjectID, input.WorkspaceID, input.ProjectID, request.IdempotencyKey)
		}
		request.Value, _ = json.Marshal(api.ProjectMemory{ID: input.ID, ProjectID: input.ProjectID, Title: input.Title, Content: input.Content, Disabled: input.Disabled})
	case "project.memory.delete":
		if input.ID == "" || input.ExpectedRevision == 0 {
			invalid(w, r)
			return
		}
		request.Value, _ = json.Marshal(api.ProjectMemory{ID: input.ID, ProjectID: input.ProjectID})
	}
	result, err := service.ProjectOperation(r.Context(), principal, request)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}
