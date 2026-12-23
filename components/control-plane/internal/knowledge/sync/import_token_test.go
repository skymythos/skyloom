package documentsync_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
)

func importTokenRepositoryContract(t *testing.T, first, second documentsync.ImportTokenRepository, task string) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	initial := documentsync.ImportToken{ID: "one", WorkspaceID: "ws", TaskID: task, CreatedBy: "owner", CreatedAt: now, ExpiresAt: now.Add(time.Hour), SecretHash: []byte("hash-one"), TargetHash: "target"}
	if err := first.SaveImportToken(ctx, initial, ""); err != nil {
		t.Fatal(err)
	}
	loaded, err := second.FindImportToken(ctx, initial.SecretHash)
	if err != nil || loaded.ID != initial.ID {
		t.Fatalf("load=%+v err=%v", loaded, err)
	}
	loaded.SecretHash[0] ^= 1
	again, err := first.GetImportToken(ctx, task)
	if err != nil || !bytes.Equal(again.SecretHash, initial.SecretHash) {
		t.Fatalf("mutated stored hash: %v", err)
	}
	replacement := initial
	replacement.ID = "two"
	replacement.SecretHash = []byte("hash-two")
	if err = second.SaveImportToken(ctx, replacement, ""); !errors.Is(err, documentsync.ErrRevision) {
		t.Fatalf("empty expected: %v", err)
	}
	if err = second.SaveImportToken(ctx, replacement, initial.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = first.FindImportToken(ctx, initial.SecretHash); !errors.Is(err, documentsync.ErrNotFound) {
		t.Fatalf("old secret: %v", err)
	}
	if err = first.SaveImportToken(ctx, initial, initial.ID); !errors.Is(err, documentsync.ErrRevision) {
		t.Fatalf("stale expected: %v", err)
	}
	at := now
	replacement.RevokedAt = &at
	if err = first.SaveImportToken(ctx, replacement, replacement.ID); err != nil {
		t.Fatal(err)
	}
	found, err := second.GetImportToken(ctx, task)
	if err != nil || found.RevokedAt == nil {
		t.Fatalf("revoked=%+v err=%v", found, err)
	}
}

func TestImportTokenMemoryContract(t *testing.T) {
	repo := knowledgesynctest.NewMemoryRepository()
	importTokenRepositoryContract(t, repo, repo, "task")
}

func TestImportTokenPostgresContract(t *testing.T) {
	repo, pool := taskPostgres(t, 3)
	root := saveTaskRoot(t, repo, "task")
	other, err := documentsync.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = other.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	importTokenRepositoryContract(t, repo, other, root.ID)
	if _, err = other.GetRoot(t.Context(), root.ID); err != nil {
		t.Fatalf("migration lost root: %v", err)
	}
}
