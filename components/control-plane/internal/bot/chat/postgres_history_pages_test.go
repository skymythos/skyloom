package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
)

func TestPostgresHistoryRejectsForeignSourcesAndCanceledReads(t *testing.T) {
	f := newHostedHistoryFixture(t, 5)
	other, err := f.service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{UserID: f.user, WorkspaceID: f.workspace, ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: "other", IdempotencyKey: "other-conversation", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []api.HistoryQuery{{MessageID: other.Message.ID}, {TurnID: other.Turn.ID}} {
		if _, err = f.repository.GetConversationPage(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, query); !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatalf("foreign source exposed: %v", err)
		}
	}
	if _, err = f.repository.GetConversationPage(t.Context(), "00000000-0000-4000-8000-000000000999", f.workspace, f.accepted.Conversation.ID, api.HistoryQuery{}); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign owner exposed: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = f.repository.GetConversationPage(ctx, f.user, f.workspace, f.accepted.Conversation.ID, api.HistoryQuery{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read=%v", err)
	}
	query := api.EventHistoryQuery{ThroughCursor: f.page(t, api.HistoryQuery{}).History.SnapshotCursor, TurnIDs: []string{other.Turn.ID}}
	page, err := f.repository.GetConversationEventHistory(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, query)
	if err != nil || len(page.Events) != 0 || page.HasMore {
		t.Fatalf("foreign Turn filter crossed conversation: %+v %v", page, err)
	}
}

func TestPostgresHistoryBudgetIncludesRecoveredContent(t *testing.T) {
	f := newHostedHistoryFixture(t, 3)
	text := strings.Repeat("x", 1200<<10)
	for _, id := range []string{"budget-a", "budget-b"} {
		_, err := f.repository.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_chat_messages(id,conversation_id,role,text,created_at,delivered_at) VALUES($1,$2,'assistant',$3,now()+interval '3 hours',now()+interval '3 hours')`, id, f.accepted.Conversation.ID, text)
		if err != nil {
			t.Fatal(err)
		}
	}
	page := f.page(t, api.HistoryQuery{})
	if len(page.History.PageMessageIDs) != 1 || !page.History.HasOlderMessages {
		t.Fatalf("post-projection budget ignored: %+v", page.History)
	}
	raw, err := json.Marshal(page.Messages)
	if err != nil || len(raw) > workspaceagent.HostedHistoryPageBytes {
		t.Fatalf("encoded page bytes=%d: %v", len(raw), err)
	}
	older := f.page(t, api.HistoryQuery{Before: page.History.NextBefore})
	if older.History.PageMessageIDs[len(older.History.PageMessageIDs)-1] == page.History.PageMessageIDs[0] {
		t.Fatal("trimmed page cursor repeated message")
	}
}

func TestPostgresHistoryAssistantChatGetConversationPageCommits(t *testing.T) {
	r, _, workspace, user := newPostgresFixture(t, "assistant-chat-history")
	s, err := workspaceagent.New(r)
	if err != nil {
		t.Fatal(err)
	}
	started, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		UserID: user, WorkspaceID: workspace, ConversationType: workspaceagent.ConversationTypeAssistantChat,
		Text: "帮我创建受管 Agent", IdempotencyKey: "rc-page-1",
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if err != nil {
		t.Fatalf("StartTurn assistant_chat: %v", err)
	}
	_, err = r.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_chat_messages(id,conversation_id,role,text,created_at,delivered_at) VALUES('rc-assistant-1',$1,'assistant','草稿已准备',now()+interval '1 second',now()+interval '1 second')`, started.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := s.GetConversationPage(t.Context(), user, workspace, started.Conversation.ID, api.HistoryQuery{Limit: 50})
	if err != nil {
		t.Fatalf("GetConversationPage assistant_chat failed: %v", err)
	}
	if detail.Conversation.ID != started.Conversation.ID || detail.Conversation.StickyRecipient != nil {
		t.Fatalf("unexpected assistant_chat conversation detail: %+v", detail.Conversation)
	}
}

type hostedHistoryFixture struct {
	repository      *workspaceagent.PostgresRepository
	service         *workspaceagent.Service
	accepted        workspaceagent.Acceptance
	user, workspace string
}

func newHostedHistoryFixture(t *testing.T, count int) hostedHistoryFixture {
	t.Helper()
	r, _, workspace, user := newPostgresFixture(t, "hosted-history")
	s, err := workspaceagent.New(r)
	if err != nil {
		t.Fatal(err)
	}
	q, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{UserID: user, WorkspaceID: workspace, ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: "旧活跃源消息", IdempotencyKey: "active-source", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	_, err = r.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_chat_messages(id,conversation_id,role,text,created_at,delivered_at)
 SELECT 'history-'||lpad(i::text,5,'0'),$1,'user',i::text,$2::timestamptz+(i/2)*interval '1 microsecond',$2::timestamptz+(i/2)*interval '1 microsecond' FROM generate_series(1,$3::integer) i`, q.Conversation.ID, at, count)
	if err != nil {
		t.Fatal(err)
	}
	return hostedHistoryFixture{r, s, q, user, workspace}
}

func (f hostedHistoryFixture) page(t *testing.T, query api.HistoryQuery) workspaceagent.ConversationDetail {
	t.Helper()
	detail, err := f.service.GetConversationPage(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, query)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

func TestPostgresHistoryPagesAreBoundedAndKeepActiveSources(t *testing.T) {
	f := newHostedHistoryFixture(t, 120)
	seen, query := map[string]bool{}, api.HistoryQuery{Limit: 10}
	for index := 0; ; index++ {
		page := f.page(t, query)
		if page.History == nil || len(page.History.PageMessageIDs) > 10 || len(page.Messages) > 11 || len(page.Turns) != 1 || page.Turns[0].ID != f.accepted.Turn.ID {
			t.Fatalf("unbounded/missing active: messages=%d turns=%d history=%+v", len(page.Messages), len(page.Turns), page.History)
		}
		if page.History.EventsComplete || len(page.Events) != 0 || page.History.SnapshotCursor == 0 {
			t.Fatalf("history incorrectly complete: %+v", page.History)
		}
		for _, id := range page.History.PageMessageIDs {
			if seen[id] {
				t.Fatalf("repeated %s", id)
			}
			seen[id] = true
		}
		if !page.History.HasOlderMessages {
			break
		}
		if index > 20 || page.History.NextBefore == nil {
			t.Fatal("cursor failed to advance")
		}
		query.Before = page.History.NextBefore
	}
	if len(seen) != 120 {
		t.Fatalf("paged %d/120", len(seen))
	}
	full, err := f.repository.GetConversation(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID)
	if err != nil || len(full.Messages) != 120 || full.History != nil {
		t.Fatalf("legacy get changed: %d %v", len(full.Messages), err)
	}
	local := &workspaceagent.LocalConversationRepository{PostgresRepository: f.repository}
	page, err := local.GetConversationPage(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, api.HistoryQuery{Limit: 10})
	if err != nil || page.History == nil || len(page.History.PageMessageIDs) != 10 {
		t.Fatalf("hosted routing still full fallback: %+v %v", page.History, err)
	}
}

func TestPostgresHistoryLocatorsAndLargeMessages(t *testing.T) {
	f := newHostedHistoryFixture(t, 120)
	page := f.page(t, api.HistoryQuery{Limit: 10, MessageID: "history-00055"})
	if page.History.PageMessageIDs[9] != "history-00055" || page.History.NextBefore.ID != "history-00046" || !page.History.HasNewerMessages {
		t.Fatalf("message locator=%+v", page.History)
	}
	page = f.page(t, api.HistoryQuery{TurnID: f.accepted.Turn.ID})
	if !page.History.HasNewerMessages || !containsMessageID(page.Messages, f.accepted.Message.ID) {
		t.Fatalf("undelivered Turn source not located: %+v", page.History)
	}
	large := strings.Repeat("x", workspaceagent.HostedHistoryPageBytes+1)
	_, err := f.repository.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_chat_messages(id,conversation_id,role,text,created_at,delivered_at) VALUES('large-history',$1,'assistant',$2,now()+interval '2 hours',now()+interval '2 hours')`, f.accepted.Conversation.ID, large)
	if err != nil {
		t.Fatal(err)
	}
	page = f.page(t, api.HistoryQuery{})
	if len(page.History.PageMessageIDs) != 1 || page.History.NextBefore.ID != "large-history" || page.Messages[len(page.Messages)-1].Text != large {
		t.Fatalf("large body truncated: %+v", page.History)
	}
	for _, query := range []api.HistoryQuery{{MessageID: "missing"}, {TurnID: "missing"}} {
		if _, err = f.repository.GetConversationPage(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, query); !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatalf("foreign locator=%v", err)
		}
	}
	if _, err = f.repository.GetConversationPage(t.Context(), f.user, "foreign-workspace", f.accepted.Conversation.ID, api.HistoryQuery{}); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("workspace boundary=%v", err)
	}
}

