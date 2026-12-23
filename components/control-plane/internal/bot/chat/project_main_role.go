package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// resolveBoundProjectRole 允许客户端用 main 标记访问历史空 role 的权威项目主会话，其余角色漂移仍拒绝。
func (a *Application) resolveBoundProjectRole(ctx context.Context, p iam.Principal, requested string, c Conversation) (string, error) {
	if requested == "" || requested == c.ProjectRole {
		return c.ProjectRole, nil
	}
	if requested == "main" && c.ProjectRole == "" {
		if err := a.verifyLegacyProjectMainConversation(ctx, p, c); err != nil {
			return "", err
		}
		return c.ProjectRole, nil
	}
	return "", ErrConflict
}

func (a *Application) matchesPreparedProjectRole(ctx context.Context, p iam.Principal, requested string, existing Conversation) error {
	if requested == existing.ProjectRole {
		return nil
	}
	if requested == "main" && existing.ProjectRole == "" {
		return a.verifyLegacyProjectMainConversation(ctx, p, existing)
	}
	return ErrConflict
}

func (a *Application) verifyLegacyProjectMainConversation(ctx context.Context, p iam.Principal, c Conversation) error {
	if !canBeLegacyProjectMain(c, p.SubjectID) {
		return ErrConflict
	}
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: "project.get", WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID})
	if err != nil {
		return mapLegacyMainLookupError(err)
	}
	var project api.Project
	if json.Unmarshal(raw, &project) != nil {
		return ErrAgentServerUnavailable
	}
	if !matchesLegacyMainProject(project, c, p.SubjectID) {
		return ErrConflict
	}
	return nil
}

func canBeLegacyProjectMain(c Conversation, user string) bool {
	if c.ProjectID == "" || c.ThreadID != "" || c.ProjectRole != "" {
		return false
	}
	return c.UserID == user && c.Type == ConversationTypeAgentSession
}

func matchesLegacyMainProject(project api.Project, c Conversation, user string) bool {
	return project.ID == c.ProjectID && project.UserID == user && project.WorkspaceID == c.WorkspaceID && project.MainConversationID == c.ID
}

func mapLegacyMainLookupError(err error) error {
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) || errors.Is(err, ErrCapabilityUnavailable) || errors.Is(err, ErrInvalid) {
		return ErrConflict
	}
	return err
}
