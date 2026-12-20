package capabilityregistry

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type currentFaultMetadata struct {
	MetadataRepository
	loadErr  error
	storeErr error
}

func (m *currentFaultMetadata) Load(ctx context.Context, id string) (Capability, error) {
	if m.loadErr != nil {
		return Capability{}, m.loadErr
	}
	return m.MetadataRepository.Load(ctx, id)
}

func (m *currentFaultMetadata) Store(ctx context.Context, value Capability, expected ExpectedRevisions) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	return m.MetadataRepository.Store(ctx, value, expected)
}

type currentCommitLostMetadata struct {
	MetadataRepository
	failure   error
	committed bool
	writes    int
	readErr   error
	editRead  func(*Capability)
}

func (m *currentCommitLostMetadata) Store(ctx context.Context, value Capability, expected ExpectedRevisions) error {
	if err := m.MetadataRepository.Store(ctx, value, expected); err != nil {
		return err
	}
	m.writes++
	m.committed = true
	return m.failure
}

func (m *currentCommitLostMetadata) Load(ctx context.Context, id string) (Capability, error) {
	value, err := m.MetadataRepository.Load(ctx, id)
	if !m.committed {
		return value, err
	}
	if m.readErr != nil {
		return Capability{}, m.readErr
	}
	if err == nil && m.editRead != nil {
		m.editRead(&value)
	}
	return value, err
}

func currentCommitRegistry(t *testing.T, postgres bool) *Registry {
	t.Helper()
	r := newTestRegistry(t)
	if !postgres {
		return r
	}
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	r.metadata = repository
	return r
}

func TestSaveCurrentRecoversExactCommittedSnapshotAfterLostReceipt(t *testing.T) {
	for _, postgres := range []bool{false, true} {
		t.Run(map[bool]string{false: "memory", true: "postgres"}[postgres], func(t *testing.T) {
			for _, failure := range []error{ErrRevisionConflict, errors.New("write receipt lost")} {
				t.Run(failure.Error(), func(t *testing.T) {
					r := currentCommitRegistry(t, postgres)
					p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"engineering"}}
					request := currentBoundaryRequest()
					original, err := r.SaveCurrent(t.Context(), p, request)
					if err != nil {
						t.Fatal(err)
					}
					metadata := &currentCommitLostMetadata{MetadataRepository: r.metadata, failure: failure}
					r.metadata = metadata
					request.Revision++
					request.Files = append(request.Files, skillbundle.File{Path: "notes.md", Mode: 0644, Content: []byte("Committed instructions")})
					p.SubjectID = "editor"
					saved, err := r.SaveCurrent(t.Context(), p, request)
					if err != nil || saved.SourceRevision != request.Revision || saved.OwnerUserID != original.OwnerUserID || saved.UpdatedBy != p.SubjectID || saved.Tags["latest"] == original.Tags["latest"] || len(saved.Releases) != 2 {
						t.Fatalf("committed snapshot not recovered = %#v, %v", saved, err)
					}
					replayed, err := r.SaveCurrent(t.Context(), p, request)
					if err != nil || !reflect.DeepEqual(saved, replayed) || metadata.writes != 1 {
						t.Fatalf("recovery changed snapshot/audit = %#v, %v, writes=%d", replayed, err, metadata.writes)
					}
				})
			}
		})
	}
}

