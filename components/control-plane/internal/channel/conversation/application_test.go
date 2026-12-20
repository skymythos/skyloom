package conversation_test

import (
	"context"
	"errors"
	"fmt"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
	"sync"
	"testing"
	"time"
)

func TestInboundRetriesCreateOneTurn(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	bind(t, repository, "tenant-a", "user-a")
	event := testEvent("tenant-a", "event-1", "message-1")
	for attempt := 0; attempt < 10; attempt++ {
		result, err := application.HandleInbound(t.Context(), event)
		if err != nil || result.TurnID != "turn-1" || result.ConversationID != "conversation-user-a" {
			t.Fatalf("attempt %d = %#v, %v", attempt, result, err)
		}
		if attempt > 0 && !result.Replayed {
			t.Fatalf("attempt %d was not marked replay", attempt)
		}
	}
	if got := submitter.calls; got != 1 {
		t.Fatalf("submit calls = %d, want 1", got)
	}
	claimed, err := repository.ClaimOutbox(t.Context(), "worker", time.Now().UTC(), time.Minute, 10)
	if err != nil || len(claimed) != 1 || claimed[0].Kind != "turn.accepted" {
		t.Fatalf("accepted outbox = %#v, %v", claimed, err)
	}
}

func TestInboundCannotTakeOverBoundThread(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	bind(t, repository, "tenant-b", "user-a")
	_, err := application.HandleInbound(t.Context(), testEvent("tenant-b", "event-2", "message-2")) // resolver maps tenant-b to user-b
	if !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("HandleInbound error = %v, want forbidden", err)
	}
	if submitter.calls != 0 {
		t.Fatalf("submit calls = %d, want 0", submitter.calls)
	}
}

func TestInboundRejectsPrincipalWhoLostWorkspaceAccess(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	submitter := &testSubmitter{turns: map[string]string{}}
	resolver := testResolver{principals: map[string]conversation.Principal{"tenant-a": testPrincipal{id: "user-a", active: true, workspaces: map[string]bool{"workspace-a": false}}}}
	application, err := conversation.NewApplication(repository, resolver, submitter)
	if err != nil {
		t.Fatal(err)
	}
	bind(t, repository, "tenant-a", "user-a")
	_, err = application.HandleInbound(t.Context(), testEvent("tenant-a", "event-3", "message-3"))
	if !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("HandleInbound error = %v, want forbidden", err)
	}
	if submitter.calls != 0 {
		t.Fatalf("submit calls = %d, want 0", submitter.calls)
	}
}

func TestExternalSubjectDoesNotCrossTenant(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	bind(t, repository, "tenant-a", "user-a")
	bind(t, repository, "tenant-c", "user-c")
	for _, tenant := range []string{"tenant-a", "tenant-c"} {
		if _, err := application.HandleInbound(t.Context(), testEvent(tenant, "event-"+tenant, "message-"+tenant)); err != nil {
			t.Fatalf("tenant %s: %v", tenant, err)
		}
	}
	if submitter.calls != 2 || submitter.submissions[0].UserID == submitter.submissions[1].UserID {
		t.Fatalf("submissions = %#v", submitter.submissions)
	}
}

// An unbound group can never produce a Turn, so its messages are dropped
// without a receipt: a busy unrelated group must not fill the receipt table.
func TestGroupChatWithoutBindingIsIgnoredWithoutReceipt(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	event := testEvent("tenant-a", "event-group", "message-group")
	event.ChatType, event.MentionedBot = conversation.ChatTypeGroup, true
	for attempt := 0; attempt < 2; attempt++ {
		result, err := application.HandleInbound(t.Context(), event)
		if err != nil || !result.Ignored || result.Rejected || result.Replayed || result.Reason != conversation.FailureGroupNotBound {
			t.Fatalf("HandleInbound = %#v, %v", result, err)
		}
	}
	if submitter.calls != 0 {
		t.Fatalf("submit calls = %d", submitter.calls)
	}
	if hasReceipt(repository, event) {
		t.Fatal("unbound group message must not write a receipt")
	}
}

// hasReceipt reports whether HandleInbound persisted a receipt for the event.
func hasReceipt(repository *conversationtest.MemoryRepository, event conversation.InboundEvent) bool {
	return repository.HasReceipt(event.Provider, event.TenantID, event.EventID)
}

func TestFirstMessageInBoundChatCreatesOneThreadSession(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", UserID: "user-a", WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", Enabled: true, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	result, err := application.HandleInbound(t.Context(), testEvent("tenant-a", "event-new", "message-new"))
	if err != nil || result.ConversationID == "" || result.TurnID == "" || submitter.calls != 1 {
		t.Fatalf("result=%#v calls=%d err=%v", result, submitter.calls, err)
	}
	if submitter.submissions[0].AgentBotID != "agent-bot-a" || submitter.submissions[0].Origin != conversation.SubmissionOriginDirect {
		t.Fatalf("AgentBot selection was not forwarded: %#v", submitter.submissions[0])
	}
	binding, err := repository.GetThreadBinding(t.Context(), conversation.ThreadLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ExternalThreadID: "thread-1"})
	if err != nil || binding.ConversationID != result.ConversationID {
		t.Fatalf("binding=%#v err=%v", binding, err)
	}
}

