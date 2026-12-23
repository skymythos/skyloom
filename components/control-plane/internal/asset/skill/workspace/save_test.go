package skillworkspace_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"
)

func savedSkillService(t *testing.T) (*skillworkspace.Service, *registry.Registry, *skillworkspacetest.MemoryRepository, identity.Principal) {
	t.Helper()
	blobs := &skillMemoryBlobs{content: map[string][]byte{}}
	capabilities, err := registry.New(registry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	repository := skillworkspacetest.NewMemoryRepository()
	service, err := skillworkspace.New(repository, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"team"}, Memberships: []identity.Membership{{WorkspaceID: "team", Role: identity.WorkspaceMember}}}
	return service, capabilities, repository, principal
}

func createSavedSkill(t *testing.T, service *skillworkspace.Service, principal identity.Principal) skillworkspace.Draft {
	t.Helper()
	value, err := service.Create(t.Context(), principal, skillworkspace.CreateRequest{Scope: registry.ScopeWorkspace, WorkspaceID: "team", Name: "review", DisplayName: "Review", Owner: "Author"})
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func resolveSavedSkill(t *testing.T, capabilities *registry.Registry, principal identity.Principal, workspaceID string) registry.CapabilityLock {
	t.Helper()
	result, err := capabilities.Resolve(t.Context(), principal, registry.ResolveRequest{WorkspaceID: workspaceID, References: []registry.CapabilityReference{{Kind: registry.KindSkill, Name: "review", Version: "latest", Required: true}}})
	if err != nil || len(result.Locks) != 1 {
		t.Fatalf("resolve = %#v, %v", result, err)
	}
	return result.Locks[0]
}

func TestSavedSkillFilesImmediatelyResolveAndInvalidEditsPreserveUsableSnapshot(t *testing.T) {
	service, capabilities, _, author := savedSkillService(t)
	value := createSavedSkill(t, service, author)
	first := resolveSavedSkill(t, capabilities, author, "team")
	saved, err := service.SaveFile(t.Context(), author, skillworkspace.SaveFileRequest{WorkspaceID: "team", CapabilityID: value.ID, Path: "scripts/check.sh", DataBase64: base64.StdEncoding.EncodeToString([]byte("#!/bin/sh\nexit 0\n")), ExpectedRevision: value.Revision})
	if err != nil || saved.Validation == nil || !saved.Validation.Valid {
		t.Fatalf("save = %#v, %v", saved, err)
	}
	second := resolveSavedSkill(t, capabilities, author, "team")
	if second.SHA256 == first.SHA256 {
		t.Fatal("valid file save did not update runtime snapshot")
	}
	invalid, err := service.SaveFile(t.Context(), author, skillworkspace.SaveFileRequest{WorkspaceID: "team", CapabilityID: value.ID, Path: "SKILL.md", DataBase64: base64.StdEncoding.EncodeToString([]byte("incomplete markdown")), ExpectedRevision: saved.Revision})
	if err != nil || invalid.Validation == nil || invalid.Validation.Valid {
		t.Fatalf("invalid edit = %#v, %v", invalid, err)
	}
	if current := resolveSavedSkill(t, capabilities, author, "team"); current.SHA256 != second.SHA256 {
		t.Fatal("invalid intermediate file replaced usable snapshot")
	}
	if _, err = service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: registry.ScopePublic, ExpectedRevision: invalid.Revision}); !errors.Is(err, skillworkspace.ErrInvalid) {
		t.Fatalf("final invalid save = %v", err)
	}
}

