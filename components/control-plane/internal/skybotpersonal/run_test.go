package skybotpersonal

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPostgresCanonicalRunReplaysReceiptWithoutNewDeviceExecution(t *testing.T) {
	store := openStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	device := pairDevice(t, store, "canonical-owner")
	connectDevice(t, store, "canonical-owner", device)
	inference := Inference{WorkspaceID: "ws", IdempotencyKey: "canonical-turn-1", Usage: UsageChat, Runtime: RuntimePi, Model: "gpt-6.1-sol", Prompt: "retain this request"}
	if err := store.CheckModel(ctx, "canonical-owner", UsageChat, RuntimePi, inference.Model); err != nil {
		t.Fatal(err)
	}
	out := make(chan error, 1)
	go func() {
		reply, err := store.Run(ctx, "canonical-owner", inference)
		if err == nil && reply != "receipt" {
			err = errors.New("unexpected reply")
		}
		out <- err
	}()
	job := awaitCanonicalJob(t, ctx, store, device.Token)
	if err := store.Complete(ctx, device.Token, job.ID, Completion{OK: true, Reply: "receipt"}); err != nil {
		t.Fatal(err)
	}
	if err := <-out; err != nil {
		t.Fatal(err)
	}
	got, err := store.Run(ctx, "canonical-owner", inference)
	if err != nil || got != "receipt" {
		t.Fatalf("replay lost its terminal result: %q %v", got, err)
	}
	if next, err := store.Claim(ctx, device.Token); err != nil || next != nil {
		t.Fatalf("replay dispatched another job: %+v %v", next, err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE skybot_personal_jobs SET finished_at=clock_timestamp()-interval '2 hours' WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Run(ctx, "canonical-owner", inference); !errors.Is(err, ErrExecutionFailed) {
		t.Fatalf("expired result did not block replay: %v", err)
	}
	if result, err := store.Claim(ctx, device.Token); err != nil || result != nil {
		t.Fatalf("an expired receipt caused a second device request: %+v %v", result, err)
	}
	inference.IdempotencyKey = canonicalKeyPrefix + inference.IdempotencyKey
	if _, err := store.Submit(ctx, "canonical-owner", inference); !errors.Is(err, ErrInvalid) {
		t.Fatalf("standalone submission could use a canonical request key: %v", err)
	}
}

func TestPostgresCanonicalRunPropagatesCancellationToClaimedJob(t *testing.T) {
	store := openStore(t)
	ctx, timeout := context.WithTimeout(t.Context(), 8*time.Second)
	defer timeout()
	device := pairDevice(t, store, "canonical-owner")
	connectDevice(t, store, "canonical-owner", device)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		_, err := store.Run(runCtx, "canonical-owner", Inference{
			WorkspaceID: "ws", IdempotencyKey: "canonical-task-cancel", Usage: UsageTask, Runtime: RuntimeCodex,
			Model: "gpt-6.1-sol", Prompt: "cancel this request",
		})
		ended <- err
	}()
	job := awaitCanonicalJob(t, ctx, store, device.Token)
	cancel()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Fatalf("execution returned %v on cancellation", err)
	}
	canceled, err := store.Heartbeat(ctx, device.Token, job.ID)
	if err != nil || !canceled {
		t.Fatalf("device was not told to cancel: %v %v", canceled, err)
	}
	if err := store.Complete(ctx, device.Token, job.ID, Completion{OK: true, Reply: "must not commit"}); err != nil {
		t.Fatal(err)
	}
	state, result, err := store.Result(ctx, "canonical-owner", "ws", job.ID)
	if err != nil || state != "finished" || result.OK || result.Error != "canceled" || result.Reply != "" {
		t.Fatalf("late completion changed the terminal state: %+v %v", result, err)
	}
}

func awaitCanonicalJob(t *testing.T, ctx context.Context, store *Store, token string) *Job {
	t.Helper()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		job, err := store.Claim(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		if job != nil {
			return job
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("device did not receive a canonical job")
		}
	}
}
