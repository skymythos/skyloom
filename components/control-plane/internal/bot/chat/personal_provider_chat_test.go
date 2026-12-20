package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestPersonalProviderCatalogAndSkyBotTurnUseOfficialProtocol(t *testing.T) {
	app, registry, _, owner := mainRuntimeApplication(t)
	ctx := identity.WithPrincipal(t.Context(), owner)
	ref := workspaceagent.ModelRef{GatewayID: "personal-deepseek", Model: "deepseek-v4-flash"}
	saveOfficialChatKey(t, registry, ctx, ref.GatewayID, "owner-key", 0)

	standard, err := app.ListAvailableModels(ctx, owner, "workspace-a", workspaceagent.ConversationTypeAgentSession, "pi")
	if err != nil || len(standard.Models) != 1 || standard.Models[0].ModelRef.GatewayID == ref.GatewayID {
		t.Fatalf("standard catalog: %+v, %v", standard, err)
	}
	if _, err := app.ListPersonalSkybotModels(ctx, owner, "workspace-a", "pi"); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("principal without a verified browser read the scoped catalog: %v", err)
	}
	personalCtx := workspaceagent.WithVerifiedChatModelBrowser(ctx, owner.SubjectID)
	personal, err := app.ListPersonalSkybotModels(personalCtx, owner, "workspace-a", "pi")
	if err != nil || len(personal) != 1 || personal[0].ModelRef != ref {
		t.Fatalf("personal catalog: %+v, %v", personal, err)
	}
	for _, runtime := range []string{"codex", "claude"} {
		if values, err := app.ListPersonalSkybotModels(personalCtx, owner, "workspace-a", runtime); err != nil || len(values) != 0 {
			t.Fatalf("%s catalog: %+v, %v", runtime, values, err)
		}
	}
	other := identity.Principal{SubjectID: "another-owner", WorkspaceIDs: []string{"workspace-a"}}
	if values, err := app.ListPersonalSkybotModels(workspaceagent.WithVerifiedChatModelBrowser(ctx, other.SubjectID), other, "workspace-a", "pi"); err != nil || len(values) != 0 {
		t.Fatalf("other user's catalog leaked the Key: %+v, %v", values, err)
	}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "test official", IdempotencyKey: "official", ModelRef: &ref}
	if _, err = app.SubmitTurn(ctx, owner, request); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("indirect call admitted: %v", err)
	}
	request.BindDirectConsoleUser(owner.SubjectID)
	accepted, err := app.SubmitTurn(ctx, owner, request)
	if err != nil || accepted.Conversation.RuntimeID != "pi" || accepted.Turn.Model.GatewayID != ref.GatewayID ||
		accepted.Turn.Model.Protocol != modelconfig.ModelProtocolOpenAIChatCompletions ||
		accepted.Turn.Model.CredentialUserID != owner.SubjectID || accepted.Turn.Model.Source != "" {
		t.Fatalf("wrong cloud binding: %+v, %v", accepted.Turn.Model, err)
	}
	lock := jsonRoundTripOfficialLock(t, accepted.Turn.Model)
	resolver := app.ModelsForTest().(*workspaceagent.PlatformModelResolver)
	resolved, err := resolver.ResolvePersonal(ctx, lock)
	if err != nil || resolved.BaseURL != "https://api.deepseek.com/v1" || resolved.APIKey != "owner-key" {
		t.Fatalf("official endpoint or owner credential mismatch: endpoint=%s err=%v", resolved.BaseURL, err)
	}
	if _, err := resolver.ResolvePersonal(identity.WithPrincipal(ctx, other), lock); !errors.Is(err, llmgateway.ErrForbidden) {
		t.Fatalf("non-owner obtained frozen official Key: %v", err)
	}
}