func TestConcurrentFirstMessagesInOneThreadShareSession(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", UserID: "user-a", WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", Enabled: true, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	events := []conversation.InboundEvent{testEvent("tenant-a", "event-concurrent-1", "message-concurrent-1"), testEvent("tenant-a", "event-concurrent-2", "message-concurrent-2")}
	var wait sync.WaitGroup
	errorsSeen := make(chan error, len(events))
	for _, event := range events {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := application.HandleInbound(t.Context(), event)
			errorsSeen <- err
		}()
	}
	wait.Wait()
	close(errorsSeen)
	for err := range errorsSeen {
		if err != nil {
			t.Fatal(err)
		}
	}
	emptyConversations := 0
	for _, submission := range submitter.submissions {
		if submission.ConversationID == "" {
			emptyConversations++
		}
	}
	if submitter.calls != 2 || emptyConversations != 1 {
		t.Fatalf("submissions=%#v", submitter.submissions)
	}
}

func TestEnqueueAssistantReplyUsesExplicitThreadBinding(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, _ := newTestApplication(t, repository)
	bind(t, repository, "tenant-a", "user-a")
	value, err := application.EnqueueAssistantReply(t.Context(), conversation.ThreadLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ExternalThreadID: "thread-1"}, "conversation-user-a", "turn-99", "done")
	if err != nil || value.Kind != "assistant.reply" {
		t.Fatalf("reply outbox = %#v, %v", value, err)
	}
	if _, err = application.EnqueueAssistantReply(t.Context(), conversation.ThreadLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ExternalThreadID: "thread-1"}, "other-conversation", "turn-99", "done"); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("wrong conversation error = %v", err)
	}
}

type testPrincipal struct {
	id         string
	active     bool
	workspaces map[string]bool
}

func (value testPrincipal) SubjectID() string                 { return value.id }
func (value testPrincipal) Active() bool                      { return value.active }
func (value testPrincipal) CanAccessWorkspace(id string) bool { return value.workspaces[id] }

type testResolver struct {
	principals map[string]conversation.Principal
}

func (value testResolver) ResolveExternalIdentity(_ context.Context, reference conversation.ExternalIdentityRef) (conversation.Principal, error) {
	principal, ok := value.principals[reference.TenantID]
	if !ok {
		return nil, conversation.ErrNotFound
	}
	return principal, nil
}

type allowAllChats struct{}

func (allowAllChats) ChatAllowed(context.Context, string, string, string, string) (bool, error) {
	return true, nil
}

type testSubmitter struct {
	mu          sync.Mutex
	calls       int
	turns       map[string]string
	submissions []conversation.WorkspaceAgentSubmission
	// failWith, when set, is returned by every submission instead of a Turn.
	failWith error
}

func (value *testSubmitter) SubmitWorkspaceAgentTurn(_ context.Context, submission conversation.WorkspaceAgentSubmission) (conversation.WorkspaceAgentAcceptance, error) {
	value.mu.Lock()
	defer value.mu.Unlock()
	value.calls++
	value.submissions = append(value.submissions, submission)
	if value.failWith != nil {
		return conversation.WorkspaceAgentAcceptance{}, value.failWith
	}
	if turn, ok := value.turns[submission.IdempotencyKey]; ok {
		return conversation.WorkspaceAgentAcceptance{ConversationID: conversationForSubmission(submission), TurnID: turn}, nil
	}
	turn := fmt.Sprintf("turn-%d", len(value.turns)+1)
	value.turns[submission.IdempotencyKey] = turn
	return conversation.WorkspaceAgentAcceptance{ConversationID: conversationForSubmission(submission), TurnID: turn}, nil
}
func conversationForSubmission(submission conversation.WorkspaceAgentSubmission) string {
	if submission.ConversationID != "" {
		return submission.ConversationID
	}
	return "conversation-" + submission.UserID
}
func newTestApplication(t *testing.T, repository conversation.Repository) (*conversation.Application, *testSubmitter) {
	t.Helper()
	submitter := &testSubmitter{turns: map[string]string{}}
	resolver := testResolver{principals: map[string]conversation.Principal{"tenant-a": testPrincipal{id: "user-a", active: true, workspaces: map[string]bool{"workspace-a": true}}, "tenant-b": testPrincipal{id: "user-b", active: true, workspaces: map[string]bool{"workspace-a": true}}, "tenant-c": testPrincipal{id: "user-c", active: true, workspaces: map[string]bool{"workspace-a": true}}}}
	application, err := conversation.NewApplication(repository, resolver, submitter)
	if err != nil {
		t.Fatal(err)
	}
	application.SetChatAllowlist(allowAllChats{})
	if resolver, ok := repository.(conversation.DeliveryActorResolver); ok {
		application.SetDeliveryActorResolver(resolver)
	}
	return application, submitter
}
func bind(t *testing.T, repository conversation.Repository, tenant, user string) {
	t.Helper()
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: tenant, ExternalChatID: "chat-1", ChatType: conversation.ChatTypeDirect, UserID: user, WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", Enabled: true, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	if err := repository.PutThreadBinding(t.Context(), conversation.ThreadBinding{Provider: "lark", TenantID: tenant, ExternalChatID: "chat-1", ExternalThreadID: "thread-1", UserID: user, WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", ConversationID: "conversation-" + user, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
}
func testEvent(tenant, eventID, messageID string) conversation.InboundEvent {
	return conversation.InboundEvent{Provider: "lark", TenantID: tenant, ExternalChatID: "chat-1", EventID: eventID, ExternalMessageID: messageID, ExternalThreadID: "thread-1", SenderExternalID: "same-open-id", ChatType: conversation.ChatTypeDirect, Text: "hello", Payload: []byte("provider payload")}
}
