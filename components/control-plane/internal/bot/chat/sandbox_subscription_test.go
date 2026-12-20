package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestSandboxSubscriptionStatusCanBeBoundOnce(t *testing.T) {
	app := &workspaceagent.Application{}
	if err := app.SetSandboxSubscriptionStatus(nil); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("missing resolver: got %v, want %v", err, workspaceagent.ErrInvalid)
	}
	resolver := func(context.Context, identity.Principal, string, string) native.SubscriptionStatus {
		return native.SubscriptionStatus{Provider: "qwen", State: "signed_out"}
	}
	if err := app.SetSandboxSubscriptionStatus(resolver); err != nil {
		t.Fatal(err)
	}
	if err := app.SetSandboxSubscriptionStatus(resolver); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("duplicate resolver: got %v, want %v", err, workspaceagent.ErrInvalid)
	}
}

func TestQwenSandboxSubscriptionAdmissionAndFrozenModel(t *testing.T) {
	app, _, _, owner := mainRuntimeApplication(t)
	ctx := identity.WithPrincipal(t.Context(), owner)
	ref := workspaceagent.ModelRef{GatewayID: native.QwenSubscriptionGatewayID, Model: "qwen-plus"}
	status := native.SubscriptionStatus{Provider: "qwen", State: "connected", Revision: "revision-1", Models: []native.SubscriptionModel{{ID: ref.Model, DisplayName: "Qwen Plus"}}}
	if err := app.SetSandboxSubscriptionStatus(func(_ context.Context, p identity.Principal, workspace, provider string) native.SubscriptionStatus {
		if p.SubjectID != owner.SubjectID || workspace != "workspace-a" || provider != "qwen" {
			t.Fatal("unexpected subscription owner, workspace or provider")
		}
		return status
	}); err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "Qwen subscription", IdempotencyKey: "qwen", RuntimeID: "qwen", ModelRef: &ref}
	if _, err := app.SubmitTurn(ctx, owner, request); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("indirect admission = %v", err)
	}
	request.BindDirectConsoleUser(owner.SubjectID)
	discussion := request
	discussion.ProjectID = "project-1"
	discussion.ProjectRole = "discussion"
	if _, err := app.SubmitTurn(ctx, owner, discussion); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("discussion role admission = %v", err)
	}
	project := request
	project.ConversationType = workspaceagent.ConversationTypeAgentSession
	project.ConversationID = "conv-proj"
	project.ProjectID = "project-1"
	project.ProjectRole = "main"
	if err := app.AuthorizeSandboxSubscriptionForTest(ctx, owner, project, workspaceagent.Conversation{
		ID: "conv-proj", UserID: owner.SubjectID, WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession,
		ProjectID: "project-1", ProjectRole: "main", RuntimeID: "qwen",
	}, nil); err != nil {
		t.Fatalf("owner personal project admission rejected: %v", err)
	}
	project.ConversationID = "conv-thread"
	if err := app.AuthorizeSandboxSubscriptionForTest(ctx, owner, project, workspaceagent.Conversation{
		ID: "conv-thread", UserID: owner.SubjectID, WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession,
		ProjectID: "project-1", ProjectRole: "main", ThreadID: "thread-1", RuntimeID: "qwen",
	}, nil); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("sub-thread admission = %v", err)
	}
	scheduled := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "Scheduled run", IdempotencyKey: "qwen-sched", RuntimeID: "qwen", ModelRef: &ref}
	scheduled.BindScheduledOwner(owner.SubjectID)
	if acceptedSched, err := app.SubmitTurn(ctx, owner, scheduled); err != nil || acceptedSched.Turn.Model.SubscriptionRevision != "revision-1" {
		t.Fatalf("owner scheduled subscription admission = (%+v, %v)", acceptedSched, err)
	}
	accepted, err := app.SubmitTurn(ctx, owner, request)
	if err != nil {
		t.Fatal(err)
	}
	lock := accepted.Turn.Model
	if accepted.Conversation.RuntimeID != "qwen" || lock.SubscriptionRevision != "revision-1" ||
		lock.CredentialUserID != owner.SubjectID || workspaceagent.SubscriptionNativeModel(lock).ValidateSubscription("qwen") != nil {
		t.Fatalf("wrong subscription lock: %+v", lock)
	}
	request.ConversationID = accepted.Conversation.ID
	status = native.SubscriptionStatus{Provider: "qwen", State: "signed_out"}
	request.IdempotencyKey = "after-logout"
	if _, err := app.SubmitTurn(ctx, owner, request); !errors.Is(err, workspaceagent.ErrSandboxSubscriptionUnavailable) {
		t.Fatalf("signed-out admission fell back to another model: %v", err)
	}
	status = native.SubscriptionStatus{Provider: "qwen", State: "connected", Revision: "revision-2", Models: []native.SubscriptionModel{{ID: ref.Model, DisplayName: "Qwen Plus"}}}
	request.IdempotencyKey = "after-login"
	if _, err := app.SubmitTurn(ctx, owner, request); !errors.Is(err, workspaceagent.ErrSandboxSubscriptionChanged) {
		t.Fatalf("existing conversation switched to a different account: %v", err)
	}
	if _, err := app.LockSandboxSubscriptionForTest(ctx, owner, request.WorkspaceID, ref, lock); !errors.Is(err, workspaceagent.ErrSandboxSubscriptionChanged) {
		t.Fatalf("changed account reopened a frozen Turn: %v", err)
	}
	request.ConversationID = ""
	if next, err := app.SubmitTurn(ctx, owner, request); err != nil || next.Turn.Model.SubscriptionRevision != "revision-2" {
		t.Fatalf("a new conversation did not use the newly connected account: %v", err)
	}
}

