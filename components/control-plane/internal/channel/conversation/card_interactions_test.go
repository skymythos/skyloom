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

type cardActor struct {
	testPrincipal
	manager bool
}

func (p cardActor) CanManageWorkspace(id string) bool { return p.manager && p.CanAccessWorkspace(id) }

type cardIdentities map[string]conversation.Principal

func (r cardIdentities) ResolveExternalIdentity(_ context.Context, ref conversation.ExternalIdentityRef) (conversation.Principal, error) {
	p, ok := r[ref.Subject]
	if !ok {
		return nil, conversation.ErrForbidden
	}
	return p, nil
}

type cardJobFixture struct {
	target  conversation.CardTarget
	jobs    map[string]conversation.CardActionJob
	digests map[string]string
	states  map[string]string
}

func (s *cardJobFixture) FindCardTarget(_ context.Context, e conversation.CardActionEvent) (conversation.CardTarget, error) {
	if e.ExternalMessageID != "card-message" {
		return conversation.CardTarget{}, conversation.ErrNotFound
	}
	return s.target, nil
}
func (s *cardJobFixture) EnqueueCardAction(_ context.Context, j conversation.CardActionJob, d string, _ time.Time) error {
	if old, ok := s.digests[j.ID]; ok {
		if old != d {
			return conversation.ErrIdempotencyConflict
		}
		return nil
	}
	s.jobs[j.ID] = j
	s.digests[j.ID] = d
	s.states[j.ID] = "queued"
	return nil
}
func (s *cardJobFixture) ClaimCardActions(_ context.Context, _, _ string, _ time.Time, _ int) ([]conversation.CardActionJob, error) {
	v := []conversation.CardActionJob{}
	for id, j := range s.jobs {
		if s.states[id] != "queued" {
			continue
		}
		j.Attempts++
		s.jobs[id] = j
		s.states[id] = "running"
		v = append(v, j)
	}
	return v, nil
}
func (s *cardJobFixture) FinishCardAction(_ context.Context, j conversation.CardActionJob, state string, _ time.Time) error {
	s.states[j.ID] = state
	return nil
}

type cardExecutorFixture struct {
	calls int
	actor string
}

func (e *cardExecutorFixture) ExecuteCardAction(_ context.Context, _ conversation.CardTarget, a conversation.AuthorizedActor, _ conversation.CardActionJob) error {
	e.calls++
	e.actor = a.UserID
	return nil
}

