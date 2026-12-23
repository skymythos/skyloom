package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// 实际 PostgreSQL root/source 与 Runner SQLite/gRPC 共同校验撤权后的终态回收。
func TestRunnerDispatchStopAfterRootTerminalAndIdentityRevocation(t *testing.T) {
	w := newThreadWorkRunnerFixtureWithSetup(t, func(f *projectThreadRunnerFixture) { seedReclamationIdentity(t, f) })
	authority := api.ProjectDispatchAuthority{OrganizationID: w.root.OrganizationID, UserID: w.root.OwnerUserID, WorkspaceID: w.root.WorkspaceID, ProjectID: w.seed.Project.ID, ParentConversationID: w.seed.Main.ID, Epoch: 1}
	q, err := projectdispatch.Normalize(api.ProjectDispatchRequest{WorkspaceID: authority.WorkspaceID, ProjectID: authority.ProjectID, ParentConversationID: authority.ParentConversationID, WorkItemID: "stop-work", OperationRevision: 1, Objective: "verify", AcceptanceCriteria: []string{"verified"}})
	if err != nil {
		t.Fatal(err)
	}
	id := projectdispatch.ID(authority, q)
	record := api.ProjectDispatchRecord{Authority: authority, Input: q, InputSHA256: projectdispatch.InputDigest(q), EnvironmentGeneration: w.seed.Main.EnvironmentGeneration, SourceTurn: w.source.Turn.ID, SubmitKey: "dispatch-submit-" + id, Operation: api.ProjectDispatchOperation{ProjectDispatchRequest: q, ID: id, OrganizationID: authority.OrganizationID, UserID: authority.UserID, RequestSHA256: strings.Repeat("a", 64), ThreadID: projectdispatch.ThreadID(authority, q.WorkItemID), Phase: "pending_capacity"}}
	ctx := iam.WithPrincipal(t.Context(), w.runner.owner)
	runnerDispatchTestCall(t, ctx, w, api.DispatchActivate, api.ProjectDispatchCommand{Authority: authority})
	runnerDispatchTestCall(t, ctx, w, api.DispatchCreate, api.ProjectDispatchCommand{Authority: authority, Record: &record})
	w.auto.dispatchReclamation, err = conversationworkspace.NewExecutionReclaimer(w.auto.authorizeDispatchStopReclamation, func(_ context.Context, ref conversationworkspace.RegisteredTurn) (conversationworkspace.RuntimeAccess, error) {
		if ref.OwnerUserID != authority.UserID || ref.TargetID != "thread-fixture-env" || ref.Generation != 7 {
			return conversationworkspace.RuntimeAccess{}, conversationworkspace.ErrForbidden
		}
		return conversationworkspace.RuntimeAccess{RuntimeEndpoint: conversationworkspace.RuntimeEndpoint{BaseURL: "http://" + w.runner.address.Load().(string), Generation: 7}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	root, _, err := w.auto.repo.RequestStop(t.Context(), w.root.ID, collaborationrun.StopCancel, "stop")
	if err != nil {
		t.Fatal(err)
	}
	coordinator, err := w.auto.repo.Coordinator(t.Context(), root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.auto.repo.CompleteCoordinator(t.Context(), coordinator.ID); err != nil {
		t.Fatal(err)
	}
	root, err = w.auto.repo.GetRoot(t.Context(), root.ID)
	if err != nil || root.State != collaborationrun.RootCancelled {
		t.Fatalf("terminal root: %+v %v", root, err)
	}
	w.revokeIdentity("membership")
	scope := workspaceagent.ProjectThreadDispatchStopScope{RootID: root.ID, UserID: root.OwnerUserID, OrganizationID: root.OrganizationID, WorkspaceID: root.WorkspaceID, ProjectID: root.Project.ID, ParentConversationID: root.ConversationID}
	sources, err := w.auto.ListRunnerProjectDispatchSources(t.Context(), scope, authority)
	if err != nil || len(sources) != 1 || sources[0] != w.source.Turn.ID {
		t.Fatalf("sources: %v %v", sources, err)
	}
	if err = w.auto.StopRunnerProjectDispatchSource(t.Context(), scope, authority, "foreign-source"); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign source: %v", err)
	}
	if err = w.auto.StopRunnerProjectDispatchSource(t.Context(), scope, authority, sources[0]); err != nil {
		t.Fatal(err)
	}
	assertRunnerDispatchStopped(t, w, authority, q)
}

func assertRunnerDispatchStopped(t *testing.T, w *threadWorkRunnerFixture, authority api.ProjectDispatchAuthority, q api.ProjectDispatchRequest) {
	t.Helper()
	connection, err := grpc.NewClient(w.runner.address.Load().(string), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	query, _ := json.Marshal(api.ProjectDispatchCommand{Authority: authority, WorkItemID: q.WorkItemID, OperationRevision: q.OperationRevision})
	call := metadata.AppendToOutgoingContext(t.Context(), "x-fusion-user-id", authority.UserID, "x-fusion-runtime-generation", "7")
	response, err := api.Call(call, connection, api.Request{Operation: api.DispatchGet, WorkspaceID: authority.WorkspaceID, ProjectID: authority.ProjectID, ConversationID: authority.ParentConversationID, Value: query})
	var stored api.ProjectDispatchRecord
	if err != nil || response.Error != "" || json.Unmarshal(response.Data, &stored) != nil || !stored.Operation.CancelRequested || stored.Operation.Phase != "cancel_requested" {
		t.Fatalf("source stop: %+v %v", response, err)
	}
}

func runnerDispatchTestCall(t *testing.T, ctx context.Context, w *threadWorkRunnerFixture, operation string, command api.ProjectDispatchCommand) {
	t.Helper()
	value, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.runner.local.CallProject(ctx, command.Authority.UserID, api.Request{Operation: operation, WorkspaceID: command.Authority.WorkspaceID, ProjectID: command.Authority.ProjectID, ConversationID: command.Authority.ParentConversationID, Value: value})
	if err != nil {
		t.Fatalf("%s: %v", operation, err)
	}
}
