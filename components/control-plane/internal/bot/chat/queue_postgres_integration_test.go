package workspaceagent_test

import (
	"context"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPostgresRepositoryDurableConversationFIFO(t *testing.T) {
	repository, _, workspaceID, userID := newPostgresFixture(t, "durable-fifo")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "first", IdempotencyKey: "first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: first.Conversation.ID, Text: "second", IdempotencyKey: "second", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	edited, err := repository.EditQueuedMessage(t.Context(), userID, workspaceID, first.Conversation.ID, second.Turn.ID, "second edited", second.Turn.Revision, time.Now().UTC())
	if err != nil || edited.Revision != 2 {
		t.Fatalf("edited=%#v err=%v", edited, err)
	}
	replayed, err := repository.FindAcceptance(t.Context(), workspaceID, userID, "second", workspaceagent.ConversationTypeAgentSession)
	if err != nil || replayed.Message.Text != "second" {
		t.Fatalf("immutable acceptance=%#v err=%v", replayed.Message, err)
	}
	detail, err := repository.GetConversation(t.Context(), userID, workspaceID, first.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	var current string
	for _, turn := range detail.Turns {
		if turn.ID == second.Turn.ID {
			current = turn.Text
		}
	}
	if current != "second edited" {
		t.Fatalf("detail message text=%q", current)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil || lease.Turn.ID != first.Turn.ID {
		t.Fatalf("first lease=%#v err=%v", lease, err)
	}
	if _, err = repository.EditQueuedMessage(t.Context(), userID, workspaceID, first.Conversation.ID, first.Turn.ID, "too late", first.Turn.Revision, time.Now().UTC()); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("leased edit error=%v", err)
	}
	if _, err = repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-b", LeaseTTL: time.Minute}); !errors.Is(err, workspaceagent.ErrJobUnavailable) {
		t.Fatalf("same conversation concurrent claim=%v", err)
	}
	completed, _, err := repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-" + first.Turn.ID, Role: "assistant", Text: "done", CreatedAt: time.Now().UTC()}})
	if err != nil || completed.Turn.Status != workspaceagent.TurnSucceeded {
		t.Fatalf("complete=%#v err=%v", completed, err)
	}
	lease, err = repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-b", LeaseTTL: time.Minute})
	if err != nil || lease.Turn.ID != second.Turn.ID || lease.Turn.Revision != edited.Revision {
		t.Fatalf("second lease=%#v err=%v", lease, err)
	}
}

func TestPostgresRepositoryProjectsQueuedInputOnlyAfterConversationHeadCompletes(t *testing.T) {
	repository, _, workspaceID, userID := newPostgresFixture(t, "fifo-history-projection")
	service, _ := workspaceagent.New(repository)
	first, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "first", IdempotencyKey: "first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: first.Conversation.ID, Text: "second", IdempotencyKey: "second", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.EditQueuedMessage(t.Context(), userID, workspaceID, first.Conversation.ID, second.Turn.ID, "second edited", second.Turn.Revision, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	detail, err := repository.GetConversation(t.Context(), userID, workspaceID, first.Conversation.ID)
	if err != nil || len(detail.Messages) != 0 {
		t.Fatalf("accepted queue leaked into sent history: messages=%#v err=%v", detail.Messages, err)
	}
	firstLease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	detail, _ = repository.GetConversation(t.Context(), userID, workspaceID, first.Conversation.ID)
	if len(detail.Messages) != 1 || detail.Messages[0].Text != "first" {
		t.Fatalf("claimed queue head history=%#v", detail.Messages)
	}
	if _, _, err = repository.Apply(t.Context(), firstLease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: firstLease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-first", Role: "assistant", Text: "answer first", CreatedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	detail, _ = repository.GetConversation(t.Context(), userID, workspaceID, first.Conversation.ID)
	if len(detail.Messages) != 2 || detail.Messages[0].Text != "first" || detail.Messages[1].Text != "answer first" {
		t.Fatalf("next queued input preceded prior terminal response: messages=%#v", detail.Messages)
	}
	if _, err = repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-b", LeaseTTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	detail, _ = repository.GetConversation(t.Context(), userID, workspaceID, first.Conversation.ID)
	if len(detail.Messages) != 3 || detail.Messages[2].ID != second.Message.ID || detail.Messages[2].Text != "second edited" {
		t.Fatalf("claimed next input history=%#v", detail.Messages)
	}
}

func TestPostgresRepositoryConcurrentClaimsRespectConversationBoundary(t *testing.T) {
	repository, _, workspaceID, userID := newPostgresFixture(t, "concurrent-claim")
	service, _ := workspaceagent.New(repository)
	first, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "first", IdempotencyKey: "first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: first.Conversation.ID, Text: "following", IdempotencyKey: "following", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256}); err != nil {
		t.Fatal(err)
	}
	other, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "other", IdempotencyKey: "other", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	type result struct {
		lease workspaceagent.Lease
		err   error
	}
	results := make(chan result, 3)
	var wg sync.WaitGroup
	for _, worker := range []string{"worker-a", "worker-b", "worker-c"} {
		wg.Add(1)
		go func(worker string) {
			defer wg.Done()
			<-start
			lease, claimErr := repository.Claim(context.Background(), workspaceagent.ClaimRequest{WorkerID: worker, LeaseTTL: time.Minute})
			results <- result{lease, claimErr}
		}(worker)
	}
	close(start)
	wg.Wait()
	close(results)
	claimed := map[string]bool{}
	unavailable := 0
	for result := range results {
		if errors.Is(result.err, workspaceagent.ErrJobUnavailable) {
			unavailable++
			continue
		}
		if result.err != nil {
			t.Fatal(result.err)
		}
		claimed[result.lease.Turn.ID] = true
	}
	if len(claimed) != 2 || !claimed[first.Turn.ID] || !claimed[other.Turn.ID] || unavailable != 1 {
		t.Fatalf("claimed=%v unavailable=%d", claimed, unavailable)
	}
}

func TestPostgresRepositoryEditClaimRaceIsAtomic(t *testing.T) {
	repository, _, workspaceID, userID := newPostgresFixture(t, "edit-claim-race")
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "original", IdempotencyKey: "race", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var lease workspaceagent.Lease
	var claimErr, editErr error
	var edited workspaceagent.Turn
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		lease, claimErr = repository.Claim(context.Background(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	}()
	go func() {
		defer wg.Done()
		<-start
		edited, editErr = repository.EditQueuedMessage(context.Background(), userID, workspaceID, accepted.Conversation.ID, accepted.Turn.ID, "edited", accepted.Turn.Revision, time.Now().UTC())
	}()
	close(start)
	wg.Wait()
	// 编辑事务持有 job 行锁时，SKIP LOCKED 可以暂时没有可领取任务。
	// 两个事务均结束后只重试这个合法分支，继续校验领取到的完整 revision。
	if errors.Is(claimErr, workspaceagent.ErrJobUnavailable) && editErr == nil {
		lease, claimErr = repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	}
	if claimErr != nil {
		t.Fatal(claimErr)
	}
	if editErr == nil {
		if edited.Revision != 2 || lease.Turn.Revision != 2 {
			t.Fatalf("edited=%#v lease=%#v", edited, lease.Turn)
		}
	} else if !errors.Is(editErr, workspaceagent.ErrConflict) || lease.Turn.Revision != 1 {
		t.Fatalf("editErr=%v lease=%#v", editErr, lease.Turn)
	}
}

func TestPostgresRepositoryMigrationReplacesLegacyActiveIndexIdempotently(t *testing.T) {
	repository, pool, _, _ := newPostgresFixture(t, "migration-index")
	if _, err := pool.Exec(t.Context(), `DROP INDEX workspace_agent_turns_one_active_conversation_idx; CREATE UNIQUE INDEX workspace_agent_turns_one_active_conversation_idx ON workspace_agent_turns(conversation_id) WHERE status IN ('queued','running')`); err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	var predicate string
	if err := pool.QueryRow(t.Context(), `SELECT pg_get_expr(indpred,indrelid) FROM pg_index WHERE indexrelid='workspace_agent_turns_one_active_conversation_idx'::regclass`).Scan(&predicate); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(predicate, "status = 'running'") || strings.Contains(predicate, "queued") {
		t.Fatalf("index predicate=%q", predicate)
	}
}

func TestPostgresRepositoryMigrationBackfillsDeliveredHistoryWithoutPromotingQueuedInput(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "migration-delivery")
	service, _ := workspaceagent.New(repository)
	completed, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "completed user", IdempotencyKey: "completed", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "legacy-assistant", Role: "assistant", Text: "completed assistant", CreatedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	queued, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: completed.Conversation.ID, Text: "still queued", IdempotencyKey: "queued", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	legacyID := "legacy-unbound-" + completed.Conversation.ID
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspace_chat_messages(id,conversation_id,role,text,action,created_at,delivered_at,turn_id) VALUES($1,$2,'user','legacy unbound','',clock_timestamp(),NULL,'')`, legacyID, completed.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE workspace_chat_messages SET delivered_at=NULL WHERE id IN ($1,$2,$3)`, completed.Message.ID, "legacy-assistant", queued.Message.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `DELETE FROM workspace_agent_events WHERE turn_id=$1 AND type='turn.running'`, completed.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	detail, err := repository.GetConversation(t.Context(), userID, workspaceID, completed.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	texts := make([]string, 0, len(detail.Messages))
	for _, message := range detail.Messages {
		texts = append(texts, message.Text)
	}
	if strings.Join(texts, "|") != "completed user|completed assistant|legacy unbound" {
		t.Fatalf("migrated history=%v", texts)
	}
	for _, message := range detail.Messages {
		if message.ID == queued.Message.ID {
			t.Fatalf("queued input was promoted by migration: %#v", message)
		}
	}
}
