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

type testAllowlist struct {
	allowed map[string]bool
	err     error
	calls   int
}

func (value *testAllowlist) ChatAllowed(_ context.Context, _, _, workspaceID, externalChatID string) (bool, error) {
	value.calls++
	if value.err != nil {
		return false, value.err
	}
	return value.allowed[workspaceID+"\x00"+externalChatID], nil
}

// claimReplies drains the outbox and returns the rendered reply texts by kind.
func claimReplies(t *testing.T, repository *conversationtest.MemoryRepository) []conversation.Outbox {
	t.Helper()
	claimed, err := repository.ClaimOutbox(t.Context(), "worker", time.Now().UTC().Add(time.Second), time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	return claimed
}

func replyText(t *testing.T, value conversation.Outbox) string {
	t.Helper()
	var payload conversation.OutboxPayload
	if err := json.Unmarshal(value.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	return payload.Text
}

func TestRemovingAChatFromTheAllowlistStopsNewTurnsAndKeepsTheBinding(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	putDirect(t, repository, "user-a")
	allowlist := &testAllowlist{allowed: map[string]bool{"workspace-a\x00chat-1": true}}
	application.SetChatAllowlist(allowlist)
	if result, err := application.HandleInbound(t.Context(), testEvent("tenant-a", "event-1", "message-1")); err != nil || result.TurnID == "" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
	_ = claimReplies(t, repository)
	// The operator revokes the chat. The chat binding and the thread stay, but
	// no new Turn is created and the member is told once per message.
	allowlist.allowed = map[string]bool{}
	second := testEvent("tenant-a", "event-2", "message-2")
	calls := submitter.calls
	result, err := application.HandleInbound(t.Context(), second)
	if !errors.Is(err, conversation.ErrChatNotAllowlisted) || !result.Rejected || submitter.calls != calls {
		t.Fatalf("result=%#v calls=%d err=%v", result, submitter.calls, err)
	}
	if receipt := receiptOf(t, repository, second); receipt.State != conversation.ReceiptRejected || receipt.FailureCode != conversation.FailureChatNotAllowlisted {
		t.Fatalf("receipt=%#v", receipt)
	}
	claimed := claimReplies(t, repository)
	if len(claimed) != 1 || replyText(t, claimed[0]) != "该会话不在本 Workspace 的可用名单内，请联系 Workspace 管理员。" {
		t.Fatalf("claimed=%#v", claimed)
	}
	if binding, bindingErr := repository.GetChatBinding(t.Context(), "lark", "tenant-a", "chat-1"); bindingErr != nil || binding.UserID != "user-a" || !binding.Enabled {
		t.Fatalf("the chat binding must survive: %#v %v", binding, bindingErr)
	}
	// The replay of the refused event stays refused and posts nothing more.
	if result, err = application.HandleInbound(t.Context(), second); !errors.Is(err, conversation.ErrChatNotAllowlisted) || !result.Replayed {
		t.Fatalf("replayed result=%#v err=%v", result, err)
	}
	if extra := claimReplies(t, repository); len(extra) != 0 {
		t.Fatalf("a replayed event posted %d more replies", len(extra))
	}
	// An allowlist outage cannot prove permission, so it fails closed.
	allowlist.err = errors.New("governance store is down")
	if result, err = application.HandleInbound(t.Context(), testEvent("tenant-a", "event-3", "message-3")); !errors.Is(err, conversation.ErrChatNotAllowlisted) || !result.Rejected {
		t.Fatalf("outage result=%#v err=%v", result, err)
	}
	// Without a port installed authorization fails closed as well.
	application.SetChatAllowlist(nil)
	if result, err = application.HandleInbound(t.Context(), testEvent("tenant-a", "event-4", "message-4")); !errors.Is(err, conversation.ErrChatNotAllowlisted) || !result.Rejected || submitter.calls != calls {
		t.Fatalf("nil port result=%#v err=%v calls=%d", result, err, submitter.calls)
	}
}

func TestChatBindingValidity(t *testing.T) {
	for name, test := range map[string]struct {
		binding conversation.ChatBinding
		valid   bool
		group   bool
	}{
		"personal direct":             {conversation.ChatBinding{Provider: "lark", TenantID: "t", ExternalChatID: "c", ChatType: conversation.ChatTypeDirect, WorkspaceID: "w", UserID: "user-a", AgentBotID: "agent-bot"}, true, false},
		"legacy direct without type":  {conversation.ChatBinding{Provider: "lark", TenantID: "t", ExternalChatID: "c", WorkspaceID: "w", UserID: "user-a", AgentBotID: "agent-bot"}, true, false},
		"personal direct without bot": {conversation.ChatBinding{Provider: "lark", TenantID: "t", ExternalChatID: "c", ChatType: conversation.ChatTypeDirect, WorkspaceID: "w", UserID: "user-a"}, false, false},
		"direct without user":         {conversation.ChatBinding{Provider: "lark", TenantID: "t", ExternalChatID: "c", ChatType: conversation.ChatTypeDirect, WorkspaceID: "w", AgentBotID: "agent-bot"}, false, false},
		"direct without Workspace":    {conversation.ChatBinding{Provider: "lark", TenantID: "t", ExternalChatID: "c", ChatType: conversation.ChatTypeDirect, UserID: "user-a", AgentBotID: "agent-bot"}, false, false},
		"group":                       {conversation.ChatBinding{Provider: "lark", TenantID: "t", ExternalChatID: "c", ChatType: conversation.ChatTypeGroup, WorkspaceID: "w"}, true, true},
		"group with copied identity":  {conversation.ChatBinding{Provider: "lark", TenantID: "t", ExternalChatID: "c", ChatType: conversation.ChatTypeGroup, WorkspaceID: "w", UserID: "user-a", AgentBotID: "agent-bot"}, true, true},
		"unknown chat type":           {conversation.ChatBinding{Provider: "lark", TenantID: "t", ExternalChatID: "c", ChatType: "channel", WorkspaceID: "w", UserID: "user-a", AgentBotID: "agent-bot"}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := test.binding.Valid(); got != test.valid {
				t.Fatalf("valid=%v want %v", got, test.valid)
			}
			if got := test.binding.IsGroup(); got != test.group {
				t.Fatalf("IsGroup=%v want %v", got, test.group)
			}
			// A group binding never stores a user or an AgentBot: it is only a
			// flow result destination of its Workspace.
			normalized := test.binding.Normalized()
			if test.group && (normalized.UserID != "" || normalized.AgentBotID != "") {
				t.Fatalf("normalized=%#v", normalized)
			}
			if normalized.Revision != 1 || normalized.ChatType == "" {
				t.Fatalf("normalized defaults=%#v", normalized)
			}
		})
	}
}

// A bound chat must never go silent. A disabled direct binding answers each
// message once, keyed by the external message id, so a provider retry adds
// nothing, and no Turn is created.
func TestDisabledDirectBindingAnswersOnce(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	application, submitter := newTestApplication(t, repository)
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ChatType: conversation.ChatTypeDirect, UserID: "user-a", WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", Enabled: false, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	event := testEvent("tenant-a", "event-1", "message-1")
	result, err := application.HandleInbound(t.Context(), event)
	if !errors.Is(err, conversation.ErrChatDisabled) || !result.Rejected || submitter.calls != 0 {
		t.Fatalf("result=%#v calls=%d err=%v", result, submitter.calls, err)
	}
	if receipt := receiptOf(t, repository, event); receipt.State != conversation.ReceiptRejected || receipt.FailureCode != conversation.FailureChatDisabled || conversation.FailureChatDisabled != "chat_disabled" {
		t.Fatalf("receipt=%#v", receipt)
	}
	claimed := claimReplies(t, repository)
	if len(claimed) != 1 || claimed[0].Kind != conversation.OutboxKindTurnRejected || replyText(t, claimed[0]) != conversation.ReplyTextChatDisabled {
		t.Fatalf("claimed=%#v", claimed)
	}
	if _, err = repository.GetThreadBinding(t.Context(), conversation.ThreadLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ExternalThreadID: "thread-1"}); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("a disabled chat must not open a thread: %v", err)
	}
	if result, err = application.HandleInbound(t.Context(), event); !errors.Is(err, conversation.ErrChatDisabled) || !result.Replayed || !result.Rejected {
		t.Fatalf("replay result=%#v err=%v", result, err)
	}
	if extra := claimReplies(t, repository); len(extra) != 0 {
		t.Fatalf("a replayed event posted %d more replies", len(extra))
	}
}

