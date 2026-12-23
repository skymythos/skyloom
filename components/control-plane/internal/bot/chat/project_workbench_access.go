package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workbench"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (a *Application) validWorkbenchPrincipal(p iam.Principal, q ProjectWorkbenchRequest) bool {
	if a == nil || a.turns == nil || a.dispatchPrincipals == nil || p.SubjectID == "" || p.IsService() || !p.CanAccessWorkspace(q.WorkspaceID) {
		return false
	}
	return validDispatchIDs(ProjectThreadDispatchRequest{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: "workbench"})
}
func (a *Application) activeWorkbenchPrincipal(ctx context.Context, p iam.Principal, q ProjectWorkbenchRequest) (iam.Principal, error) {
	current, err := a.dispatchPrincipals.ResolveActivePrincipal(ctx, p.SubjectID)
	if err != nil || current.SubjectID != p.SubjectID || current.IsService() || !current.CanAccessWorkspace(q.WorkspaceID) || dispatchOrganization(current, q.WorkspaceID) != dispatchOrganization(p, q.WorkspaceID) {
		return current, ErrForbidden
	}
	return current, nil
}
func (a *Application) validateWorkbenchMain(ctx context.Context, p iam.Principal, q ProjectWorkbenchRequest) error {
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: "project.get", WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID})
	if err != nil {
		return err
	}
	var project api.Project
	if json.Unmarshal(raw, &project) != nil {
		return ErrAgentServerUnavailable
	}
	if project.MainConversationID != q.ParentConversationID || project.ID != q.ProjectID || project.WorkspaceID != q.WorkspaceID || project.UserID != p.SubjectID {
		return ErrForbidden
	}
	return nil
}

func (q ProjectWorkbenchRequest) matchesParent(c Conversation, user string) bool {
	return c.ID == q.ParentConversationID && c.UserID == user && c.WorkspaceID == q.WorkspaceID &&
		c.ProjectID == q.ProjectID && c.ThreadID == "" && c.ParentConversationID == ""
}

func (r workbenchRecord) matches(t workbenchTarget) bool {
	return r.Target.ID == t.ID && r.Target.UserID == t.UserID && r.Target.OrganizationID == t.OrganizationID &&
		r.Target.Scope == t.Scope && workbench.ValidSnapshot(r.Snapshot, t.Scope)
}

// validWorkbenchSnapshot 只接受同一运行环境的合法投影，不能跨代次降级。
func validWorkbenchSnapshot(ctx context.Context, repo projectWorkbenchRepository, target workbenchTarget) (api.ProjectWorkbenchSnapshot, bool, error) {
	record, _, err := repo.ReadWorkbench(ctx, target, 0, 1)
	return record.Snapshot, record.matches(target), err
}
func workbenchFallback(ctx context.Context, repo projectWorkbenchRepository, target workbenchTarget, value api.ProjectWorkbenchSnapshot, cause error) (api.ProjectWorkbenchSnapshot, error) {
	if errors.Is(cause, ErrConflict) {
		winner, valid, err := validWorkbenchSnapshot(ctx, repo, target)
		if err != nil {
			return value, err
		}
		if valid {
			return winner, nil
		}
	}
	if errors.Is(cause, ErrForbidden) || errors.Is(cause, ErrNotFound) {
		return value, cause
	}
	old, valid, err := validWorkbenchSnapshot(ctx, repo, target)
	if err != nil || !valid {
		return value, cause
	}
	old.Stale, old.StaleReason = true, "source_unavailable"
	return old, nil
}
