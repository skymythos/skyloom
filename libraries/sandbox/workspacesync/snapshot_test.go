package workspacesync

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestGitSnapshotBindsEvenEmptyFileManifestToScope(t *testing.T) {
	t.Parallel()
	blobs := transcriptstore.NewMemoryBlobSink()
	engine := NewSnapshotEngine(blobs)
	scope := TenantScope{OrgID: "org", WorkspaceID: "workspace", UserID: "session"}
	ctx := t.Context()
	previous, err := engine.SyncIncremental(ctx, scope, 1, 1, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	legacyRaw, err := json.Marshal(previous.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.LoadSnapshot(ctx, scope, previous.Manifest.CheckpointID, fmt.Sprintf("%x", sha256.Sum256(legacyRaw))); err != nil {
		t.Fatalf("legacy snapshot: %v", err)
	}
	result, err := engine.SyncGitSnapshot(ctx, scope, 2, 2, &previous.Manifest, nil, strings.Repeat("a", 40), []string{"src/deleted"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Manifest.ParentID != previous.Manifest.CheckpointID {
		t.Fatalf("unexpected predecessor: %q", result.Manifest.ParentID)
	}
	raw, err := json.Marshal(result.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	id := result.Manifest.CheckpointID
	if _, err := engine.LoadSnapshot(ctx, scope, id, digest); err != nil {
		t.Fatal(err)
	}
	other := scope
	other.WorkspaceID = "other"
	key, err := other.ObjectKey(LayerCheckpoints, id+".json")
	if err != nil {
		t.Fatal(err)
	}
	if err := blobs.PutSegment(ctx, key, raw); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.LoadSnapshot(ctx, other, id, digest); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("cross-scope manifest accepted: %v", err)
	}
}

func TestGitSnapshotRejectsInvalidOrConflictingDeletionPaths(t *testing.T) {
	t.Parallel()
	engine := NewSnapshotEngine(nil)
	scope := TenantScope{OrgID: "org", WorkspaceID: "workspace", UserID: "session"}
	files := []LocalFile{{Layer: LayerRepositories, RelPath: "current.txt"}}
	for _, paths := range [][]string{
		{"../outside"}, {"subdir/.git/config"}, {"node_modules/file"}, {"state.sqlite-wal"}, {".ssh/id_rsa"},
		{"current.txt"}, {"duplicate", "duplicate"},
	} {
		if _, err := engine.SyncGitSnapshot(t.Context(), scope, 1, 1, nil, files, strings.Repeat("a", 40), paths); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("paths %q accepted: %v", paths, err)
		}
	}
}
