package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func configureMainRuntimeModel(t *testing.T, gateway *llmgateway.Registry, admin context.Context, runtime string, capacity int) {
	t.Helper()
	catalog, err := gateway.GetAdmin(admin, "models")
	if err != nil {
		t.Fatal(err)
	}
	model := catalog.Models["coding"]
	model.DefaultRuntimeID, model.ContextWindowTokens, model.MaxOutputTokens = runtime, capacity, 10000
	catalog.Models["coding"] = model
	if _, err = gateway.Save(admin, llmgateway.SaveRequest{Gateway: catalog, ExpectedRevision: catalog.Revision}); err != nil {
		t.Fatal(err)
	}
}

func mainRuntimeApplication(t *testing.T) (*workspaceagent.Application, *llmgateway.Registry, context.Context, identity.Principal) {
	t.Helper()
	gateway, models, admin, _ := credentialBoundaryModels(t)
	configureMainRuntimeModel(t, gateway, admin, "codex", 100000)
	service, _ := workspaceagent.New(chattest.NewMemoryRepository())
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "main-snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, models)
	_ = app.SetConversationWorkspace(&fakeConversationWorkspace{})
	_ = app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	return app, gateway, admin, principal
}

func TestNewMainConversationUsesPiWithoutChangingCatalogOrExplicitExecution(t *testing.T) {
	app, gateway, admin, principal := mainRuntimeApplication(t)
	ctx := identity.WithPrincipal(t.Context(), principal)
	if _, err := gateway.SetCurrent(ctx, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "personal-only"}); err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", AgentBotID: "assistant", Text: "main", IdempotencyKey: "main-pi"}
	first, err := app.SubmitTurn(ctx, principal, request)
	if err != nil || first.Conversation.RuntimeID != "pi" || first.Turn.Model.CredentialUserID != principal.SubjectID {
		t.Fatalf("main runtime=%q model=%+v err=%v", first.Conversation.RuntimeID, first.Turn.Model, err)
	}
	configureMainRuntimeModel(t, gateway, admin, "", 100000)
	retried, err := app.SubmitTurn(ctx, principal, request)
	if err != nil || retried.Turn.ID != first.Turn.ID || !retried.Turn.Model.Equal(first.Turn.Model) || retried.Conversation.RuntimeID != "pi" {
		t.Fatalf("retry changed frozen execution: %+v err=%v", retried, err)
	}
	request.IdempotencyKey, request.RuntimeID = "explicit-codex", "codex"
	explicit, err := app.SubmitTurn(ctx, principal, request)
	if err != nil || explicit.Conversation.RuntimeID != "codex" {
		t.Fatalf("explicit runtime=%q err=%v", explicit.Conversation.RuntimeID, err)
	}
	catalog, err := gateway.GetAdmin(admin, "models")
	if err != nil || catalog.Models["coding"].DefaultRuntimeID != "" {
		t.Fatalf("main execution changed catalog default: %+v %v", catalog, err)
	}
	request.ConversationID, request.RuntimeID, request.IdempotencyKey = explicit.Conversation.ID, "", "continue-codex"
	continued, err := app.SubmitTurn(ctx, principal, request)
	if err != nil || continued.Conversation.RuntimeID != "codex" {
		t.Fatalf("continuation migrated existing runtime: %q %v", continued.Conversation.RuntimeID, err)
	}
}

func TestNewMainConversationRequiresPersonalCredentialButPlatformAssistantDoesNot(t *testing.T) {
	app, _, _, principal := mainRuntimeApplication(t)
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", AgentBotID: "assistant", Text: "main", IdempotencyKey: "no-personal-key"}
	if _, err := app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("main used platform credential: %v", err)
	}
	request.ConversationType, request.AgentBotID, request.IdempotencyKey = workspaceagent.ConversationTypeAssistantChat, "", "platform-assistant"
	accepted, err := app.SubmitTurn(t.Context(), principal, request)
	if err != nil || accepted.Conversation.RuntimeID != "" || accepted.Turn.Model.CredentialUserID != "" {
		t.Fatalf("platform assistant boundary changed: %+v %v", accepted.Conversation, err)
	}
}