func TestSaveCurrentLostReceiptRequiresExactContentAndAudit(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*Capability)
	}{
		{"different source revision", func(v *Capability) { v.SourceRevision++ }},
		{"different editor", func(v *Capability) { v.UpdatedBy = "other-editor" }},
		{"different edit time", func(v *Capability) { v.UpdatedAt = v.UpdatedAt.Add(time.Second) }},
		{"different author", func(v *Capability) { v.OwnerUserID = "different-author" }},
		{"deleted snapshot", func(v *Capability) { v.Deleted = true }},
		{"corrupt content", func(v *Capability) { v.Releases[0].SHA256 = "corrupt" }},
		{"corrupt manifest", func(v *Capability) { v.Releases[0].Manifest.Raw = "corrupt" }},
		{"different tag", func(v *Capability) { v.Tags["latest"] = "different" }},
		{"different tag revision", func(v *Capability) { v.TagRevision++ }},
		{"invalid creation time", func(v *Capability) { v.CreatedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := newTestRegistry(t)
			r.metadata = &currentCommitLostMetadata{MetadataRepository: r.metadata, failure: ErrRevisionConflict, editRead: test.edit}
			p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"engineering"}}
			if _, err := r.SaveCurrent(t.Context(), p, currentBoundaryRequest()); !errors.Is(err, ErrRevisionConflict) {
				t.Fatalf("mismatched persisted snapshot accepted: %v", err)
			}
		})
	}
}

func TestSaveCurrentLostReceiptRetainsOriginalErrorWhenConfirmationFails(t *testing.T) {
	r := newTestRegistry(t)
	failure := errors.New("write receipt lost")
	r.metadata = &currentCommitLostMetadata{MetadataRepository: r.metadata, failure: failure, readErr: errors.New("read unavailable")}
	p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"engineering"}}
	if _, err := r.SaveCurrent(t.Context(), p, currentBoundaryRequest()); !errors.Is(err, failure) {
		t.Fatalf("lost original storage error = %v", err)
	}
}

func TestCurrentCommitSnapshotPreservesReleaseLifecycleWithoutMutation(t *testing.T) {
	clock := time.Date(2026, 11, 7, 1, 0, 0, 123456789, time.UTC)
	original := Capability{CreatedAt: clock, UpdatedAt: clock, Releases: []Release{{Version: "2.0.0", PublishedAt: clock, DeprecatedAt: &clock, YankedAt: &clock}, {Version: "1.0.0", PublishedAt: clock}}}
	value := currentCommitSnapshot(original)
	if value.Releases[0].Version != "1.0.0" || !value.Releases[1].DeprecatedAt.Equal(clock.Truncate(time.Microsecond)) || !value.Releases[1].YankedAt.Equal(clock.Truncate(time.Microsecond)) {
		t.Fatalf("commit normalization = %#v", value)
	}
	if original.CreatedAt != clock || original.Releases[0].Version != "2.0.0" || *original.Releases[0].DeprecatedAt != clock || *original.Releases[0].YankedAt != clock {
		t.Fatal("confirmation mutated authoritative content or audit")
	}
}

type currentFaultBlobs struct {
	BlobStore
	err error
}

func (b *currentFaultBlobs) Put(ctx context.Context, source io.Reader, limit int64) (Blob, error) {
	if b.err != nil {
		return Blob{}, b.err
	}
	return b.BlobStore.Put(ctx, source, limit)
}

func currentBoundaryRequest() SaveCurrentRequest {
	return SaveCurrentRequest{CapabilityID: "saved-review", Scope: ScopePublic, WorkspaceID: "engineering", OwnerUserID: "author", Name: "review", DisplayName: "Review", Owner: "Author", Revision: 7, Files: []skillbundle.File{{Path: "SKILL.md", Mode: 0644, Content: []byte("---\nname: review\ndescription: Review changes\n---\nReview carefully.")}}}
}

