package state

import (
	"context"
	"testing"
)

func TestConsumeWorkspaceSourceIsOneTimePersistentAndFailsClosed(t *testing.T) {
	store, root := openWorkspaceEditStore(t)
	ctx := context.Background()
	if err := store.ConsumeWorkspaceSource(ctx, ""); err == nil {
		t.Fatal("empty source identity was accepted")
	}
	if err := store.ConsumeWorkspaceSource(ctx, "source-identity-a"); err != nil {
		t.Fatal(err)
	}
	for _, identity := range []string{"source-identity-a", "source-identity-b"} {
		if err := store.ConsumeWorkspaceSource(ctx, identity); err == nil {
			t.Fatalf("second source identity %q was accepted", identity)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if err = reopened.ConsumeWorkspaceSource(ctx, "source-identity-b"); err == nil {
		t.Fatal("reopened state forgot the consumed source")
	}
	if err = reopened.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = reopened.ConsumeWorkspaceSource(ctx, "source-identity-c"); err == nil {
		t.Fatal("closed database error was hidden")
	}
}