func containsMessageID(messages []workspaceagent.Message, id string) bool {
	for _, message := range messages {
		if message.ID == id {
			return true
		}
	}
	return false
}

func TestPostgresEventHistoryFiltersAtFixedSnapshot(t *testing.T) {
	f := newHostedHistoryFixture(t, 2)
	_, err := f.repository.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_agent_events(turn_id,sequence,type,payload,occurred_at) SELECT $1,100+i,'diagnostic','{}'::jsonb,now() FROM generate_series(1,8) i`, f.accepted.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := f.page(t, api.HistoryQuery{}).History.SnapshotCursor
	query := api.EventHistoryQuery{ThroughCursor: snapshot, Limit: 2, TurnIDs: []string{f.accepted.Turn.ID}}
	_, err = f.repository.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_agent_events(turn_id,sequence,type,payload,occurred_at) VALUES($1,999,'late','{}',now())`, f.accepted.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[uint64]bool{}
	for {
		page, err := f.service.GetConversationEventHistory(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, query)
		if err != nil || len(page.Events) > 2 || page.ThroughCursor != snapshot {
			t.Fatalf("event page=%+v %v", page, err)
		}
		for _, event := range page.Events {
			if seen[event.Cursor] || event.Cursor > snapshot {
				t.Fatalf("cursor repeated/escaped snapshot: %d", event.Cursor)
			}
			seen[event.Cursor] = true
		}
		if !page.HasMore {
			if page.NextCursor != nil {
				t.Fatal("terminal cursor retained")
			}
			break
		}
		query.AfterCursor = *page.NextCursor
	}
	if len(seen) != 9 {
		t.Fatalf("events=%d want9", len(seen))
	}
	query.AfterCursor, query.TurnIDs = 0, []string{"unmatched"}
	page, err := f.repository.GetConversationEventHistory(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, query)
	if err != nil || len(page.Events) != 0 || page.HasMore || page.NextCursor != nil {
		t.Fatalf("empty filtered busy loop: %+v %v", page, err)
	}
	query.ThroughCursor = math.MaxUint64
	if _, err = f.repository.GetConversationEventHistory(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, query); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("future snapshot=%v", err)
	}
}