func TestSaveCurrentReplayRejectsStaleOrChangedRuntimeRevision(t *testing.T) {
	r := newTestRegistry(t)
	p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"engineering"}}
	request := currentBoundaryRequest()
	original, err := r.SaveCurrent(t.Context(), p, request)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := r.SaveCurrent(t.Context(), p, request)
	if err != nil || !reflect.DeepEqual(replayed, original) {
		t.Fatalf("exact replay = %#v, %v", replayed, err)
	}
	for _, test := range []struct {
		name string
		edit func(*SaveCurrentRequest)
	}{
		{"older runtime", func(r *SaveCurrentRequest) { r.Revision-- }},
		{"changed content", func(r *SaveCurrentRequest) {
			r.Files = append(r.Files, skillbundle.File{Path: "notes.md", Mode: 0644, Content: []byte("new instructions")})
		}},
		{"changed scope", func(r *SaveCurrentRequest) { r.Scope = ScopeWorkspace }},
		{"changed label", func(r *SaveCurrentRequest) { r.DisplayName = "Overwritten" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			rejected := request
			test.edit(&rejected)
			if _, err := r.SaveCurrent(t.Context(), p, rejected); !errors.Is(err, ErrRevisionConflict) {
				t.Fatalf("replay = %v", err)
			}
			stored, err := r.metadata.Load(t.Context(), original.ID)
			if err != nil || !reflect.DeepEqual(stored, original) {
				t.Fatalf("rejected replay changed snapshot = %#v, %v", stored, err)
			}
		})
	}
	request.Revision++
	advanced, err := r.SaveCurrent(t.Context(), p, request)
	if err != nil || advanced.SourceRevision != request.Revision || len(advanced.Releases) != 1 || advanced.Tags["latest"] != original.Tags["latest"] {
		t.Fatalf("same content at newer runtime = %#v, %v", advanced, err)
	}
}

func TestSaveCurrentRejectsInvalidOriginIdentityAndTreeWithoutCreatingMetadata(t *testing.T) {
	r := newTestRegistry(t)
	p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"engineering"}}
	for _, test := range []struct {
		name string
		edit func(*SaveCurrentRequest)
		want error
	}{
		{"missing origin", func(r *SaveCurrentRequest) { r.WorkspaceID = "" }, ErrForbidden},
		{"foreign origin", func(r *SaveCurrentRequest) { r.WorkspaceID = "other" }, ErrForbidden},
		{"missing id", func(r *SaveCurrentRequest) { r.CapabilityID = "" }, ErrForbidden},
		{"missing revision", func(r *SaveCurrentRequest) { r.Revision = 0 }, ErrForbidden},
		{"retired identity", func(r *SaveCurrentRequest) { r.CapabilityID = "self:author:skill:review" }, ErrForbidden},
		{"personal scope", func(r *SaveCurrentRequest) { r.Scope = "self" }, ErrForbidden},
		{"invalid tree", func(r *SaveCurrentRequest) { r.Files = nil }, ErrInvalid},
		{"different name", func(r *SaveCurrentRequest) { r.Name = "other" }, ErrInvalid},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := currentBoundaryRequest()
			test.edit(&request)
			if _, err := r.SaveCurrent(t.Context(), p, request); !errors.Is(err, test.want) {
				t.Fatalf("save = %v, want %v", err, test.want)
			}
			if _, err := r.metadata.Load(t.Context(), "saved-review"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("invalid input persisted metadata = %v", err)
			}
		})
	}
}

func TestSaveCurrentCannotMovePublicResourceToAnotherOrigin(t *testing.T) {
	r := newTestRegistry(t)
	p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"engineering", "other"}}
	request := currentBoundaryRequest()
	original, err := r.SaveCurrent(t.Context(), p, request)
	if err != nil {
		t.Fatal(err)
	}
	request.WorkspaceID, request.Revision = "other", request.Revision+1
	if _, err = r.SaveCurrent(t.Context(), p, request); !errors.Is(err, ErrForbidden) {
		t.Fatalf("origin takeover = %v", err)
	}
	stored, err := r.metadata.Load(t.Context(), original.ID)
	if err != nil || !reflect.DeepEqual(stored, original) {
		t.Fatalf("origin changed = %#v, %v", stored, err)
	}
}

