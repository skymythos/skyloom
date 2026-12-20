package application

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
)

func TestExecutableFormationPreservesWorkspaceScopeAndRequiresMembership(t *testing.T) {
	t.Parallel()
	f := newExecutableFormationFixture(t)
	f.formation.AssetScope = "workspace"
	for i := range f.entries {
		f.entries[i].Kind, f.entries[i].WorkspaceID, f.entries[i].ProjectID, f.entries[i].Generalized = "instruction", "ws", "", false
	}
	artifact, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries)
	if err != nil {
		t.Fatal(err)
	}
	value := f.saved(t, artifact)
	if value.Scope != capabilityregistry.ScopeWorkspace || value.WorkspaceID != "ws" || value.OwnerUserID != f.p.SubjectID {
		t.Fatalf("workspace source lost ownership or scope: %+v", value)
	}
	f.p.WorkspaceIDs = nil
	if _, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("revoked source membership ignored: %v", err)
	}
}

func TestExecutableFormationRejectsScopeWideningAndInvalidInputs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		edit func(*executableFormationFixture)
		want error
	}{
		{"inactive principal", func(f *executableFormationFixture) { f.p.Status = "disabled" }, employee.ErrForbidden},
		{"anonymous principal", func(f *executableFormationFixture) { f.p.SubjectID = "" }, employee.ErrForbidden},
		{"workspace inaccessible", func(f *executableFormationFixture) { f.formation.Request.WorkspaceID = "other" }, employee.ErrForbidden},
		{"invalid asset scope", func(f *executableFormationFixture) { f.formation.AssetScope = "public" }, employee.ErrInvalid},
		{"invalid formation id", func(f *executableFormationFixture) { f.formation.ID = "short" }, employee.ErrInvalid},
		{"no executable entries", func(f *executableFormationFixture) { f.entries = nil }, employee.ErrInvalid},
		{"inactive entry", func(f *executableFormationFixture) { f.entries[0].State = "excluded" }, employee.ErrNotReady},
		{"missing identity", func(f *executableFormationFixture) { f.entries[0].ID = "" }, employee.ErrNotReady},
		{"unfixed revision", func(f *executableFormationFixture) { f.entries[0].Revision = 0 }, employee.ErrNotReady},
		{"group scope", func(f *executableFormationFixture) {
			f.entries[0].AudienceKind, f.entries[0].AudienceID = "group", "group"
		}, employee.ErrForbidden},
		{"hidden audience", func(f *executableFormationFixture) { f.entries[0].AudienceID = "group" }, employee.ErrForbidden},
		{"unvalidated project method", func(f *executableFormationFixture) { f.entries[0].Generalized = false }, employee.ErrNotReady},
		{"generalized personal method", func(f *executableFormationFixture) { f.entries[0].WorkspaceID = "" }, employee.ErrForbidden},
		{"different workspace", func(f *executableFormationFixture) {
			f.formation.AssetScope = "workspace"
			f.entries[0].Generalized, f.entries[0].Kind, f.entries[0].ProjectID = false, "instruction", ""
		}, employee.ErrForbidden},
		{"invalid source metadata", func(f *executableFormationFixture) { f.entries[0].Executable.SourceDigest = "invalid" }, employee.ErrInvalid},
		{"duplicate entries", func(f *executableFormationFixture) { f.entries = append(f.entries, f.entries[0]) }, employee.ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newExecutableFormationFixture(t)
			tt.edit(f)
			if _, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries); !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

type executableFormationCommitConflict struct {
	capabilityregistry.MetadataRepository
}

func (s executableFormationCommitConflict) Store(ctx context.Context, value capabilityregistry.Capability, expected capabilityregistry.ExpectedRevisions) error {
	if err := s.MetadataRepository.Store(ctx, value, expected); err != nil {
		return err
	}
	return capabilityregistry.ErrRevisionConflict
}

func TestExecutableFormationRecoversCommittedSnapshotAndRejectsCorruption(t *testing.T) {
	t.Parallel()
	f := newExecutableFormationFixture(t)
	registry, err := capabilityregistry.New(executableFormationCommitConflict{f.metadata}, f.blobs)
	if err != nil {
		t.Fatal(err)
	}
	f.setRegistry(t, registry)
	artifact, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries)
	if err != nil || artifact.IsDraft || f.tree(t, artifact).Revision != 1 {
		t.Fatalf("lost save acknowledgement did not recover: %+v %v", artifact, err)
	}
	stored := f.saved(t, artifact)
	revision := stored.TagRevision
	stored.Releases[0].SHA256 = strings.Repeat("d", 64)
	if err := f.metadata.Store(t.Context(), stored, capabilityregistry.ExpectedRevisions{Tag: &revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries); !errors.Is(err, employee.ErrIdempotencyConflict) {
		t.Fatalf("silently accepted modified immutable content: %v", err)
	}
}

func TestExecutableFormationReusesSavedSnapshotWithoutCreatingDraft(t *testing.T) {
	t.Parallel()
	f := newExecutableFormationFixture(t)
	artifact, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries)
	if err != nil || replay != artifact || f.tree(t, artifact).Revision != 1 || f.saved(t, artifact).Draft != nil {
		t.Fatalf("saved snapshot replay changed resource: %+v %v", replay, err)
	}
}

