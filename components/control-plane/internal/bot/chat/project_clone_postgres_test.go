package workspaceagent_test

import (
	"context"
	"encoding/json"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectCloneAuthority struct {
	*chattest.MemoryRepository
	archived bool
}

func (r *projectCloneAuthority) CallProject(_ context.Context, user string, request api.Request) (json.RawMessage, error) {
	return json.Marshal(api.Project{ID: request.ProjectID, UserID: user, WorkspaceID: request.WorkspaceID, Archived: r.archived})
}

type projectCloneWorkspaceFake struct {
	workspaceagent.ConversationWorkspaceService
	machine string
}

func (w *projectCloneWorkspaceFake) CloneRepository(ctx context.Context, _ iam.Principal, _ conversationworkspace.RepositoryCloneRequest, _ conversationworkspace.RepositoryCloneCredential) (conversationworkspace.RepositoryCloneResult, error) {
	w.machine, _ = executionenvironment.Selected(ctx)
	return conversationworkspace.RepositoryCloneResult{Path: "repositories/repo"}, nil
}

type projectClonePrincipalFake struct{ principal iam.Principal }

func (r projectClonePrincipalFake) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return r.principal, nil
}
