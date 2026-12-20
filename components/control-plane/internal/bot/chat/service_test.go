package workspaceagent_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func TestConversationLifecycleRenamesBothTypesAndSoftDeletesOnlyIdleConversation(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	for index, conversationType := range []workspaceagent.ConversationType{workspaceagent.ConversationTypeAssistantChat, workspaceagent.ConversationTypeAgentSession} {
		accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "原始标题", IdempotencyKey: "lifecycle-" + string(rune('a'+index)), PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: conversationType})
		if err != nil {
			t.Fatal(err)
		}
		renamed, err := service.RenameConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID, "  自定义会话名称  ")
		if err != nil || renamed.Title != "自定义会话名称" || renamed.Type != conversationType {
			t.Fatalf("renamed=%#v err=%v", renamed, err)
		}
		if err = service.DeleteConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID); !errors.Is(err, workspaceagent.ErrTurnActive) {
			t.Fatalf("active delete error=%v", err)
		}
		if _, err = service.RenameConversation(t.Context(), "user-b", "workspace-a", accepted.Conversation.ID, "越权"); !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatalf("foreign owner rename error=%v", err)
		}
		if err = service.DeleteConversation(t.Context(), "user-a", "workspace-b", accepted.Conversation.ID); !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatalf("foreign workspace delete error=%v", err)
		}
		if _, _, err = service.CancelTurn(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID, accepted.Turn.ID, accepted.Turn.Revision); err != nil {
			t.Fatal(err)
		}
		continued, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: accepted.Conversation.ID, Text: "继续", IdempotencyKey: "continued-" + string(rune('a'+index)), PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: conversationType})
		if err != nil || continued.Conversation.Title != "自定义会话名称" {
			t.Fatalf("continued=%#v err=%v", continued.Conversation, err)
		}
		if _, _, err = service.CancelTurn(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID, continued.Turn.ID, continued.Turn.Revision); err != nil {
			t.Fatal(err)
		}
		if err = service.DeleteConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID); err != nil {
			t.Fatal(err)
		}
		if _, err = service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID); !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatalf("deleted get error=%v", err)
		}
		if _, err = service.FindAcceptance(t.Context(), "user-a", "workspace-a", "lifecycle-"+string(rune('a'+index)), workspaceagent.ConversationTypeAgentSession); !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatalf("deleted retry error=%v", err)
		}
		if _, err = service.SubscribeEvents(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID, 0); !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatalf("deleted subscribe error=%v", err)
		}
	}
	if _, err := service.RenameConversation(t.Context(), "user-a", "workspace-a", "missing", strings.Repeat("名", 121)); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("long title error=%v", err)
	}
}

const snapshotSHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestServiceStartTurnCreatesConversationUserMessageAndQueuedTurn(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 23, 10, 0, 0, 0, time.UTC)
	(*service.NowPtrForTest()) = func() time.Time { return now }

	accepted, err := service.StartTurn(context.Background(), workspaceagent.StartTurnRequest{
		WorkspaceID:                  "workspace-a",
		UserID:                       "user-a",
		Text:                         "梳理这个仓库的任务队列",
		IdempotencyKey:               "chat-submit-1",
		PersonalMemorySnapshotID:     "personal-snapshot-1",
		PersonalMemorySnapshotSHA256: snapshotSHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Conversation.ID == "" || accepted.Conversation.UserID != "user-a" || accepted.Conversation.WorkspaceID != "workspace-a" {
		t.Fatalf("conversation = %#v", accepted.Conversation)
	}
	if accepted.Conversation.Type != workspaceagent.ConversationTypeAgentSession {
		t.Fatalf("conversation type = %q, want %q", accepted.Conversation.Type, workspaceagent.ConversationTypeAgentSession)
	}
	if accepted.Message.Role != "user" || accepted.Message.Text != "梳理这个仓库的任务队列" {
		t.Fatalf("message = %#v", accepted.Message)
	}
	if accepted.Turn.Status != workspaceagent.TurnQueued || accepted.Turn.PersonalMemorySnapshotID != "personal-snapshot-1" || accepted.Turn.PersonalMemorySnapshotSHA256 != snapshotSHA256 || accepted.Job.State != workspaceagent.JobQueued {
		t.Fatalf("acceptance = %#v", accepted)
	}
	if len(accepted.Events) != 1 || accepted.Events[0].Sequence != 1 || accepted.Events[0].Type != workspaceagent.EventTurnAccepted {
		t.Fatalf("initial events = %#v", accepted.Events)
	}
}

func TestServiceStartTurnIdempotencyReturnsOriginalAcceptance(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "排查失败", IdempotencyKey: "submit-1", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256}
	first, err := service.StartTurn(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.StartTurn(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if second.Turn.ID != first.Turn.ID || second.Conversation.ID != first.Conversation.ID || second.Job.RunID != first.Job.RunID {
		t.Fatalf("idempotent acceptance changed identity: first=%#v second=%#v", first, second)
	}
	if len(second.Events) != 1 || second.Message.ID != first.Message.ID {
		t.Fatalf("idempotent retry generated another message or event: first=%#v second=%#v", first, second)
	}
	differentSnapshot := request
	differentSnapshot.PersonalMemorySnapshotID = "personal-snapshot-racing-retry"
	differentSnapshot.PersonalMemorySnapshotSHA256 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	retried, err := service.StartTurn(context.Background(), differentSnapshot)
	if err != nil || retried.Turn.PersonalMemorySnapshotID != first.Turn.PersonalMemorySnapshotID {
		t.Fatalf("concurrent-style retry did not preserve original frozen Memory: acceptance=%#v error=%v", retried, err)
	}
	differentText := request
	differentText.Text = "不同请求"
	if _, err = service.StartTurn(context.Background(), differentText); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("different request error = %v, want %v", err, workspaceagent.ErrIdempotencyConflict)
	}
	differentType := request
	differentType.ConversationType = workspaceagent.ConversationTypeAssistantChat
	if _, err = service.StartTurn(context.Background(), differentType); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("different conversation type error = %v, want %v", err, workspaceagent.ErrIdempotencyConflict)
	}
}

func TestAssistantFeaturePersistsStableConversationTagsAndIdempotency(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	request := workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "解释 AgentBot", IdempotencyKey: "assistant-feature-1", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat, AssistantFeature: workspaceagent.AssistantFeatureAgentBot}
	first, err := service.StartTurn(t.Context(), request)
	if err != nil || len(first.Conversation.AssistantFeatures) != 1 || first.Conversation.AssistantFeatures[0] != workspaceagent.AssistantFeatureAgentBot {
		t.Fatalf("first=%#v err=%v", first.Conversation, err)
	}
	differentFeature := request
	differentFeature.AssistantFeature = workspaceagent.AssistantFeatureWorkflow
	if _, err = service.StartTurn(t.Context(), differentFeature); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("different feature idempotency error=%v, want %v", err, workspaceagent.ErrIdempotencyConflict)
	}
	if _, _, err = service.CancelTurn(t.Context(), "user-a", "workspace-a", first.Conversation.ID, first.Turn.ID, first.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	second, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: first.Conversation.ID, Text: "解释 Workflow", IdempotencyKey: "assistant-feature-2", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat, AssistantFeature: workspaceagent.AssistantFeatureWorkflow})
	if err != nil || len(second.Conversation.AssistantFeatures) != 2 || second.Conversation.AssistantFeatures[0] != workspaceagent.AssistantFeatureAgentBot || second.Conversation.AssistantFeatures[1] != workspaceagent.AssistantFeatureWorkflow {
		t.Fatalf("second=%#v err=%v", second.Conversation, err)
	}
	if _, _, err = service.CancelTurn(t.Context(), "user-a", "workspace-a", second.Conversation.ID, second.Turn.ID, second.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	duplicate, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: first.Conversation.ID, Text: "继续 AgentBot", IdempotencyKey: "assistant-feature-3", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAssistantChat, AssistantFeature: workspaceagent.AssistantFeatureAgentBot})
	if err != nil || len(duplicate.Conversation.AssistantFeatures) != 2 {
		t.Fatalf("duplicate=%#v err=%v", duplicate.Conversation, err)
	}
	if _, err = service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "invalid", IdempotencyKey: "assistant-feature-invalid", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAgentSession, AssistantFeature: workspaceagent.AssistantFeatureAgentBot}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("agent session feature error=%v, want %v", err, workspaceagent.ErrInvalid)
	}
}

