package taskruntime

import (
	"context"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type chatProjectRepositories interface {
	StartProjectRepositoryClone(context.Context, iam.Principal, workspaceagent.RepositoryCloneStartRequest) (workspaceagent.RepositoryCloneJob, error)
	ListProjectRepositoryClones(context.Context, iam.Principal, string, string) ([]workspaceagent.RepositoryCloneJob, error)
	ListProjectRepositories(context.Context, iam.Principal, string, string) (conversationworkspace.RepositoryList, error)
}

func (h *Handler) startProjectRepositoryClone(w http.ResponseWriter, r *http.Request) {
	var request workspaceagent.RepositoryCloneStartRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	service, ok := h.services.Chat.(chatProjectRepositories)
	if !ok {
		conversationRepositoryCloneFailure(w, r, workspaceagent.ErrCapabilityUnavailable)
		return
	}
	value, err := service.StartProjectRepositoryClone(r.Context(), principal, request)
	if err != nil {
		conversationRepositoryCloneFailure(w, r, err)
		return
	}
	response.Accepted(w, r, value)
}

func (h *Handler) projectRepositoryQuery(w http.ResponseWriter, r *http.Request) (iam.Principal, string, string, bool) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "projectId", Required: true})
	if !ok {
		return iam.Principal{}, "", "", false
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return iam.Principal{}, "", "", false
	}
	return principal, values.String("workspaceId"), values.String("projectId"), true
}

func (h *Handler) listProjectRepositoryClones(w http.ResponseWriter, r *http.Request) {
	principal, workspaceID, projectID, ok := h.projectRepositoryQuery(w, r)
	if !ok {
		return
	}
	service, ok := h.services.Chat.(chatProjectRepositories)
	if !ok {
		conversationRepositoryCloneFailure(w, r, workspaceagent.ErrCapabilityUnavailable)
		return
	}
	jobs, err := service.ListProjectRepositoryClones(r.Context(), principal, workspaceID, projectID)
	if err != nil {
		conversationRepositoryCloneFailure(w, r, err)
		return
	}
	if jobs == nil {
		jobs = []workspaceagent.RepositoryCloneJob{}
	}
	response.OK(w, r, struct {
		Jobs []workspaceagent.RepositoryCloneJob `json:"jobs"`
	}{jobs})
}

func (h *Handler) listProjectRepositories(w http.ResponseWriter, r *http.Request) {
	principal, workspaceID, projectID, ok := h.projectRepositoryQuery(w, r)
	if !ok {
		return
	}
	service, ok := h.services.Chat.(chatProjectRepositories)
	if !ok {
		conversationRepositoryCloneFailure(w, r, workspaceagent.ErrCapabilityUnavailable)
		return
	}
	value, err := service.ListProjectRepositories(r.Context(), principal, workspaceID, projectID)
	if err != nil {
		conversationRepositoryCloneFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
