package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workspace"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notification"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresRepositoryAcceptClaimAndFencedEventSequence(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "turn")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "分析一个失败", IdempotencyKey: "submit-1", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	checkpointed, first, err := repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	if first.Sequence != 2 || checkpointed.Turn.Status != workspaceagent.TurnRunning {
		t.Fatalf("checkpoint = %#v event=%#v", checkpointed, first)
	}
	old := lease
	if _, _, err = repository.Apply(t.Context(), old, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: checkpointed.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-stale", Role: "assistant", Text: "stale", CreatedAt: time.Now().UTC()}}); !errors.Is(err, workspaceagent.ErrLeaseLost) {
		t.Fatalf("old lease Apply() error = %v, want %v", err, workspaceagent.ErrLeaseLost)
	}
	completed, second, err := repository.Apply(t.Context(), checkpointed, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: checkpointed.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-complete", Role: "assistant", Text: "done", CreatedAt: time.Now().UTC()}})
	if err != nil {
		t.Fatal(err)
	}
	if completed.Turn.Status != workspaceagent.TurnSucceeded || completed.Job.State != workspaceagent.JobSucceeded || second.Sequence != 3 || second.TurnID != accepted.Turn.ID {
		t.Fatalf("completion = %#v event=%#v", completed, second)
	}
	var bodyCopied bool
	if err = pool.QueryRow(t.Context(), `SELECT user_text<>'' OR assistant_text<>'' FROM workspace_agent_memory_evidence_outbox WHERE turn_id=$1`, accepted.Turn.ID).Scan(&bodyCopied); err != nil || bodyCopied {
		t.Fatalf("outbox copied raw evidence: %v %v", bodyCopied, err)
	}
	deliveries, err := repository.ClaimMemoryEvidence(t.Context(), "relay-integration", 10, time.Minute, time.Now().UTC().Add(time.Hour))
	if err != nil || len(deliveries) != 1 || deliveries[0].TurnID != accepted.Turn.ID || deliveries[0].WorkspaceID != workspaceID {
		t.Fatalf("memory evidence deliveries=%#v err=%v", deliveries, err)
	}
}