func TestSavedSkillVisibilityKeepsOriginAndEnforcesWorkspaceMembership(t *testing.T) {
	service, capabilities, _, author := savedSkillService(t)
	value := createSavedSkill(t, service, author)
	outsider := identity.Principal{SubjectID: "outsider", WorkspaceIDs: []string{"other"}}
	member := identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"team"}}
	if _, err := service.Save(t.Context(), outsider, skillworkspace.SaveRequest{WorkspaceID: "other", CapabilityID: value.ID, Scope: registry.ScopePublic, ExpectedRevision: value.Revision}); !errors.Is(err, skillworkspace.ErrForbidden) {
		t.Fatalf("outside workspace save = %v", err)
	}
	value, err := service.Save(t.Context(), member, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: registry.ScopePublic, ExpectedRevision: value.Revision})
	if err != nil || value.OwnerUserID != author.SubjectID {
		t.Fatalf("other member save = %#v, %v", value, err)
	}
	workspaceAdmin := identity.Principal{SubjectID: "workspace-admin", WorkspaceIDs: []string{"team"}, Memberships: []identity.Membership{{WorkspaceID: "team", Role: identity.WorkspaceAdmin}}}
	public, err := service.Save(t.Context(), workspaceAdmin, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: registry.ScopePublic, DisplayName: "Public review", ExpectedRevision: value.Revision})
	if err != nil || public.WorkspaceID != "team" || public.ID != value.ID || public.OwnerUserID != author.SubjectID {
		t.Fatalf("public = %#v, %v", public, err)
	}
	lock := resolveSavedSkill(t, capabilities, outsider, "other")
	if lock.Scope != registry.ScopePublic || lock.WorkspaceID != "team" {
		t.Fatalf("public lock = %#v", lock)
	}
	former := identity.Principal{SubjectID: author.SubjectID, WorkspaceIDs: []string{"other"}}
	if _, err := service.Get(t.Context(), former, skillworkspace.GetRequest{WorkspaceID: "other", CapabilityID: public.ID}); !errors.Is(err, skillworkspace.ErrForbidden) {
		t.Fatalf("former member = %v", err)
	}
	private, err := service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: public.ID, Scope: registry.ScopeWorkspace, ExpectedRevision: public.Revision})
	if err != nil {
		t.Fatal(err)
	}
	resolveSavedSkill(t, capabilities, author, "team")
	if _, err := capabilities.Resolve(t.Context(), outsider, registry.ResolveRequest{WorkspaceID: "other", References: []registry.CapabilityReference{{Kind: registry.KindSkill, Name: "review", Version: "latest"}}}); !errors.Is(err, registry.ErrNotFound) {
		t.Fatalf("private visibility = %v", err)
	}
	if private.ID != value.ID {
		t.Fatal("scope change changed resource identity")
	}
}

func TestSavedSkillDeleteKeepsHistoricalBundleAndStopsNewResolution(t *testing.T) {
	service, capabilities, _, author := savedSkillService(t)
	value := createSavedSkill(t, service, author)
	lock := resolveSavedSkill(t, capabilities, author, "team")
	member := identity.Principal{SubjectID: "editor", WorkspaceIDs: []string{"team"}}
	if err := service.Delete(t.Context(), member, skillworkspace.DeleteRequest{WorkspaceID: "team", CapabilityID: value.ID, ExpectedRevision: value.Revision}); !errors.Is(err, skillworkspace.ErrForbidden) {
		t.Fatalf("other member delete = %v, want forbidden", err)
	}
	if err := service.Delete(t.Context(), author, skillworkspace.DeleteRequest{WorkspaceID: "team", CapabilityID: value.ID, ExpectedRevision: value.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := capabilities.Resolve(t.Context(), author, registry.ResolveRequest{WorkspaceID: "team", References: []registry.CapabilityReference{{Kind: registry.KindSkill, Name: "review", Version: "latest"}}}); !errors.Is(err, registry.ErrNotFound) {
		t.Fatalf("deleted resolution = %v", err)
	}
	bundle, err := capabilities.GetReleaseBundle(t.Context(), author, registry.ReleaseBundleRequest{WorkspaceID: "team", CapabilityID: value.ID, Version: lock.Version})
	if err != nil || bundle.Release.SHA256 != lock.SHA256 {
		t.Fatalf("history = %#v, %v", bundle, err)
	}
	if _, err = capabilities.GetInstallableSkillBundle(t.Context(), author, registry.ReleaseBundleRequest{WorkspaceID: "team", CapabilityID: value.ID, Version: lock.Version}); err != nil {
		t.Fatalf("existing runtime lock cannot materialize after delete: %v", err)
	}
	if _, err = capabilities.SaveCurrent(t.Context(), author, registry.SaveCurrentRequest{CapabilityID: value.ID, Scope: value.Scope, WorkspaceID: value.WorkspaceID, OwnerUserID: author.SubjectID, Name: value.Name, DisplayName: value.DisplayName, Owner: value.Owner, Revision: value.Revision, Files: skillworkspace.BundleFiles(value.Files)}); !errors.Is(err, registry.ErrRevisionConflict) {
		t.Fatalf("stale snapshot replay after delete = %v", err)
	}
	recreated := createSavedSkill(t, service, author)
	if recreated.ID == value.ID {
		t.Fatal("recreating a deleted Skill reused historical identity")
	}
	resolveSavedSkill(t, capabilities, author, "team")
}

func TestLegacyPersonalSkillIsNeitherVisibleNorEditable(t *testing.T) {
	service, _, repository, author := savedSkillService(t)
	for _, value := range []skillworkspace.Draft{
		{ID: "legacy-personal", Scope: "self", OwnerUserID: author.SubjectID, Name: "review", Revision: 1},
		{ID: "self:author:skill:review", Scope: registry.ScopeWorkspace, WorkspaceID: "team", OwnerUserID: author.SubjectID, Name: "review", Revision: 1},
	} {
		repository.PutRaw(value)
		if _, err := service.Get(t.Context(), author, skillworkspace.GetRequest{WorkspaceID: "team", CapabilityID: value.ID}); !errors.Is(err, skillworkspace.ErrNotFound) {
			t.Fatalf("read legacy draft: %v", err)
		}
		if _, err := service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: registry.ScopeWorkspace, ExpectedRevision: value.Revision}); !errors.Is(err, skillworkspace.ErrNotFound) {
			t.Fatalf("save legacy draft as workspace: %v", err)
		}
		if err := service.Delete(t.Context(), author, skillworkspace.DeleteRequest{WorkspaceID: "team", CapabilityID: value.ID, ExpectedRevision: value.Revision}); !errors.Is(err, skillworkspace.ErrNotFound) {
			t.Fatalf("delete legacy draft: %v", err)
		}
	}
	if listed, err := service.List(t.Context(), author, skillworkspace.ListRequest{WorkspaceID: "team"}); err != nil || len(listed) != 0 {
		t.Fatalf("legacy drafts listed: %#v, %v", listed, err)
	}
}