func TestServiceFreezesAgentSessionRuntimeAndRejectsSwitch(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	first, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "first", IdempotencyKey: "runtime-first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, RuntimeID: "codex"})
	if err != nil || first.Conversation.RuntimeID != "codex" {
		t.Fatalf("first=%#v err=%v", first.Conversation, err)
	}
	if _, err = service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: first.Conversation.ID, Text: "switch", IdempotencyKey: "runtime-switch", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, RuntimeID: "claude"}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("runtime switch error=%v, want %v", err, workspaceagent.ErrConflict)
	}
}

func TestRetryFailedTurnReusesMessageAndSerializesSource(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	start := func(key, conversationID, text, retryTurnID string) (workspaceagent.Acceptance, error) {
		return service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: conversationID, Text: text, IdempotencyKey: key, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, RetryTurnID: retryTurnID})
	}
	failTurn := func() {
		lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, FailureCode: "runtime_failed", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}})
		if err != nil {
			t.Fatal(err)
		}
	}

	source, err := start("source", "", "same text", "")
	if err != nil {
		t.Fatal(err)
	}
	failTurn()
	retry, err := start("retry-1", source.Conversation.ID, source.Message.Text, source.Turn.ID)
	if err != nil || retry.Message.ID != source.Message.ID || retry.Turn.MessageID != source.Message.ID || retry.Turn.RetrySourceTurnID != source.Turn.ID {
		t.Fatalf("retry=%#v err=%v", retry, err)
	}
	responseRetry, err := start("retry-1", source.Conversation.ID, source.Message.Text, source.Turn.ID)
	if err != nil || responseRetry.Turn.ID != retry.Turn.ID {
		t.Fatalf("lost-response retry=%#v err=%v", responseRetry, err)
	}
	if _, err = start("retry-edited", source.Conversation.ID, "edited", source.Turn.ID); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("edited retry error=%v", err)
	}
	failTurn()
	secondRetry, err := start("retry-2", source.Conversation.ID, source.Message.Text, retry.Turn.ID)
	if err != nil || secondRetry.Message.ID != source.Message.ID {
		t.Fatalf("second retry=%#v err=%v", secondRetry, err)
	}
	failTurn()
	normal, err := start("normal-same-text", source.Conversation.ID, source.Message.Text, "")
	if err != nil || normal.Message.ID == source.Message.ID {
		t.Fatalf("normal send=%#v err=%v", normal, err)
	}
}

func TestRetryFailedTurnRejectsStaleForeignConcurrentAndPreCleanSource(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	start := func(userID, key, conversationID, retryTurnID string) (workspaceagent.Acceptance, error) {
		return service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: userID, ConversationID: conversationID, Text: "retry me", IdempotencyKey: key, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, RetryTurnID: retryTurnID})
	}
	source, err := start("user-a", "source", "", "")
	if err != nil {
		t.Fatal(err)
	}
	lease, _ := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, FailureCode: "runtime_failed", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); err != nil {
		t.Fatal(err)
	}
	if _, err = start("user-b", "foreign", source.Conversation.ID, source.Turn.ID); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("foreign retry error=%v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, errs[index] = start("user-a", fmt.Sprintf("concurrent-%d", index), source.Conversation.ID, source.Turn.ID)
		}(i)
	}
	wg.Wait()
	accepted := 0
	for _, concurrentErr := range errs {
		if concurrentErr == nil {
			accepted++
		} else if !errors.Is(concurrentErr, workspaceagent.ErrConflict) {
			t.Fatalf("concurrent errors=%#v", errs)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted=%d errors=%#v", accepted, errs)
	}

	cleanRepository := chattest.NewMemoryRepository()
	cleanService, _ := workspaceagent.New(cleanRepository)
	cleanSource, err := cleanService.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "retry me", IdempotencyKey: "clean-source", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	cleanLease, _ := cleanRepository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	cleanLease, _, err = cleanRepository.Apply(t.Context(), cleanLease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: cleanLease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = cleanRepository.Apply(t.Context(), cleanLease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: cleanLease.Turn.Revision, FailureCode: "runtime_failed", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); err != nil {
		t.Fatal(err)
	}
	if err = cleanRepository.CleanContext(t.Context(), "user-a", "workspace-a", cleanSource.Conversation.ID, "clean", time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err = cleanService.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: cleanSource.Conversation.ID, Text: "retry me", IdempotencyKey: "after-clean", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, RetryTurnID: cleanSource.Turn.ID}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("pre-clean retry error=%v", err)
	}
}

