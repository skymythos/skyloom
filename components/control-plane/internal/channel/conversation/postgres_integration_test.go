package conversation_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	workspaceschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workspace"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"

	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

const integrationSnapshotSHA256 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

// newPostgresLarkFixture migrates the identity, chat, Workspace Agent and Lark
// channel schemas (the Lark one twice, to prove replay safety) and provisions
// one user and Workspace for Turn rows.
func newPostgresLarkFixture(t *testing.T) (*conversation.PostgresRepository, *workspaceagent.PostgresRepository, *pgxpool.Pool, string, string) {
	t.Helper()
	databaseURL := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = workspaceschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	agents, err := workspaceagent.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = agents.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository, err := conversation.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err = repository.Migrate(t.Context()); err != nil {
			t.Fatalf("migration replay %d: %v", attempt, err)
		}
	}
	suffix := fmt.Sprintf("%x", time.Now().UnixNano())
	workspaceID := "workspace-lark-" + suffix
	userID := fmt.Sprintf("00000000-0000-4000-8000-%012x", time.Now().UnixNano()&0xffffffffffff)
	if _, err = pool.Exec(t.Context(), "INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Lark test','active','test',now(),now())", userID, userID+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), "INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,$2,false,now(),now(),'00000000-0000-4000-8000-000000000001')", workspaceID, workspaceID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_chat_bindings WHERE workspace_id=$1", workspaceID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id=$1", userID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM workspaces WHERE id=$1", workspaceID)
	})
	return repository, agents, pool, workspaceID, userID
}