func TestHostedLearningReferenceCommitsWithTerminalTurnAndUsesLeaseCAS(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "hosted-learning")
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "以后核对测试", IdempotencyKey: "hosted-learning", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-hosted", Role: "assistant", Text: "完成", CreatedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	refs, err := repository.ClaimHostedLearning(t.Context(), 10, time.Minute)
	if err != nil || len(refs) != 1 || refs[0].TurnID != accepted.Turn.ID || refs[0].UserID != userID || refs[0].WorkspaceID != workspaceID {
		t.Fatalf("refs=%+v err=%v", refs, err)
	}
	var columns int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM information_schema.columns WHERE table_name='workspace_agent_hosted_learning_refs' AND column_name IN ('user_text','assistant_text','prompt','response')`).Scan(&columns); err != nil || columns != 0 {
		t.Fatalf("outbox contains body columns: count=%d err=%v", columns, err)
	}
	stale := refs[0]
	firstToken := stale.LeaseToken
	stale.LeaseToken = "wrong-token"
	if err = repository.CompleteHostedLearning(t.Context(), stale); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("stale completion=%v", err)
	}
	if err = repository.RetryHostedLearning(t.Context(), refs[0], 0); err != nil {
		t.Fatal(err)
	}
	refs, err = repository.ClaimHostedLearning(t.Context(), 10, time.Minute)
	if err != nil || len(refs) != 1 || refs[0].LeaseToken == firstToken {
		t.Fatalf("reclaimed=%+v err=%v", refs, err)
	}
	if err = repository.CompleteHostedLearning(t.Context(), refs[0]); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresRepositoryPreservesFrozenMaxOutputTokens(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "frozen-max-output")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	lock := testModelLock
	lock.CredentialUserID = userID
	lock.ContextWindowTokens = 128000
	lock.MaxOutputTokens = 8192
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "冻结输出上限", IdempotencyKey: "frozen-output", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: lock})
	if err != nil {
		t.Fatal(err)
	}
	var stored int
	if err = pool.QueryRow(t.Context(), `SELECT model_max_output_tokens FROM workspace_agent_turns WHERE id=$1`, accepted.Turn.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 8192 {
		t.Fatalf("stored max output tokens = %d, want 8192", stored)
	}
	detail, err := service.GetConversation(t.Context(), userID, workspaceID, accepted.Conversation.ID)
	if err != nil || len(detail.Turns) != 1 || detail.Turns[0].Model.MaxOutputTokens != 8192 || detail.Turns[0].Model.CredentialUserID != userID {
		t.Fatalf("reloaded turn = %#v, err=%v", detail.Turns, err)
	}
}

func TestPostgresRepositoryRetryFailedTurnIsAtomic(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "retry-failed-turn")
	service, _ := workspaceagent.New(repository)
	source, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "retry me", IdempotencyKey: "source", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, FailureCode: "runtime_failed", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: source.Conversation.ID, Text: source.Message.Text, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, RetryTurnID: source.Turn.ID}
	var wg sync.WaitGroup
	results := make([]workspaceagent.Acceptance, 2)
	errs := make([]error, 2)
	for index := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			candidate := request
			candidate.IdempotencyKey = fmt.Sprintf("retry-%d", i)
			results[i], errs[i] = service.StartTurn(t.Context(), candidate)
		}(index)
	}
	wg.Wait()
	accepted := -1
	for index, retryErr := range errs {
		if retryErr == nil {
			accepted = index
		} else if !errors.Is(retryErr, workspaceagent.ErrConflict) {
			t.Fatalf("concurrent errors=%#v", errs)
		}
	}
	if accepted < 0 || results[accepted].Message.ID != source.Message.ID || results[accepted].Turn.RetrySourceTurnID != source.Turn.ID {
		t.Fatalf("results=%#v errors=%#v", results, errs)
	}
	var messageCount, turnCount int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_chat_messages WHERE conversation_id=$1 AND role='user'`, source.Conversation.ID).Scan(&messageCount); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_agent_turns WHERE conversation_id=$1`, source.Conversation.ID).Scan(&turnCount); err != nil {
		t.Fatal(err)
	}
	if messageCount != 1 || turnCount != 2 {
		t.Fatalf("messageCount=%d turnCount=%d", messageCount, turnCount)
	}
	idempotent := request
	idempotent.IdempotencyKey = fmt.Sprintf("retry-%d", accepted)
	replayed, err := service.StartTurn(t.Context(), idempotent)
	if err != nil || replayed.Turn.ID != results[accepted].Turn.ID || replayed.Message.ID != source.Message.ID {
		t.Fatalf("idempotent replay=%#v err=%v", replayed, err)
	}
	if _, _, err = service.CancelTurn(t.Context(), userID, workspaceID, source.Conversation.ID, replayed.Turn.ID, replayed.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	if err = service.DeleteConversation(t.Context(), userID, workspaceID, source.Conversation.ID); err != nil {
		t.Fatalf("soft delete retry chain: %v", err)
	}
	if _, err = pool.Exec(t.Context(), `DELETE FROM workspace_chat_conversations WHERE id=$1`, source.Conversation.ID); err != nil {
		t.Fatalf("hard cleanup retry chain: %v", err)
	}
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_agent_turns WHERE conversation_id=$1`, source.Conversation.ID).Scan(&turnCount); err != nil || turnCount != 0 {
		t.Fatalf("hard cleanup turnCount=%d err=%v", turnCount, err)
	}
}