type skillMemoryBlobs struct {
	mu      sync.Mutex
	content map[string][]byte
}

func (s *skillMemoryBlobs) Put(ctx context.Context, source io.Reader, limit int64) (registry.Blob, error) {
	content, err := io.ReadAll(io.LimitReader(source, limit+1))
	if err != nil {
		return registry.Blob{}, err
	}
	if err = ctx.Err(); err != nil {
		return registry.Blob{}, err
	}
	if int64(len(content)) > limit {
		return registry.Blob{}, registry.ErrBlobTooLarge
	}
	digest := sha256.Sum256(content)
	blob := registry.Blob{SHA256: hex.EncodeToString(digest[:]), Size: int64(len(content))}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.content[blob.SHA256] = content
	return blob, nil
}

func (s *skillMemoryBlobs) Open(ctx context.Context, digest string) (io.ReadCloser, registry.Blob, error) {
	if err := ctx.Err(); err != nil {
		return nil, registry.Blob{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	content, exists := s.content[digest]
	if !exists {
		return nil, registry.Blob{}, registry.ErrBlobNotFound
	}
	return io.NopCloser(bytes.NewReader(content)), registry.Blob{SHA256: digest, Size: int64(len(content))}, nil
}

func TestDeleteFencesAnInflightSnapshotBeyondLastUsableRevision(t *testing.T) {
	service, capabilities, repository, author := savedSkillService(t)
	value := createSavedSkill(t, service, author)
	// Model saves committed to authoring storage while registry writes are delayed.
	for range 3 {
		var err error
		value, err = repository.Store(t.Context(), value, value.Revision)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := service.Delete(t.Context(), author, skillworkspace.DeleteRequest{WorkspaceID: "team", CapabilityID: value.ID, ExpectedRevision: value.Revision}); err != nil {
		t.Fatal(err)
	}
	_, err := capabilities.SaveCurrent(t.Context(), author, registry.SaveCurrentRequest{CapabilityID: value.ID, Scope: value.Scope, WorkspaceID: value.WorkspaceID, OwnerUserID: author.SubjectID, Name: value.Name, DisplayName: value.DisplayName, Owner: value.Owner, Revision: value.Revision, Files: skillworkspace.BundleFiles(value.Files)})
	if !errors.Is(err, registry.ErrRevisionConflict) {
		t.Fatalf("delayed snapshot after delete = %v", err)
	}
}

func TestZIPUploadAndFileDeletionUpdateCurrentSkill(t *testing.T) {
	service, capabilities, _, author := savedSkillService(t)
	request := skillworkspace.UploadZIPRequest{Scope: registry.ScopePublic, WorkspaceID: "team", Name: "review", DisplayName: "Review", Owner: "Author", Filename: "review.zip", ArchiveBase64: base64.StdEncoding.EncodeToString(testSkillZIP(t, "review"))}
	value, err := service.UploadZIP(t.Context(), author, request)
	if err != nil {
		t.Fatal(err)
	}
	first := resolveSavedSkill(t, capabilities, author, "team")
	changed, err := service.SaveFile(t.Context(), author, skillworkspace.SaveFileRequest{WorkspaceID: "team", CapabilityID: value.ID, Path: "references/example.md", DataBase64: base64.StdEncoding.EncodeToString([]byte("Example")), ExpectedRevision: value.Revision})
	if err != nil {
		t.Fatal(err)
	}
	second := resolveSavedSkill(t, capabilities, author, "team")
	if second.SHA256 == first.SHA256 {
		t.Fatal("file addition did not update current Skill")
	}
	deleted, err := service.DeleteFile(t.Context(), author, skillworkspace.DeleteFileRequest{WorkspaceID: "team", CapabilityID: value.ID, Path: "references/example.md", ExpectedRevision: changed.Revision})
	if err != nil || deleted.Validation == nil || !deleted.Validation.Valid {
		t.Fatalf("delete file = %#v, %v", deleted, err)
	}
	if current := resolveSavedSkill(t, capabilities, author, "team"); current.SHA256 != first.SHA256 {
		t.Fatal("file deletion did not restore original current contents")
	}
	refreshed, err := service.UploadZIP(t.Context(), author, request)
	if err != nil || refreshed.ID != value.ID || refreshed.Revision <= deleted.Revision {
		t.Fatalf("repeat upload = %#v, %v", refreshed, err)
	}
}

func TestRestoreSavedSkillKeepsIdentityAndRuntimeRevision(t *testing.T) {
	service, capabilities, repository, author := savedSkillService(t)
	value := createSavedSkill(t, service, author)
	for range 3 {
		var err error
		value, err = service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: registry.ScopePublic, ExpectedRevision: value.Revision})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := repository.Delete(t.Context(), value.ID, value.Revision); err != nil {
		t.Fatal(err)
	}
	restored, err := service.Restore(t.Context(), author, skillworkspace.RestoreRequest{WorkspaceID: "team", Scope: registry.ScopePublic, Name: value.Name})
	if err != nil || restored.ID != value.ID || restored.WorkspaceID != "team" || restored.RuntimeRevision != value.RuntimeRevision {
		t.Fatalf("restore = %#v, %v", restored, err)
	}
	saved, err := service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: restored.ID, Scope: registry.ScopePublic, ExpectedRevision: restored.Revision})
	if err != nil || saved.RuntimeRevision <= value.RuntimeRevision {
		t.Fatalf("save restored = %#v, %v", saved, err)
	}
	resolveSavedSkill(t, capabilities, author, "team")
}

