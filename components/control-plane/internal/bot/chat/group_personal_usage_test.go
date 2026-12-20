package workspaceagent_test

import (
	"context"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestGroupPersonalUsage(t *testing.T) {
	gateway, models, _, _ := credentialBoundaryModels(t)
	repo := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repo)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "private", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, models)
	(*app.InstructionsPtrForTest()) = sharedInstructionFixture{}
	_ = app.SetConversationWorkspace(&fakeConversationWorkspace{})
	_ = app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	runs := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	statistics := &statisticsCapture{}
	runs.Facts = statistics
	calls := 0
	native := &nativeSessionFixture{run: func(_ context.Context, p iam.Principal, r agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
		calls++
		if r.Model.APIKey != "key-"+p.SubjectID || strings.Contains(r.Context, "private identity") {
			t.Error("credential or group context mismatch")
		}
		for i := 1; i <= 2; i++ {
			cost := 0.01
			if err := emit(agentbotv1.Event{Sequence: uint64(i), Kind: "usage", InputTokens: 3, OutputTokens: 1, UsageScope: "model_call", ReportedCostUSD: &cost}); err != nil {
				return err
			}
		}
		return emit(agentbotv1.Event{Sequence: 3, Kind: "completed", Text: "done"})
	}}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{RequireAgentSessions: true, AgentSessions: native, Repository: repo, Runtime: &workerRuntime{}, Principals: nativePrincipalFunc(func(_ context.Context, id string) (iam.Principal, error) {
		return iam.Principal{SubjectID: id, WorkspaceIDs: []string{"workspace-a"}}, nil
	}), PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: workspaceagent.SharedContextSnapshotID, SHA256: workspaceagent.SharedContextDigest()}}, Models: models.Personal(), ObservabilityRuns: runs, WorkerID: "group-usage", LeaseTTL: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"user-a", "user-b"} {
		p := iam.Principal{SubjectID: user, WorkspaceIDs: []string{"workspace-a"}}
		ctx := iam.WithPrincipal(t.Context(), p)
		if _, err := gateway.SetCurrent(ctx, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "key-" + user}); err != nil {
			t.Fatal(err)
		}
		prepared, err := app.PrepareConversation(ctx, p, workspaceagent.PrepareConversationRequest{WorkspaceID: "workspace-a", IdempotencyKey: "prepare-" + user, RuntimeID: "codex"})
		if err != nil {
			t.Fatal(err)
		}
		_, group := sharedFixture(t)
		group.OwnerID, group.ConversationID = user, prepared.Conversation.ID
		group.Binding.OwnerID, group.Binding.ConsumerID = user, group.ConversationID
		ctx, err = workspaceagent.WithSharedGroupContext(ctx, group)
		if err != nil {
			t.Fatal(err)
		}
		q := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: group.ConversationID, ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex", ModelRef: &workspaceagent.ModelRef{GatewayID: "models", Model: "coding"}, Text: "hello", IdempotencyKey: "im-" + user}
		accepted, err := app.SubmitTurn(ctx, p, q)
		if err != nil {
			t.Fatal(err)
		}
		if accepted.Turn.Model.CredentialUserID != user {
			t.Fatal("wrong credential owner")
		}
		replay, err := app.SubmitTurn(ctx, p, q)
		if err != nil || replay.Turn.ID != accepted.Turn.ID {
			t.Fatalf("replay: %v", err)
		}
		if ok, err := worker.ProcessOne(ctx); err != nil || !ok {
			t.Fatalf("worker: %v %v", ok, err)
		}
		values, err := runs.List(ctx, "workspace-a")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, run := range values {
			if run.TaskID == accepted.Turn.ID {
				found = true
				if run.OwnerUserID != user {
					t.Fatalf("usage mismatch: %+v", run)
				}
			}
		}
		var input, cost int64
		usageCalls := 0
		identities := map[string]bool{}
		for _, fact := range statistics.facts {
			if fact.ExecutionID != accepted.Turn.ID || fact.Kind != "usage" {
				continue
			}
			if fact.WorkspaceID != "workspace-a" || !fact.CostKnown || identities[fact.ID] {
				t.Fatalf("invalid personal usage fact: %+v", fact)
			}
			identities[fact.ID] = true
			input += fact.InputTokens
			cost += fact.CostMicros
			usageCalls++
		}
		if usageCalls != 2 || input != 6 || cost != 20_000 {
			t.Fatalf("usage facts: calls=%d input=%d costMicros=%d", usageCalls, input, cost)
		}
		if !found {
			detail, _ := service.GetConversation(ctx, user, "workspace-a", group.ConversationID)
			t.Fatalf("missing run: %+v", detail.Turns)
		}
	}
	if calls != 2 {
		t.Fatalf("runtime calls=%d", calls)
	}
}