func TestSaveCurrentStorageFailurePreservesLastSnapshotAndCanRetry(t *testing.T) {
	for _, stage := range []string{"load", "blob", "metadata"} {
		t.Run(stage, func(t *testing.T) {
			r := newTestRegistry(t)
			p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"engineering"}}
			request := currentBoundaryRequest()
			original, err := r.SaveCurrent(t.Context(), p, request)
			if err != nil {
				t.Fatal(err)
			}
			metadata := &currentFaultMetadata{MetadataRepository: r.metadata}
			blobs := &currentFaultBlobs{BlobStore: r.blobs}
			r.metadata, r.blobs = metadata, blobs
			failure := errors.New("storage offline")
			switch stage {
			case "load":
				metadata.loadErr = failure
			case "blob":
				blobs.err = failure
			case "metadata":
				metadata.storeErr = failure
			}
			request.Revision++
			request.Files = append(request.Files, skillbundle.File{Path: "notes.md", Mode: 0644, Content: []byte("Changed instructions")})
			if _, err = r.SaveCurrent(t.Context(), p, request); !errors.Is(err, failure) {
				t.Fatalf("failed save = %v", err)
			}
			stored, err := metadata.MetadataRepository.Load(t.Context(), original.ID)
			if err != nil || !reflect.DeepEqual(stored, original) {
				t.Fatalf("failed write replaced usable snapshot = %#v, %v", stored, err)
			}
			metadata.loadErr, metadata.storeErr, blobs.err = nil, nil, nil
			recovered, err := r.SaveCurrent(t.Context(), p, request)
			if err != nil || recovered.Tags["latest"] == original.Tags["latest"] || len(recovered.Releases) != 2 || recovered.SourceRevision != request.Revision {
				t.Fatalf("retry = %#v, %v", recovered, err)
			}
			if _, err = r.GetReleaseBundle(t.Context(), p, ReleaseBundleRequest{WorkspaceID: "engineering", CapabilityID: original.ID, Version: original.Tags["latest"]}); err != nil {
				t.Fatalf("history after retry = %v", err)
			}
		})
	}
}

func TestSaveCurrentUsesCompactSnapshotVersion(t *testing.T) {
	r := newTestRegistry(t)
	p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"engineering"}}
	saved, err := r.SaveCurrent(t.Context(), p, currentBoundaryRequest())
	if err != nil {
		t.Fatal(err)
	}
	latest := saved.Tags["latest"]
	if len(latest) != 24 || latest != SavedSnapshotVersion(saved.Releases[0].SHA256) {
		t.Fatalf("expected compact 24-char snapshot version, got %q (len=%d)", latest, len(latest))
	}
}

func TestScopeChangeThenSaveDraftAndPublishSucceeds(t *testing.T) {
	r := newTestRegistry(t)
	p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"engineering"}, PlatformRole: identity.PlatformRoleAdmin}
	request := currentBoundaryRequest()
	request.Scope = ScopeWorkspace
	saved, err := r.SaveCurrent(t.Context(), p, request)
	if err != nil {
		t.Fatal(err)
	}
	request.Scope = ScopePublic
	request.Revision++
	changed, err := r.SaveCurrent(t.Context(), p, request)
	if err != nil {
		t.Fatal(err)
	}
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := compiler.Compile(request.Files)
	if err != nil {
		t.Fatal(err)
	}
	manifest := "apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: review\n  owner: Author\n  version: 1.0.0\n"
	drafted, err := r.SaveDraft(t.Context(), p, SaveDraftRequest{
		Scope:            ScopePublic,
		WorkspaceID:      "engineering",
		Kind:             KindSkill,
		Name:             "review",
		DisplayName:      "Review",
		Manifest:         manifest,
		BlobBase64:       base64.StdEncoding.EncodeToString(compiled.Archive),
		ExpectedRevision: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	published, err := r.Publish(t.Context(), p, PublishRequest{
		Scope:               ScopePublic,
		WorkspaceID:         "engineering",
		Kind:                KindSkill,
		Name:                "review",
		Version:             "1.0.0",
		ExpectedRevision:    drafted.Draft.Revision,
		ExpectedTagRevision: changed.TagRevision,
		UpdateLatest:        true,
	})
	if err != nil {
		t.Fatalf("Publish after scope change failed: %v", err)
	}
	if published.ID != saved.ID || published.Tags["latest"] != "1.0.0" {
		t.Fatalf("unexpected published capability: %#v", published)
	}
}
