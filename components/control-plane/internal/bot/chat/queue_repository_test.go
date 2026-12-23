package workspaceagent_test

import (
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	"testing"
	"time"
)

func TestMemoryRepositoryConversationFIFOAndQueuedEdit(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "first", IdempotencyKey: "first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: first.Conversation.ID, Text: "second", IdempotencyKey: "second", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	edited, err := repository.EditQueuedMessage(t.Context(), "user-a", "workspace-a", first.Conversation.ID, second.Turn.ID, "second edited", second.Turn.Revision, time.Now().UTC())
	if err != nil || edited.Revision != second.Turn.Revision+1 {
		t.Fatalf("edited=%#v err=%v", edited, err)
	}
	if _, err = repository.EditQueuedMessage(t.Context(), "user-a", "workspace-a", first.Conversation.ID, second.Turn.ID, "stale", second.Turn.Revision, time.Now().UTC()); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("stale edit error=%v", err)
	}
	replayed, err := repository.FindAcceptance(t.Context(), "workspace-a", "user-a", "second", workspaceagent.ConversationTypeAgentSession)
	if err != nil || replayed.Message.Text != "second" {
		t.Fatalf("immutable acceptance=%#v err=%v", replayed.Message, err)
	}
	detail, err := repository.GetConversation(t.Context(), "user-a", "workspace-a", first.Conversation.ID)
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
	if _, err = repository.EditQueuedMessage(t.Context(), "user-a", "workspace-a", first.Conversation.ID, first.Turn.ID, "too late", first.Turn.Revision, time.Now().UTC()); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("leased edit error=%v", err)
	}
	if _, err = repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-b", LeaseTTL: time.Minute}); !errors.Is(err, workspaceagent.ErrJobUnavailable) {
		t.Fatalf("same conversation concurrent claim=%v", err)
	}
	retryAt := time.Now().UTC().Add(time.Hour)
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Retry, ExpectedRevision: lease.Turn.Revision, RetryAt: retryAt, FailureCode: "temporary", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-b", LeaseTTL: time.Minute}); !errors.Is(err, workspaceagent.ErrJobUnavailable) {
		t.Fatalf("retrying queue head must block following turn, error=%v", err)
	}
}

func TestMemoryRepositoryProjectsQueuedInputOnlyAfterConversationHeadCompletes(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	first, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "first", IdempotencyKey: "first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: first.Conversation.ID, Text: "second", IdempotencyKey: "second", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.EditQueuedMessage(t.Context(), "user-a", "workspace-a", first.Conversation.ID, second.Turn.ID, "second edited", second.Turn.Revision, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	detail, err := repository.GetConversation(t.Context(), "user-a", "workspace-a", first.Conversation.ID)
	if err != nil || len(detail.Messages) != 0 {
		t.Fatalf("accepted queue leaked into sent history: messages=%#v err=%v", detail.Messages, err)
	}
	firstLease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	detail, _ = repository.GetConversation(t.Context(), "user-a", "workspace-a", first.Conversation.ID)
	if len(detail.Messages) != 1 || detail.Messages[0].Text != "first" {
		t.Fatalf("claimed queue head history=%#v", detail.Messages)
	}
	if _, _, err = repository.Apply(t.Context(), firstLease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: firstLease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-first", Role: "assistant", Text: "answer first", CreatedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	detail, _ = repository.GetConversation(t.Context(), "user-a", "workspace-a", first.Conversation.ID)
	if len(detail.Messages) != 2 || detail.Messages[0].Text != "first" || detail.Messages[1].Text != "answer first" {
		t.Fatalf("next queued input preceded prior terminal response: messages=%#v", detail.Messages)
	}
	if _, err = repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-b", LeaseTTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	detail, _ = repository.GetConversation(t.Context(), "user-a", "workspace-a", first.Conversation.ID)
	if len(detail.Messages) != 3 || detail.Messages[2].ID != second.Message.ID || detail.Messages[2].Text != "second edited" {
		t.Fatalf("claimed next input history=%#v", detail.Messages)
	}
}

func TestMemoryRepositoryClaimsDifferentConversationsConcurrently(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	first, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "first", IdempotencyKey: "first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "second", IdempotencyKey: "second", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	one, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil || one.Turn.ID != first.Turn.ID {
		t.Fatalf("first lease=%#v err=%v", one, err)
	}
	two, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-b", LeaseTTL: time.Minute})
	if err != nil || two.Turn.ID != second.Turn.ID {
		t.Fatalf("second lease=%#v err=%v", two, err)
	}
}

func TestMemoryRepositoryDeliverySurvivesAutomaticRetryAndDistinguishesQueuedCancel(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	retrying, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "retrying", IdempotencyKey: "retrying", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Retry, ExpectedRevision: lease.Turn.Revision, RetryAt: time.Now().UTC().Add(time.Hour), FailureCode: "temporary", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); err != nil {
		t.Fatal(err)
	}
	detail, _ := repository.GetConversation(t.Context(), "user-a", "workspace-a", retrying.Conversation.ID)
	if len(detail.Messages) != 1 || detail.Messages[0].DeliveredAt == nil || detail.Messages[0].Text != "retrying" {
		t.Fatalf("automatic retry lost delivered input: %#v", detail.Messages)
	}

	canceled, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "cancel before claim", IdempotencyKey: "cancel-before", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Cancel(t.Context(), "user-a", "workspace-a", canceled.Conversation.ID, canceled.Turn.ID, canceled.Turn.Revision, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	detail, _ = repository.GetConversation(t.Context(), "user-a", "workspace-a", canceled.Conversation.ID)
	if len(detail.Messages) != 0 {
		t.Fatalf("never-delivered canceled input entered history: %#v", detail.Messages)
	}
}