// A direct chat whose sender cannot be mapped onto an active platform user
// learns why instead of writing into a silent chat.
func TestUnknownSenderInDirectChatIsAnsweredOnce(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	submitter := &testSubmitter{turns: map[string]string{}}
	application, err := conversation.NewApplication(repository, testResolver{principals: map[string]conversation.Principal{"tenant-a": nil}}, submitter)
	if err != nil {
		t.Fatal(err)
	}
	application.SetChatAllowlist(allowAllChats{})
	putDirect(t, repository, "user-a")
	event := testEvent("tenant-a", "event-1", "message-1")
	result, err := application.HandleInbound(t.Context(), event)
	if !errors.Is(err, conversation.ErrForbidden) || !result.Rejected || submitter.calls != 0 {
		t.Fatalf("result=%#v calls=%d err=%v", result, submitter.calls, err)
	}
	if receipt := receiptOf(t, repository, event); receipt.FailureCode != conversation.FailurePrincipalForbidden {
		t.Fatalf("receipt=%#v", receipt)
	}
	claimed := claimReplies(t, repository)
	if len(claimed) != 1 || replyText(t, claimed[0]) != "无法识别你的平台身份，请联系 Workspace 管理员确认账号绑定与权限。" {
		t.Fatalf("claimed=%#v", claimed)
	}
	if _, err = application.HandleInbound(t.Context(), event); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("replay err=%v", err)
	}
	if extra := claimReplies(t, repository); len(extra) != 0 {
		t.Fatalf("a replayed event posted %d more replies", len(extra))
	}
}