func TestOpenAISandboxSubscriptionAdmissionAndFrozenModel(t *testing.T) {
	app, _, _, owner := mainRuntimeApplication(t)
	ctx := identity.WithPrincipal(t.Context(), owner)
	ref := workspaceagent.ModelRef{GatewayID: native.OpenAISubscriptionGatewayID, Model: "gpt-6.1-sol"}
	status := native.SubscriptionStatus{
		Provider: "openai", State: "connected", Revision: "openai-rev-1",
		Models: []native.SubscriptionModel{{ID: ref.Model, DisplayName: "GPT 6.1 Sol"}},
	}
	if err := app.SetSandboxSubscriptionStatus(func(_ context.Context, p identity.Principal, workspace, provider string) native.SubscriptionStatus {
		if p.SubjectID != owner.SubjectID || workspace != "workspace-a" || provider != "openai" {
			t.Fatal("unexpected subscription owner, workspace or provider")
		}
		return status
	}); err != nil {
		t.Fatal(err)
	}
	for _, runtimeID := range []string{"pi", "codex"} {
		request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "OpenAI subscription", IdempotencyKey: "openai-" + runtimeID, RuntimeID: runtimeID, ModelRef: &ref}
		request.BindDirectConsoleUser(owner.SubjectID)
		accepted, err := app.SubmitTurn(ctx, owner, request)
		if err != nil {
			t.Fatal(err)
		}
		lock := accepted.Turn.Model
		if accepted.Conversation.RuntimeID != runtimeID || lock.SubscriptionRevision != "openai-rev-1" ||
			!workspaceagent.ValidSandboxSubscriptionLockForRuntime(lock, runtimeID) {
			t.Fatalf("wrong OpenAI subscription lock for %s: %+v", runtimeID, lock)
		}
	}
	disallowed := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "OpenAI on claude", IdempotencyKey: "openai-claude", RuntimeID: "claude", ModelRef: &ref}
	disallowed.BindDirectConsoleUser(owner.SubjectID)
	if _, err := app.SubmitTurn(ctx, owner, disallowed); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("claude runtime admitted OpenAI subscription: %v", err)
	}
}

func TestSandboxSubscriptionColdWakeScopeAndPendingLock(t *testing.T) {
	ref := workspaceagent.ModelRef{GatewayID: native.QwenSubscriptionGatewayID, Model: "qwen-plus"}
	req := workspaceagent.SubmitTurnRequest{
		WorkspaceID:      "workspace-a",
		ConversationType: workspaceagent.ConversationTypeAgentSession,
		RuntimeID:        "qwen",
		ModelRef:         &ref,
	}
	if !workspaceagent.NativePersonalTurnScope(req) {
		t.Fatal("sandbox subscription turn should be eligible for cold sandbox wake scope")
	}
	lock, err := workspaceagent.PendingWakeSubscriptionModel("owner-1", ref)
	if err != nil || lock.GatewayID != native.QwenSubscriptionGatewayID || lock.CredentialUserID != "owner-1" || lock.SubscriptionRevision != "" {
		t.Fatalf("unexpected pending wake subscription lock: (%+v, %v)", lock, err)
	}
	if _, err := workspaceagent.PendingWakeSubscriptionModel("owner-1", workspaceagent.ModelRef{GatewayID: "platform-gw", Model: "m1"}); !errors.Is(err, workspaceagent.ErrSandboxSubscriptionUnavailable) {
		t.Fatalf("non-subscription gateway produced pending lock: %v", err)
	}
}
