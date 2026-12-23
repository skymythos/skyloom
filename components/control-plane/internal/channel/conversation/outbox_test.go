package conversation_test

import (
	"errors"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
	"testing"
	"time"
)

func TestOutboxRetriesThenDeadLetters(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	if _, err := repository.EnqueueOutbox(t.Context(), conversation.Outbox{ID: "outbox-1", DedupeKey: "dedupe-1", Kind: "assistant.reply", Payload: []byte("x"), State: conversation.OutboxQueued, AvailableAt: now, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	first, err := repository.ClaimOutbox(t.Context(), "worker-a", now, time.Minute, 1)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim=%#v %v", first, err)
	}
	if err = repository.RetryOutbox(t.Context(), first[0].ID, "worker-a", first[0].LeaseToken, now.Add(time.Second), "network", 2); err != nil {
		t.Fatal(err)
	}
	second, err := repository.ClaimOutbox(t.Context(), "worker-b", now.Add(time.Second), time.Minute, 1)
	if err != nil || len(second) != 1 || second[0].Attempts != 2 {
		t.Fatalf("second claim=%#v %v", second, err)
	}
	if err = repository.RetryOutbox(t.Context(), second[0].ID, "worker-b", second[0].LeaseToken, now.Add(time.Hour), "still down", 2); err != nil {
		t.Fatal(err)
	}
	final, err := repository.ClaimOutbox(t.Context(), "worker-c", now.Add(2*time.Hour), time.Minute, 1)
	if err != nil || len(final) != 0 {
		t.Fatalf("dead letter claim=%#v %v", final, err)
	}
	if err = repository.MarkOutboxDelivered(t.Context(), second[0].ID, "worker-b", second[0].LeaseToken, now); !errors.Is(err, conversation.ErrLeaseLost) {
		t.Fatalf("delivering dead letter = %v", err)
	}
}
