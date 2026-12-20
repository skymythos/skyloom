package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	material "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/material/v1"
)

type materialWorkspaceFake struct {
	fakeConversationWorkspace
	calls int
}

func (w *materialWorkspaceFake) ImportMaterial(context.Context, identity.Principal, material.ImportRequest) (material.ImportResult, error) {
	w.calls++
	return material.ImportResult{State: "created"}, nil
}
func TestImportConversationMaterialReauthorizesOwner(t *testing.T) {
	service, _ := workspaceagent.New(chattest.NewMemoryRepository())
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "test", Model: testModelLock.ModelID}})
	port := &materialWorkspaceFake{}
	_ = app.SetConversationWorkspace(port)
	_ = app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	owner := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	accepted, err := app.SubmitTurn(t.Context(), owner, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "first", IdempotencyKey: "material-first"})
	if err != nil {
		t.Fatal(err)
	}
	q := material.ImportRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID}
	if _, err = app.ImportConversationMaterial(t.Context(), identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}, q); !errors.Is(err, workspaceagent.ErrNotFound) || port.calls != 0 {
		t.Fatal(err)
	}
	if _, err = app.ImportConversationMaterial(t.Context(), owner, q); err != nil || port.calls != 1 {
		t.Fatal(err)
	}
	_ = app.SetConversationWorkspace(&fakeConversationWorkspace{})
	if _, err = app.ImportConversationMaterial(t.Context(), owner, q); !errors.Is(err, workspace.ErrUnavailable) {
		t.Fatal(err)
	}
}
