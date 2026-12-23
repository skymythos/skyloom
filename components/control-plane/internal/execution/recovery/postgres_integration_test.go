package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func recoveryStore(t *testing.T) PostgresStore {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := PostgresStore{Pool: pool}
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return store
}

func command(workspaceID, commandID string, payload json.RawMessage) Command {
	return Command{Key: Key{WorkspaceID: workspaceID, Kind: "task", RunID: "run-1", CommandID: commandID},
		ActorID: "user-1", ExpectedGeneration: 3, Payload: payload}
}

func receiptAttemptID(t *testing.T, receipt json.RawMessage) string {
	t.Helper()
	var value struct {
		AttemptID string `json:"attemptId"`
	}
	if err := json.Unmarshal(receipt, &value); err != nil {
		t.Fatal(err)
	}
	return value.AttemptID
}

func TestPostgresAcceptDeduplicatesIntentAndIsolatesWorkspace(t *testing.T) {
	store := recoveryStore(t)
	first, err := store.Accept(t.Context(), command("workspace-a", "cmd-1", json.RawMessage(`{"target":"resume"}`)))
	if err != nil || first.Status != "pending" || first.ExpectedGeneration != 3 {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	// A retry uses the first accepted generation even if the caller's product
	// projection has advanced since the response was lost.
	again, err := store.Accept(t.Context(), command("workspace-a", "cmd-1", json.RawMessage(`{"target":"resume"}`)))
	if err != nil || again.Fingerprint != first.Fingerprint || again.ExpectedGeneration != 3 {
		t.Fatalf("duplicate=%+v err=%v", again, err)
	}
	advanced := command("workspace-a", "cmd-1", json.RawMessage(`{"target":"resume"}`))
	advanced.ExpectedGeneration = 9
	again, err = store.Accept(t.Context(), advanced)
	if err != nil || again.ExpectedGeneration != 3 {
		t.Fatalf("generation drift duplicate=%+v err=%v", again, err)
	}
	for _, changed := range []Command{
		command("workspace-a", "cmd-1", json.RawMessage(`{"target":"cancel"}`)),
		func() Command {
			c := command("workspace-a", "cmd-1", json.RawMessage(`{"target":"resume"}`))
			c.ActorID = "user-2"
			return c
		}(),
	} {
		if _, err := store.Accept(t.Context(), changed); !errors.Is(err, ErrConflict) {
			t.Fatalf("changed intent accepted: %v", err)
		}
	}
	if _, err := store.Accept(t.Context(), command("workspace-a", "cmd-2", json.RawMessage(`{"target":"resume"}`))); !errors.Is(err, ErrConflict) {
		t.Fatalf("second pending command for one run: %v", err)
	}
	other, err := store.Accept(t.Context(), command("workspace-b", "cmd-1", json.RawMessage(`{"target":"resume"}`)))
	if err != nil || other.WorkspaceID != "workspace-b" {
		t.Fatalf("other workspace=%+v err=%v", other, err)
	}
	if _, err := store.Get(t.Context(), Key{WorkspaceID: "workspace-c", Kind: "task", RunID: "run-1", CommandID: "cmd-1"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-workspace read: %v", err)
	}
}

func TestPostgresExpiredLeaseCannotCompleteAfterReclaim(t *testing.T) {
	store := recoveryStore(t)
	accepted, err := store.Accept(t.Context(), command("workspace-a", "cmd-1", json.RawMessage(`{"target":"resume"}`)))
	if err != nil {
		t.Fatal(err)
	}
	oldOwner, err := store.Claim(t.Context(), accepted.Key, 5*time.Second)
	if err != nil || oldOwner.LeaseToken == "" {
		t.Fatalf("old claim=%+v err=%v", oldOwner, err)
	}
	if _, err := store.Claim(t.Context(), accepted.Key, 5*time.Second); !errors.Is(err, ErrPending) {
		t.Fatalf("claim while leased: %v", err)
	}
	if _, err := store.Pool.Exec(t.Context(), `UPDATE execution_recovery_commands SET lease_until=now()-interval '1 second' WHERE workspace_id=$1 AND kind=$2 AND run_id=$3 AND command_id=$4`, accepted.WorkspaceID, accepted.Kind, accepted.RunID, accepted.CommandID); err != nil {
		t.Fatal(err)
	}
	newOwner, err := store.Claim(t.Context(), accepted.Key, 5*time.Second)
	if err != nil || newOwner.LeaseToken == "" || newOwner.LeaseToken == oldOwner.LeaseToken {
		t.Fatalf("new claim=%+v err=%v", newOwner, err)
	}
	if err := store.Complete(t.Context(), oldOwner, json.RawMessage(`{"attemptId":"old"}`), ""); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale completion: %v", err)
	}
	if err := store.Complete(t.Context(), newOwner, json.RawMessage(`{"attemptId":"current"}`), ""); err != nil {
		t.Fatal(err)
	}
	stored, err := store.Get(t.Context(), accepted.Key)
	if err != nil || stored.Status != "applied" || receiptAttemptID(t, stored.Receipt) != "current" {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
}

func TestPostgresExecuteLostResponseReturnsReceiptWithoutInvokingAgain(t *testing.T) {
	store := recoveryStore(t)
	accepted, err := store.Accept(t.Context(), command("workspace-a", "cmd-1", json.RawMessage(`{"target":"resume"}`)))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	invoke := func(_ context.Context, got Command) (Outcome, error) {
		calls++
		if got.CommandID != accepted.CommandID || got.ExpectedGeneration != 3 {
			t.Fatalf("invoke command=%+v", got)
		}
		return Outcome{Receipt: json.RawMessage(`{"attemptId":"attempt-1"}`)}, nil
	}
	first, err := Execute(t.Context(), store, accepted.Key, invoke)
	if err != nil || first.Status != "applied" || calls != 1 {
		t.Fatalf("first=%+v calls=%d err=%v", first, calls, err)
	}
	// Simulate a client that never received first. The same key must expose the
	// durable receipt instead of creating or invoking a second Attempt.
	again, err := store.Accept(t.Context(), command("workspace-a", "cmd-1", json.RawMessage(`{"target":"resume"}`)))
	if err != nil || again.Status != "applied" {
		t.Fatalf("accepted after lost response=%+v err=%v", again, err)
	}
	result, err := Execute(t.Context(), store, accepted.Key, invoke)
	if err != nil || result.Status != "applied" || receiptAttemptID(t, result.Receipt) != "attempt-1" || calls != 1 {
		t.Fatalf("recovered=%+v calls=%d err=%v", result, calls, err)
	}
}

func TestPostgresPendingCommandRetriesAfterTransientInvokeFailure(t *testing.T) {
	store := recoveryStore(t)
	accepted, err := store.Accept(t.Context(), command("workspace-a", "cmd-1", json.RawMessage(`{"target":"resume"}`)))
	if err != nil {
		t.Fatal(err)
	}
	transient := errors.New("runner temporarily unavailable")
	_, err = Execute(t.Context(), store, accepted.Key, func(context.Context, Command) (Outcome, error) { return Outcome{}, transient })
	if !errors.Is(err, transient) {
		t.Fatalf("first invoke: %v", err)
	}
	stored, err := store.Get(t.Context(), accepted.Key)
	if err != nil || stored.Status != "pending" || stored.LeaseToken != "" {
		t.Fatalf("after retry release=%+v err=%v", stored, err)
	}
	if pending, err := store.Pending(t.Context(), "task", 10); err != nil || len(pending) != 0 {
		t.Fatalf("retry fired before backoff: pending=%+v err=%v", pending, err)
	}
	if _, err := store.Pool.Exec(t.Context(), `UPDATE execution_recovery_commands SET next_attempt_at=now()-interval '1 second' WHERE workspace_id=$1 AND kind=$2 AND run_id=$3 AND command_id=$4`, accepted.WorkspaceID, accepted.Kind, accepted.RunID, accepted.CommandID); err != nil {
		t.Fatal(err)
	}
	pending, err := store.Pending(t.Context(), "task", 10)
	if err != nil || len(pending) != 1 || pending[0].CommandID != accepted.CommandID {
		t.Fatalf("retry queue=%+v err=%v", pending, err)
	}
	result, err := Execute(t.Context(), store, accepted.Key, func(context.Context, Command) (Outcome, error) {
		return Outcome{Receipt: json.RawMessage(`{"attemptId":"attempt-1"}`)}, nil
	})
	if err != nil || result.Status != "applied" {
		t.Fatalf("retry result=%+v err=%v", result, err)
	}
	if pending, err := store.Pending(t.Context(), "task", 10); err != nil || len(pending) != 0 {
		t.Fatalf("completed command still pending: %+v err=%v", pending, err)
	}
}

func TestPostgresActiveIncludesLeasedAndBackoffPending(t *testing.T) {
	store := recoveryStore(t)
	key := command("workspace-a", "cmd-1", json.RawMessage(`{"target":"resume"}`)).Key
	for _, check := range []struct {
		key  Key
		want bool
	}{
		{key, false},
		{Key{WorkspaceID: "workspace-b", Kind: key.Kind, RunID: key.RunID}, false},
	} {
		active, err := store.Active(t.Context(), check.key)
		if err != nil || active != check.want {
			t.Fatalf("initial active(%+v)=%t err=%v", check.key, active, err)
		}
	}
	if _, err := store.Accept(t.Context(), command("workspace-a", "cmd-1", json.RawMessage(`{"target":"resume"}`))); err != nil {
		t.Fatal(err)
	}
	claimed, err := store.Claim(t.Context(), key, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	active, err := store.Active(t.Context(), key)
	if err != nil || !active {
		t.Fatalf("leased pending active=%t err=%v", active, err)
	}
	other := Key{WorkspaceID: "workspace-b", Kind: key.Kind, RunID: key.RunID, CommandID: key.CommandID}
	if active, err := store.Active(t.Context(), other); err != nil || active {
		t.Fatalf("other workspace active=%t err=%v", active, err)
	}
	if err := store.Retry(t.Context(), claimed); err != nil {
		t.Fatal(err)
	}
	if pending, err := store.Pending(t.Context(), key.Kind, 10); err != nil || len(pending) != 0 {
		t.Fatalf("backoff command became runnable: pending=%+v err=%v", pending, err)
	}
	if active, err := store.Active(t.Context(), key); err != nil || !active {
		t.Fatalf("backoff pending active=%t err=%v", active, err)
	}
	if _, err := store.Pool.Exec(t.Context(), `UPDATE execution_recovery_commands SET next_attempt_at=now()-interval '1 second' WHERE workspace_id=$1 AND kind=$2 AND run_id=$3`, key.WorkspaceID, key.Kind, key.RunID); err != nil {
		t.Fatal(err)
	}
	claimed, err = store.Claim(t.Context(), key, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Complete(t.Context(), claimed, json.RawMessage(`{"attemptId":"attempt-1"}`), ""); err != nil {
		t.Fatal(err)
	}
	if active, err := store.Active(t.Context(), key); err != nil || active {
		t.Fatalf("completed command active=%t err=%v", active, err)
	}
}
