package runtimesnapshot_test

import (
	"context"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	runtimesnapshottest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/runtimesnapshottest"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServiceCapturesVerifiesAndRestoresWhitelistedFiles(t *testing.T) {
	t.Parallel()
	source := t.TempDir()
	writeFile(t, source, "workspace/main.go", "package workspace\n", 0o640)
	writeFile(t, source, "state/dag.sqlite", "sqlite snapshot", 0o600)
	store := runtimesnapshottest.NewMemoryStore()
	catalog := runtimesnapshottest.NewMemoryCatalog()
	service := runtimesnapshot.NewService(store, catalog, runtimesnapshot.Limits{MaxFiles: 4, MaxFileBytes: 1024, MaxTotalBytes: 2048})
	createdAt := time.Date(2026, time.August, 12, 8, 0, 0, 0, time.UTC)

	record, err := service.Capture(context.Background(), runtimesnapshot.CaptureRequest{
		SnapshotID:          "snapshot-1",
		TaskID:              "task-1",
		RuntimeGeneration:   3,
		ExecutionGeneration: 7,
		RootDir:             source,
		Paths:               []string{"workspace/main.go", "state/dag.sqlite"},
		CreatedAt:           createdAt,
	})
	if err != nil {
		t.Fatalf("Capture() = %v", err)
	}
	if record.Status != runtimesnapshot.SnapshotReady || record.Manifest.Version != runtimesnapshot.ManifestVersion || record.Manifest.CreatedAt != createdAt || len(record.Manifest.Entries) != 2 || record.ManifestSHA256 == "" {
		t.Fatalf("Capture() record = %#v", record)
	}
	if record.Manifest.Entries[0].Path != "state/dag.sqlite" || record.Manifest.Entries[1].Path != "workspace/main.go" {
		t.Fatalf("manifest order = %#v", record.Manifest.Entries)
	}
	if entry := record.Manifest.Entries[1]; entry.Size != int64(len("package workspace\n")) || entry.Mode != 0o640 || len(entry.SHA256) != 64 {
		t.Fatalf("workspace entry = %#v", entry)
	}
	if exists, err := store.Exists(context.Background(), record.ManifestSHA256); err != nil || !exists {
		t.Fatalf("manifest exists=%v err=%v", exists, err)
	}

	restored := filepath.Join(t.TempDir(), "restored")
	manifest, err := service.Restore(context.Background(), record.ID, restored)
	if err != nil {
		t.Fatalf("Restore() = %v", err)
	}
	if !runtimesnapshot.ManifestsEqual(manifest, record.Manifest) {
		t.Fatalf("Restore() manifest = %#v, want %#v", manifest, record.Manifest)
	}
	for _, want := range []struct {
		path    string
		content string
		mode    fs.FileMode
	}{
		{"workspace/main.go", "package workspace\n", 0o640},
		{"state/dag.sqlite", "sqlite snapshot", 0o600},
	} {
		content, err := os.ReadFile(filepath.Join(restored, want.path))
		if err != nil || string(content) != want.content {
			t.Fatalf("restored %s = %q, %v", want.path, content, err)
		}
		info, err := os.Stat(filepath.Join(restored, want.path))
		if err != nil || info.Mode().Perm() != want.mode {
			t.Fatalf("restored %s mode = %v, %v", want.path, info.Mode(), err)
		}
	}
}

func TestServiceRejectsUnsafeAndSpecialWhitelistEntries(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "safe.txt", "safe", 0o600)
	if err := os.Symlink("safe.txt", filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	writeFile(t, outside, "escaped.txt", "escaped", 0o600)
	if err := os.Symlink(outside, filepath.Join(root, "linked-dir")); err != nil {
		t.Fatal(err)
	}
	service := runtimesnapshot.NewService(runtimesnapshottest.NewMemoryStore(), runtimesnapshottest.NewMemoryCatalog(), runtimesnapshot.Limits{MaxFiles: 4, MaxFileBytes: 1024, MaxTotalBytes: 2048})
	for _, paths := range [][]string{{"../outside"}, {"/absolute"}, {"link.txt"}, {"linked-dir/escaped.txt"}} {
		if _, err := service.Capture(context.Background(), runtimesnapshot.CaptureRequest{SnapshotID: "unsafe-" + strings.ReplaceAll(strings.Join(paths, "-"), "/", "_"), TaskID: "task", RuntimeGeneration: 1, ExecutionGeneration: 1, RootDir: root, Paths: paths}); err == nil {
			t.Fatalf("Capture(%q) succeeded", paths)
		}
	}
}