func TestLegacySubscriptionRequiresExplicitSandboxModel(t *testing.T) {
	for _, history := range []string{"subscription-only", "mixed-models"} {
		t.Run(history, func(t *testing.T) {
			app, registry, _, owner := mainRuntimeApplication(t)
			ctx := identity.WithPrincipal(t.Context(), owner)
			platform := workspaceagent.ModelRef{GatewayID: "models", Model: "coding"}
			if _, err := registry.SetCurrent(ctx, llmgateway.SetCredentialRequest{GatewayID: platform.GatewayID, APIKey: "synthetic-platform-key"}); err != nil {
				t.Fatal(err)
			}
			legacy := workspaceagent.SubmitTurnRequest{
				WorkspaceID: "workspace-a", Text: "old subscription", IdempotencyKey: "legacy",
				ModelSource: workspaceagent.PersonalChatModelSource, ModelRef: &workspaceagent.ModelRef{Model: "gpt-plan"},
			}
			legacy.VerifyPersonalChatBrowser(owner.SubjectID)
			if history == "mixed-models" {
				native, err := app.SubmitTurn(ctx, owner, workspaceagent.SubmitTurnRequest{
					WorkspaceID: legacy.WorkspaceID, Text: "old platform turn", IdempotencyKey: "native",
					RuntimeID: "pi", ModelRef: &platform,
				})
				if err != nil {
					t.Fatal(err)
				}
				legacy.ConversationID = native.Conversation.ID
			}
			accepted, err := app.SubmitTurn(ctx, owner, legacy)
			if err != nil {
				t.Fatal(err)
			}
			if replay, err := app.SubmitTurn(ctx, owner, legacy); err != nil || replay.Turn.ID != accepted.Turn.ID {
				t.Fatalf("existing subscription replay changed: %v", err)
			}

			next := workspaceagent.SubmitTurnRequest{
				WorkspaceID: legacy.WorkspaceID, ConversationID: accepted.Conversation.ID,
				Text: "use the Sandbox", IdempotencyKey: "cloud",
			}
			if _, err := app.SubmitTurn(ctx, owner, next); !errors.Is(err, workspaceagent.ErrSandboxModelRequired) {
				t.Fatalf("continuation without an explicit Sandbox model: %v", err)
			}
			personal := workspaceagent.ModelRef{GatewayID: "personal-openai", Model: "gpt-5.4"}
			saveOfficialChatKey(t, registry, ctx, personal.GatewayID, "synthetic-official-key", 0)
			next.ModelRef = &personal
			next.BindDirectConsoleUser(owner.SubjectID)
			continued, err := app.SubmitTurn(ctx, owner, next)
			if err != nil || continued.Conversation.ID != accepted.Conversation.ID || continued.Turn.Model.GatewayID != personal.GatewayID {
				t.Fatalf("explicit Sandbox selection did not continue the original conversation: %v", err)
			}
		})
	}
}

func TestPersonalProviderChatRetryUsesFailedTurnRevisionAndRejectsRevocation(t *testing.T) {
	app, registry, _, owner := mainRuntimeApplication(t)
	ctx := identity.WithPrincipal(t.Context(), owner)
	ref := workspaceagent.ModelRef{GatewayID: "personal-openai", Model: "gpt-5.4"}
	initial := saveOfficialChatKey(t, registry, ctx, ref.GatewayID, "first-key", 0)
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "retry official", IdempotencyKey: "first", ModelRef: &ref}
	request.BindDirectConsoleUser(owner.SubjectID)
	first, err := app.SubmitTurn(ctx, owner, request)
	if err != nil {
		t.Fatal(err)
	}
	delegated := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "retry official", IdempotencyKey: "delegated", ConversationID: first.Conversation.ID}
	if _, err := app.SubmitTurn(ctx, owner, delegated); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("delegated request inherited an official model: %v", err)
	}
	repo := app.TurnsForTest().RepositoryForTest()
	lease, err := repo.Claim(ctx, workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = repo.Apply(ctx, lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repo.Apply(ctx, lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}, FailureCode: "fixture"}); err != nil {
		t.Fatal(err)
	}
	delegatedRetry := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "retry official", IdempotencyKey: "delegated-retry", ConversationID: first.Conversation.ID, RetryTurnID: first.Turn.ID}
	if _, err := app.SubmitTurn(ctx, owner, delegatedRetry); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("delegated request retried a frozen official model: %v", err)
	}
	current := saveOfficialChatKey(t, registry, ctx, ref.GatewayID, "second-key", initial)
	request.ConversationID, request.RetryTurnID, request.IdempotencyKey = first.Conversation.ID, first.Turn.ID, "retry"
	retry, err := app.SubmitTurn(ctx, owner, request)
	if err != nil || retry.Turn.Model.CredentialRevision != initial {
		t.Fatalf("retry picked a different revision: %d, %v", retry.Turn.Model.CredentialRevision, err)
	}
	request.RetryTurnID, request.IdempotencyKey = "", "new-turn"
	next, err := app.SubmitTurn(ctx, owner, request)
	if err != nil || next.Turn.Model.CredentialRevision != current {
		t.Fatalf("new turn didn't freeze current Key: %d, %v", next.Turn.Model.CredentialRevision, err)
	}
	if _, err = registry.DeletePersonalModelKey(ctx, llmgateway.DeleteCredentialRequest{GatewayID: ref.GatewayID, ExpectedRevision: current}); err != nil {
		t.Fatal(err)
	}
	request.RetryTurnID, request.IdempotencyKey = first.Turn.ID, "after-delete"
	if _, err := app.SubmitTurn(ctx, owner, request); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("deleted credential used on retry: %v", err)
	}
	if models, err := app.ListPersonalSkybotModels(workspaceagent.WithVerifiedChatModelBrowser(ctx, owner.SubjectID), owner, "workspace-a", "pi"); err != nil || len(models) != 0 {
		t.Fatalf("deleted credential still selectable: %+v, %v", models, err)
	}
}

