package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestUserThreadContinuationFreezesOwnedCurrentGeneration(t *testing.T) {
	q := workspaceagent.AcceptRequest{Conversation: workspaceagent.Conversation{ID: "thread", ThreadID: "thread", ProjectID: "project", WorkspaceID: "workspace", UserID: "owner", ParentConversationID: "parent"}, Message: workspaceagent.Message{Role: "user"}}
	thread := api.Thread{ID: "thread", ProjectID: "project", WorkspaceID: "workspace", ParentConversationID: "parent", WorkItemID: "work", OperationRevision: 2, RequirementsRevision: 3, ExecutionGeneration: 4}
	thread.Context.Project.UserID = "owner"
	calls := 0
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: localTransportFunc(func(_ context.Context, owner string, request api.Request) (api.Response, error) {
		calls++
		if owner != "owner" || request.Operation != "project.thread.get" || request.ProjectID != "project" || request.ConversationID != "thread" || request.WorkspaceID != "workspace" {
			t.Fatalf("unexpected scope: %s %#v", owner, request)
		}
		data, _ := json.Marshal(thread)
		return api.Response{Data: data}, nil
	})})
	var request api.Accept
	if err := repo.PrepareUserThreadContinuationForTest(t.Context(), q, &request); err != nil || calls != 0 || request.UserThreadContinuation != nil {
		t.Fatalf("model input gained user identity: %#v %v", request, err)
	}
	ctx := context.WithValue(t.Context(), workspaceagent.UserThreadContinuationKey{}, true)
	if err := repo.PrepareUserThreadContinuationForTest(ctx, q, &request); err != nil || request.UserThreadContinuation == nil {
		t.Fatalf("user continuation: %#v %v", request, err)
	}
	got := request.UserThreadContinuation
	if got.WorkItemID != "work" || got.OperationRevision != 2 || got.RequirementsRevision != 3 || got.ExecutionGeneration != 4 || request.ThreadSourceTurnID != "" || request.ThreadWorkItemID != "" {
		t.Fatalf("lost identity or forged dispatch: %#v", request)
	}
	thread.Context.Project.UserID = "other"
	if err := repo.PrepareUserThreadContinuationForTest(ctx, q, &api.Accept{}); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("cross-owner continuation: %v", err)
	}
	thread.Context.Project.UserID = "owner"
	thread.WorkItemID = ""
	ordinary := api.Accept{}
	if err := repo.PrepareUserThreadContinuationForTest(ctx, q, &ordinary); err != nil || ordinary.UserThreadContinuation != nil {
		t.Fatalf("unmanaged thread changed: %#v %v", ordinary, err)
	}
	for _, invalid := range []api.Accept{{ThreadSourceTurnID: "source"}, {ThreadWorkItemID: "work"}, {ThreadOperationRevision: 2}, {CollaborationBatchID: "batch"}} {
		if err := repo.PrepareUserThreadContinuationForTest(ctx, q, &invalid); !errors.Is(err, workspaceagent.ErrConflict) {
			t.Fatalf("mixed authority: %#v %v", invalid, err)
		}
	}
	q.CreateConversation = true
	if err := repo.PrepareUserThreadContinuationForTest(ctx, q, &api.Accept{}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("new thread bypassed dispatch: %v", err)
	}
	q.CreateConversation = false
	q.Message.Role = "system"
	if err := repo.PrepareUserThreadContinuationForTest(ctx, q, &api.Accept{}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("system message gained user identity: %v", err)
	}
	q.Message.Role = "user"
	(*repo.TransportPtrForTest()) = nil
	if err := repo.PrepareUserThreadContinuationForTest(ctx, q, &api.Accept{}); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("unavailable thread accepted: %v", err)
	}
}

func TestUserThreadContinuationRejectsServiceAndDelegationOrigins(t *testing.T) {
	app := &workspaceagent.Application{}
	for _, tc := range []struct {
		principal identity.Principal
		source    string
	}{
		{principal: identity.Principal{Kind: identity.UserKindService}},
		{source: "parent-agent-turn"},
	} {
		_, err := app.SubmitTurn(t.Context(), tc.principal, workspaceagent.SubmitTurnRequest{UserThreadContinuation: true, ThreadSourceTurnID: tc.source})
		if !errors.Is(err, workspaceagent.ErrForbidden) {
			t.Fatalf("mixed user origin: %v", err)
		}
	}
}
