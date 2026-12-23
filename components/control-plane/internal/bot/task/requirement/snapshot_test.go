package requirement

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestFreezeInlineMarkdownCreatesVerifiedPrimarySnapshot(t *testing.T) {
	store, err := NewFilesystemStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	resolver := NewResolver(store, nil)

	snapshot, err := resolver.Freeze(context.Background(), Request{
		TaskID: "task-requirements",
		Sources: []SourceIntent{{
			ID: "prd", Role: RolePrimary, Kind: "prd", Title: "Checkout PRD", Source: "inline", Version: "v1",
			Content: "\n# Checkout\n\nThe payment must be idempotent.\n",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Ref.SnapshotID == "" || !strings.HasPrefix(snapshot.Ref.SHA256, "sha256:") {
		t.Fatalf("snapshot ref = %#v", snapshot.Ref)
	}
	if len(snapshot.Documents) != 1 || snapshot.Documents[0].Role != string(RolePrimary) || snapshot.Documents[0].SHA256 == "" {
		t.Fatalf("documents = %#v", snapshot.Documents)
	}

	loaded, err := store.Load(context.Background(), snapshot.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(loaded.Files[snapshot.Documents[0].Path]); got != "# Checkout\n\nThe payment must be idempotent." {
		t.Fatalf("materialized requirement = %q", got)
	}
}

func TestFilesystemStoreReusesVerifiedExistingSnapshot(t *testing.T) {
	root := t.TempDir()
	store, err := NewFilesystemStore(root)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewResolver(store, nil).Freeze(t.Context(), Request{TaskID: "task-existing", Sources: []SourceIntent{{ID: "prd", Role: RolePrimary, Kind: "prd", Title: "PRD", Source: "inline", Version: "v1", Content: "# Requirement"}}})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(t.Context(), snapshot.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(t.Context(), loaded.Snapshot, loaded.Files); err != nil {
		t.Fatalf("idempotent Put() error = %v", err)
	}
	loadedAgain, err := store.Load(t.Context(), snapshot.Ref)
	if err != nil || !reflect.DeepEqual(loadedAgain, loaded) {
		t.Fatalf("reloaded snapshot = %#v, %v", loadedAgain, err)
	}
}

func TestFreezeReusesVerifiedExistingSnapshot(t *testing.T) {
	store, err := NewFilesystemStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	resolver := NewResolver(store, nil)
	request := Request{TaskID: "task-retried", Sources: []SourceIntent{{ID: "prd", Role: RolePrimary, Kind: "prd", Title: "PRD", Source: "inline", Version: "v1", Content: "# Requirement"}}}
	first, err := resolver.Freeze(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := resolver.Freeze(t.Context(), request)
	if err != nil {
		t.Fatalf("retried Freeze() error = %v", err)
	}
	if !reflect.DeepEqual(second, first) {
		t.Fatalf("retried snapshot = %#v, want %#v", second, first)
	}
}

func TestFilesystemStoreConcurrentPutReusesVerifiedSnapshot(t *testing.T) {
	root := t.TempDir()
	store, err := NewFilesystemStore(root)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := Snapshot{Documents: []Document{{ID: "prd", Role: string(RolePrimary), Kind: "prd", Title: "PRD", Source: "inline", Version: "v1", MediaType: "text/markdown", Path: "01-prd.md", SHA256: digest([]byte("# Requirement")), Size: int64(len("# Requirement"))}}}
	snapshot.Ref.SnapshotID = "task-concurrent-requirements-a"
	snapshot.Ref.SHA256, err = snapshotDigest(snapshot.Documents)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"01-prd.md": []byte("# Requirement")}

	const writers = 8
	start := make(chan struct{})
	errorsByWriter := make(chan error, writers)
	var group sync.WaitGroup
	for range writers {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			errorsByWriter <- store.Put(t.Context(), snapshot, files)
		}()
	}
	close(start)
	group.Wait()
	close(errorsByWriter)
	for putErr := range errorsByWriter {
		if putErr != nil {
			t.Fatalf("concurrent Put() error = %v", putErr)
		}
	}
	if _, err := store.Load(t.Context(), snapshot.Ref); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
}

func TestFilesystemStoreRejectsConflictingOrSymlinkedSnapshots(t *testing.T) {
	root := t.TempDir()
	store, err := NewFilesystemStore(root)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewResolver(store, nil).Freeze(t.Context(), Request{TaskID: "task-existing", Sources: []SourceIntent{{ID: "prd", Role: RolePrimary, Kind: "prd", Title: "PRD", Source: "inline", Version: "v1", Content: "# Requirement"}}})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(t.Context(), snapshot.Ref)
	if err != nil {
		t.Fatal(err)
	}
	conflicting := loaded.Snapshot
	conflicting.Documents = append([]Document(nil), conflicting.Documents...)
	conflicting.Documents[0].Title = "Different PRD"
	conflicting.Ref.SHA256, err = snapshotDigest(conflicting.Documents)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(t.Context(), conflicting, loaded.Files); err == nil {
		t.Fatal("conflicting existing snapshot was accepted")
	}

	symlinkSnapshot := loaded.Snapshot
	symlinkSnapshot.Ref.SnapshotID = "task-symlink-requirements-a"
	link := filepath.Join(root, "snapshots", symlinkSnapshot.Ref.SnapshotID)
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(t.Context(), symlinkSnapshot, loaded.Files); err == nil {
		t.Fatal("symlinked snapshot destination was accepted")
	}
}

func TestNewFilesystemStoreRejectsSymlinkRoot(t *testing.T) {
	link := filepath.Join(t.TempDir(), "snapshot-root")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFilesystemStore(link); err == nil {
		t.Fatal("symlinked store root was accepted")
	}
}

func TestFilesystemStoreCleansPartialSnapshotOnIntegrityFailure(t *testing.T) {
	root := t.TempDir()
	store, err := NewFilesystemStore(root)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := Snapshot{Ref: Ref{SnapshotID: "task-partial-requirements-a", SHA256: digest(nil)}, Documents: []Document{{ID: "prd", Role: string(RolePrimary), Kind: "prd", Title: "PRD", Source: "inline", Version: "v1", MediaType: "text/markdown", Path: "01-prd.md", SHA256: digest([]byte("# PRD")), Size: int64(len("# PRD"))}, {ID: "td", Role: string(RoleSupplemental), Kind: "td", Title: "TD", Source: "inline", Version: "v1", MediaType: "text/markdown", Path: "02-td.md", SHA256: digest([]byte("# TD")), Size: int64(len("# TD"))}}}
	value, err := snapshotDigest(snapshot.Documents)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Ref.SHA256 = value
	err = store.Put(t.Context(), snapshot, map[string][]byte{"01-prd.md": []byte("# PRD")})
	if err == nil {
		t.Fatal("integrity failure was accepted")
	}
	if _, statErr := os.Lstat(filepath.Join(root, "snapshots", snapshot.Ref.SnapshotID)); !os.IsNotExist(statErr) {
		t.Fatalf("partial snapshot survived: %v", statErr)
	}
	entries, err := os.ReadDir(filepath.Join(root, "snapshots"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".snapshot-") {
			t.Fatalf("temporary snapshot survived: %s", entry.Name())
		}
	}
}

func TestFreezeFailsClosedWhenExternalSourceHasNoResolver(t *testing.T) {
	store, err := NewFilesystemStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewResolver(store, nil).Freeze(context.Background(), Request{
		TaskID:  "task-external",
		Sources: []SourceIntent{{ID: "prd", Role: RolePrimary, Kind: "prd", Title: "Remote PRD", Source: "lark", Version: "latest", URI: "https://example.larksuite.com/docx/abc"}},
	})
	if err == nil || !strings.Contains(err.Error(), "external requirement resolver") {
		t.Fatalf("Freeze() error = %v", err)
	}
}

func TestFreezeUsesInjectedExternalResolverWithoutClaimingProviderSupport(t *testing.T) {
	store, err := NewFilesystemStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	resolver := NewResolver(store, externalResolverFunc(func(_ context.Context, source SourceIntent) (ResolvedSource, error) {
		if source.URI != "https://requirements.example/doc/123" {
			t.Fatalf("source = %#v", source)
		}
		return ResolvedSource{Content: []byte("# Frozen remote requirement"), MediaType: "text/markdown", Version: "revision-42"}, nil
	}))
	snapshot, err := resolver.Freeze(t.Context(), Request{TaskID: "task-external", Sources: []SourceIntent{{ID: "remote-prd", Role: RolePrimary, Kind: "prd", Title: "Remote PRD", Source: "external", URI: "https://requirements.example/doc/123", Version: "latest"}}})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Documents[0].Version != "revision-42" || snapshot.Documents[0].URI != "https://requirements.example/doc/123" {
		t.Fatalf("document provenance = %#v", snapshot.Documents[0])
	}
}

type externalResolverFunc func(context.Context, SourceIntent) (ResolvedSource, error)

func (fn externalResolverFunc) Resolve(ctx context.Context, source SourceIntent) (ResolvedSource, error) {
	return fn(ctx, source)
}
