package state

import (
	"context"
	"errors"
	"testing"
)

func TestOpenContextUsesCallerCancellationForInitialization(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store, err := OpenContext(ctx, t.TempDir())
	if store != nil {
		_ = store.Close()
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("OpenContext error=%v, want context.Canceled", err)
	}
}

func TestOpenRetiresLegacyIsolationJournalAndPreservesFileReceipts(t *testing.T) {
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	resource := registerEditResource(t, store, "resource-a")
	if _, err = store.db.Exec(`CREATE TABLE workspace_writers (id TEXT PRIMARY KEY, document BLOB NOT NULL); INSERT INTO workspace_writers VALUES ('orphan', '{}')`); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var count int
	if err = store.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='workspace_writers'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("obsolete journal remains: count=%d err=%v", count, err)
	}
	if err = store.CheckWorkspaceResource(t.Context(), resource); err != nil {
		t.Fatalf("workspace identity lost: %v", err)
	}
}
