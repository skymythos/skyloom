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

// newGroupApplication returns an application whose repository holds one
// enabled group binding "group-1" of workspace-a. A group binding is only a
// flow result destination: it names no user and no AgentBot.
func newGroupApplication(t *testing.T) (*conversation.Application, *conversationtest.MemoryRepository, *testSubmitter) {
	t.Helper()
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", ChatType: conversation.ChatTypeGroup, WorkspaceID: "workspace-a", Enabled: true, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	return application, repository, submitter
}

// putDirect writes an enabled personal direct binding for chat-1 of
// tenant-a without a thread binding, so the first message opens a thread.
func putDirect(t *testing.T, repository conversation.Repository, user string) {
	t.Helper()
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ChatType: conversation.ChatTypeDirect, UserID: user, WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", Enabled: true, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
}

func groupEvent(eventID, messageID, threadID, sender string, mentioned bool) conversation.InboundEvent {
	return conversation.InboundEvent{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", EventID: eventID, ExternalMessageID: messageID, ExternalThreadID: threadID, SenderExternalID: sender, ChatType: conversation.ChatTypeGroup, Text: "请帮我看一下", MentionedBot: mentioned, Payload: []byte("payload " + eventID)}
}

func receiptOf(t *testing.T, repository *conversationtest.MemoryRepository, event conversation.InboundEvent) conversation.EventReceipt {
	t.Helper()
	receipt, err := repository.ReceiveEvent(t.Context(), conversation.EventReceipt{Provider: event.Provider, TenantID: event.TenantID, EventID: event.EventID, PayloadSHA256: event.Digest()})
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

// Fusion Bot serves groups through another channel. Every group message is
// dropped here before any receipt, reply or submission, whatever the binding
// state and whether the bot was mentioned.
func TestEveryGroupMessageIsIgnoredWithoutReceiptOrReply(t *testing.T) {
	application, repository, submitter := newGroupApplication(t)
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-off", ChatType: conversation.ChatTypeGroup, WorkspaceID: "workspace-a", Enabled: false, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	bareMention := groupEvent("event-bare", "message-bare", "message-bare", "ou-alice", true)
	bareMention.Text = "   "
	disabled := groupEvent("event-off", "message-off", "message-off", "ou-alice", true)
	disabled.ExternalChatID = "group-off"
	unbound := groupEvent("event-unbound", "message-unbound", "message-unbound", "ou-alice", true)
	unbound.ExternalChatID = "group-unbound"
	for name, event := range map[string]conversation.InboundEvent{
		"not mentioned":    groupEvent("event-quiet", "message-quiet", "message-quiet", "ou-anyone", false),
		"mentioned":        groupEvent("event-mention", "message-mention", "message-mention", "ou-alice", true),
		"thread follow-up": groupEvent("event-follow", "message-follow", "message-mention", "ou-bob", false),
		"bare mention":     bareMention,
		"disabled binding": disabled,
		"unbound group":    unbound,
	} {
		t.Run(name, func(t *testing.T) {
			// A provider retry is ignored the same way: nothing was recorded.
			for attempt := range 2 {
				result, err := application.HandleInbound(t.Context(), event)
				if err != nil || !result.Ignored || result.Rejected || result.Replayed || result.Reason != conversation.FailureGroupNotBound {
					t.Fatalf("attempt %d result=%#v err=%v", attempt, result, err)
				}
			}
			if hasReceipt(repository, event) {
				t.Fatal("a group message must not write a receipt")
			}
		})
	}
	if submitter.calls != 0 {
		t.Fatalf("submit calls = %d", submitter.calls)
	}
	if queued := claimReplies(t, repository); len(queued) != 0 {
		t.Fatalf("group messages queued replies: %#v", queued)
	}
	if _, err := repository.GetThreadBinding(t.Context(), conversation.ThreadLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", ExternalThreadID: "message-mention"}); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("thread binding must not exist: %v", err)
	}
	// An empty text without a mention is still an invalid event.
	plain := groupEvent("event-plain", "message-plain", "message-1", "ou-alice", false)
	plain.Text = ""
	if _, err := application.HandleInbound(t.Context(), plain); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("empty un-mentioned group text = %v, want invalid", err)
	}
	// Direct chats keep requiring text, even with a mention flag.
	direct := testEvent("tenant-a", "event-direct-empty", "message-direct-empty")
	direct.Text, direct.MentionedBot = "", true
	if _, err := application.HandleInbound(t.Context(), direct); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("empty direct text = %v, want invalid", err)
	}
}