// cardActionFixture serves a card of alice's personal direct chat. The chat
// binding names alice as its user; bob and admin can access the Workspace but
// do not own the chat.
func cardActionFixture(t *testing.T) (*conversation.CardActions, *cardJobFixture, *cardExecutorFixture, conversation.CardActionEvent, cardIdentities) {
	t.Helper()
	repository := conversationtest.NewMemoryRepository()
	app, _ := newTestApplication(t, repository)
	now := time.Now().UTC()
	if err := repository.PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ChatType: conversation.ChatTypeDirect, UserID: "alice", WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", Enabled: true, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	identities := cardIdentities{}
	for _, name := range []string{"alice", "bob", "admin"} {
		identities[name] = cardActor{testPrincipal: testPrincipal{id: name, active: true, workspaces: map[string]bool{"workspace-a": true}}, manager: name == "admin"}
	}
	conversation.SetIdentities(app, identities)
	store := &cardJobFixture{target: conversation.CardTarget{Locator: conversation.ThreadLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ExternalThreadID: "thread-1"}, ConversationID: "conversation-1", TurnID: "turn-1", UserID: "alice", WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", SenderExternalID: "alice"}, jobs: map[string]conversation.CardActionJob{}, digests: map[string]string{}, states: map[string]string{}}
	store.target.Card = &conversation.ProgressCard{TurnStatus: "running", Permission: &conversation.CardPermission{ID: "permission-1", Options: []conversation.CardPermissionOption{{ID: "allow_once"}, {ID: "reject_once"}}}}
	executor := &cardExecutorFixture{}
	actions, err := conversation.NewCardActions(app, store, executor, "lark", "tenant-a")
	if err != nil {
		t.Fatal(err)
	}
	event := conversation.CardActionEvent{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ExternalMessageID: "card-message", SenderExternalID: "alice", EventID: "click-1", Action: conversation.CardAction{Action: "cancel", TurnID: "turn-1", ConversationID: "conversation-1", ExternalThreadID: "thread-1"}}
	return actions, store, executor, event, identities
}

// Only the chat's own member may act on its cards. A Workspace manager has no
// extra right in another member's personal chat.
func TestCardActionsEnforceOperatorAndApprovalRoles(t *testing.T) {
	for _, tc := range []struct {
		name, actor, action string
		allowed             bool
	}{{"owner cancels", "alice", "cancel", true}, {"other cannot cancel", "bob", "cancel", false}, {"admin cannot cancel", "admin", "cancel", false}, {"owner approves", "alice", "permission", true}, {"admin cannot approve", "admin", "permission", false}, {"unknown denied", "stranger", "cancel", false}} {
		t.Run(tc.name, func(t *testing.T) {
			a, store, exec, event, _ := cardActionFixture(t)
			event.SenderExternalID = tc.actor
			event.Action.Action = tc.action
			if tc.action == "permission" {
				event.Action.RequestID = "permission-1"
				event.Action.OptionID = "allow_once"
			}
			err := a.HandleCardAction(t.Context(), event)
			if tc.allowed {
				if err != nil {
					t.Fatal(err)
				}
				if exec.calls != 0 {
					t.Fatal("callback must persist before execution")
				}
				if err = conversation.RunOnceCardActions(t.Context(), a); err != nil {
					t.Fatal(err)
				}
				if exec.calls != 1 {
					t.Fatalf("calls=%d", exec.calls)
				}
			} else if err == nil || len(store.jobs) > 0 {
				t.Fatalf("denied action enqueued: %v", err)
			}
		})
	}
}

func TestCardActionsRejectForgedLocators(t *testing.T) {
	for _, field := range []string{"tenant", "chat", "message", "turn", "conversation", "thread"} {
		t.Run(field, func(t *testing.T) {
			a, s, _, e, _ := cardActionFixture(t)
			switch field {
			case "tenant":
				e.TenantID = "other"
			case "chat":
				e.ExternalChatID = "other"
			case "message":
				e.ExternalMessageID = "other"
			case "turn":
				e.Action.TurnID = "other"
			case "conversation":
				e.Action.ConversationID = "other"
			case "thread":
				e.Action.ExternalThreadID = "other"
			}
			if err := a.HandleCardAction(t.Context(), e); err == nil || len(s.jobs) != 0 {
				t.Fatalf("forged locator accepted: %v", err)
			}
		})
	}
}

func TestCardActionsRevalidateRevocationBeforeExecution(t *testing.T) {
	a, s, exec, e, identities := cardActionFixture(t)
	if err := a.HandleCardAction(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	delete(identities, "alice")
	if err := conversation.RunOnceCardActions(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if exec.calls != 0 || s.states[conversation.CardActionKey(e)] != "rejected" {
		t.Fatalf("revoked queued operation executed: %d %#v", exec.calls, s.states)
	}
}

func TestCardActionsDeduplicateAndRejectChangedApproval(t *testing.T) {
	a, s, exec, e, _ := cardActionFixture(t)
	e.Action.Action = "permission"
	e.Action.RequestID = "p1"
	s.target.Card.Permission.ID = "p1"
	e.Action.OptionID = "allow_once"
	if err := a.HandleCardAction(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	e.EventID = "provider-retry"
	if err := a.HandleCardAction(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	e.Action.OptionID = "reject_once"
	if err := a.HandleCardAction(t.Context(), e); !errors.Is(err, conversation.ErrIdempotencyConflict) {
		t.Fatalf("changed approval=%v", err)
	}
	if len(s.jobs) != 1 {
		t.Fatalf("jobs=%d", len(s.jobs))
	}
	if err := conversation.RunOnceCardActions(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if err := conversation.RunOnceCardActions(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if exec.calls != 1 {
		t.Fatalf("approval executions=%d", exec.calls)
	}
}

func TestCardActionsInvalidFormDoesNotConsumeAnswer(t *testing.T) {
	a, s, _, event, _ := cardActionFixture(t)
	s.target.Card.Question = &conversation.CardQuestion{ID: "q1", Source: "durable", Revision: 2, Schema: json.RawMessage(`{"type":"object","properties":{"count":{"type":"integer","minimum":1}},"required":["count"]}`)}
	event.Action = conversation.CardAction{Action: "answer", TurnID: "turn-1", ConversationID: "conversation-1", ExternalThreadID: "thread-1", QuestionID: "q1", QuestionSource: "durable", ExpectedRevision: 2, Answers: json.RawMessage(`{"count":"bad"}`)}
	if err := a.HandleCardAction(t.Context(), event); !errors.Is(err, conversation.ErrInvalid) || len(s.jobs) != 0 {
		t.Fatalf("invalid form consumed answer: %v", err)
	}
	event.Action.Answers = json.RawMessage(`{"count":"3"}`)
	if err := a.HandleCardAction(t.Context(), event); err != nil || len(s.jobs) != 1 {
		t.Fatalf("corrected form refused: %v", err)
	}
}

func TestCardActionsRejectReboundExecutionIdentity(t *testing.T) {
	a, s, _, e, _ := cardActionFixture(t)
	s.target.AgentBotID = "previous-agent-bot"
	if err := a.HandleCardAction(t.Context(), e); !errors.Is(err, conversation.ErrThreadRebound) {
		t.Fatalf("rebound card=%v", err)
	}
}

// The clicking member must be the sender of the message that started the
// Turn, even when the chat binding authorizes them.
func TestCardActionsRequireTheOriginalSender(t *testing.T) {
	a, s, _, e, _ := cardActionFixture(t)
	s.target.SenderExternalID = "alice-old-account"
	if err := a.HandleCardAction(t.Context(), e); !errors.Is(err, conversation.ErrForbidden) || len(s.jobs) != 0 {
		t.Fatalf("foreign sender card=%v jobs=%d", err, len(s.jobs))
	}
}

// A card in a group chat is refused: a group binding authorizes no member.
func TestCardActionsRefuseGroupChats(t *testing.T) {
	a, s, _, e, _ := cardActionFixture(t)
	now := time.Now().UTC()
	if err := conversation.ApplicationRepository(a).PutChatBinding(t.Context(), conversation.ChatBinding{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "group-1", ChatType: conversation.ChatTypeGroup, WorkspaceID: "workspace-a", Enabled: true, CreatedAt: now, UpdatedAt: now}, 0); err != nil {
		t.Fatal(err)
	}
	s.target.Locator.ExternalChatID = "group-1"
	e.ExternalChatID = "group-1"
	if err := a.HandleCardAction(t.Context(), e); !errors.Is(err, conversation.ErrGroupNotBound) || len(s.jobs) != 0 {
		t.Fatalf("group card=%v jobs=%d", err, len(s.jobs))
	}
}

func TestPostgresCardActionInboxScopesClaimsAndFencesLeases(t *testing.T) {
	r, _, _, _, _ := newPostgresLarkFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()
	job := conversation.CardActionJob{ID: "action-1", Event: conversation.CardActionEvent{Provider: "lark", TenantID: "tenant-1"}}
	if err := r.EnqueueCardAction(ctx, job, "digest-1", now); err != nil {
		t.Fatal(err)
	}
	if err := r.EnqueueCardAction(ctx, job, "digest-1", now); err != nil {
		t.Fatal(err)
	}
	if err := r.EnqueueCardAction(ctx, job, "digest-2", now); !errors.Is(err, conversation.ErrIdempotencyConflict) {
		t.Fatalf("conflict=%v", err)
	}
	if jobs, err := r.ClaimCardActions(ctx, "feishu", "tenant-1", now, 10); err != nil || len(jobs) != 0 {
		t.Fatalf("cross-provider claim=%#v %v", jobs, err)
	}
	jobs, err := r.ClaimCardActions(ctx, "lark", "tenant-1", now, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("claim=%#v %v", jobs, err)
	}
	stale := jobs[0]
	stale.LeaseToken = "stale"
	if err = r.FinishCardAction(ctx, stale, "completed", now); !errors.Is(err, conversation.ErrLeaseLost) {
		t.Fatalf("stale lease=%v", err)
	}
	if err = r.FinishCardAction(ctx, jobs[0], "completed", now); err != nil {
		t.Fatal(err)
	}
	if jobs, err = r.ClaimCardActions(ctx, "lark", "tenant-1", now.Add(time.Hour), 10); err != nil || len(jobs) != 0 {
		t.Fatalf("terminal claimed=%#v %v", jobs, err)
	}
}

func TestPostgresChannelOutboxNeverClaimsAnotherProvider(t *testing.T) {
	r, _, _, _, _ := newPostgresLarkFixture(t)
	now := time.Now().UTC()
	for _, provider := range []string{"lark", "feishu"} {
		raw, _ := json.Marshal(conversation.OutboxPayload{Provider: provider, TenantID: "tenant-1", ExternalChatID: "chat"})
		_, err := r.EnqueueOutbox(t.Context(), conversation.Outbox{ID: provider, DedupeKey: provider, Kind: conversation.OutboxKindTurnRejected, Payload: raw, State: conversation.OutboxQueued, AvailableAt: now, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			t.Fatal(err)
		}
	}
	items, err := r.ClaimChannelOutbox(t.Context(), "lark-worker", now, time.Minute, 10, "lark", "tenant-1")
	if err != nil || len(items) != 1 || items[0].ID != "lark" {
		t.Fatalf("lark claims=%#v %v", items, err)
	}
	items, err = r.ClaimChannelOutbox(t.Context(), "feishu-worker", now, time.Minute, 10, "feishu", "tenant-1")
	if err != nil || len(items) != 1 || items[0].ID != "feishu" {
		t.Fatalf("feishu claims=%#v %v", items, err)
	}
}

func TestPostgresCardTargetUsesDeliveredMessageAndDurableSnapshot(t *testing.T) {
	r, _, _, _, _ := newPostgresLarkFixture(t)
	now := time.Now().UTC()
	ctx := t.Context()
	bind(t, r, "tenant-a", "user-a")
	m := conversation.MessageBinding{Provider: "lark", TenantID: "tenant-a", ExternalMessageID: "input-message", EventID: "event", ExternalChatID: "chat-1", ExternalThreadID: "thread-1", ConversationID: "conversation-user-a", UserID: "user-a", WorkspaceID: "workspace-a", AgentBotID: "agent-bot-a", SenderExternalID: "sender-a", SubmitKey: "submit-card-test", State: conversation.MessagePending, CreatedAt: now, UpdatedAt: now}
	if _, err := r.BeginMessage(ctx, m); err != nil {
		t.Fatal(err)
	}
	if _, err := r.CompleteMessage(ctx, m.Provider, m.TenantID, m.ExternalMessageID, m.ConversationID, "turn-card-test", now); err != nil {
		t.Fatal(err)
	}
	snapshot := conversation.ProgressSnapshot{Locator: conversation.ThreadLocator{Provider: m.Provider, TenantID: m.TenantID, ExternalChatID: m.ExternalChatID, ExternalThreadID: m.ExternalThreadID}, ConversationID: m.ConversationID, TurnID: "turn-card-test", Card: conversation.ProgressCard{TurnStatus: "running", Answer: "persisted reply"}}
	if _, _, err := r.UpsertProgress(ctx, snapshot, now, 0); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordProgressCardMessageID(ctx, snapshot.Key(), "delivered-card", now); err != nil {
		t.Fatal(err)
	}
	e := conversation.CardActionEvent{Provider: m.Provider, TenantID: m.TenantID, ExternalChatID: m.ExternalChatID, ExternalMessageID: "delivered-card", Action: conversation.CardAction{TurnID: snapshot.TurnID}}
	target, err := r.FindCardTarget(ctx, e)
	if err != nil || target.Card == nil || target.Card.Answer != "persisted reply" || target.SenderExternalID != "sender-a" {
		t.Fatalf("target=%#v err=%v", target, err)
	}
	e.ExternalMessageID = "copied-card"
	if _, err = r.FindCardTarget(ctx, e); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("copied card accepted: %v", err)
	}
}
