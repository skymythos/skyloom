package workspaceagent_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func TestAssistantTurnWithProjectDiscoveryReachesRuntime(t *testing.T) {
	repo := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repo)
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{ConversationType: workspaceagent.ConversationTypeAssistantChat, WorkspaceID: "workspace-a", UserID: principal.SubjectID, Text: "hello", IdempotencyKey: "assistant-projects", Model: testModelLock, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &workerRuntime{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repo, Runtime: runtime, Principals: workerPrincipalResolver{principal: principal}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{}, ProjectTools: workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: service}), WorkerID: "assistant-test", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("ProcessOne=%v,%v", processed, err)
	}
	detail, err := repo.GetConversation(t.Context(), principal.SubjectID, "workspace-a", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 1 || detail.Turns[0].Status != workspaceagent.TurnSucceeded || runtime.request.TurnID != accepted.Turn.ID {
		t.Fatalf("assistant failed before runtime: %+v", detail.Turns)
	}
	found := false
	for _, tool := range runtime.request.AdditionalTools {
		name := tool.Definition().Name
		found = found || name == "project_lookup"
		if strings.HasPrefix(name, "project_thread_") {
			t.Fatalf("assistant received project thread tool %s", name)
		}
	}
	if !found {
		t.Fatal("assistant lost project discovery")
	}
}

func TestAssistantThreadScopeStillRejectsForeignWorkspace(t *testing.T) {
	f := newThreadToolFixture(t)
	f.repo.Mu.Lock()
	binding := f.repo.Conversations[f.turn.ConversationID]
	binding.Type = workspaceagent.ConversationTypeAssistantChat
	binding.WorkspaceID = "foreign"
	f.repo.Conversations[binding.ID] = binding
	f.repo.Mu.Unlock()
	if _, _, err := f.app.ResolveProjectTools(t.Context(), f.principal, f.turn); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("foreign binding must remain forbidden: %v", err)
	}
}