func TestDirectChatIgnoresGroupBindingAndMentionFlag(t *testing.T) {
	// A direct chat keeps the personal contract even when the event carries
	// mention flags, and a group binding never authorizes a direct chat.
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ChatType: conversation.ChatTypeGroup, WorkspaceID: "workspace-a", Enabled: true, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	event := testEvent("tenant-a", "event-direct", "message-direct")
	event.MentionedBot = true
	if _, err := application.HandleInbound(t.Context(), event); !errors.Is(err, conversation.ErrForbidden) || submitter.calls != 0 {
		t.Fatalf("calls=%d err=%v", submitter.calls, err)
	}
	if receipt := receiptOf(t, repository, event); receipt.FailureCode != conversation.FailurePrincipalForbidden {
		t.Fatalf("receipt=%#v", receipt)
	}
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", UserID: "user-a", WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", Enabled: true, CreatedAt: now, UpdatedAt: now}, 1); err != nil {
		t.Fatal(err)
	}
	if result, err := application.HandleInbound(t.Context(), testEvent("tenant-a", "event-direct-2", "message-direct-2")); err != nil || submitter.calls != 1 || submitter.submissions[0].UserID != "user-a" || submitter.submissions[0].Origin != conversation.SubmissionOriginDirect {
		t.Fatalf("result=%#v calls=%d err=%v", result, submitter.calls, err)
	}
}

func TestTurnAcceptedOutboxCarriesAcceptedMessageID(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	putDirect(t, repository, "user-a")
	if _, err := application.HandleInbound(t.Context(), testEvent("tenant-a", "event-1", "message-1")); err != nil {
		t.Fatal(err)
	}
	// The chat is carried to the submitter so the Turn's observability Run can
	// name the chat it answered in.
	if submitter.submissions[0].Provider != "lark" || submitter.submissions[0].ExternalChatID != "chat-1" {
		t.Fatalf("chat identity was not carried: %#v", submitter.submissions[0])
	}
	claimed := claimReplies(t, repository)
	if len(claimed) != 1 || claimed[0].Kind != conversation.OutboxKindTurnAccepted {
		t.Fatalf("claimed=%#v", claimed)
	}
	var payload conversation.OutboxPayload
	if err := json.Unmarshal(claimed[0].Payload, &payload); err != nil || payload.ExternalMessageID != "message-1" || payload.ExternalThreadID != "thread-1" || payload.ExternalChatID != "chat-1" || payload.TurnID != "turn-1" {
		t.Fatalf("payload=%#v err=%v", payload, err)
	}
}