func TestServiceFailsClosedWhenBlobVerificationFails(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "state.txt", "state", 0o600)
	catalog := runtimesnapshottest.NewMemoryCatalog()
	service := runtimesnapshot.NewService(corruptReadStore{BlobStore: runtimesnapshottest.NewMemoryStore()}, catalog, runtimesnapshot.Limits{MaxFiles: 4, MaxFileBytes: 1024, MaxTotalBytes: 2048})
	record, err := service.Capture(context.Background(), runtimesnapshot.CaptureRequest{SnapshotID: "snapshot-failed", TaskID: "task", RuntimeGeneration: 1, ExecutionGeneration: 1, RootDir: root, Paths: []string{"state.txt"}})
	if err == nil || record.Status != runtimesnapshot.SnapshotFailed || record.Failure == "" {
		t.Fatalf("Capture() record=%#v err=%v", record, err)
	}
	stored, found, getErr := catalog.Get(context.Background(), record.ID)
	if getErr != nil || !found || stored.Status != runtimesnapshot.SnapshotFailed {
		t.Fatalf("catalog record=%#v found=%v err=%v", stored, found, getErr)
	}
}

func TestServiceRestoreRejectsTamperedBlobAndNonEmptyDestination(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "state.txt", "state", 0o600)
	store := runtimesnapshottest.NewMemoryStore()
	service := runtimesnapshot.NewService(store, runtimesnapshottest.NewMemoryCatalog(), runtimesnapshot.Limits{MaxFiles: 4, MaxFileBytes: 1024, MaxTotalBytes: 2048})
	record, err := service.Capture(context.Background(), runtimesnapshot.CaptureRequest{SnapshotID: "snapshot-restore", TaskID: "task", RuntimeGeneration: 1, ExecutionGeneration: 1, RootDir: root, Paths: []string{"state.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	destination := t.TempDir()
	writeFile(t, destination, "already-there", "no", 0o600)
	if _, err := service.Restore(context.Background(), record.ID, destination); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("Restore(non-empty) = %v", err)
	}
	if err := store.Put(context.Background(), record.Manifest.Entries[0].SHA256, []byte("tampered")); err == nil {
		t.Fatal("Put() allowed a digest mismatch")
	}
}

func TestFilesystemStoreIsContentAddressedAndVerifiesDigest(t *testing.T) {
	t.Parallel()
	store, err := runtimesnapshot.NewFilesystemStore(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	digest := runtimesnapshot.SHA256([]byte("blob"))
	if err := store.Put(context.Background(), digest, []byte("blob")); err != nil {
		t.Fatalf("Put() = %v", err)
	}
	if err := store.Put(context.Background(), digest, []byte("blob")); err != nil {
		t.Fatalf("idempotent Put() = %v", err)
	}
	if err := store.Put(context.Background(), digest, []byte("wrong")); err == nil {
		t.Fatal("Put() accepted incorrect digest")
	}
	got, err := store.Get(context.Background(), digest)
	if err != nil || string(got) != "blob" {
		t.Fatalf("Get() = %q, %v", got, err)
	}
	if err := store.Delete(context.Background(), digest); err != nil {
		t.Fatalf("Delete() = %v", err)
	}
	if exists, err := store.Exists(context.Background(), digest); err != nil || exists {
		t.Fatalf("Exists() = %v, %v", exists, err)
	}
}

func TestMemoryCatalogListsExactTaskRecordsByNewestAndExcludesSoftDeleted(t *testing.T) {
	t.Parallel()
	catalog := runtimesnapshottest.NewMemoryCatalog()
	newRecord := func(id, taskID string, at time.Time) runtimesnapshot.SnapshotRecord {
		return runtimesnapshot.SnapshotRecord{ID: id, Status: runtimesnapshot.SnapshotReady, CreatedAt: at, UpdatedAt: at, Manifest: runtimesnapshot.Manifest{Version: runtimesnapshot.ManifestVersion, TaskID: taskID}}
	}
	older := newRecord("snapshot-old", "task-1", time.Date(2026, time.August, 10, 0, 0, 0, 0, time.UTC))
	newer := newRecord("snapshot-new", "task-1", time.Date(2026, time.August, 11, 0, 0, 0, 0, time.UTC))
	other := newRecord("snapshot-other", "task-2", time.Date(2026, time.August, 12, 0, 0, 0, 0, time.UTC))
	for _, record := range []runtimesnapshot.SnapshotRecord{older, newer, other} {
		if err := catalog.Put(context.Background(), record); err != nil {
			t.Fatal(err)
		}
	}
	if err := catalog.SoftDelete(context.Background(), older.ID); err != nil {
		t.Fatal(err)
	}
	listed, err := catalog.List(context.Background(), "task-1")
	if err != nil || len(listed) != 1 || listed[0].ID != newer.ID {
		t.Fatalf("List() = %#v, %v", listed, err)
	}
}

type corruptReadStore struct{ runtimesnapshot.BlobStore }

func (store corruptReadStore) Get(ctx context.Context, sha256 string) ([]byte, error) {
	content, err := store.BlobStore.Get(ctx, sha256)
	if err != nil || len(content) == 0 {
		return content, err
	}
	content = append([]byte(nil), content...)
	content[0] ^= 0xff
	return content, nil
}

func writeFile(t *testing.T, root, relative, content string, mode fs.FileMode) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}