func TestPostgresRepositorySerializesQuestionContinuation(t *testing.T) {
	repository, _, workspaceID, userID := newPostgresFixture(t, "question-continuation")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	source, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "需要环境", IdempotencyKey: "question-source", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "question-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(agentruntime.NativeQuestion{ID: "question-pg", Message: "请选择发布环境", Options: []string{"测试", "生产"}})
	checkpointed, _, err := repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventQuestionRequested, Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), checkpointed, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: checkpointed.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: uuid.NewString(), Role: "assistant", Text: "请选择发布环境", CreatedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	response := &workspaceagent.QuestionResponse{TurnID: source.Turn.ID, QuestionID: "question-pg", Action: workspaceagent.QuestionResponseAccept, Answer: "测试"}
	request := workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: source.Conversation.ID, Text: workspaceagent.QuestionResponseText(agentruntime.NativeQuestion{ID: "question-pg", Message: "请选择发布环境"}, response), IdempotencyKey: "question-answer", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, QuestionResponse: response}

	var wg sync.WaitGroup
	results, errs := make([]workspaceagent.Acceptance, 2), make([]error, 2)
	for index := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = service.StartTurn(t.Context(), request)
		}(index)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || results[0].Turn.ID != results[1].Turn.ID {
		t.Fatalf("same-key results=%#v errors=%#v", results, errs)
	}
	different := request
	different.IdempotencyKey = "question-answer-again"
	if _, err = service.StartTurn(t.Context(), different); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("cross-key duplicate response error=%v", err)
	}
	foreign := request
	foreign.IdempotencyKey, foreign.UserID = "question-answer-foreign", uuid.NewString()
	if _, err = service.StartTurn(t.Context(), foreign); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("cross-user response error=%v", err)
	}
	detail, err := service.GetConversation(t.Context(), userID, workspaceID, source.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := workspaceagent.QuestionResponseFromAcceptance(workspaceagent.Acceptance{Events: detail.Events[len(detail.Events)-1:]}); !workspaceagent.SameQuestionResponse(got, response) {
		t.Fatalf("persisted question response=%#v events=%#v", got, detail.Events)
	}
}

func TestPostgresRepositoryPersistsConversationTypeAndDefaultsLegacyRows(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "conversation-type")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "解释平台", IdempotencyKey: "assistant-type", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := repository.GetConversation(t.Context(), userID, workspaceID, accepted.Conversation.ID)
	if err != nil || persisted.Conversation.Type != workspaceagent.ConversationTypeAssistantChat {
		t.Fatalf("persisted conversation=%#v err=%v", persisted.Conversation, err)
	}
	legacyID := "legacy-" + accepted.Conversation.ID
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id,title,created_at,updated_at) VALUES($1,$2,$3,'legacy',now(),now())`, legacyID, userID, workspaceID); err != nil {
		t.Fatal(err)
	}
	legacy, err := repository.GetConversation(t.Context(), userID, workspaceID, legacyID)
	if err != nil || legacy.Conversation.Type != workspaceagent.ConversationTypeAgentSession {
		t.Fatalf("legacy conversation=%#v err=%v", legacy.Conversation, err)
	}
}

func TestPostgresRepositoryPersistsAssistantFeaturesInFirstSeenOrder(t *testing.T) {
	repository, _, workspaceID, userID := newPostgresFixture(t, "assistant-features")
	service, _ := workspaceagent.New(repository)
	first, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "AgentBot", IdempotencyKey: "assistant-feature-1", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat, AssistantFeature: workspaceagent.AssistantFeatureAgentBot})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.CancelTurn(t.Context(), userID, workspaceID, first.Conversation.ID, first.Turn.ID, first.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	second, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: first.Conversation.ID, Text: "Workflow", IdempotencyKey: "assistant-feature-2", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat, AssistantFeature: workspaceagent.AssistantFeatureWorkflow})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.CancelTurn(t.Context(), userID, workspaceID, second.Conversation.ID, second.Turn.ID, second.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: first.Conversation.ID, Text: "AgentBot again", IdempotencyKey: "assistant-feature-3", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat, AssistantFeature: workspaceagent.AssistantFeatureAgentBot}); err != nil {
		t.Fatal(err)
	}
	detail, err := service.GetConversation(t.Context(), userID, workspaceID, first.Conversation.ID)
	if err != nil || len(detail.Conversation.AssistantFeatures) != 2 || detail.Conversation.AssistantFeatures[0] != workspaceagent.AssistantFeatureAgentBot || detail.Conversation.AssistantFeatures[1] != workspaceagent.AssistantFeatureWorkflow {
		t.Fatalf("assistant features=%#v err=%v", detail.Conversation.AssistantFeatures, err)
	}
	listed, err := service.ListConversations(t.Context(), userID, workspaceID, workspaceagent.ConversationTypeAssistantChat)
	if err != nil || len(listed) != 1 || len(listed[0].AssistantFeatures) != 2 {
		t.Fatalf("listed=%#v err=%v", listed, err)
	}
}

func TestPostgresRepositoryAtomicallyInitializesLegacyAgentSessionRuntime(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "legacy-runtime")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	conversationID := "legacy-runtime-" + workspaceID
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id,title,created_at,updated_at) VALUES($1,$2,$3,'legacy',now(),now())`, conversationID, userID, workspaceID); err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: conversationID, Text: "resume", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256}
	results := make([]workspaceagent.Acceptance, 2)
	errs := make([]error, 2)
	runtimes := []string{"codex", "claude"}
	var group sync.WaitGroup
	for index := range runtimes {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			candidate := request
			candidate.IdempotencyKey = "legacy-runtime-" + runtimes[index]
			candidate.RuntimeID = runtimes[index]
			results[index], errs[index] = service.StartTurn(t.Context(), candidate)
		}(index)
	}
	group.Wait()
	succeeded := -1
	for index, acceptErr := range errs {
		if acceptErr == nil {
			if succeeded >= 0 {
				t.Fatalf("competing runtimes %s and %s were both accepted", runtimes[succeeded], runtimes[index])
			}
			succeeded = index
		} else if !errors.Is(acceptErr, workspaceagent.ErrConflict) {
			t.Fatalf("runtime initialization errors=%#v", errs)
		}
	}
	if succeeded < 0 || results[succeeded].Conversation.RuntimeID != runtimes[succeeded] {
		t.Fatalf("results=%#v errors=%#v", results, errs)
	}
	persisted, err := repository.GetConversation(t.Context(), userID, workspaceID, conversationID)
	if err != nil || persisted.Conversation.RuntimeID != runtimes[succeeded] || len(persisted.Turns) != 1 || persisted.Turns[0].ID != results[succeeded].Turn.ID {
		t.Fatalf("persisted=%#v turns=%#v err=%v", persisted.Conversation, persisted.Turns, err)
	}
}