func TestPostgresChatBindingGroupLifecycle(t *testing.T) {
	repository, _, pool, workspaceID, userID := newPostgresLarkFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	group := conversation.ChatBinding{Provider: "lark", TenantID: "tenant-it", ExternalChatID: "oc-group-" + workspaceID, ChatType: conversation.ChatTypeGroup, UserID: userID, WorkspaceID: workspaceID, AgentBotID: "agent-bot-stale", Enabled: true, UpdatedBy: userID, CreatedAt: now, UpdatedAt: now}
	if err := repository.PutChatBinding(t.Context(), group, 0); err != nil {
		t.Fatal(err)
	}
	got, err := repository.GetChatBinding(t.Context(), group.Provider, group.TenantID, group.ExternalChatID)
	if err != nil || got.ChatType != conversation.ChatTypeGroup || !got.Enabled || got.Revision != 1 || got.UpdatedBy != userID {
		t.Fatalf("group binding=%#v err=%v", got, err)
	}
	// A group row is a flow result destination: it never keeps a user or AgentBot.
	if got.UserID != "" || got.AgentBotID != "" {
		t.Fatalf("group binding kept copied identity: %#v", got)
	}
	// Legacy direct rows written before the group columns existed keep
	// working: chat_type defaults to direct.
	if _, err = pool.Exec(t.Context(), `INSERT INTO lark_channel_chat_bindings(provider,tenant_id,external_chat_id,user_id,workspace_id,agent_bot_id,created_at,updated_at) VALUES('lark','tenant-it',$1,$2,$3,'agent-bot-a',$4,$4)`, "oc-direct-"+workspaceID, userID, workspaceID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	direct, err := repository.GetChatBinding(t.Context(), "lark", "tenant-it", "oc-direct-"+workspaceID)
	if err != nil || direct.ChatType != conversation.ChatTypeDirect || direct.AgentBotID != "agent-bot-a" || !direct.Enabled || direct.Revision != 1 || direct.UserID != userID {
		t.Fatalf("legacy direct binding=%#v err=%v", direct, err)
	}
	values, err := repository.ListChatBindings(t.Context(), workspaceID)
	if err != nil || len(values) != 2 || values[0].ExternalChatID != group.ExternalChatID || values[1].ExternalChatID != direct.ExternalChatID {
		t.Fatalf("list=%#v err=%v", values, err)
	}
	group.Enabled = false
	// The update carries the revision it read: a blind save would be refused.
	if err = repository.PutChatBinding(t.Context(), group, 1); err != nil {
		t.Fatal(err)
	}
	if got, err = repository.GetChatBinding(t.Context(), group.Provider, group.TenantID, group.ExternalChatID); err != nil || got.Revision != 2 || got.Enabled || !got.CreatedAt.Equal(now) {
		t.Fatalf("updated group binding=%#v err=%v", got, err)
	}
	// The same revision a second time is the losing writer of two concurrent
	// administrative saves: it is refused instead of replacing the row.
	if err = repository.PutChatBinding(t.Context(), group, 1); !errors.Is(err, conversation.ErrConflict) {
		t.Fatalf("stale revision = %v", err)
	}
	// A create over an existing binding is refused too.
	if err = repository.PutChatBinding(t.Context(), group, 0); !errors.Is(err, conversation.ErrConflict) {
		t.Fatalf("create over an existing binding = %v", err)
	}
	if err = repository.DeleteChatBinding(t.Context(), group.Provider, group.TenantID, group.ExternalChatID); err != nil {
		t.Fatal(err)
	}
	if err = repository.DeleteChatBinding(t.Context(), group.Provider, group.TenantID, group.ExternalChatID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("second delete = %v", err)
	}
	if values, err = repository.ListChatBindings(t.Context(), workspaceID); err != nil || len(values) != 1 || values[0].ChatType != conversation.ChatTypeDirect {
		t.Fatalf("list after delete=%#v err=%v", values, err)
	}
	// sender_external_id is persisted for audit on message bindings.
	message, err := repository.BeginMessage(t.Context(), conversation.MessageBinding{Provider: "lark", TenantID: "tenant-it", ExternalMessageID: "om-audit-" + workspaceID, EventID: "ev-audit-" + workspaceID, ExternalChatID: direct.ExternalChatID, ExternalThreadID: "om-audit-" + workspaceID, SenderExternalID: "ou-sender", UserID: userID, WorkspaceID: workspaceID, AgentBotID: "agent-bot-a", SubmitKey: "lark:lark:tenant-it:om-audit-" + workspaceID, State: conversation.MessagePending, CreatedAt: now, UpdatedAt: now})
	if err != nil || message.SenderExternalID != "ou-sender" {
		t.Fatalf("message=%#v err=%v", message, err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_message_bindings WHERE external_message_id=$1", message.ExternalMessageID)
	})
	// A refused submission is marked failed; the same message (same event
	// and submit key) is re-armed to pending by BeginMessage so a retry
	// re-submits under the original idempotency key. A different event id
	// for the same message stays an idempotency conflict.
	if err = repository.FailMessage(t.Context(), message.Provider, message.TenantID, message.ExternalMessageID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err = repository.FailMessage(t.Context(), message.Provider, message.TenantID, message.ExternalMessageID, now.Add(time.Second)); !errors.Is(err, conversation.ErrIdempotencyConflict) {
		t.Fatalf("second FailMessage = %v", err)
	}
	if _, err = repository.BeginMessage(t.Context(), conversation.MessageBinding{Provider: message.Provider, TenantID: message.TenantID, ExternalMessageID: message.ExternalMessageID, EventID: "ev-other", SubmitKey: message.SubmitKey, UpdatedAt: now}); !errors.Is(err, conversation.ErrIdempotencyConflict) {
		t.Fatalf("BeginMessage with other event = %v", err)
	}
	rearmed, err := repository.BeginMessage(t.Context(), conversation.MessageBinding{Provider: message.Provider, TenantID: message.TenantID, ExternalMessageID: message.ExternalMessageID, EventID: message.EventID, SubmitKey: message.SubmitKey, State: conversation.MessagePending, CreatedAt: now, UpdatedAt: now.Add(2 * time.Second)})
	if err != nil || rearmed.State != conversation.MessagePending || rearmed.SenderExternalID != "ou-sender" {
		t.Fatalf("re-armed message=%#v err=%v", rearmed, err)
	}
	if _, err = repository.CompleteMessage(t.Context(), message.Provider, message.TenantID, message.ExternalMessageID, "conversation-it", "turn-it", now.Add(3*time.Second)); err != nil {
		t.Fatalf("complete re-armed message: %v", err)
	}
}

func TestPostgresListReplyCandidatesClassifiesFailedAndSucceededTurns(t *testing.T) {
	repository, agents, pool, workspaceID, userID := newPostgresLarkFixture(t)
	service, err := workspaceagent.New(agents)
	if err != nil {
		t.Fatal(err)
	}
	application, err := conversation.NewApplication(repository, testResolver{principals: map[string]conversation.Principal{}}, &testSubmitter{turns: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	relay, err := conversation.NewReplyRelay(repository, application)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	type terminal struct {
		thread   string
		status   string
		text     string
		failure  string
		turnID   string
		expected string
	}
	cases := []*terminal{
		{thread: "om-failed-" + workspaceID, status: "failed", failure: "runtime exited with code 1\nstack frame\nsecret=leak", expected: "任务执行失败：runtime exited with code 1"},
		{thread: "om-ok-" + workspaceID, status: "succeeded", text: "完成", expected: "完成"},
		// A Turn that produced an answer and failed afterwards delivers the
		// answer with the terminal status noted on a trailing line.
		{thread: "om-failed-text-" + workspaceID, status: "failed", text: "部分结论", failure: "sandbox timeout\ntrace", expected: "部分结论\n（本轮随后执行失败：sandbox timeout）"},
	}
	for _, item := range cases {
		accepted, startErr := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "群消息 " + item.thread, IdempotencyKey: "lark:lark:tenant-it:" + item.thread, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: integrationSnapshotSHA256})
		if startErr != nil {
			t.Fatal(startErr)
		}
		item.turnID = accepted.Turn.ID
		lease := claimTurn(t, agents, accepted.Turn.ID, "lark-it-"+item.thread)
		if item.status == "failed" {
			_, _, err = agents.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, FailureCode: "runtime_failed", FailureMessage: item.failure, Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}})
			if err == nil && item.text != "" {
				// The worker cannot attach an assistant message to a failed
				// Turn, so the produced answer is stored the way the runtime
				// stores streamed assistant text: as a conversation message.
				_, err = pool.Exec(t.Context(), `INSERT INTO workspace_chat_messages(id,conversation_id,role,text,action,created_at,delivered_at,turn_id) VALUES($1,$2,'assistant',$3,'',clock_timestamp(),clock_timestamp(),$4)`, "assistant-"+item.thread, accepted.Conversation.ID, item.text, accepted.Turn.ID)
			}
		} else {
			_, _, err = agents.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-" + item.thread, Role: "assistant", Text: item.text, CreatedAt: time.Now().UTC()}})
		}
		if err != nil {
			t.Fatal(err)
		}
		locator := conversation.ThreadLocator{Provider: "lark", TenantID: "tenant-it", ExternalChatID: "oc-group-" + workspaceID, ExternalThreadID: item.thread}
		if err = repository.PutThreadBinding(t.Context(), conversation.ThreadBinding{Provider: locator.Provider, TenantID: locator.TenantID, ExternalChatID: locator.ExternalChatID, ExternalThreadID: locator.ExternalThreadID, UserID: userID, WorkspaceID: workspaceID, AgentBotID: "agent-bot-cowork", ConversationID: accepted.Conversation.ID, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if _, err = repository.BeginMessage(t.Context(), conversation.MessageBinding{Provider: locator.Provider, TenantID: locator.TenantID, ExternalMessageID: item.thread, EventID: "ev-" + item.thread, ExternalChatID: locator.ExternalChatID, ExternalThreadID: locator.ExternalThreadID, SenderExternalID: "ou-member", UserID: userID, WorkspaceID: workspaceID, AgentBotID: "agent-bot-cowork", SubmitKey: "lark:lark:tenant-it:" + item.thread, State: conversation.MessagePending, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if _, err = repository.CompleteMessage(t.Context(), locator.Provider, locator.TenantID, item.thread, accepted.Conversation.ID, accepted.Turn.ID, now); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_outbox WHERE dedupe_key LIKE '%'||$1", accepted.Turn.ID)
			_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_message_bindings WHERE external_message_id=$1", item.thread)
			_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_thread_bindings WHERE external_thread_id=$1", item.thread)
		})
	}
	candidates, err := repository.ListReplyCandidates(t.Context(), 50)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]conversation.ReplyCandidate{}
	for _, candidate := range candidates {
		found[candidate.TurnID] = candidate
	}
	for _, item := range cases {
		candidate, ok := found[item.turnID]
		if !ok || candidate.Status != item.status || candidate.Locator.ExternalThreadID != item.thread {
			t.Fatalf("candidate for %s = %#v (present=%v)", item.thread, candidate, ok)
		}
		if item.status == "failed" && candidate.FailureMessage != item.failure || candidate.Text != item.text {
			t.Fatalf("candidate payload for %s = %#v", item.thread, candidate)
		}
		outbox, relayErr := relay.Relay(t.Context(), candidate)
		if relayErr != nil {
			t.Fatal(relayErr)
		}
		wantKind := conversation.OutboxKindAssistantReply
		if item.status == "failed" && item.text == "" {
			wantKind = conversation.OutboxKindTurnFailed
		}
		var text string
		if err = pool.QueryRow(t.Context(), `SELECT convert_from(payload,'UTF8')::jsonb->>'text' FROM lark_channel_outbox WHERE id=$1`, outbox.ID).Scan(&text); err != nil || outbox.Kind != wantKind || text != item.expected {
			t.Fatalf("outbox for %s = %#v text=%q err=%v", item.thread, outbox, text, err)
		}
	}
	// Both Turns now have an outbox row of their kind and drop out of the
	// candidate list, so the relay never double-posts.
	candidates, err = repository.ListReplyCandidates(t.Context(), 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range candidates {
		for _, item := range cases {
			if candidate.TurnID == item.turnID {
				t.Fatalf("turn %s was listed again: %#v", item.turnID, candidate)
			}
		}
	}
}

// claimTurn claims the given Turn, failing any stale queued job from another
// test run that gets in the way, and moves it to running. A job whose
// available_at (Go clock) still trails the database clock by a few
// milliseconds is retried after a short pause instead of failing the test.
func claimTurn(t *testing.T, agents *workspaceagent.PostgresRepository, turnID, worker string) workspaceagent.Lease {
	t.Helper()
	var lease workspaceagent.Lease
	var err error
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for attempt := 0; attempt < 20; attempt++ {
		lease, err = agents.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: worker, LeaseTTL: time.Minute})
		if errors.Is(err, workspaceagent.ErrJobUnavailable) {
			select {
			case <-t.Context().Done():
				t.Fatal(t.Context().Err())
			case <-ticker.C:
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if lease.Turn.ID == turnID {
			break
		}
		// A stale queued job from another test run was claimed: fail it so
		// it does not shadow ours and try again.
		lease, _, err = agents.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
		if err == nil {
			_, _, _ = agents.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, FailureCode: "test_fixture", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}})
		}
	}
	if lease.Turn.ID != turnID {
		t.Fatalf("could not claim turn %s", turnID)
	}
	lease, _, err = agents.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	return lease
}