func TestPrepareMainDefaultsToPiButReplaysPreviouslyBoundCLI(t *testing.T) {
	app, _, _, principal := mainRuntimeApplication(t)
	request := workspaceagent.PrepareConversationRequest{WorkspaceID: "workspace-a", IdempotencyKey: "legacy-prepared", RuntimeID: "codex"}
	old, err := app.PrepareConversation(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	request.RuntimeID = ""
	replayed, err := app.PrepareConversation(t.Context(), principal, request)
	if err != nil || replayed.Conversation.ID != old.Conversation.ID || replayed.Conversation.RuntimeID != "codex" {
		t.Fatalf("empty retry changed legacy preparation: %+v %v", replayed.Conversation, err)
	}
	request.RuntimeID = "pi"
	if _, err = app.PrepareConversation(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("explicit retry replaced legacy CLI: %v", err)
	}
	request.IdempotencyKey, request.RuntimeID = "new-main", ""
	prepared, err := app.PrepareConversation(t.Context(), principal, request)
	if err != nil || prepared.Conversation.RuntimeID != "pi" || len(prepared.Messages) != 0 || len(prepared.Turns) != 0 {
		t.Fatalf("new default preparation=%+v %v", prepared, err)
	}
}

func TestMainRuntimePolicyPreservesExplicitEmployeeAndHostedBindings(t *testing.T) {
	cases := []struct {
		name    string
		request workspaceagent.SubmitTurnRequest
		want    string
	}{
		{"main", workspaceagent.SubmitTurnRequest{ConversationType: workspaceagent.ConversationTypeAgentSession}, "pi"},
		{"root", workspaceagent.SubmitTurnRequest{ConversationType: workspaceagent.ConversationTypeAgentSession, AgentBotID: workspaceagent.FusionBotAgentID}, "pi"},
		{"explicit", workspaceagent.SubmitTurnRequest{ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "claude"}, "claude"},
		{"existing", workspaceagent.SubmitTurnRequest{ConversationType: workspaceagent.ConversationTypeAgentSession, ConversationID: "existing"}, ""},
		{"employee", workspaceagent.SubmitTurnRequest{ConversationType: workspaceagent.ConversationTypeAgentSession, EmployeeID: "employee-a"}, ""},
		{"agent", workspaceagent.SubmitTurnRequest{ConversationType: workspaceagent.ConversationTypeAgentSession, AgentBotID: "specialist"}, ""},
		{"hosted", workspaceagent.SubmitTurnRequest{ConversationType: workspaceagent.ConversationTypeAssistantChat}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := workspaceagent.NewConversationRuntime(tc.request, false); got != tc.want {
				t.Fatalf("runtime=%q want=%q", got, tc.want)
			}
		})
	}
}

func TestMainEmployeeRuntimeUsesAuthorizedKind(t *testing.T) {
	cases := []struct {
		name     string
		root     bool
		explicit string
		want     string
	}{
		{"root-employee", true, "", "pi"},
		{"professional-employee", false, "", "codex"},
		{"explicit-root", true, "codex", "codex"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, gateway, _, principal := mainRuntimeApplication(t)
			ctx := identity.WithPrincipal(t.Context(), principal)
			if _, err := gateway.SetCurrent(ctx, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "personal-only"}); err != nil {
				t.Fatal(err)
			}
			calls := 0
			app.ResolveEmployeeAssignment = func(_ context.Context, p identity.Principal, id, ws, project string) (workspaceagent.EmployeeAssignment, error) {
				calls++
				if p.SubjectID != principal.SubjectID || id != "employee-a" || ws != "workspace-a" || project != "" {
					t.Fatalf("wrong employee authorization scope: %s %s %s %s", p.SubjectID, id, ws, project)
				}
				return workspaceagent.EmployeeAssignment{Source: workspaceagent.InstructionSource{Kind: "employee_assignment", ID: id, Version: "7", Enabled: true}, Root: tc.root}, nil
			}
			request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", EmployeeID: "employee-a", RuntimeID: tc.explicit, Text: "employee", IdempotencyKey: tc.name}
			first, err := app.SubmitTurn(ctx, principal, request)
			if err != nil || first.Conversation.RuntimeID != tc.want || calls != 1 {
				t.Fatalf("runtime=%q calls=%d err=%v", first.Conversation.RuntimeID, calls, err)
			}
			if !workspaceagent.MatchesEmployeeAssignment(first.Turn.Instructions, request.EmployeeID) {
				t.Fatal("authorized employee source was not frozen")
			}
			app.ResolveEmployeeAssignment = func(context.Context, identity.Principal, string, string, string) (workspaceagent.EmployeeAssignment, error) {
				t.Fatal("transport retry re-read mutable employee state")
				return workspaceagent.EmployeeAssignment{}, workspaceagent.ErrForbidden
			}
			retried, err := app.SubmitTurn(ctx, principal, request)
			if err != nil || retried.Turn.ID != first.Turn.ID || retried.Conversation.RuntimeID != tc.want {
				t.Fatalf("retry changed employee execution: %+v %v", retried.Conversation, err)
			}
		})
	}
}

