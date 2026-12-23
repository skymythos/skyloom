package application

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	botgovernance "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/governance"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
)

// 私聊只提交到绑定用户的 Agent Session。
func TestLarkSubmitTurnRequestUsesTheLinkedAgentSession(t *testing.T) {
	t.Parallel()
	direct := larkSubmitTurnRequest(conversation.WorkspaceAgentSubmission{Origin: conversation.SubmissionOriginDirect, UserID: "user-a", WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", ConversationID: "chat-1", Text: "hi", IdempotencyKey: "k"})
	if direct.ConversationType != workspaceagent.ConversationTypeAgentSession || direct.AgentBotID != "agent-bot-a" || direct.WorkspaceID != "workspace-a" || direct.ConversationID != "chat-1" || direct.Text != "hi" || direct.IdempotencyKey != "k" {
		t.Fatalf("direct request=%#v", direct)
	}
	// An unset origin keeps the direct contract.
	if legacy := larkSubmitTurnRequest(conversation.WorkspaceAgentSubmission{AgentBotID: "agent-bot-a"}); legacy.ConversationType != workspaceagent.ConversationTypeAgentSession || legacy.AgentBotID != "agent-bot-a" {
		t.Fatalf("legacy request=%#v", legacy)
	}
}

func larkBindingRequest(t *testing.T, principal iam.Principal, body string) *http.Request {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/lark/chat-binding-save", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	return request.WithContext(iam.WithPrincipal(request.Context(), principal))
}

func larkBindingStatus(t *testing.T, handler larkChannelHTTP, principal iam.Principal, body string) (int, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.PutChatBinding(recorder, larkBindingRequest(t, principal, body))
	return recorder.Code, recorder.Body.String()
}

func TestPutChatBindingProtectsExistingBindings(t *testing.T) {
	t.Parallel()
	repository := conversationtest.NewMemoryRepository()
	handler := larkChannelHTTP{repository: repository, provider: "lark", tenantID: "tenant-a"}
	member := iam.Principal{SubjectID: "user-member", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-a"}}
	otherMember := iam.Principal{SubjectID: "user-other", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-a"}}
	manager := iam.Principal{SubjectID: "user-manager", Status: iam.UserActive, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", ChatType: conversation.ChatTypeGroup, WorkspaceID: "workspace-a", Enabled: true, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", UserID: "user-member", WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", Enabled: true, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	// A direct save can never overwrite a group binding, not even by a manager.
	for _, principal := range []iam.Principal{member, manager} {
		if status, body := larkBindingStatus(t, handler, principal, `{"workspaceId":"workspace-a","externalChatId":"group-1","agentBotId":"agent-bot-a"}`); status != http.StatusConflict || !strings.Contains(body, "lark_chat_binding_conflict") {
			t.Fatalf("direct over group by %s: status=%d body=%s", principal.SubjectID, status, body)
		}
	}
	// A group save over an existing group binding requires management rights.
	if status, body := larkBindingStatus(t, handler, member, `{"workspaceId":"workspace-a","externalChatId":"group-1","chatType":"group"}`); status != http.StatusForbidden || !strings.Contains(body, "lark_chat_binding_forbidden") {
		t.Fatalf("group over group by member: status=%d body=%s", status, body)
	}
	// Changing another user's direct binding requires management rights.
	if status, body := larkBindingStatus(t, handler, otherMember, `{"workspaceId":"workspace-a","externalChatId":"chat-1","agentBotId":"agent-bot-b"}`); status != http.StatusForbidden || !strings.Contains(body, "lark_chat_binding_forbidden") {
		t.Fatalf("direct over other user's direct: status=%d body=%s", status, body)
	}
	// A group body must not carry an AgentBot: a group is a flow result destination.
	if status, body := larkBindingStatus(t, handler, manager, `{"workspaceId":"workspace-a","externalChatId":"group-2","chatType":"group","agentBotId":"agent-bot-x"}`); status != http.StatusBadRequest || !strings.Contains(body, "lark_chat_binding_invalid") {
		t.Fatalf("group body with agentBotId: status=%d body=%s", status, body)
	}
	// The cross-Workspace rule still applies before any type check.
	foreign := iam.Principal{SubjectID: "user-foreign", Status: iam.UserActive, Memberships: []iam.Membership{{WorkspaceID: "workspace-b", Role: iam.WorkspaceAdmin}}}
	if status, body := larkBindingStatus(t, handler, foreign, `{"workspaceId":"workspace-b","externalChatId":"group-1","chatType":"group"}`); status != http.StatusConflict || !strings.Contains(body, "lark_chat_binding_conflict") {
		t.Fatalf("cross-workspace: status=%d body=%s", status, body)
	}
	if saved, err := repository.GetChatBinding(t.Context(), "lark", "tenant-a", "group-1"); err != nil || saved.Revision != 1 || saved.UpdatedBy != "" {
		t.Fatalf("group binding was modified: %#v err=%v", saved, err)
	}
}

// 群绑定属于工作区，由工作区管理员创建，成员不能创建。已退役的助手字段被拒绝。
func TestPutChatBindingSavesAGroupForTheWorkspace(t *testing.T) {
	t.Parallel()
	manager := iam.Principal{SubjectID: "00000000-0000-4000-8000-00000000000a", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	member := iam.Principal{SubjectID: "00000000-0000-4000-8000-00000000000b", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-a"}}
	handler, _ := newGovernedLarkHandler(t)
	body := `{"workspaceId":"workspace-a","externalChatId":"group-flows","chatType":"group"}`
	if status, response := larkBindingStatus(t, handler, member, body); status != http.StatusForbidden || !strings.Contains(response, "lark_chat_binding_forbidden") {
		t.Fatalf("member: status=%d body=%s", status, response)
	}
	if status, response := larkBindingStatus(t, handler, manager, body); status != http.StatusOK {
		t.Fatalf("manager: status=%d body=%s", status, response)
	}
	saved, err := handler.repository.GetChatBinding(t.Context(), "lark", "tenant-a", "group-flows")
	if err != nil || !saved.IsGroup() || !saved.Enabled || saved.UserID != "" || saved.WorkspaceID != "workspace-a" || saved.UpdatedBy != manager.SubjectID {
		t.Fatalf("saved=%#v err=%v", saved, err)
	}
	if status, response := larkBindingStatus(t, handler, manager, `{"workspaceId":"workspace-a","externalChatId":"group-flows","chatType":"group","agentCoworkId":"acw-1"}`); status != http.StatusBadRequest || !strings.Contains(response, "lark_chat_binding_invalid") {
		t.Fatalf("retired assistant field: status=%d body=%s", status, response)
	}
}

func TestPutChatBindingDecodesStrictly(t *testing.T) {
	t.Parallel()
	handler := larkChannelHTTP{repository: conversationtest.NewMemoryRepository(), provider: "lark", tenantID: "tenant-a"}
	member := iam.Principal{SubjectID: "user-member", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-a"}}
	if status, body := larkBindingStatus(t, handler, member, `{"workspaceId":"workspace-a","externalChatId":"chat-1","agentBotId":"agent-bot-a","unknown":1}`); status != http.StatusBadRequest || !strings.Contains(body, "lark_chat_binding_invalid") {
		t.Fatalf("unknown field: status=%d body=%s", status, body)
	}
	if status, body := larkBindingStatus(t, handler, member, `{"workspaceId":"workspace-a","externalChatId":"chat-1","agentBotId":"`+strings.Repeat("x", 40<<10)+`"}`); status != http.StatusRequestEntityTooLarge || !strings.Contains(body, "lark_chat_binding_invalid") {
		t.Fatalf("oversized body: status=%d body=%s", status, body)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/lark/chat-binding-delete", strings.NewReader(`not json`))
	request.Header.Set("Content-Type", "application/json")
	handler.DeleteChatBinding(recorder, request.WithContext(iam.WithPrincipal(request.Context(), member)))
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "lark_chat_binding_invalid") {
		t.Fatalf("delete with bad JSON: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

// stubAllowlist is the stored chat allowlist policy of one Workspace.
type stubAllowlist struct {
	enforced bool
	entries  map[string]bool
}

func (a *stubAllowlist) AllowlistEntryExists(_ context.Context, _, _, externalChatID string) (bool, error) {
	return a.entries[externalChatID], nil
}

func (a *stubAllowlist) GetPolicy(_ context.Context, workspaceID string) (botgovernance.WorkspacePolicy, error) {
	return botgovernance.WorkspacePolicy{WorkspaceID: workspaceID, EnforceChatAllowlist: a.enforced}, nil
}

func newGovernedLarkHandler(t *testing.T) (larkChannelHTTP, *stubAllowlist) {
	t.Helper()
	allowlist := &stubAllowlist{entries: map[string]bool{}}
	governance, err := botgovernance.New(allowlist)
	if err != nil {
		t.Fatal(err)
	}
	return larkChannelHTTP{repository: conversationtest.NewMemoryRepository(), governance: governance, provider: "lark", tenantID: "tenant-a"}, allowlist
}

// With the allowlist enforced, a chat outside it cannot be bound at all.
func TestPutChatBindingRequiresTheChatAllowlist(t *testing.T) {
	t.Parallel()
	manager := iam.Principal{SubjectID: "00000000-0000-4000-8000-00000000000a", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	handler, allowlist := newGovernedLarkHandler(t)
	allowlist.enforced, allowlist.entries["group-allowed"] = true, true
	if status, response := larkBindingStatus(t, handler, manager, `{"workspaceId":"workspace-a","externalChatId":"group-blocked","chatType":"group"}`); status != http.StatusForbidden || !strings.Contains(response, "lark_chat_not_allowlisted") {
		t.Fatalf("blocked group: status=%d body=%s", status, response)
	}
	if status, response := larkBindingStatus(t, handler, manager, `{"workspaceId":"workspace-a","externalChatId":"group-allowed","chatType":"group"}`); status != http.StatusOK {
		t.Fatalf("allowed group: status=%d body=%s", status, response)
	}
}

// conflictingBindingRepository answers every save with a revision conflict, as
// a concurrent administrative write does.
type conflictingBindingRepository struct {
	*conversationtest.MemoryRepository
}

func (conflictingBindingRepository) PutChatBinding(context.Context, conversation.ChatBinding, uint64) error {
	return conversation.ErrConflict
}

// Saving a binding is a compare-and-swap: the handler guards on the revision it
// read, and a caller that sends its own revision is checked against the stored
// one. A blind upsert used to let the later of two concurrent saves discard the
// earlier one without telling anybody.
func TestPutChatBindingRefusesAStaleRevision(t *testing.T) {
	t.Parallel()
	manager := iam.Principal{SubjectID: "00000000-0000-4000-8000-00000000000a", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	handler, _ := newGovernedLarkHandler(t)
	save := func(revision string) (int, string) {
		t.Helper()
		return larkBindingStatus(t, handler, manager, `{"workspaceId":"workspace-a","externalChatId":"group-1","chatType":"group"`+revision+`}`)
	}
	if status, body := save(`,"revision":0`); status != http.StatusOK {
		t.Fatalf("create: status=%d body=%s", status, body)
	}
	// A create over an existing binding is refused instead of replacing it.
	if status, body := save(`,"revision":0`); status != http.StatusConflict || !strings.Contains(body, "lark_chat_binding_conflict") {
		t.Fatalf("second create: status=%d body=%s", status, body)
	}
	if status, body := save(`,"revision":1`); status != http.StatusOK {
		t.Fatalf("update: status=%d body=%s", status, body)
	}
	saved, err := handler.repository.GetChatBinding(t.Context(), "lark", "tenant-a", "group-1")
	if err != nil || saved.Revision != 2 {
		t.Fatalf("saved=%#v err=%v", saved, err)
	}
	// The same revision a second time is the losing writer of two concurrent
	// saves: it is told, not silently applied.
	if status, body := save(`,"revision":1`); status != http.StatusConflict || !strings.Contains(body, "lark_chat_binding_conflict") {
		t.Fatalf("stale update: status=%d body=%s", status, body)
	}
	// A caller that sends no revision still works: the handler guards on the
	// revision it just read.
	if status, body := save(""); status != http.StatusOK {
		t.Fatalf("update without revision: status=%d body=%s", status, body)
	}
	if saved, err = handler.repository.GetChatBinding(t.Context(), "lark", "tenant-a", "group-1"); err != nil || saved.Revision != 3 {
		t.Fatalf("saved=%#v err=%v", saved, err)
	}
	// A conflict the store reports (the row changed between the read and the
	// write) becomes 409 instead of a 500.
	racing := handler
	racing.repository = conflictingBindingRepository{MemoryRepository: conversationtest.NewMemoryRepository()}
	if status, body := larkBindingStatus(t, racing, manager, `{"workspaceId":"workspace-a","externalChatId":"group-2","chatType":"group"}`); status != http.StatusConflict || !strings.Contains(body, "lark_chat_binding_conflict") {
		t.Fatalf("store conflict: status=%d body=%s", status, body)
	}
}