// Two Turns of one thread that both complete before a relay tick must each
// carry their own assistant text: the reply is matched by turn_id, not by
// "latest assistant message since the Turn started".
func TestPostgresListReplyCandidatesMatchesReplyByTurnID(t *testing.T) {
	repository, agents, pool, workspaceID, userID := newPostgresLarkFixture(t)
	service, err := workspaceagent.New(agents)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	thread := "om-two-turns-" + workspaceID
	locator := conversation.ThreadLocator{Provider: "lark", TenantID: "tenant-it", ExternalChatID: "oc-group-" + workspaceID, ExternalThreadID: thread}
	texts := []string{"第一轮回复", "第二轮回复"}
	turnIDs := make([]string, 0, len(texts))
	conversationID := ""
	for index, text := range texts {
		messageID := fmt.Sprintf("%s-%d", thread, index)
		accepted, startErr := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: conversationID, Text: "群消息 " + messageID, IdempotencyKey: "lark:lark:tenant-it:" + messageID, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: integrationSnapshotSHA256})
		if startErr != nil {
			t.Fatal(startErr)
		}
		if conversationID != "" && accepted.Conversation.ID != conversationID {
			t.Fatalf("second turn opened a new conversation %s != %s", accepted.Conversation.ID, conversationID)
		}
		conversationID = accepted.Conversation.ID
		turnIDs = append(turnIDs, accepted.Turn.ID)
		lease := claimTurn(t, agents, accepted.Turn.ID, "lark-it-"+messageID)
		if _, _, err = agents.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-" + messageID, Role: "assistant", Text: text, CreatedAt: time.Now().UTC()}}); err != nil {
			t.Fatal(err)
		}
		if index == 0 {
			if err = repository.PutThreadBinding(t.Context(), conversation.ThreadBinding{Provider: locator.Provider, TenantID: locator.TenantID, ExternalChatID: locator.ExternalChatID, ExternalThreadID: locator.ExternalThreadID, UserID: userID, WorkspaceID: workspaceID, AgentBotID: "agent-bot-cowork", ConversationID: conversationID, CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err = repository.BeginMessage(t.Context(), conversation.MessageBinding{Provider: locator.Provider, TenantID: locator.TenantID, ExternalMessageID: messageID, EventID: "ev-" + messageID, ExternalChatID: locator.ExternalChatID, ExternalThreadID: locator.ExternalThreadID, SenderExternalID: "ou-member", UserID: userID, WorkspaceID: workspaceID, AgentBotID: "agent-bot-cowork", SubmitKey: "lark:lark:tenant-it:" + messageID, State: conversation.MessagePending, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if _, err = repository.CompleteMessage(t.Context(), locator.Provider, locator.TenantID, messageID, conversationID, accepted.Turn.ID, now); err != nil {
			t.Fatal(err)
		}
		turnID := accepted.Turn.ID
		t.Cleanup(func() {
			_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_outbox WHERE dedupe_key LIKE '%'||$1", turnID)
			_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_message_bindings WHERE external_message_id=$1", messageID)
		})
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_thread_bindings WHERE external_thread_id=$1", thread)
	})
	// Both assistant rows carry their Turn's id: the Complete path writes it.
	var linked int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_chat_messages WHERE conversation_id=$1 AND role='assistant' AND turn_id = ANY($2)`, conversationID, turnIDs).Scan(&linked); err != nil || linked != len(turnIDs) {
		t.Fatalf("assistant messages linked to their turn = %d err=%v", linked, err)
	}
	candidates, err := repository.ListReplyCandidates(t.Context(), 50)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]conversation.ReplyCandidate{}
	for _, candidate := range candidates {
		found[candidate.TurnID] = candidate
	}
	for index, turnID := range turnIDs {
		candidate, ok := found[turnID]
		if !ok || candidate.Status != "succeeded" || candidate.ConversationID != conversationID || candidate.Locator.ExternalThreadID != thread {
			t.Fatalf("candidate for turn %d = %#v (present=%v)", index, candidate, ok)
		}
		if candidate.Text != texts[index] {
			t.Fatalf("candidate for turn %d carries text %q, want %q", index, candidate.Text, texts[index])
		}
	}
}

// The progress projection reads the Turn's native session events, the card row
// is the dedupe and throttle authority, and a Cowork Run terminal event lands
// in the same thread exactly once.
func TestPostgresProgressCard(t *testing.T) {
	repository, agents, pool, workspaceID, userID := newPostgresLarkFixture(t)
	service, err := workspaceagent.New(agents)
	if err != nil {
		t.Fatal(err)
	}
	thread := "om-progress-" + workspaceID
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "群消息 " + thread, IdempotencyKey: "lark:lark:tenant-it:" + thread, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: integrationSnapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease := claimTurn(t, agents, accepted.Turn.ID, "lark-it-progress-"+workspaceID)
	now := time.Now().UTC()
	locator := conversation.ThreadLocator{Provider: "lark", TenantID: "tenant-it", ExternalChatID: "oc-group-" + workspaceID, ExternalThreadID: thread}
	if err = repository.PutThreadBinding(t.Context(), conversation.ThreadBinding{Provider: locator.Provider, TenantID: locator.TenantID, ExternalChatID: locator.ExternalChatID, ExternalThreadID: locator.ExternalThreadID, UserID: userID, WorkspaceID: workspaceID, AgentBotID: "agent-bot-cowork", ConversationID: accepted.Conversation.ID, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.BeginMessage(t.Context(), conversation.MessageBinding{Provider: locator.Provider, TenantID: locator.TenantID, ExternalMessageID: thread, EventID: "ev-" + thread, ExternalChatID: locator.ExternalChatID, ExternalThreadID: locator.ExternalThreadID, SenderExternalID: "ou-member", UserID: userID, WorkspaceID: workspaceID, AgentBotID: "agent-bot-cowork", SubmitKey: "lark:lark:tenant-it:" + thread, State: conversation.MessagePending, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.CompleteMessage(t.Context(), locator.Provider, locator.TenantID, thread, accepted.Conversation.ID, accepted.Turn.ID, now); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_outbox WHERE dedupe_key LIKE '%'||$1", accepted.Turn.ID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_progress_cards WHERE turn_id=$1", accepted.Turn.ID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_message_bindings WHERE external_message_id=$1", thread)
		_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_thread_bindings WHERE external_thread_id=$1", thread)
	})
	for _, frame := range []string{
		`{"sequence":1,"kind":"plan","data":{"entries":[{"content":"读取需求","status":"completed"},{"content":"写补丁","status":"in_progress"}]}}`,
		`{"sequence":2,"kind":"tool","toolId":"tool-1","title":"读取 README","status":"completed"}`,
		// The deferred-MCP startup teardown is the newest tool frame and must
		// not become the card's current tool.
		`{"sequence":3,"kind":"tool","toolId":"mcp_startup.deepwiki","title":"mcp__deepwiki__startup","status":"failed"}`,
	} {
		lease, _, err = agents.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventAgentACP, Data: []byte(frame)}})
		if err != nil {
			t.Fatal(err)
		}
	}
	pending, err := repository.ListPendingChatTurns(t.Context(), locator.Provider, locator.TenantID, conversation.PendingChatTurnCursor{}, 50)
	if err != nil {
		t.Fatal(err)
	}
	var pendingTurn conversation.PendingChatTurn
	for _, value := range pending {
		if value.TurnID == accepted.Turn.ID {
			pendingTurn = value
		}
	}
	if pendingTurn.TurnID == "" || pendingTurn.UserID != userID || pendingTurn.ConversationID != accepted.Conversation.ID || pendingTurn.Locator != locator {
		t.Fatalf("pending channel Turn=%#v", pendingTurn)
	}
	page, err := repository.ListPendingChatTurns(t.Context(), locator.Provider, locator.TenantID, conversation.PendingChatTurnCursor{CreatedAt: pendingTurn.CreatedAt, ExternalMessageID: pendingTurn.ExternalMessageID}, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range page {
		if value.TurnID == accepted.Turn.ID {
			t.Fatalf("exclusive cursor repeated Turn: %#v", value)
		}
	}
	otherTenant, err := repository.ListPendingChatTurns(t.Context(), locator.Provider, "other-tenant", conversation.PendingChatTurnCursor{}, 50)
	if err != nil || len(otherTenant) != 0 {
		t.Fatalf("cross-tenant pending rows=%#v err=%v", otherTenant, err)
	}
	candidates, err := repository.ListProgressCandidates(t.Context(), 50)
	if err != nil {
		t.Fatal(err)
	}
	var candidate conversation.ProgressCandidate
	for _, value := range candidates {
		if value.TurnID == accepted.Turn.ID {
			candidate = value
		}
	}
	if candidate.TurnID == "" || candidate.Sequence == 0 || candidate.CardMessageID != "" || candidate.TurnStatus != "running" {
		t.Fatalf("candidate=%#v", candidate)
	}
	snapshot, ok := candidate.Snapshot(time.Now().UTC())
	if !ok || len(snapshot.Card.Items) != 2 || snapshot.Card.CurrentTool != "读取 README" {
		t.Fatalf("snapshot=%#v ok=%v", snapshot, ok)
	}
	first, queued, err := repository.UpsertProgress(t.Context(), snapshot, now, conversation.ProgressThrottle)
	if err != nil || !queued || first.Kind != conversation.OutboxKindProgress {
		t.Fatalf("first=%#v queued=%v err=%v", first, queued, err)
	}
	if _, queued, err = repository.UpsertProgress(t.Context(), snapshot, now.Add(time.Minute), conversation.ProgressThrottle); err != nil || queued {
		t.Fatalf("an unchanged card must not be queued again: queued=%v err=%v", queued, err)
	}
	changed := snapshot
	changed.Card.CurrentTool = "跑测试"
	if _, queued, err = repository.UpsertProgress(t.Context(), changed, now.Add(time.Second), conversation.ProgressThrottle); err != nil || queued {
		t.Fatalf("a change inside the throttle window must wait: queued=%v err=%v", queued, err)
	}
	if _, queued, err = repository.UpsertProgress(t.Context(), changed, now.Add(conversation.ProgressThrottle), conversation.ProgressThrottle); err != nil || !queued {
		t.Fatalf("a change after the throttle window must be queued: queued=%v err=%v", queued, err)
	}
	if err = repository.RecordProgressCardMessageID(t.Context(), snapshot.Key(), "om-card-1", now); err != nil {
		t.Fatal(err)
	}
	if err = repository.RecordProgressCardMessageID(t.Context(), snapshot.Key(), "om-card-2", now); err != nil {
		t.Fatal(err)
	}
	messageID, err := repository.ProgressCardMessageID(t.Context(), snapshot.Key())
	if err != nil || messageID != "om-card-1" {
		t.Fatalf("card message id=%q err=%v (the first write must win)", messageID, err)
	}
	// The terminal patch ignores the throttle window and closes the card: the
	// Turn is no longer projected as a candidate.
	terminal := changed
	terminal.Card.TurnStatus = "succeeded"
	if _, queued, err = repository.UpsertProgress(t.Context(), terminal, now.Add(conversation.ProgressThrottle), conversation.ProgressThrottle); err != nil || !queued {
		t.Fatalf("terminal patch queued=%v err=%v", queued, err)
	}
	if candidates, err = repository.ListProgressCandidates(t.Context(), 50); err != nil {
		t.Fatal(err)
	}
	for _, value := range candidates {
		if value.TurnID == accepted.Turn.ID {
			t.Fatalf("a closed card must not be projected again: %#v", value)
		}
	}
	if pending, err = repository.ListPendingChatTurns(t.Context(), locator.Provider, locator.TenantID, conversation.PendingChatTurnCursor{}, 50); err != nil {
		t.Fatal(err)
	}
	for _, value := range pending {
		if value.TurnID == accepted.Turn.ID {
			t.Fatalf("terminal card remained pending: %#v", value)
		}
	}
	// One Turn keeps exactly one progress outbox row.
	var rows int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM lark_channel_outbox WHERE kind=$1 AND dedupe_key LIKE '%'||$2`, conversation.OutboxKindProgress, accepted.Turn.ID).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("progress outbox rows=%d err=%v", rows, err)
	}
}