type executableFormationConcurrentBlobs struct {
	*managedAssetBlobs
	mu sync.Mutex
}

func (b *executableFormationConcurrentBlobs) Put(ctx context.Context, r io.Reader, limit int64) (capabilityregistry.Blob, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.managedAssetBlobs.Put(ctx, r, limit)
}

func (b *executableFormationConcurrentBlobs) Open(ctx context.Context, digest string) (io.ReadCloser, capabilityregistry.Blob, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.managedAssetBlobs.Open(ctx, digest)
}

func TestExecutableFormationConcurrentRetriesSaveOneSnapshot(t *testing.T) {
	t.Parallel()
	f := newExecutableFormationFixture(t)
	blobs := &executableFormationConcurrentBlobs{managedAssetBlobs: f.blobs}
	registry, err := capabilityregistry.New(f.metadata, blobs)
	if err != nil {
		t.Fatal(err)
	}
	f.setRegistry(t, registry)
	type result struct {
		artifact employeelearning.Artifact
		err      error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			artifact, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries)
			results <- result{artifact, err}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.artifact != second.artifact || f.tree(t, first.artifact).Revision != 1 {
		t.Fatalf("concurrent retry diverged: %+v %+v", first, second)
	}
}

func TestExecutableFormationConflictsWhenParameterContractChanges(t *testing.T) {
	t.Parallel()
	f := newExecutableFormationFixture(t)
	artifact, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries)
	if err != nil {
		t.Fatal(err)
	}
	f.entries[0].Executable.InputSchema = []byte(`{"type":"object","required":["newParameter"]}`)
	if _, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries); !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("parameter schema silently replaced: %v", err)
	}
	if f.tree(t, artifact).Revision != 1 {
		t.Fatal("schema conflict changed draft")
	}
}

func TestExecutableFormationMissingDependenciesAndMixedText(t *testing.T) {
	t.Parallel()
	f := newExecutableFormationFixture(t)
	f.entries = append(f.entries, employee.Experience{EmployeeID: "employee", ID: "text", Revision: 1, Kind: "instruction", State: "active", WorkspaceID: "ws", Content: "普通说明仍需保留"})
	if _, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries); err != nil {
		t.Fatal(err)
	}
	f.publisher.learning = nil
	if _, err := f.publisher.skillExecutable(t.Context(), f.p, f.formation, f.entries); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("missing reader accepted: %v", err)
	}
	if hasExecutableExperience([]employee.Experience{{Content: "text"}}) {
		t.Fatal("ordinary text incorrectly dispatched as executable")
	}
	if err := executableFormationScope(f.p, employeelearning.Formation{ID: f.formation.ID, AssetScope: "self", Request: f.formation.Request}, []employee.Experience{{ID: "plain", EmployeeID: "emp", Kind: "instruction", State: "active", Revision: 1}}); !errors.Is(err, employee.ErrInvalid) {
		t.Fatalf("plain text accepted by executable-only entry: %v", err)
	}
}