func TestMemoryRetryRejectsLaterLegacyUserAndAnyActiveTurnWithoutMutation(t *testing.T) {
	setup := func(t *testing.T) (*chattest.MemoryRepository, *workspaceagent.Service, workspaceagent.Acceptance) {
		repository := chattest.NewMemoryRepository()
		service, _ := workspaceagent.New(repository)
		source, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "source", IdempotencyKey: "source", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
		if err != nil {
			t.Fatal(err)
		}
		lease, _ := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
		lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, FailureCode: "runtime_failed", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); err != nil {
			t.Fatal(err)
		}
		return repository, service, source
	}
	for _, fixture := range []string{"later-user", "active"} {
		t.Run(fixture, func(t *testing.T) {
			repository, service, source := setup(t)
			before := repository.Conversations[source.Conversation.ID].UpdatedAt
			if fixture == "later-user" {
				repository.Messages["legacy-later"] = workspaceagent.Message{ID: "legacy-later", ConversationID: source.Conversation.ID, Role: "user", Text: "later", CreatedAt: source.Message.CreatedAt.Add(time.Second)}
			} else {
				repository.Turns["legacy-active"] = workspaceagent.Turn{ID: "legacy-active", ConversationID: source.Conversation.ID, WorkspaceID: "workspace-a", UserID: "user-a", Status: workspaceagent.TurnQueued}
			}
			_, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: source.Conversation.ID, Text: source.Message.Text, IdempotencyKey: "retry", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, RetryTurnID: source.Turn.ID})
			if !errors.Is(err, workspaceagent.ErrConflict) || len(repository.Acceptances) != 1 || !repository.Conversations[source.Conversation.ID].UpdatedAt.Equal(before) {
				t.Fatalf("error=%v acceptances=%d conversation=%#v", err, len(repository.Acceptances), repository.Conversations[source.Conversation.ID])
			}
		})
	}
}