func TestReplyRelayClassifiesTerminalTurns(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, _ := newTestApplication(t, repository)
	bind(t, repository, "tenant-a", "user-a")
	relay, err := conversation.NewReplyRelay(&staticCandidates{}, application)
	if err != nil {
		t.Fatal(err)
	}
	locator := conversation.ThreadLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ExternalThreadID: "thread-1"}
	failed, err := relay.Relay(t.Context(), conversation.ReplyCandidate{Locator: locator, ConversationID: "conversation-user-a", TurnID: "turn-failed", Status: "failed", FailureMessage: "runtime exited with code 1\n  at main.go:12\n  secret=do-not-leak"})
	if err != nil || failed.Kind != conversation.OutboxKindTurnFailed || failed.DedupeKey != "turn-failed:lark:tenant-a:turn-failed" {
		t.Fatalf("failed outbox=%#v err=%v", failed, err)
	}
	var payload conversation.OutboxPayload
	_ = json.Unmarshal(failed.Payload, &payload)
	if payload.Text != "任务执行失败：runtime exited with code 1" {
		t.Fatalf("failure text=%q", payload.Text)
	}
	canceled, err := relay.Relay(t.Context(), conversation.ReplyCandidate{Locator: locator, ConversationID: "conversation-user-a", TurnID: "turn-canceled", Status: "canceled"})
	_ = json.Unmarshal(canceled.Payload, &payload)
	if err != nil || canceled.Kind != conversation.OutboxKindTurnFailed || payload.Text != "任务已取消。" {
		t.Fatalf("canceled outbox=%#v text=%q err=%v", canceled, payload.Text, err)
	}
	// A Turn that produced an answer before failing or being canceled still
	// delivers the answer, with the terminal status noted on its own line.
	failedWithText, err := relay.Relay(t.Context(), conversation.ReplyCandidate{Locator: locator, ConversationID: "conversation-user-a", TurnID: "turn-failed-text", Status: "failed", Text: "部分结果", FailureMessage: "sandbox timeout\ntrace"})
	_ = json.Unmarshal(failedWithText.Payload, &payload)
	if err != nil || failedWithText.Kind != conversation.OutboxKindAssistantReply || failedWithText.DedupeKey != "assistant-reply:lark:tenant-a:turn-failed-text" || payload.Text != "部分结果\n（本轮随后执行失败：sandbox timeout）" {
		t.Fatalf("failed-with-text outbox=%#v text=%q err=%v", failedWithText, payload.Text, err)
	}
	canceledWithText, err := relay.Relay(t.Context(), conversation.ReplyCandidate{Locator: locator, ConversationID: "conversation-user-a", TurnID: "turn-canceled-text", Status: "canceled", Text: "结论"})
	_ = json.Unmarshal(canceledWithText.Payload, &payload)
	if err != nil || canceledWithText.Kind != conversation.OutboxKindAssistantReply || payload.Text != "结论\n（本轮随后被取消）" {
		t.Fatalf("canceled-with-text outbox=%#v text=%q err=%v", canceledWithText, payload.Text, err)
	}
	succeeded, err := relay.Relay(t.Context(), conversation.ReplyCandidate{Locator: locator, ConversationID: "conversation-user-a", TurnID: "turn-ok", Status: "succeeded", Text: "结果"})
	if err != nil || succeeded.Kind != conversation.OutboxKindAssistantReply || succeeded.DedupeKey != "assistant-reply:lark:tenant-a:turn-ok" {
		t.Fatalf("succeeded outbox=%#v err=%v", succeeded, err)
	}
	// Relaying the same failed Turn again is deduplicated.
	again, err := relay.Relay(t.Context(), conversation.ReplyCandidate{Locator: locator, ConversationID: "conversation-user-a", TurnID: "turn-failed", Status: "failed"})
	if err != nil || again.ID != failed.ID {
		t.Fatalf("dedupe outbox=%#v err=%v", again, err)
	}
}

func TestFailureReplyTextIsSingleLineAndBounded(t *testing.T) {
	long := make([]rune, 0, 300)
	for range 300 {
		long = append(long, '错')
	}
	if got := conversation.FailureReplyText("failed", string(long)); len([]rune(got)) != len([]rune("任务执行失败："))+conversation.FailureReplyLimit+1 {
		t.Fatalf("bounded text length = %d", len([]rune(got)))
	}
	if got := conversation.FailureReplyText("failed", "   \n trace"); got != "任务执行失败。" {
		t.Fatalf("empty first line = %q", got)
	}
}

type staticCandidates struct{}

func (staticCandidates) ListReplyCandidates(context.Context, int) ([]conversation.ReplyCandidate, error) {
	return nil, nil
}

func TestChatBindingListAndDelete(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", ChatType: conversation.ChatTypeGroup, WorkspaceID: "workspace-a", Enabled: true, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", UserID: "user-a", WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", Enabled: true, CreatedAt: now.Add(time.Second), UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-2", ChatType: conversation.ChatTypeGroup, WorkspaceID: "workspace-b", Enabled: true, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-4", ChatType: conversation.ChatTypeGroup}, 0); !errors.Is(err, conversation.ErrInvalid) {
		t.Fatalf("group binding without Workspace = %v", err)
	}
	values, err := repository.ListChatBindings(t.Context(), "workspace-a")
	if err != nil || len(values) != 2 || values[0].ExternalChatID != "group-1" || values[0].ChatType != conversation.ChatTypeGroup || values[0].Revision != 1 || values[1].ChatType != conversation.ChatTypeDirect {
		t.Fatalf("list=%#v err=%v", values, err)
	}
	// A group binding never keeps a user or AgentBot: it only names the
	// Workspace whose flow results it receives.
	if err = repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", ChatType: conversation.ChatTypeGroup, WorkspaceID: "workspace-a", UserID: "user-stale", AgentBotID: "agent-bot-stale", Enabled: false, CreatedAt: now, UpdatedAt: now}, 1); err != nil {
		t.Fatal(err)
	}
	if got, _ := repository.GetChatBinding(t.Context(), "lark", "tenant-a", "group-1"); got.Revision != 2 || got.Enabled || got.UserID != "" || got.AgentBotID != "" {
		t.Fatalf("updated=%#v", got)
	}
	if err = repository.DeleteChatBinding(t.Context(), "lark", "tenant-a", "group-1"); err != nil {
		t.Fatal(err)
	}
	if err = repository.DeleteChatBinding(t.Context(), "lark", "tenant-a", "group-1"); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("second delete = %v", err)
	}
	if values, err = repository.ListChatBindings(t.Context(), "workspace-a"); err != nil || len(values) != 1 {
		t.Fatalf("list after delete=%#v err=%v", values, err)
	}
}

