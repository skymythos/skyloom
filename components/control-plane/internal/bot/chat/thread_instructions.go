package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (a *Application) instructionProject(ctx context.Context, principal iam.Principal, workspace, project, conversation string) (api.Project, error) {
	if conversation == "" {
		return a.threadToolProject(ctx, principal, workspace, project)
	}
	binding, err := a.turns.GetConversationBinding(ctx, principal.SubjectID, conversation)
	if errors.Is(err, ErrNotFound) {
		return a.threadToolProject(ctx, principal, workspace, project)
	}
	if err != nil {
		return api.Project{}, err
	}
	if binding.UserID != principal.SubjectID || binding.WorkspaceID != workspace || binding.ProjectID != project {
		return api.Project{}, ErrForbidden
	}
	if binding.ThreadID == "" {
		return a.threadToolProject(ctx, principal, workspace, project)
	}
	if binding.ThreadID != binding.ID {
		return api.Project{}, ErrForbidden
	}
	thread, err := a.loadProjectThread(ctx, principal, workspace, project, binding.ThreadID)
	return thread.Context.Project, err
}

func (a *Application) loadProjectThread(ctx context.Context, principal iam.Principal, workspace, project, id string) (api.Thread, error) {
	var thread api.Thread
	raw, err := a.ProjectOperation(ctx, principal, api.Request{Operation: "project.thread.get", WorkspaceID: workspace, ProjectID: project, ConversationID: id})
	if err != nil {
		return thread, err
	}
	if json.Unmarshal(raw, &thread) != nil {
		return thread, ErrAgentServerUnavailable
	}
	if thread.ID != id || thread.WorkspaceID != workspace || thread.ProjectID != project || thread.Context.Project.ID != project || thread.Context.Project.WorkspaceID != workspace || thread.Context.Project.UserID != principal.SubjectID {
		return thread, ErrForbidden
	}
	return thread, nil
}

type threadSourceKey struct{}

func withThreadSource(ctx context.Context, turn string) context.Context {
	return context.WithValue(ctx, threadSourceKey{}, turn)
}

func threadSourceTurnID(ctx context.Context) string {
	value, _ := ctx.Value(threadSourceKey{}).(string)
	return value
}