func TestDeletingRestoredLegacySkillKeepsRuntimeSnapshot(t *testing.T) {
	service, capabilities, _, author := savedSkillService(t)
	author.Roles = []identity.Role{identity.RoleWorkspaceAdmin}
	author.Memberships = nil
	draft, err := capabilities.SaveDraft(t.Context(), author, registry.SaveDraftRequest{Scope: registry.ScopeWorkspace, WorkspaceID: "team", Kind: registry.KindSkill, Name: "review", DisplayName: "Review", Manifest: "apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: review\n  owner: Author\n  version: 1.0.0\n", BlobBase64: base64.StdEncoding.EncodeToString(testSkillZIP(t, "review"))})
	if err != nil {
		t.Fatal(err)
	}
	published, err := capabilities.Publish(t.Context(), author, registry.PublishRequest{Scope: draft.Scope, WorkspaceID: "team", Kind: registry.KindSkill, Name: draft.Name, Version: "1.0.0", ExpectedRevision: draft.Draft.Revision, UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	editable, err := service.Restore(t.Context(), author, skillworkspace.RestoreRequest{Scope: registry.ScopeWorkspace, WorkspaceID: "team", Name: draft.Name})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Delete(t.Context(), author, skillworkspace.DeleteRequest{WorkspaceID: "team", CapabilityID: editable.ID, ExpectedRevision: editable.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = capabilities.GetInstallableSkillBundle(t.Context(), author, registry.ReleaseBundleRequest{WorkspaceID: "team", CapabilityID: published.ID, Version: "1.0.0"}); err != nil {
		t.Fatalf("legacy runtime snapshot after delete = %v", err)
	}
}

func buildVersionedSkillZIP(t *testing.T, name, skillVersion, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.Create("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	content := "---\nname: " + name + "\ndescription: Versioned\n"
	if skillVersion != "" {
		content += "version: " + skillVersion + "\n"
	}
	content += "---\n\n" + body + "\n"
	if _, err = f.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUploadZIPRecordsDeclaredReleaseVersionDirectlyAndPublishesIdempotently(t *testing.T) {
	service, capabilities, _, author := savedSkillService(t)
	zipBytes := buildVersionedSkillZIP(t, "review", "2.1.0", "# Initial")
	draft, err := service.UploadZIP(t.Context(), author, skillworkspace.UploadZIPRequest{
		Scope:         registry.ScopeWorkspace,
		WorkspaceID:   "team",
		Name:          "review",
		DisplayName:   "Review",
		Owner:         "Author",
		Filename:      "review.zip",
		ArchiveBase64: base64.StdEncoding.EncodeToString(zipBytes),
	})
	if err != nil {
		t.Fatal(err)
	}
	current, err := capabilities.GetManaged(t.Context(), author, registry.ScopeWorkspace, "team", registry.KindSkill, "review")
	if err != nil {
		t.Fatal(err)
	}
	if got := current.Tags["latest"]; got != "2.1.0" {
		t.Fatalf("UploadZIP latest = %q, want %q", got, "2.1.0")
	}

	published, err := service.Publish(t.Context(), author, skillworkspace.PublishRequest{
		WorkspaceID:      "team",
		CapabilityID:     draft.ID,
		Version:          "2.1.0",
		ExpectedRevision: draft.Revision,
	})
	if err != nil {
		t.Fatalf("idempotent Publish error = %v", err)
	}
	if published.Capability.Tags["latest"] != "2.1.0" {
		t.Fatalf("published latest = %q, want 2.1.0", published.Capability.Tags["latest"])
	}

	modifiedZIP := buildVersionedSkillZIP(t, "review", "2.1.0", "# Modified without bumping version")
	updatedDraft, err := service.UploadZIP(t.Context(), author, skillworkspace.UploadZIPRequest{
		Scope:         registry.ScopeWorkspace,
		WorkspaceID:   "team",
		Name:          "review",
		DisplayName:   "Review",
		Owner:         "Author",
		Filename:      "review.zip",
		ArchiveBase64: base64.StdEncoding.EncodeToString(modifiedZIP),
	})
	if err != nil {
		t.Fatalf("UploadZIP modified content with reused version err = %v", err)
	}
	afterModified, err := capabilities.GetManaged(t.Context(), author, registry.ScopeWorkspace, "team", registry.KindSkill, "review")
	if err != nil {
		t.Fatal(err)
	}
	if got := afterModified.Tags["latest"]; got != "2.1.0" {
		t.Fatalf("modified content latest = %q, want formal release 2.1.0 preserved", got)
	}
	if !strings.HasPrefix(afterModified.Tags["preview"], "0.0.0-saved.") {
		t.Fatalf("modified content preview = %q, want 0.0.0-saved.* preview snapshot", afterModified.Tags["preview"])
	}
	if _, err = service.Publish(t.Context(), author, skillworkspace.PublishRequest{
		WorkspaceID:      "team",
		CapabilityID:     updatedDraft.ID,
		Version:          "2.1.0",
		ExpectedRevision: updatedDraft.Revision,
	}); !errors.Is(err, registry.ErrVersionExists) {
		t.Fatalf("explicit Publish reused version with modified content = %v, want ErrVersionExists", err)
	}
}