func TestPostgresRepositorySwitchesPreparedRuntimeBeforeFirstTurn(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "prepared-runtime")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	conversationID := "prepared-runtime-" + workspaceID
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id,title,runtime_id,created_at,updated_at) VALUES($1,$2,$3,'prepared','codex',now(),now())`, conversationID, userID, workspaceID); err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: conversationID, Text: "start", IdempotencyKey: "prepared-runtime-first", RuntimeID: "claude", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256}
	accepted, err := service.StartTurn(t.Context(), request)
	if err != nil || accepted.Conversation.RuntimeID != "claude" {
		t.Fatalf("acceptance=%#v err=%v", accepted.Conversation, err)
	}
	request.IdempotencyKey, request.RuntimeID = "prepared-runtime-second", "codex"
	if _, err = service.StartTurn(t.Context(), request); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("switch runtime after first turn error=%v", err)
	}
}

func TestPostgresRepositoryRenamesAndSoftDeletesIdleConversation(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "conversation-lifecycle")
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "原始标题", IdempotencyKey: "lifecycle", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.RenameConversation(t.Context(), userID, workspaceID, accepted.Conversation.ID, "自定义名称"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.RenameConversation(t.Context(), uuid.NewString(), workspaceID, accepted.Conversation.ID, "越权"); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign owner rename error=%v", err)
	}
	if err = service.DeleteConversation(t.Context(), userID, "workspace-other", accepted.Conversation.ID); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign workspace delete error=%v", err)
	}
	if err = service.DeleteConversation(t.Context(), userID, workspaceID, accepted.Conversation.ID); !errors.Is(err, workspaceagent.ErrTurnActive) {
		t.Fatalf("active delete error=%v", err)
	}
	if _, _, err = service.CancelTurn(t.Context(), userID, workspaceID, accepted.Conversation.ID, accepted.Turn.ID, accepted.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	continued, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: accepted.Conversation.ID, Text: "继续", IdempotencyKey: "lifecycle-continued", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil || continued.Conversation.Title != "自定义名称" {
		t.Fatalf("continued=%#v err=%v", continued.Conversation, err)
	}
	if _, _, err = service.CancelTurn(t.Context(), userID, workspaceID, accepted.Conversation.ID, continued.Turn.ID, continued.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	if err = service.DeleteConversation(t.Context(), userID, workspaceID, accepted.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.GetConversation(t.Context(), userID, workspaceID, accepted.Conversation.ID); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("deleted get error=%v", err)
	}
	if _, err = service.FindAcceptance(t.Context(), userID, workspaceID, "lifecycle", workspaceagent.ConversationTypeAgentSession); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("deleted idempotency error=%v", err)
	}
	if _, err = service.SubscribeEvents(t.Context(), userID, workspaceID, accepted.Conversation.ID, 0); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("deleted subscribe error=%v", err)
	}
	var title string
	var deletedAt *time.Time
	if err = pool.QueryRow(t.Context(), `SELECT title,deleted_at FROM workspace_chat_conversations WHERE id=$1`, accepted.Conversation.ID).Scan(&title, &deletedAt); err != nil || title != "自定义名称" || deletedAt == nil {
		t.Fatalf("tombstone title=%q deletedAt=%v err=%v", title, deletedAt, err)
	}
}

func TestPostgresRepositoryPersistsImmutableAgentSessionExecutionBinding(t *testing.T) {
	repository, _, workspaceID, userID := newPostgresFixture(t, "agent-session-binding")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: workspaceID, UserID: userID, ConversationID: "chat-bound-" + workspaceID, CreateConversation: true,
		Text: "从飞书继续", IdempotencyKey: "lark-bound-session", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256,
		ConversationType: workspaceagent.ConversationTypeAgentSession, AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 7,
	})
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := repository.GetConversation(t.Context(), userID, workspaceID, accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	conversation := persisted.Conversation
	if conversation.AgentBotID != "assistant" || conversation.AgentBotRevision != 1 || conversation.EnvironmentGeneration != 7 {
		t.Fatalf("execution binding = %#v", conversation)
	}
}

func TestPostgresRepositoryConcurrentAcceptReturnsOneTurn(t *testing.T) {
	repository, _, workspaceID, userID := newPostgresFixture(t, "idempotency")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "完成前序 Turn", IdempotencyKey: "seed", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-seed", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-seed", Role: "assistant", Text: "done", CreatedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	const callers = 8
	results := make(chan workspaceagent.Acceptance, callers)
	errs := make(chan error, callers)
	var group sync.WaitGroup
	for index := 0; index < callers; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			accepted, acceptErr := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: seed.Conversation.ID, Text: "同一请求", IdempotencyKey: "submit-one", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
			if acceptErr != nil {
				errs <- acceptErr
				return
			}
			results <- accepted
		}()
	}
	group.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent StartTurn() error = %v", err)
	}
	var turnID string
	for result := range results {
		if turnID == "" {
			turnID = result.Turn.ID
		}
		if result.Turn.ID != turnID {
			t.Fatalf("multiple Turns accepted: %s and %s", turnID, result.Turn.ID)
		}
	}
}

func TestPostgresRepositoryPersistsOpaqueMemorySnapshotReference(t *testing.T) {
	repository, _, workspaceID, userID := newPostgresFixture(t, "snapshot-reference")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "使用已由 Memory Engine 校验的快照", IdempotencyKey: "snapshot-reference", PersonalMemorySnapshotID: "personal-snapshot-independent", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Turn.PersonalMemorySnapshotID != "personal-snapshot-independent" || accepted.Turn.PersonalMemorySnapshotSHA256 != snapshotSHA256 {
		t.Fatalf("turn=%#v", accepted.Turn)
	}
}

func TestPostgresRepositorySubscriptionUsesDurableConversationCursorAndOwnerScope(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "event-cursor")
	if err := notification.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	notifications, err := notification.NewService(pool, notification.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err = notifications.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(notifications.Close)
	repository.SetEventWake(notifications.SubscribeWake)
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "订阅持久事件", IdempotencyKey: "event-cursor", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if len(accepted.Events) != 1 || accepted.Events[0].Cursor == 0 {
		t.Fatalf("accepted events = %#v", accepted.Events)
	}
	if _, err := service.SubscribeEvents(t.Context(), "00000000-0000-4000-8000-000000000099", workspaceID, accepted.Conversation.ID, 0); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("cross-user SubscribeEvents() error = %v, want %v", err, workspaceagent.ErrNotFound)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	subscription, err := service.SubscribeEvents(ctx, userID, workspaceID, accepted.Conversation.ID, accepted.Events[0].Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(subscription.Backlog) != 0 {
		t.Fatalf("after accepted cursor backlog = %#v", subscription.Backlog)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "subscription-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	_, appended, err := repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	if appended.Cursor <= accepted.Events[0].Cursor {
		t.Fatalf("appended cursor = %d, accepted cursor = %d", appended.Cursor, accepted.Events[0].Cursor)
	}
	select {
	case event := <-subscription.Events:
		if event.Cursor != appended.Cursor || event.TurnID != accepted.Turn.ID || event.Sequence != 2 {
			t.Fatalf("streamed event = %#v, appended=%#v", event, appended)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for PostgreSQL incremental event")
	}
}

func TestPostgresProposalPersistsDecisionResultAndAuditEvents(t *testing.T) {
	repository, _, workspaceID, userID := newPostgresFixture(t, "proposal")
	turns, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := turns.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "创建任务提案", IdempotencyKey: "proposal-turn", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	proposals, err := workspaceagent.NewProposalService(repository)
	if err != nil {
		t.Fatal(err)
	}
	if err = proposals.SetActionReceiptVerifier(workspaceagent.ActionReceiptVerifierFunc(func(_ context.Context, _ identity.Principal, _ workspaceagent.ActionProposal, result workspaceagent.ActionResult) (workspaceagent.ActionResult, error) {
		return result, nil
	})); err != nil {
		t.Fatal(err)
	}
	proposal, err := proposals.Propose(t.Context(), workspaceagent.ProposeActionRequest{ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, WorkspaceID: workspaceID, UserID: userID, Kind: workspaceagent.ActionDevelopmentEnvironmentCreate, Summary: "创建开发机", Payload: json.RawMessage(`{"workspaceId":"` + workspaceID + `","name":"review-lab"}`)})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: userID, WorkspaceIDs: []string{workspaceID}}
	applied, err := proposals.CompleteActionForm(t.Context(), principal, workspaceagent.CompleteActionFormRequest{WorkspaceID: workspaceID, ProposalID: proposal.ID, ExpectedRevision: proposal.Revision, IdempotencyKey: "action-form-receipt", Result: workspaceagent.ActionResult{ResourceKind: "development_environment", ResourceID: "dev-created"}})
	if err != nil {
		t.Fatal(err)
	}
	if applied.Status != workspaceagent.ProposalApplied || applied.Result == nil {
		t.Fatalf("applied=%#v", applied)
	}
	detail, err := turns.GetConversation(t.Context(), userID, workspaceID, accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Proposals) != 1 || detail.Proposals[0].Status != workspaceagent.ProposalApplied {
		t.Fatalf("proposals = %#v", detail.Proposals)
	}
	wantTypes := map[workspaceagent.EventType]bool{workspaceagent.EventProposalCreated: false, workspaceagent.EventProposalApproved: false, workspaceagent.EventProposalApplied: false}
	for _, event := range detail.Events {
		if _, ok := wantTypes[event.Type]; ok {
			wantTypes[event.Type] = true
		}
	}
	for eventType, seen := range wantTypes {
		if !seen {
			t.Fatalf("missing audit event %s in %#v", eventType, detail.Events)
		}
	}
}

func TestPostgresCancelFencesLeasedWorker(t *testing.T) {
	repository, _, workspaceID, userID := newPostgresFixture(t, "cancel")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "停止执行", IdempotencyKey: "cancel", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-cancel", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	canceled, event, err := service.CancelTurn(t.Context(), userID, workspaceID, accepted.Conversation.ID, accepted.Turn.ID, accepted.Turn.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if canceled.Status != workspaceagent.TurnCanceled || event.Type != workspaceagent.EventTurnCanceled {
		t.Fatalf("canceled=%#v event=%#v", canceled, event)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, FailureCode: "late", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); !errors.Is(err, workspaceagent.ErrLeaseLost) {
		t.Fatalf("late Apply() error = %v, want %v", err, workspaceagent.ErrLeaseLost)
	}
}

func newPostgresFixture(t *testing.T, name string) (*workspaceagent.PostgresRepository, *pgxpool.Pool, string, string) {
	t.Helper()
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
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
	repository, err := workspaceagent.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	suffix := fmt.Sprintf("%s-%x", name, time.Now().UnixNano())
	workspaceID := "workspace-agent-" + suffix
	userID := fmt.Sprintf("00000000-0000-4000-8000-%012x", time.Now().UnixNano()&0xffffffffffff)
	if _, err = pool.Exec(t.Context(), "INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Agent test','active','test',now(),now())", userID, userID+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), "INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,$2,false,now(),now(),'00000000-0000-4000-8000-000000000001')", workspaceID, workspaceID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id=$1", userID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM workspaces WHERE id=$1", workspaceID)
	})
	return repository, pool, workspaceID, userID
}

// 已退役的 Agent Cowork 会话在迁移时连同 Turn、消息和事件一起删除，列和放宽的约束也被去掉。
// 迁移重复执行时不再改变表结构。
func TestPostgresRepositoryMigrationRetiresAgentCoworkConversations(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "agent-cowork")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	start := func(key string) workspaceagent.Acceptance {
		t.Helper()
		accepted, startErr := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: "群里的问题", IdempotencyKey: key, PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
		if startErr != nil {
			t.Fatal(startErr)
		}
		return accepted
	}
	legacy, kept := start("legacy-cowork"), start("kept-assistant")
	// 模拟旧版 022 留下的表结构和一条助手会话。
	for _, statement := range []string{
		`ALTER TABLE workspace_chat_conversations ADD COLUMN agent_cowork_id text NOT NULL DEFAULT ''`,
		`ALTER TABLE workspace_chat_conversations DROP CONSTRAINT workspace_chat_conversations_type_check`,
		`ALTER TABLE workspace_chat_conversations ADD CONSTRAINT workspace_chat_conversations_type_check CHECK (conversation_type IN ('assistant_chat', 'agent_session', 'agent_cowork'))`,
		`ALTER TABLE workspace_chat_conversations DROP CONSTRAINT workspace_chat_conversations_runtime_check`,
		`ALTER TABLE workspace_chat_conversations ADD CONSTRAINT workspace_chat_conversations_runtime_check CHECK ((conversation_type = 'assistant_chat' AND runtime_id = '') OR (conversation_type IN ('agent_session', 'agent_cowork') AND runtime_id IN ('', 'codex', 'claude')))`,
		`UPDATE workspace_chat_conversations SET conversation_type='agent_cowork', runtime_id='claude', agent_cowork_id='acw-1' WHERE id='` + legacy.Conversation.ID + `'`,
		`ALTER TABLE workspace_chat_conversations ADD CONSTRAINT workspace_chat_conversations_agent_cowork_check CHECK ((conversation_type = 'agent_cowork') = (agent_cowork_id <> ''))`,
	} {
		if _, err = pool.Exec(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	for attempt := range 2 {
		if err = repository.Migrate(t.Context()); err != nil {
			t.Fatalf("migration attempt %d: %v", attempt, err)
		}
	}
	var remaining int
	if err = pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM workspace_chat_conversations WHERE id=$1)+(SELECT count(*) FROM workspace_agent_turns WHERE id=$2)+(SELECT count(*) FROM workspace_chat_messages WHERE conversation_id=$1)+(SELECT count(*) FROM workspace_agent_events WHERE turn_id=$2)+(SELECT count(*) FROM workspace_agent_turn_jobs WHERE turn_id=$2)`, legacy.Conversation.ID, legacy.Turn.ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("retired conversation rows remain: %d %v", remaining, err)
	}
	if _, err = repository.GetConversation(t.Context(), userID, workspaceID, kept.Conversation.ID); err != nil {
		t.Fatalf("an assistant_chat conversation was removed: %v", err)
	}
	var column bool
	if err = pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_name='workspace_chat_conversations' AND column_name='agent_cowork_id')`).Scan(&column); err != nil || column {
		t.Fatalf("agent_cowork_id column remains: %t %v", column, err)
	}
	for name, statement := range map[string]string{
		"assistant_chat with runtime": `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id,conversation_type,title,action_mode_requested,action_mode_revision,runtime_id,created_at,updated_at) VALUES('chat-invalid-1',$1,$2,'assistant_chat','t','smart_approval',1,'codex',now(),now())`,
		"retired agent_cowork":        `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id,conversation_type,title,action_mode_requested,action_mode_revision,runtime_id,created_at,updated_at) VALUES('chat-invalid-2',$1,$2,'agent_cowork','t','automatic',1,'codex',now(),now())`,
		"unknown type":                `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id,conversation_type,title,action_mode_requested,action_mode_revision,created_at,updated_at) VALUES('chat-invalid-3',$1,$2,'agent_other','t','automatic',1,now(),now())`,
	} {
		if _, err = pool.Exec(t.Context(), statement, userID, workspaceID); err == nil {
			t.Fatalf("%s was accepted by the database", name)
		}
	}
}

func TestPostgresRepositoryDeleteConversationAllowsWaitingAndExpiredRunningTurns(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "delete-running-states")
	service, _ := workspaceagent.New(repository)

	startRunning := func(key string) (workspaceagent.Acceptance, workspaceagent.Lease) {
		t.Helper()
		accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
			WorkspaceID: workspaceID, UserID: userID, Text: "test " + key,
			IdempotencyKey: key, PersonalMemorySnapshotID: "snapshot",
			PersonalMemorySnapshotSHA256: snapshotSHA256,
			ConversationType:             workspaceagent.ConversationTypeAssistantChat,
		})
		if err != nil {
			t.Fatal(err)
		}
		lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-" + key, LeaseTTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		running, _, err := repository.Apply(t.Context(), lease, workspaceagent.Update{
			Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision,
			Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning},
		})
		if err != nil {
			t.Fatal(err)
		}
		return accepted, running
	}

	// 1. 正常活跃租约的 running turn 仍阻断删除；租约过期后允许删除并将 turn/job 置为 canceled。
	expiredAcc, _ := startRunning("expired-lease")
	if err := service.DeleteConversation(t.Context(), userID, workspaceID, expiredAcc.Conversation.ID); !errors.Is(err, workspaceagent.ErrTurnActive) {
		t.Fatalf("active running delete err = %v, want ErrTurnActive", err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE workspace_agent_turn_jobs SET lease_until=clock_timestamp()-interval '1 minute' WHERE turn_id=$1`, expiredAcc.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteConversation(t.Context(), userID, workspaceID, expiredAcc.Conversation.ID); err != nil {
		t.Fatalf("expired-lease delete err = %v", err)
	}
	var turnStatus, jobState string
	if err := pool.QueryRow(t.Context(), `SELECT t.status,j.state FROM workspace_agent_turns t JOIN workspace_agent_turn_jobs j ON j.turn_id=t.id WHERE t.id=$1`, expiredAcc.Turn.ID).Scan(&turnStatus, &jobState); err != nil || turnStatus != "canceled" || jobState != "canceled" {
		t.Fatalf("expired-lease turn=%q job=%q err=%v", turnStatus, jobState, err)
	}

	// 2. 等待人工提问（question.requested）的 running turn 允许删除。
	questionAcc, questionLease := startRunning("waiting-question")
	questionData := json.RawMessage(`{"questionId":"q-1","prompt":"continue?"}`)
	if _, _, err := repository.Apply(t.Context(), questionLease, workspaceagent.Update{
		Disposition: workspaceagent.Checkpoint, ExpectedRevision: questionLease.Turn.Revision,
		Event: workspaceagent.Event{Type: workspaceagent.EventQuestionRequested, Data: questionData},
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteConversation(t.Context(), userID, workspaceID, questionAcc.Conversation.ID); err != nil {
		t.Fatalf("waiting-question delete err = %v", err)
	}

	// 3. 等待人工审批（pending proposal）的 running turn 允许删除。
	proposalAcc, _ := startRunning("waiting-proposal")
	now := time.Now().UTC()
	if _, err := repository.CreateProposal(t.Context(), workspaceagent.ActionProposal{
		ID: "prop-del-1", ConversationID: proposalAcc.Conversation.ID, TurnID: proposalAcc.Turn.ID,
		WorkspaceID: workspaceID, UserID: userID, Kind: workspaceagent.ActionTaskCreate,
		Summary: "approve task", Payload: json.RawMessage(`{"title":"demo"}`),
		Status: workspaceagent.ProposalPending, Revision: 1, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteConversation(t.Context(), userID, workspaceID, proposalAcc.Conversation.ID); err != nil {
		t.Fatalf("waiting-proposal delete err = %v", err)
	}
}
