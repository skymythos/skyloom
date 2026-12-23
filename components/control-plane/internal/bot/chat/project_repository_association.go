package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type ProjectRepositoryAssociationRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	ProjectID        string `json:"projectId"`
	RepositoryPath   string `json:"repositoryPath"`
	Associated       bool   `json:"associated"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	IdempotencyKey   string `json:"-"`
}

// SetProjectRepositoryAssociation 只修改真实 checkout 的关联元数据，不移动目录或修改旧 Thread。
func (a *Application) SetProjectRepositoryAssociation(ctx context.Context, principal iam.Principal, request ProjectRepositoryAssociationRequest) (api.Project, error) {
	if !validRepositoryAssociationRequest(request) {
		return api.Project{}, ErrInvalid
	}
	if _, err := a.repositoryProject(ctx, principal, request.WorkspaceID, request.ProjectID, true); err != nil {
		return api.Project{}, err
	}
	if a.workspace == nil {
		return api.Project{}, ErrCapabilityUnavailable
	}
	actual, err := a.actualProjectRepositories(ctx, principal, request.WorkspaceID, request.ProjectID)
	if err != nil {
		return api.Project{}, err
	}
	if err = requireActualRepository(actual, request.RepositoryPath); err != nil {
		return api.Project{}, err
	}
	value := api.ProjectRepositoryAssociation{RepositoryPath: request.RepositoryPath, Associated: request.Associated, ExpectedRevision: request.ExpectedRevision}
	payload, _ := json.Marshal(value)
	raw, err := a.ProjectOperation(ctx, principal, api.Request{Operation: "project.repository.associate", WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, IdempotencyKey: request.IdempotencyKey, Value: payload})
	if err != nil {
		return api.Project{}, err
	}
	var project api.Project
	if json.Unmarshal(raw, &project) != nil || project.ID != request.ProjectID || project.WorkspaceID != request.WorkspaceID {
		return project, ErrAgentServerUnavailable
	}
	return project, nil
}

func validRepositoryAssociationRequest(request ProjectRepositoryAssociationRequest) bool {
	if !validProjectRepositoryPath(request.RepositoryPath) || strings.HasPrefix(request.RepositoryPath, "repositories/") || strings.ContainsAny(request.RepositoryPath, "\r\n") || len(request.RepositoryPath) > 1024 {
		return false
	}
	return request.ExpectedRevision > 0 && request.IdempotencyKey != "" && len(request.IdempotencyKey) <= 200
}

func requireActualRepository(actual conversationworkspace.RepositoryList, requested string) error {
	found := false
	for _, repository := range actual.Repositories {
		if repository.Path == requested {
			if found {
				return ErrConflict
			}
			found = true
		}
	}
	if !found {
		if actual.Truncated {
			return ErrAgentServerUnavailable
		}
		return ErrNotFound
	}
	return nil
}