// Each stored failure code maps back to the error of the original rejection,
// so a replayed event reports the same refusal.
func TestRejectionErrorMapsEveryFailureCode(t *testing.T) {
	for code, want := range map[string]error{
		conversation.FailureGroupChatClosed:    conversation.ErrGroupChatClosed,
		conversation.FailureGroupNotBound:      conversation.ErrGroupNotBound,
		conversation.FailureDirectChatNotBound: conversation.ErrChatNotBound,
		conversation.FailureChatDisabled:       conversation.ErrChatDisabled,
		conversation.FailureThreadRebound:      conversation.ErrThreadRebound,
		conversation.FailureChatNotAllowlisted: conversation.ErrChatNotAllowlisted,
		conversation.FailurePrincipalForbidden: conversation.ErrForbidden,
		"unknown":                              conversation.ErrForbidden,
	} {
		got := conversation.RejectionError(code)
		if !errors.Is(got, want) || !conversation.IsRejection(got) {
			t.Fatalf("conversation.RejectionError(%q)=%v want %v", code, got, want)
		}
	}
	if conversation.IsRejection(conversation.ErrInvalid) || conversation.IsRejection(errors.New("transport")) {
		t.Fatal("a non-rejection error was classified as a rejection")
	}
}

// failingOutbox fails every outbox write with a storage error.
type failingOutbox struct {
	*conversationtest.MemoryRepository
	err error
}

func (repository failingOutbox) EnqueueOutbox(context.Context, conversation.Outbox) (conversation.Outbox, error) {
	return conversation.Outbox{}, repository.err
}

// A refusal whose reply cannot be queued returns the storage error instead of
// the rejection, so the provider retries and the member is still answered.
func TestRejectionReplyOutageIsReturned(t *testing.T) {
	outage := errors.New("outbox is down")
	now := time.Now().UTC()
	for name, setup := range map[string]func(*testing.T, *conversationtest.MemoryRepository, *conversation.Application){
		"not bound": func(*testing.T, *conversationtest.MemoryRepository, *conversation.Application) {},
		"disabled": func(t *testing.T, repository *conversationtest.MemoryRepository, _ *conversation.Application) {
			if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", UserID: "user-a", WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", Enabled: false, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
				t.Fatal(err)
			}
		},
		"not allowlisted": func(t *testing.T, repository *conversationtest.MemoryRepository, application *conversation.Application) {
			putDirect(t, repository, "user-a")
			application.SetChatAllowlist(nil)
		},
		"forbidden": func(t *testing.T, repository *conversationtest.MemoryRepository, _ *conversation.Application) {
			putDirect(t, repository, "user-other")
		},
	} {
		t.Run(name, func(t *testing.T) {
			memory := conversationtest.NewMemoryRepository()
			application, submitter := newTestApplication(t, failingOutbox{MemoryRepository: memory, err: outage})
			setup(t, memory, application)
			if _, err := application.HandleInbound(t.Context(), testEvent("tenant-a", "event-1", "message-1")); !errors.Is(err, outage) || submitter.calls != 0 {
				t.Fatalf("calls=%d err=%v", submitter.calls, err)
			}
		})
	}
}