func TestMainRootEmployeeDoesNotMigrateExistingConversation(t *testing.T) {
	app, gateway, _, principal := mainRuntimeApplication(t)
	ctx := identity.WithPrincipal(t.Context(), principal)
	if _, err := gateway.SetCurrent(ctx, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "personal-only"}); err != nil {
		t.Fatal(err)
	}
	app.ResolveEmployeeAssignment = func(_ context.Context, _ identity.Principal, id, _, _ string) (workspaceagent.EmployeeAssignment, error) {
		return workspaceagent.EmployeeAssignment{Source: workspaceagent.InstructionSource{Kind: "employee_assignment", ID: id, Enabled: true}, Root: true}, nil
	}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", EmployeeID: "root-a", RuntimeID: "codex", Text: "root", IdempotencyKey: "legacy-root"}
	first, err := app.SubmitTurn(ctx, principal, request)
	if err != nil {
		t.Fatal(err)
	}
	request.ConversationID, request.RuntimeID, request.IdempotencyKey = first.Conversation.ID, "", "continue-root"
	continued, err := app.SubmitTurn(ctx, principal, request)
	if err != nil || continued.Conversation.RuntimeID != "codex" {
		t.Fatalf("root employee migrated existing runtime: %q %v", continued.Conversation.RuntimeID, err)
	}
}

func TestMainEmployeeAssignmentFailuresRejectBeforeModelLock(t *testing.T) {
	app, _, _, principal := mainRuntimeApplication(t)
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", EmployeeID: "root-a", Text: "employee", IdempotencyKey: "denied"}
	if _, err := app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("missing employee resolver: %v", err)
	}
	app.ResolveEmployeeAssignment = func(context.Context, identity.Principal, string, string, string) (workspaceagent.EmployeeAssignment, error) {
		return workspaceagent.EmployeeAssignment{}, workspaceagent.ErrForbidden
	}
	if _, err := app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("employee authorization did not precede model resolution: %v", err)
	}
	request.ConversationType = workspaceagent.ConversationTypeAssistantChat
	if _, err := app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("hosted assistant accepted employee assignment: %v", err)
	}
}

func TestPiRuntimeRequiresPositiveInputAndOutputCapacity(t *testing.T) {
	for _, capacity := range [][2]int{{0, 1}, {1, 0}, {-1, 1}, {1, -1}} {
		resolved := llmgateway.ResolvedModel{Protocol: runnerv1.ModelProtocolOpenAIResponses, ContextWindowTokens: capacity[0], MaxOutputTokens: capacity[1]}
		if _, err := workspaceagent.ModelLockForRuntime(resolved, nil, "pi"); !errors.Is(err, workspaceagent.ErrModelRuntimeUnavailable) {
			t.Fatalf("invalid Pi capacity=%v err=%v", capacity, err)
		}
	}
}

func TestMainModelExecutionIgnoresConfiguredCLIAndRejectsMissingPiCapacity(t *testing.T) {
	gateway, models, admin, user := credentialBoundaryModels(t)
	if _, err := models.LockMainModelExecution(user); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("platform fallback: %v", err)
	}
	if _, err := gateway.SetCurrent(user, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "personal"}); err != nil {
		t.Fatal(err)
	}
	configureMainRuntimeModel(t, gateway, admin, "codex", 100000)
	main, err := models.LockMainModelExecution(user)
	if err != nil || main.RuntimeID != "pi" || main.Model.CredentialUserID != "user-a" {
		t.Fatalf("main=%+v %v", main, err)
	}
	professional, err := models.LockModelExecution(user, nil)
	if err != nil || professional.RuntimeID != "codex" {
		t.Fatalf("professional CLI did not follow model protocols: %+v %v", professional, err)
	}
	configureMainRuntimeModel(t, gateway, admin, "codex", 0)
	if _, err = models.LockMainModelExecution(user); !errors.Is(err, workspaceagent.ErrModelRuntimeUnavailable) {
		t.Fatalf("accepted unusable Pi model: %v", err)
	}
	if _, err = models.LockModel(user, workspaceagent.ModelRef{GatewayID: "models", Model: "coding"}, "pi"); !errors.Is(err, workspaceagent.ErrModelRuntimeUnavailable) {
		t.Fatalf("explicit Pi bypassed capacity check: %v", err)
	}
}
