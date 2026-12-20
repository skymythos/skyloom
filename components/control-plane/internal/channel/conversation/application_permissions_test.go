package conversation_test

import (
	"context"
	"encoding/json"
	"errors"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
	"testing"
	"time"
)

type managedTestPrincipal struct {
	testPrincipal
	manager bool
}

func (principal managedTestPrincipal) CanManageWorkspace(string) bool { return principal.manager }

type subjectResolver struct {
	principals map[string]conversation.Principal
	err        error
}

func (resolver subjectResolver) ResolveExternalIdentity(_ context.Context, reference conversation.ExternalIdentityRef) (conversation.Principal, error) {
	if resolver.err != nil {
		return nil, resolver.err
	}
	principal, ok := resolver.principals[reference.Subject]
	if !ok {
		return nil, conversation.ErrNotFound
	}
	return principal, nil
}

// failingChatBindings fails every chat binding read with a storage error.
type failingChatBindings struct {
	*conversationtest.MemoryRepository
	err error
}

func (repository failingChatBindings) GetChatBinding(context.Context, string, string, string) (conversation.ChatBinding, error) {
	return conversation.ChatBinding{}, repository.err
}

func TestAuthorizeActorUsesTheStoredBindingAndCurrentHumanPermission(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	resolver := subjectResolver{principals: map[string]conversation.Principal{
		"active":   managedTestPrincipal{testPrincipal: testPrincipal{id: "user-a", active: true, workspaces: map[string]bool{"workspace-a": true}}, manager: true},
		"member":   testPrincipal{id: "user-a", active: true, workspaces: map[string]bool{"workspace-a": true}},
		"other":    testPrincipal{id: "user-x", active: true, workspaces: map[string]bool{"workspace-a": true}},
		"disabled": testPrincipal{id: "user-b", active: false, workspaces: map[string]bool{"workspace-a": true}},
		"revoked":  testPrincipal{id: "user-c", active: true, workspaces: map[string]bool{"workspace-a": false}},
	}}
	application, err := conversation.NewApplication(repository, resolver, &testSubmitter{turns: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	application.SetChatAllowlist(allowAllChats{})
	putDirect(t, repository, "user-a")
	// The event's chat type is ignored: the stored binding decides.
	actor, err := application.AuthorizeActor(t.Context(), conversation.InboundEvent{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", SenderExternalID: "active", ChatType: conversation.ChatTypeGroup})
	if err != nil || actor.UserID != "user-a" || actor.ExecutionUserID != "user-a" || actor.AgentBotID != "agent-bot-a" || !actor.CanManageWorkspace || actor.Binding.IsGroup() {
		t.Fatalf("actor=%#v err=%v", actor, err)
	}
	if actor, err = application.AuthorizeActor(t.Context(), conversation.InboundEvent{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", SenderExternalID: "member"}); err != nil || actor.CanManageWorkspace {
		t.Fatalf("member actor=%#v err=%v", actor, err)
	}
	for subject, want := range map[string]error{"unknown": conversation.ErrNotFound, "other": conversation.ErrForbidden, "disabled": conversation.ErrForbidden, "revoked": conversation.ErrForbidden} {
		if _, err = application.AuthorizeActor(t.Context(), conversation.InboundEvent{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", SenderExternalID: subject}); !errors.Is(err, want) {
			t.Fatalf("subject %q err=%v want %v", subject, err, want)
		}
	}
	if _, err = application.AuthorizeActor(t.Context(), conversation.InboundEvent{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1"}); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("event without sender err=%v", err)
	}
	if _, err = application.AuthorizeActor(t.Context(), conversation.InboundEvent{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-missing", SenderExternalID: "active"}); !errors.Is(err, conversation.ErrChatNotBound) {
		t.Fatalf("missing binding err=%v", err)
	}
	var nilApplication *conversation.Application
	if _, err = nilApplication.AuthorizeActor(t.Context(), conversation.InboundEvent{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", SenderExternalID: "active"}); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("nil application err=%v", err)
	}
}

// A group binding is a flow result destination. It never authorizes a member
// action, whoever the sender is.
func TestAuthorizeActorRefusesGroupAndDisabledBindings(t *testing.T) {
	application, repository, _ := newGroupApplication(t)
	conversation.SetIdentities(application, subjectResolver{principals: map[string]conversation.Principal{"active": managedTestPrincipal{testPrincipal: testPrincipal{id: "user-a", active: true, workspaces: map[string]bool{"workspace-a": true}}, manager: true}}})
	if _, err := application.AuthorizeActor(t.Context(), conversation.InboundEvent{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", SenderExternalID: "active", ChatType: conversation.ChatTypeDirect}); !errors.Is(err, conversation.ErrGroupNotBound) {
		t.Fatalf("group binding err=%v", err)
	}
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-off", ChatType: conversation.ChatTypeDirect, UserID: "user-a", WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", Enabled: false, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := application.AuthorizeActor(t.Context(), conversation.InboundEvent{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-off", SenderExternalID: "active"}); !errors.Is(err, conversation.ErrChatDisabled) {
		t.Fatalf("disabled binding err=%v", err)
	}
	// The allowlist is checked before the binding kind and state.
	application.SetChatAllowlist(&testAllowlist{allowed: map[string]bool{}})
	if _, err := application.AuthorizeActor(t.Context(), conversation.InboundEvent{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", SenderExternalID: "active"}); !errors.Is(err, conversation.ErrChatNotAllowlisted) {
		t.Fatalf("unallowlisted group err=%v", err)
	}
}

// AuthorizeActor returns storage and identity outages as they are, so card
// callbacks and deliveries can tell an outage from a refusal.
func TestAuthorizeActorReturnsDependencyErrors(t *testing.T) {
	outage := errors.New("store is down")
	repository := failingChatBindings{MemoryRepository: conversationtest.NewMemoryRepository(), err: outage}
	application, _ := newTestApplication(t, repository)
	event := testEvent("tenant-a", "event-1", "message-1")
	if _, err := application.AuthorizeActor(t.Context(), event); !errors.Is(err, outage) {
		t.Fatalf("binding outage err=%v", err)
	}
	identityOutage := errors.New("iam is down")
	direct := conversationtest.NewMemoryRepository()
	putDirect(t, direct, "user-a")
	other, err := conversation.NewApplication(direct, subjectResolver{err: identityOutage}, &testSubmitter{turns: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	other.SetChatAllowlist(allowAllChats{})
	if _, err = other.AuthorizeActor(t.Context(), event); !errors.Is(err, identityOutage) {
		t.Fatalf("identity outage err=%v", err)
	}
}

func TestUnboundDirectChatReportsMissingRoute(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	event := testEvent("tenant-a", "unbound-event", "unbound-message")
	for attempt := 0; attempt < 2; attempt++ {
		result, err := application.HandleInbound(t.Context(), event)
		if !errors.Is(err, conversation.ErrChatNotBound) || !result.Rejected || result.Replayed != (attempt > 0) {
			t.Fatalf("attempt %d: result=%+v err=%v", attempt, result, err)
		}
	}
	if submitter.calls != 0 {
		t.Fatalf("unbound chat submitted %d turns", submitter.calls)
	}
	claimed, err := repository.ClaimOutbox(t.Context(), "worker", time.Now().UTC(), time.Minute, 10)
	if err != nil || len(claimed) != 1 || replyText(t, claimed[0]) != "此私聊尚未绑定 Workspace 和 AgentBot，请先完成私聊接入配置。" {
		t.Fatalf("missing-route reply=%+v err=%v", claimed, err)
	}
}

func TestDirectFollowUpRequiresTheCurrentChatBinding(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	bind(t, repository, "tenant-a", "user-a")
	if _, err := application.HandleInbound(t.Context(), testEvent("tenant-a", "event-1", "message-1")); err != nil {
		t.Fatal(err)
	}
	current, err := repository.GetChatBinding(t.Context(), "lark", "tenant-a", "chat-1")
	if err != nil {
		t.Fatal(err)
	}
	current.AgentBotID = "agent-bot-b"
	if err = repository.PutChatBinding(t.Context(), current, current.Revision); err != nil {
		t.Fatal(err)
	}
	followUp := testEvent("tenant-a", "event-2", "message-2")
	if _, err = application.HandleInbound(t.Context(), followUp); !errors.Is(err, conversation.ErrThreadRebound) || submitter.calls != 1 {
		t.Fatalf("calls=%d err=%v", submitter.calls, err)
	}
	if err = repository.DeleteChatBinding(t.Context(), "lark", "tenant-a", "chat-1"); err != nil {
		t.Fatal(err)
	}
	followUp.EventID, followUp.ExternalMessageID = "event-3", "message-3"
	if _, err = application.HandleInbound(t.Context(), followUp); err == nil || submitter.calls != 1 {
		t.Fatalf("removed binding calls=%d err=%v", submitter.calls, err)
	}
}

func TestDisabledDirectBindingRejectsFollowUp(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	bind(t, repository, "tenant-a", "user-a")
	if _, err := application.HandleInbound(t.Context(), testEvent("tenant-a", "event-1", "message-1")); err != nil {
		t.Fatal(err)
	}
	current, err := repository.GetChatBinding(t.Context(), "lark", "tenant-a", "chat-1")
	if err != nil {
		t.Fatal(err)
	}
	current.Enabled = false
	if err = repository.PutChatBinding(t.Context(), current, current.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = application.HandleInbound(t.Context(), testEvent("tenant-a", "event-2", "message-2")); !errors.Is(err, conversation.ErrChatDisabled) || submitter.calls != 1 {
		t.Fatalf("disabled direct calls=%d err=%v", submitter.calls, err)
	}
}

func TestAuthorizeDeliveryRevalidatesActorBindingAndAllowlist(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, _ := newTestApplication(t, repository)
	putDirect(t, repository, "user-a")
	if _, err := application.HandleInbound(t.Context(), testEvent("tenant-a", "event-1", "message-1")); err != nil {
		t.Fatal(err)
	}
	claimed := claimReplies(t, repository)
	if len(claimed) != 1 {
		t.Fatalf("claimed=%#v", claimed)
	}
	accepted := claimed[0]
	if err := application.AuthorizeDelivery(t.Context(), accepted); err != nil {
		t.Fatalf("authorized delivery err=%v", err)
	}
	conversation.SetIdentities(application, subjectResolver{principals: map[string]conversation.Principal{"same-open-id": testPrincipal{id: "user-a", active: true, workspaces: map[string]bool{"workspace-a": false}}}})
	if err := application.AuthorizeDelivery(t.Context(), accepted); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("revoked actor delivery err=%v", err)
	}
	conversation.SetIdentities(application, testResolver{principals: map[string]conversation.Principal{"tenant-a": testPrincipal{id: "user-a", active: true, workspaces: map[string]bool{"workspace-a": true}}}})
	application.SetChatAllowlist(nil)
	if err := application.AuthorizeDelivery(t.Context(), accepted); !errors.Is(err, conversation.ErrChatNotAllowlisted) {
		t.Fatalf("nil allowlist err=%v", err)
	}
	application.SetChatAllowlist(allowAllChats{})
	// A rebound chat stops results of the Turns of its old thread.
	current, err := repository.GetChatBinding(t.Context(), "lark", "tenant-a", "chat-1")
	if err != nil {
		t.Fatal(err)
	}
	current.AgentBotID = "agent-bot-other"
	if err = repository.PutChatBinding(t.Context(), current, current.Revision); err != nil {
		t.Fatal(err)
	}
	if err = application.AuthorizeDelivery(t.Context(), accepted); !errors.Is(err, conversation.ErrThreadRebound) {
		t.Fatalf("rebound delivery err=%v", err)
	}
	// Without an actor resolver no Turn result can prove its actor.
	application.SetDeliveryActorResolver(nil)
	if err = application.AuthorizeDelivery(t.Context(), accepted); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("missing actor resolver err=%v", err)
	}
	rejectionPayload, _ := json.Marshal(conversation.OutboxPayload{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ExternalMessageID: "message-x"})
	if err = application.AuthorizeDelivery(t.Context(), conversation.Outbox{Kind: conversation.OutboxKindTurnRejected, Payload: rejectionPayload}); err != nil {
		t.Fatalf("rejection reply must remain deliverable: %v", err)
	}
	if err = application.AuthorizeDelivery(t.Context(), conversation.Outbox{Kind: conversation.OutboxKindTurnFailed, Payload: rejectionPayload}); err != nil {
		t.Fatalf("submission failure reply must remain deliverable: %v", err)
	}
	if err = application.AuthorizeDelivery(t.Context(), conversation.Outbox{Kind: conversation.OutboxKindTurnAccepted, Payload: []byte("{")}); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("malformed payload err=%v", err)
	}
}

// Every direct message revalidates its own sender: another member who writes
// into a bound personal chat is refused and told why, and no Turn is created.
func TestEveryDirectMessageRevalidatesItsOwnSender(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	resolver := subjectResolver{principals: map[string]conversation.Principal{
		"alice": testPrincipal{id: "user-a", active: true, workspaces: map[string]bool{"workspace-a": true}},
		"bob":   testPrincipal{id: "user-b", active: true, workspaces: map[string]bool{"workspace-a": true}},
	}}
	submitter := &testSubmitter{turns: map[string]string{}}
	application, err := conversation.NewApplication(repository, resolver, submitter)
	if err != nil {
		t.Fatal(err)
	}
	application.SetChatAllowlist(allowAllChats{})
	putDirect(t, repository, "user-a")
	first := testEvent("tenant-a", "event-1", "message-1")
	first.SenderExternalID = "alice"
	if _, err = application.HandleInbound(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	_ = claimReplies(t, repository)
	followUp := testEvent("tenant-a", "event-2", "message-2")
	followUp.SenderExternalID = "bob"
	if _, err = application.HandleInbound(t.Context(), followUp); !errors.Is(err, conversation.ErrForbidden) || submitter.calls != 1 {
		t.Fatalf("calls=%d err=%v", submitter.calls, err)
	}
	if receipt := receiptOf(t, repository, followUp); receipt.FailureCode != conversation.FailurePrincipalForbidden {
		t.Fatalf("receipt=%#v", receipt)
	}
	if claimed := claimReplies(t, repository); len(claimed) != 1 || replyText(t, claimed[0]) != conversation.ReplyTextPrincipalForbidden {
		t.Fatalf("claimed=%#v", claimed)
	}
}