func TestMemoryRepositoryFencesExpiredLeaseAndAppendsStrictlyIncreasingEvents(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(context.Background(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "执行一次受治理的查询", IdempotencyKey: "submit-1", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(context.Background(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if lease.Turn.ID != accepted.Turn.ID || lease.Job.State != workspaceagent.JobLeased || lease.Job.Attempts != 1 || lease.Job.LeaseToken == "" {
		t.Fatalf("lease = %#v", lease)
	}
	checkpointed, firstEvent, err := repository.Apply(context.Background(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	if checkpointed.Turn.Status != workspaceagent.TurnRunning || firstEvent.Sequence != 2 || firstEvent.TurnID != accepted.Turn.ID {
		t.Fatalf("checkpoint = %#v event=%#v", checkpointed, firstEvent)
	}
	stale := lease
	if _, _, err = repository.Apply(context.Background(), stale, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: checkpointed.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-stale", Role: "assistant", Text: "stale", CreatedAt: time.Now().UTC()}}); !errors.Is(err, workspaceagent.ErrLeaseLost) {
		t.Fatalf("stale revision Apply error = %v, want %v", err, workspaceagent.ErrLeaseLost)
	}
	completed, secondEvent, err := repository.Apply(context.Background(), checkpointed, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: checkpointed.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-1", Role: "assistant", Text: "已完成", CreatedAt: time.Now().UTC()}})
	if err != nil {
		t.Fatal(err)
	}
	if completed.Turn.Status != workspaceagent.TurnSucceeded || completed.Job.State != workspaceagent.JobSucceeded || secondEvent.Sequence != 3 || completed.Turn.NextEventSequence != 3 {
		t.Fatalf("complete = %#v event=%#v", completed, secondEvent)
	}
	detail, err := service.GetConversation(context.Background(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil || len(detail.Messages) != 2 || detail.Messages[1].Role != "assistant" || detail.Messages[1].Text != "已完成" || len(detail.Events) != 3 {
		t.Fatalf("completed conversation detail = %#v, %v", detail, err)
	}
	if _, err = repository.Renew(context.Background(), checkpointed, time.Minute); !errors.Is(err, workspaceagent.ErrLeaseLost) {
		t.Fatalf("completed lease renewal error = %v, want %v", err, workspaceagent.ErrLeaseLost)
	}
	memoryEngine, memoryRepository, _, _, _ := memorytest.NativeService(t)
	if err = personalmemory.SetSourceLoader(memoryEngine, memoryLoaderFixture{service: service}); err != nil {
		t.Fatal(err)
	}
	relay, err := workspaceagent.NewMemoryEvidenceRelay(repository, memoryEngine, "relay-a")
	if err != nil {
		t.Fatal(err)
	}
	if processed, relayErr := relay.RunOnce(t.Context(), 10); relayErr != nil || processed != 1 {
		t.Fatalf("memory evidence relay processed=%d err=%v", processed, relayErr)
	}
	memories, err := memoryRepository.ListMemories(t.Context(), "user-a")
	if err != nil || len(memories) != 1 || memories[0].Provenance == nil || len(memories[0].Provenance.EvidenceIDs) != 1 {
		t.Fatalf("delivery: %+v %v", memories, err)
	}
	evidence, err := memoryRepository.GetEvidence(t.Context(), "user-a", memories[0].Provenance.EvidenceIDs[0])
	if err != nil || evidence.Source.Label != accepted.Turn.ID || evidence.Content != "" {
		t.Fatalf("raw source copied: %+v %v", evidence, err)
	}

}

func TestCancelTurnFencesWorkerAndPersistsTerminalEvent(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "停止这次执行", IdempotencyKey: "cancel-1", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	canceled, event, err := service.CancelTurn(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID, accepted.Turn.ID, accepted.Turn.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if canceled.Status != workspaceagent.TurnCanceled || event.Type != workspaceagent.EventTurnCanceled || event.Cursor <= accepted.Events[0].Cursor {
		t.Fatalf("canceled=%#v event=%#v", canceled, event)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, FailureCode: "late", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); !errors.Is(err, workspaceagent.ErrLeaseLost) {
		t.Fatalf("late worker Apply() error = %v, want %v", err, workspaceagent.ErrLeaseLost)
	}
}

func TestListConversationsFiltersImmutableType(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		key              string
		conversationType workspaceagent.ConversationType
	}{
		{key: "assistant", conversationType: workspaceagent.ConversationTypeAssistantChat},
		{key: "agent", conversationType: workspaceagent.ConversationTypeAgentSession},
	} {
		if _, err = service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: fixture.key, IdempotencyKey: fixture.key, PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: fixture.conversationType}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := service.ListConversations(t.Context(), "user-a", "workspace-a", workspaceagent.ConversationTypeAssistantChat)
	if err != nil || len(items) != 1 || items[0].Type != workspaceagent.ConversationTypeAssistantChat {
		t.Fatalf("assistant conversations=%#v err=%v", items, err)
	}
	if _, err = service.ListConversations(t.Context(), "user-a", "workspace-a", workspaceagent.ConversationType("unknown")); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("invalid filter error=%v, want %v", err, workspaceagent.ErrInvalid)
	}
}

func TestMemoryRepositoryConcurrentExistingConversationRetryReturnsOneAcceptance(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := service.StartTurn(context.Background(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "完成前序 Turn", IdempotencyKey: "seed", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(context.Background(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(context.Background(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-existing", Role: "assistant", Text: "done", CreatedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	const callers = 6
	results := make(chan workspaceagent.Acceptance, callers)
	errs := make(chan error, callers)
	var group sync.WaitGroup
	for index := 0; index < callers; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			accepted, acceptErr := service.StartTurn(context.Background(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: seed.Conversation.ID, Text: "同一个已存在 Conversation", IdempotencyKey: "retry-existing", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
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
	for accepted := range results {
		if turnID == "" {
			turnID = accepted.Turn.ID
		}
		if accepted.Turn.ID != turnID {
			t.Fatalf("multiple Turn identities: %s and %s", turnID, accepted.Turn.ID)
		}
	}
}

type memoryLoaderFixture struct{ service *workspaceagent.Service }

func (f memoryLoaderFixture) LoadEvidence(ctx context.Context, e personalmemory.MemoryEvidence) (string, error) {
	detail, err := f.service.GetConversation(ctx, e.UserID, e.WorkspaceID, e.ScopeID)
	if err != nil {
		return "", err
	}
	for _, message := range detail.Messages {
		if message.TurnID == e.Source.Label && message.Role == "user" {
			return message.Text, nil
		}
	}
	return "", workspaceagent.ErrNotFound
}