func TestReboundThreadIsRejectedWithoutSubmission(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	putDirect(t, repository, "user-a")
	if _, err := application.HandleInbound(t.Context(), testEvent("tenant-a", "event-1", "message-1")); err != nil {
		t.Fatal(err)
	}
	_ = claimReplies(t, repository)
	// The chat is rebound to another AgentBot; the thread keeps the old one.
	current, err := repository.GetChatBinding(t.Context(), "lark", "tenant-a", "chat-1")
	if err != nil {
		t.Fatal(err)
	}
	current.AgentBotID = "agent-bot-other"
	if err = repository.PutChatBinding(t.Context(), current, current.Revision); err != nil {
		t.Fatal(err)
	}
	followUp := testEvent("tenant-a", "event-2", "message-2")
	result, err := application.HandleInbound(t.Context(), followUp)
	if !errors.Is(err, conversation.ErrThreadRebound) || !result.Rejected || submitter.calls != 1 {
		t.Fatalf("result=%#v calls=%d err=%v", result, submitter.calls, err)
	}
	if receipt := receiptOf(t, repository, followUp); receipt.State != conversation.ReceiptRejected || receipt.FailureCode != conversation.FailureThreadRebound {
		t.Fatalf("receipt=%#v", receipt)
	}
	if queued := claimReplies(t, repository); len(queued) != 0 {
		t.Fatalf("queued=%#v", queued)
	}
	// The replay of the rejected event stays rejected.
	if result, err = application.HandleInbound(t.Context(), followUp); !errors.Is(err, conversation.ErrThreadRebound) || !result.Replayed || !result.Rejected {
		t.Fatalf("replayed result=%#v err=%v", result, err)
	}
	// A message in a new thread opens a session under the new AgentBot.
	fresh := testEvent("tenant-a", "event-3", "message-3")
	fresh.ExternalThreadID = "thread-3"
	if result, err = application.HandleInbound(t.Context(), fresh); err != nil || submitter.calls != 2 || submitter.submissions[1].AgentBotID != "agent-bot-other" || submitter.submissions[1].ConversationID != "" {
		t.Fatalf("new thread result=%#v submissions=%#v err=%v", result, submitter.submissions, err)
	}
}

