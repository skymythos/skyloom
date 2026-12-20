package state

import (
	"bytes"
	"testing"
)

func TestLookupInboxDoesNotReserveOrRecoverOwnership(t *testing.T) {
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	missing, err := store.LookupInbox(ctx, "scope", "missing", "fingerprint")
	if err != nil || missing.Result != InboxNotFound || store.inboxLock != nil {
		t.Fatalf("missing=%+v err=%v", missing, err)
	}
	if _, err = store.BeginInbox(ctx, "scope", "key", "fingerprint"); err != nil {
		t.Fatal(err)
	}
	if err = store.MarkInboxDispatch(ctx, "scope", "key", "fingerprint"); err != nil {
		t.Fatal(err)
	}
	live, err := store.LookupInbox(ctx, "scope", "key", "fingerprint")
	if err != nil || live.Result != InboxInProgress || live.OutcomeUnknown {
		t.Fatalf("live=%+v err=%v", live, err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var before, after int
	if err = store.db.QueryRowContext(ctx, "SELECT total_changes()").Scan(&before); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		scope, key, fingerprint string
		want                    InboxResult
		unknown                 bool
	}{
		{"scope", "key", "fingerprint", InboxInProgress, true},
		{"scope", "key", "other-actor-or-content", InboxConflict, false},
		{"other-scope", "key", "fingerprint", InboxNotFound, false},
		{"scope", "other-key", "fingerprint", InboxNotFound, false},
	} {
		got, err := store.LookupInbox(ctx, test.scope, test.key, test.fingerprint)
		if err != nil || got.Result != test.want || got.OutcomeUnknown != test.unknown {
			t.Fatalf("lookup %+v=%+v %v", test, got, err)
		}
	}
	if err = store.db.QueryRowContext(ctx, "SELECT total_changes()").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before || store.inboxLock != nil || len(store.inboxOwned) != 0 {
		t.Fatal("lookup wrote or claimed command ownership")
	}
}

func TestLookupInboxRetainsAppliedAndCompletedEvidenceAcrossRestart(t *testing.T) {
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"taskId":"task","workspaceId":"workspace","executionGeneration":7}`)
	for _, status := range []string{"processing", "completed"} {
		err = store.ImportCommandReceipts(t.Context(), []CommandRecord{{Scope: "scope", Key: status, Fingerprint: "fp", Status: status, ResponseJSON: []byte("saved-response"), AppliedSnapshot: raw, AppliedGeneration: 7}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	applied, err := store.LookupInbox(t.Context(), "scope", "processing", "fp")
	if err != nil || applied.Result != InboxInProgress || applied.OutcomeUnknown || applied.AppliedGeneration != 7 || !bytes.Equal(applied.AppliedSnapshot, raw) {
		t.Fatalf("applied=%+v err=%v", applied, err)
	}
	completed, err := store.LookupInbox(t.Context(), "scope", "completed", "fp")
	if err != nil || completed.Result != InboxCompleted || string(completed.ResponseJSON) != "saved-response" {
		t.Fatalf("completed=%+v err=%v", completed, err)
	}
	var status string
	if err = store.db.QueryRowContext(t.Context(), "SELECT status FROM command_inbox WHERE idempotency_key='processing'").Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "processing" {
		t.Fatal("lookup completed inbox as a side effect")
	}
}
