package taskruntime

import (
	"context"
	"net/http"
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type chatProjectRepositoryAssociator interface {
	SetProjectRepositoryAssociation(context.Context, identity.Principal, workspaceagent.ProjectRepositoryAssociationRequest) (api.Project, error)
}

type projectRepositoryAssociationInput struct {
	WorkspaceID      string `json:"workspaceId"`
	ProjectID        string `json:"projectId"`
	RepositoryPath   string `json:"repositoryPath"`
	Associated       *bool  `json:"associated"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

func validProjectRepositoryAssociationInput(input projectRepositoryAssociationInput) bool {
	return input.ProjectID != "" && strings.TrimSpace(input.RepositoryPath) != "" && input.Associated != nil && input.ExpectedRevision > 0
}

func (h *Handler) setChatProjectRepositoryAssociation(w http.ResponseWriter, r *http.Request) {
	var input projectRepositoryAssociationInput
	if !body(w, r, &input) {
		return
	}
	if !validProjectRepositoryAssociationInput(input) {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, input.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	service, ok := h.services.Chat.(chatProjectRepositoryAssociator)
	if !ok {
		unavailable(w, r, "chat.projects_unavailable", "项目服务不可用。")
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	project, err := service.SetProjectRepositoryAssociation(r.Context(), principal, workspaceagent.ProjectRepositoryAssociationRequest{WorkspaceID: input.WorkspaceID, ProjectID: input.ProjectID, RepositoryPath: input.RepositoryPath, Associated: *input.Associated, ExpectedRevision: input.ExpectedRevision, IdempotencyKey: key})
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, project)
}