func TestPersonalProviderTurnRejectsNonSkybotScopes(t *testing.T) {
	app, _, _, _ := mainRuntimeApplication(t)
	owner := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace-a"}}
	q := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationType: workspaceagent.ConversationTypeAgentSession, ConversationID: "chat-a",
		ModelRef: &workspaceagent.ModelRef{GatewayID: "personal-claude", Model: "claude-sonnet-5-5"}}
	q.BindDirectConsoleUser(owner.SubjectID)
	c := workspaceagent.Conversation{ID: "chat-a", UserID: owner.SubjectID, WorkspaceID: q.WorkspaceID, Type: q.ConversationType, AgentBotID: workspaceagent.FusionBotAgentID}
	for name, change := range map[string]func(*workspaceagent.SubmitTurnRequest, *workspaceagent.Conversation){
		"non-owner": func(_ *workspaceagent.SubmitTurnRequest, c *workspaceagent.Conversation) { c.UserID = "other" },
		"employee": func(q *workspaceagent.SubmitTurnRequest, _ *workspaceagent.Conversation) {
			q.EmployeeID = "another-employee"
		},
		"thread": func(_ *workspaceagent.SubmitTurnRequest, c *workspaceagent.Conversation) { c.ThreadID = "thread-a" },
		"discussion": func(_ *workspaceagent.SubmitTurnRequest, c *workspaceagent.Conversation) {
			c.ProjectRole = "discussion"
		},
		"assistant": func(q *workspaceagent.SubmitTurnRequest, _ *workspaceagent.Conversation) {
			q.ConversationType = workspaceagent.ConversationTypeAssistantChat
		},
		"local": func(_ *workspaceagent.SubmitTurnRequest, c *workspaceagent.Conversation) { c.MachineID = "machine-a" },
	} {
		t.Run(name, func(t *testing.T) {
			request, stored := q, c
			change(&request, &stored)
			if err := app.AuthorizePersonalProviderTurnForTest(t.Context(), owner, request, stored, nil); !errors.Is(err, workspaceagent.ErrForbidden) {
				t.Fatalf("scope admitted: %v", err)
			}
		})
	}
}

func TestOfficialSelectionRejectsAnInjectedDefaultModel(t *testing.T) {
	app, _, _, owner := mainRuntimeApplication(t)
	(*app.ModelsPtrForTest()) = workerModelResolver{}
	request := workspaceagent.SubmitTurnRequest{
		WorkspaceID: "workspace-a", Text: "test", IdempotencyKey: "official-without-resolver",
		ModelRef: &workspaceagent.ModelRef{GatewayID: "personal-openai", Model: "gpt-5.4"},
	}
	request.BindDirectConsoleUser(owner.SubjectID)
	if _, err := app.SubmitTurn(t.Context(), owner, request); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("official selection fell back to another model: %v", err)
	}
}

func saveOfficialChatKey(t *testing.T, registry *llmgateway.Registry, ctx context.Context, id, key string, revision uint64) uint64 {
	t.Helper()
	status, err := registry.SetPersonalModelKey(ctx, llmgateway.SetCredentialRequest{GatewayID: id, ExpectedRevision: revision, APIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	return status.Revision
}

func jsonRoundTripOfficialLock(t *testing.T, snapshot workspaceagent.ModelLock) workspaceagent.ModelLock {
	t.Helper()
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var lock workspaceagent.ModelLock
	if err := json.Unmarshal(data, &lock); err != nil {
		t.Fatal(err)
	}
	return lock
}