func TestSubmitFailureIsRecordedAndRetryResubmits(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	putDirect(t, repository, "user-a")
	submitter.failWith = errors.New("dial tcp: connection refused (token=secret)")
	event := testEvent("tenant-a", "event-1", "message-1")
	result, err := application.HandleInbound(t.Context(), event)
	if err != nil || !result.Rejected || result.Reason != conversation.FailureSubmitFailed || result.TurnID != "" || submitter.calls != 1 {
		t.Fatalf("result=%#v calls=%d err=%v", result, submitter.calls, err)
	}
	if receipt := receiptOf(t, repository, event); receipt.State != conversation.ReceiptRejected || receipt.FailureCode != conversation.FailureSubmitFailed {
		t.Fatalf("receipt=%#v", receipt)
	}
	message, err := repository.BeginMessage(t.Context(), conversation.MessageBinding{Provider: "lark", TenantID: "tenant-a", ExternalMessageID: "message-1", EventID: "event-1", SubmitKey: "lark:lark:tenant-a:message-1"})
	if err != nil || message.State != conversation.MessagePending {
		// Reading through BeginMessage re-arms the failed row to pending.
		t.Fatalf("message=%#v err=%v", message, err)
	}
	claimed := claimReplies(t, repository)
	if len(claimed) != 1 || claimed[0].Kind != conversation.OutboxKindTurnFailed {
		t.Fatalf("claimed=%#v", claimed)
	}
	var payload conversation.OutboxPayload
	if err = json.Unmarshal(claimed[0].Payload, &payload); err != nil || payload.ExternalMessageID != "message-1" || payload.Text != "任务提交失败，请稍后重试。" {
		t.Fatalf("payload=%#v err=%v", payload, err)
	}
	if _, err = repository.GetThreadBinding(t.Context(), conversation.ThreadLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ExternalThreadID: "thread-1"}); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("failed submission must not persist a thread binding: %v", err)
	}
	// Once the port recovers, a retry of the same message re-submits under
	// the same idempotency key and converges on one Turn.
	submitter.failWith = nil
	result, err = application.HandleInbound(t.Context(), event)
	if err != nil || result.Rejected || result.TurnID != "turn-1" || submitter.calls != 2 || submitter.submissions[1].IdempotencyKey != submitter.submissions[0].IdempotencyKey {
		t.Fatalf("retry result=%#v calls=%d err=%v", result, submitter.calls, err)
	}
	if receipt := receiptOf(t, repository, event); receipt.State != conversation.ReceiptSubmitted {
		t.Fatalf("receipt after retry=%#v", receipt)
	}
	if message, err = repository.BeginMessage(t.Context(), conversation.MessageBinding{Provider: "lark", TenantID: "tenant-a", ExternalMessageID: "message-1", EventID: "event-1", SubmitKey: "lark:lark:tenant-a:message-1"}); err != nil || message.State != conversation.MessageSubmitted || message.TurnID != "turn-1" {
		t.Fatalf("message after retry=%#v err=%v", message, err)
	}
}

// A submitter that refuses with a rejection error is reported as a rejection,
// not recorded as a retryable submit failure.
func TestSubmitterRejectionIsReturnedAsRejection(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	putDirect(t, repository, "user-a")
	submitter.failWith = conversation.ErrForbidden
	result, err := application.HandleInbound(t.Context(), testEvent("tenant-a", "event-1", "message-1"))
	if !errors.Is(err, conversation.ErrForbidden) || !result.Rejected || result.Reason != "" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
	if queued := claimReplies(t, repository); len(queued) != 0 {
		t.Fatalf("queued=%#v", queued)
	}
}

// Saving a binding is a compare-and-swap on its revision: two administrators
// editing the same chat cannot silently discard one another's write, and a
// create never overwrites an existing route.
func TestChatBindingSaveIsGuardedByRevision(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	now := time.Now().UTC()
	binding := conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", ChatType: conversation.ChatTypeGroup, WorkspaceID: "workspace-a", Enabled: true, UpdatedBy: "admin-1", CreatedAt: now, UpdatedAt: now}
	if err := repository.PutChatBinding(t.Context(), binding, 0); err != nil {
		t.Fatal(err)
	}
	// A second create refuses instead of replacing the existing route.
	other := binding
	other.UpdatedBy = "admin-2"
	if err := repository.PutChatBinding(t.Context(), other, 0); !errors.Is(err, conversation.ErrConflict) {
		t.Fatalf("create over an existing binding = %v", err)
	}
	// Two writers read revision 1; the loser is told instead of overwriting.
	if err := repository.PutChatBinding(t.Context(), other, 1); err != nil {
		t.Fatal(err)
	}
	stale := binding
	stale.UpdatedBy = "admin-3"
	if err := repository.PutChatBinding(t.Context(), stale, 1); !errors.Is(err, conversation.ErrConflict) {
		t.Fatalf("stale revision = %v", err)
	}
	got, err := repository.GetChatBinding(t.Context(), binding.Provider, binding.TenantID, binding.ExternalChatID)
	if err != nil || got.UpdatedBy != "admin-2" || got.Revision != 2 {
		t.Fatalf("binding=%#v err=%v", got, err)
	}
	// An update of a chat that has no binding is a conflict, not a create.
	missing := binding
	missing.ExternalChatID = "group-absent"
	if err = repository.PutChatBinding(t.Context(), missing, 1); !errors.Is(err, conversation.ErrConflict) {
		t.Fatalf("update of a missing binding = %v", err)
	}
}