func TestPostgresHistoryUsesOneRepeatableSnapshot(t *testing.T) {
	f := newHostedHistoryFixture(t, 10)
	tx, err := f.repository.PoolForTest().BeginTx(t.Context(), pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	conversation, err := workspaceagent.ReadPGHistoryConversation(t.Context(), tx, f.user, f.workspace, f.accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.repository.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_chat_messages(id,conversation_id,role,text,created_at,delivered_at) VALUES('after-snapshot',$1,'assistant','new',now()+interval '3 hours',now()+interval '3 hours');`, conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := workspaceagent.ReadPGHistoryPage(t.Context(), tx, conversation, api.HistoryQuery{Limit: 50})
	if err != nil || containsMessageID(detail.Messages, "after-snapshot") || len(detail.History.PageMessageIDs) != 10 {
		t.Fatalf("mixed snapshot: %+v %v", detail.History, err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !containsMessageID(f.page(t, api.HistoryQuery{}).Messages, "after-snapshot") {
		t.Fatal("fresh snapshot did not see committed message")
	}
}

func TestPostgresHistoryProjectsPositiveMessageOrdinal(t *testing.T) {
	f := newHostedHistoryFixture(t, 4)
	page := f.page(t, api.HistoryQuery{Limit: 10})
	if len(page.Messages) < 4 {
		t.Fatalf("expected >=4 messages, got %d", len(page.Messages))
	}
	var prev int64
	for _, msg := range page.Messages {
		if msg.DeliveredAt == nil {
			continue
		}
		if msg.Ordinal <= 0 || msg.Ordinal < prev {
			t.Fatalf("invalid hosted message ordinal order: msg=%s ordinal=%d prev=%d", msg.ID, msg.Ordinal, prev)
		}
		prev = msg.Ordinal
	}
}

func TestPostgresTurnLifecycleEventsCarryMonotonicMessageOrdinals(t *testing.T) {
	f := newHostedHistoryFixture(t, 0)
	lease, err := f.repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "ord-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	runningLease, runEv, err := f.repository.Apply(t.Context(), lease, workspaceagent.Update{
		Disposition:      workspaceagent.Checkpoint,
		ExpectedRevision: lease.Turn.Revision,
		Event:            workspaceagent.Event{Type: workspaceagent.EventTurnRunning},
	})
	if err != nil {
		t.Fatal(err)
	}
	var runPayload struct {
		Status    string                 `json:"status"`
		MessageID string                 `json:"messageId"`
		Revision  uint64                 `json:"revision"`
		Message   workspaceagent.Message `json:"message"`
	}
	if err = json.Unmarshal(runEv.Data, &runPayload); err != nil {
		t.Fatalf("unmarshal turn.running: %v", err)
	}
	if runPayload.Status != "running" || runPayload.MessageID != f.accepted.Message.ID || runPayload.Revision != 2 || runPayload.Message.Ordinal <= 0 || runPayload.Message.DeliveredAt == nil {
		t.Fatalf("unexpected turn.running payload: %+v", runPayload)
	}

	_, okEv, err := f.repository.Apply(t.Context(), runningLease, workspaceagent.Update{
		Disposition:      workspaceagent.Complete,
		ExpectedRevision: runningLease.Turn.Revision,
		Event:            workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded, Data: json.RawMessage(`{"status":"succeeded"}`)},
		AssistantMessage: &workspaceagent.Message{ID: "assistant-ord-1", Role: "assistant", Text: "完成", CreatedAt: time.Now().UTC()},
	})
	if err != nil {
		t.Fatal(err)
	}
	var okPayload struct {
		Revision uint64                 `json:"revision"`
		Message  workspaceagent.Message `json:"message"`
	}
	if err = json.Unmarshal(okEv.Data, &okPayload); err != nil {
		t.Fatalf("unmarshal turn.succeeded: %v", err)
	}
	if okPayload.Revision != 3 || okPayload.Message.ID != "assistant-ord-1" || okPayload.Message.Ordinal <= runPayload.Message.Ordinal {
		t.Fatalf("assistant ordinal did not strictly follow user ordinal: run=%d ok=%+v", runPayload.Message.Ordinal, okPayload)
	}

	page := f.page(t, api.HistoryQuery{Limit: 10})
	if len(page.Messages) != 2 || page.Messages[0].Ordinal != runPayload.Message.Ordinal || page.Messages[1].Ordinal != okPayload.Message.Ordinal {
		t.Fatalf("page messages ordinal mismatch: %+v", page.Messages)
	}
}
