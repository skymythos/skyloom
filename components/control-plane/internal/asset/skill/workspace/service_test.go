package skillworkspace_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"
)

func TestLocalizedSkillDistributionZIPsUploadAsPlatformDrafts(t *testing.T) {
	artifactRoot := filepath.Join("..", "..", "..", "..", "..", "..", "ai-artifacts")
	outputRoot := t.TempDir()
	command := exec.Command("python3", filepath.Join(artifactRoot, "scripts", "build-zips.py"), "--output-dir", outputRoot)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build localized Skill ZIPs: %v\n%s", err, output)
	}
	check := exec.Command("python3", filepath.Join(artifactRoot, "scripts", "build-zips.py"), "--output-dir", outputRoot, "--check")
	if output, err := check.CombinedOutput(); err != nil {
		t.Fatalf("check localized Skill ZIPs: %v\n%s", err, output)
	}

	type catalog struct {
		Language string            `json:"language"`
		Versions map[string]string `json:"versions"`
		Archives map[string]string `json:"archives"`
	}
	catalogPaths, err := filepath.Glob(filepath.Join(artifactRoot, "*", "skills", "catalog.json"))
	if err != nil || len(catalogPaths) < 2 {
		t.Fatalf("localized Skill catalogs = %v, %v", catalogPaths, err)
	}
	sort.Strings(catalogPaths)
	for _, catalogPath := range catalogPaths {
		language := filepath.Base(filepath.Dir(filepath.Dir(catalogPath)))
		content, err := os.ReadFile(catalogPath)
		if err != nil {
			t.Fatal(err)
		}
		var catalog catalog
		if err := json.Unmarshal(content, &catalog); err != nil {
			t.Fatal(err)
		}
		if catalog.Language != language || len(catalog.Versions) == 0 || len(catalog.Archives) != len(catalog.Versions) {
			t.Fatalf("%s catalog = %#v", language, catalog)
		}

		blobs, err := capabilityregistry.NewFileBlobStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), blobs)
		if err != nil {
			t.Fatal(err)
		}
		service, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository(), registry)
		if err != nil {
			t.Fatal(err)
		}
		principal := identity.Principal{SubjectID: "system-admin", Roles: []identity.Role{identity.RolePlatformAdmin}, WorkspaceIDs: []string{"platform"}}
		names := make([]string, 0, len(catalog.Versions))
		for name := range catalog.Versions {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if !strings.HasPrefix(name, "skymythos-") {
				t.Fatalf("%s catalog contains non-SkyMythos System Skill %q", language, name)
			}
			version := catalog.Versions[name]
			archivePath := catalog.Archives[name]
			if archivePath != filepath.ToSlash(filepath.Join("zips", name+".zip")) {
				t.Fatalf("%s catalog archive for %s = %q", language, name, archivePath)
			}
			archive, readErr := os.ReadFile(filepath.Join(outputRoot, language, "skills", archivePath))
			if readErr != nil {
				t.Fatalf("read %s/%s: %v", language, archivePath, readErr)
			}
			assertImportableZIPLayout(t, filepath.Join(language, "skills", archivePath), archive)
			request := skillworkspace.UploadZIPRequest{
				Scope:         capabilityregistry.ScopePublic,
				WorkspaceID:   "platform",
				Name:          name,
				DisplayName:   name,
				Owner:         "Fusion",
				Filename:      name + ".zip",
				ArchiveBase64: base64.StdEncoding.EncodeToString(archive),
			}
			draft, uploadErr := service.UploadZIP(t.Context(), principal, request)
			if uploadErr != nil {
				t.Fatalf("upload %s/%s: %v", language, archivePath, uploadErr)
			}
			if draft.Revision != 1 || draft.SourceKind != skillworkspace.SourceZIP || draft.Validation == nil || !draft.Validation.Valid || draft.Validation.Name != name || draft.Validation.Version != version {
				t.Fatalf("%s/%s draft = %#v", language, archivePath, draft)
			}
			refreshed, refreshErr := service.UploadZIP(t.Context(), principal, request)
			if refreshErr != nil {
				t.Fatalf("refresh %s/%s: %v", language, archivePath, refreshErr)
			}
			if refreshed.ID != draft.ID || refreshed.Revision != 2 || refreshed.UploadEvidence == nil || refreshed.UploadEvidence.SHA256 != draft.UploadEvidence.SHA256 {
				t.Fatalf("refreshed %s/%s draft = %#v, original = %#v", language, archivePath, refreshed, draft)
			}
			published, publishErr := service.Publish(t.Context(), principal, skillworkspace.PublishRequest{WorkspaceID: "platform", CapabilityID: refreshed.ID, ExpectedRevision: refreshed.Revision})
			if publishErr != nil {
				t.Fatalf("publish %s/%s without explicit version: %v", language, name, publishErr)
			}
			if got := published.Capability.Tags["latest"]; got != version {
				t.Fatalf("%s/%s latest = %q, want %q", language, name, got, version)
			}
		}
	}
}

func assertImportableZIPLayout(t *testing.T, archivePath string, archive []byte) {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatalf("open %s: %v", archivePath, err)
	}
	rootSkill := false
	for _, entry := range reader.File {
		if entry.Name == "SKILL.md" {
			rootSkill = true
		}
		for _, segment := range strings.Split(entry.Name, "/") {
			if segment == "__MACOSX" || segment == ".DS_Store" || strings.HasPrefix(segment, "._") {
				t.Fatalf("%s contains platform metadata entry %q", archivePath, entry.Name)
			}
		}
	}
	if !rootSkill {
		t.Fatalf("%s does not contain root SKILL.md", archivePath)
	}
}

func TestUploadZIPReturnsConflictWhenTheDraftChangesDuringRefresh(t *testing.T) {
	repository := &conflictingUploadRepository{MemoryRepository: skillworkspacetest.NewMemoryRepository()}
	service, err := skillworkspace.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "system-admin", Roles: []identity.Role{identity.RolePlatformAdmin}, WorkspaceIDs: []string{"platform"}}
	request := skillworkspace.UploadZIPRequest{
		Scope:         capabilityregistry.ScopePublic,
		WorkspaceID:   "platform",
		Name:          "review",
		DisplayName:   "Review",
		Owner:         "Fusion",
		Filename:      "review.zip",
		ArchiveBase64: base64.StdEncoding.EncodeToString(testSkillZIP(t, "review")),
	}
	if _, err = service.UploadZIP(t.Context(), principal, request); err != nil {
		t.Fatal(err)
	}
	repository.conflictOnStore = true
	if _, err = service.UploadZIP(t.Context(), principal, request); !errors.Is(err, skillworkspace.ErrRevisionConflict) {
		t.Fatalf("refresh after concurrent change error = %v, want ErrRevisionConflict", err)
	}
}

type conflictingUploadRepository struct {
	*skillworkspacetest.MemoryRepository
	conflictOnStore bool
}

func (r *conflictingUploadRepository) Store(ctx context.Context, value skillworkspace.Draft, expected uint64) (skillworkspace.Draft, error) {
	if r.conflictOnStore && expected > 0 {
		r.conflictOnStore = false
		current, err := r.MemoryRepository.Load(ctx, value.ID)
		if err != nil {
			return skillworkspace.Draft{}, err
		}
		current.DisplayName = "Concurrent update"
		if _, err = r.MemoryRepository.Store(ctx, current, expected); err != nil {
			return skillworkspace.Draft{}, err
		}
	}
	return r.MemoryRepository.Store(ctx, value, expected)
}

func testSkillZIP(t *testing.T, name string) []byte {
	t.Helper()
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, err := writer.Create("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = entry.Write([]byte("---\nname: " + name + "\ndescription: Review changes\nversion: 1.0.0\n---\n\n# Review\n")); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

func TestPlatformDraftFileLifecycleAndCAS(t *testing.T) {
	service, _ := skillworkspace.New(skillworkspacetest.NewMemoryRepository())
	principal := identity.Principal{SubjectID: "admin", WorkspaceIDs: []string{"platform"}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	draft, err := service.Create(context.Background(), principal, skillworkspace.CreateRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "platform", Name: "review", DisplayName: "Review", Owner: "Platform"})
	if err != nil || draft.Revision != 1 || len(draft.Files) != 1 || draft.Files[0].Path != "SKILL.md" {
		t.Fatalf("Create() = %#v, %v", draft, err)
	}
	saved, err := service.SaveFile(context.Background(), principal, skillworkspace.SaveFileRequest{WorkspaceID: "platform", CapabilityID: draft.ID, Path: "scripts/check.sh", DataBase64: base64.StdEncoding.EncodeToString([]byte("#!/bin/sh\n")), ExpectedRevision: 1})
	if err != nil || saved.Revision != 2 || saved.Files[1].Mode != 0o755 {
		t.Fatalf("SaveFile() = %#v, %v", saved, err)
	}
	if _, err := service.SaveFile(context.Background(), principal, skillworkspace.SaveFileRequest{WorkspaceID: "platform", CapabilityID: draft.ID, Path: "references/a.md", DataBase64: base64.StdEncoding.EncodeToString([]byte("a")), ExpectedRevision: 1}); !errors.Is(err, skillworkspace.ErrRevisionConflict) {
		t.Fatalf("stale SaveFile error = %v", err)
	}
	deleted, err := service.DeleteFile(context.Background(), principal, skillworkspace.DeleteFileRequest{WorkspaceID: "platform", CapabilityID: draft.ID, Path: "scripts/check.sh", ExpectedRevision: 2})
	if err != nil || deleted.Revision != 3 || len(deleted.Files) != 1 {
		t.Fatalf("DeleteFile() = %#v, %v", deleted, err)
	}
	if _, err := service.DeleteFile(context.Background(), principal, skillworkspace.DeleteFileRequest{WorkspaceID: "platform", CapabilityID: draft.ID, Path: "SKILL.md", ExpectedRevision: 3}); !errors.Is(err, skillworkspace.ErrInvalid) {
		t.Fatalf("delete SKILL.md error = %v", err)
	}
}

func TestPlatformDraftScopeAuthorizationRequiresMembership(t *testing.T) {
	service, _ := skillworkspace.New(skillworkspacetest.NewMemoryRepository())
	member := identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"other"}}
	if _, err := service.Create(context.Background(), member, skillworkspace.CreateRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "platform", Name: "review", DisplayName: "Review", Owner: "Platform"}); !errors.Is(err, skillworkspace.ErrForbidden) {
		t.Fatalf("member Create error = %v", err)
	}
}

func TestSkillCreationAndRestoreRejectPersonalScope(t *testing.T) {
	service, _, _, author := savedSkillService(t)
	if _, err := service.Create(t.Context(), author, skillworkspace.CreateRequest{Scope: "self", WorkspaceID: "team", Name: "review", DisplayName: "Review", Owner: "Author"}); !errors.Is(err, skillworkspace.ErrForbidden) {
		t.Fatalf("create self: %v", err)
	}
	if _, err := service.UploadZIP(t.Context(), author, skillworkspace.UploadZIPRequest{Scope: "self", WorkspaceID: "team", Name: "review", DisplayName: "Review", Owner: "Author"}); !errors.Is(err, skillworkspace.ErrForbidden) {
		t.Fatalf("upload self: %v", err)
	}
	if _, err := service.Restore(t.Context(), author, skillworkspace.RestoreRequest{Scope: "self", WorkspaceID: "team", Name: "review"}); !errors.Is(err, skillworkspace.ErrForbidden) {
		t.Fatalf("restore self: %v", err)
	}
	if err := service.Unpublish(t.Context(), author, skillworkspace.UnpublishRequest{Scope: "self", WorkspaceID: "team", Name: "review"}); !errors.Is(err, skillworkspace.ErrForbidden) {
		t.Fatalf("unpublish self: %v", err)
	}
}

func TestListAndDeleteDraftsRespectScopeManagementAndCAS(t *testing.T) {
	service, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	publicAdmin := identity.Principal{SubjectID: "system-admin", Roles: []identity.Role{identity.RolePlatformAdmin}, WorkspaceIDs: []string{"platform"}}
	workspaceAdmin := identity.Principal{SubjectID: "workspace-admin", WorkspaceIDs: []string{"platform"}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	publicDraft, err := service.Create(t.Context(), publicAdmin, skillworkspace.CreateRequest{Scope: capabilityregistry.ScopePublic, WorkspaceID: "platform", Name: "public-review", DisplayName: "Public review", Owner: "Fusion"})
	if err != nil {
		t.Fatal(err)
	}
	privateDraft, err := service.Create(t.Context(), workspaceAdmin, skillworkspace.CreateRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "platform", Name: "private-review", DisplayName: "Private review", Owner: "Platform"})
	if err != nil {
		t.Fatal(err)
	}
	publicValues, err := service.List(t.Context(), publicAdmin, skillworkspace.ListRequest{WorkspaceID: "platform"})
	if err != nil || len(publicValues) != 2 {
		t.Fatalf("public List() = %#v, %v", publicValues, err)
	}
	if value, getErr := service.Get(t.Context(), publicAdmin, skillworkspace.GetRequest{WorkspaceID: "platform", CapabilityID: publicDraft.ID}); getErr != nil || value.ID != publicDraft.ID {
		t.Fatalf("public Get() = %#v, %v", value, getErr)
	}
	_ = privateDraft
	privateValues, err := service.List(t.Context(), workspaceAdmin, skillworkspace.ListRequest{WorkspaceID: "platform"})
	if err != nil || len(privateValues) != 2 {
		t.Fatalf("private List() = %#v, %v", privateValues, err)
	}
	member := identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"platform"}}
	_, err = service.Create(t.Context(), member, skillworkspace.CreateRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "platform", Name: "member-review", DisplayName: "Member review", Owner: "Member"})
	if err != nil {
		t.Fatal(err)
	}
	memberValues, err := service.List(t.Context(), member, skillworkspace.ListRequest{WorkspaceID: "platform"})
	if err != nil || len(memberValues) != 3 {
		t.Fatalf("member List() = %#v, %v", memberValues, err)
	}
	if err = service.Delete(t.Context(), member, skillworkspace.DeleteRequest{WorkspaceID: "platform", CapabilityID: publicDraft.ID, ExpectedRevision: publicDraft.Revision}); !errors.Is(err, skillworkspace.ErrForbidden) {
		t.Fatalf("member delete other draft = %v, want forbidden", err)
	}
	if err = service.Delete(t.Context(), publicAdmin, skillworkspace.DeleteRequest{WorkspaceID: "platform", CapabilityID: publicDraft.ID, ExpectedRevision: publicDraft.Revision + 1}); !errors.Is(err, skillworkspace.ErrRevisionConflict) {
		t.Fatalf("stale Delete() error = %v", err)
	}
	if err = service.Delete(t.Context(), publicAdmin, skillworkspace.DeleteRequest{WorkspaceID: "platform", CapabilityID: publicDraft.ID, ExpectedRevision: publicDraft.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Get(t.Context(), publicAdmin, skillworkspace.GetRequest{WorkspaceID: "platform", CapabilityID: publicDraft.ID}); !errors.Is(err, skillworkspace.ErrNotFound) {
		t.Fatalf("Get() after Delete error = %v", err)
	}
}

func TestValidateAndPublishUseTheSameBundleCompiler(t *testing.T) {
	blobs, err := capabilityregistry.NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	service, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository(), registry)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "admin", WorkspaceIDs: []string{"platform"}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	draft, err := service.Create(context.Background(), principal, skillworkspace.CreateRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "platform", Name: "review", DisplayName: "Review", Owner: "Platform"})
	if err != nil {
		t.Fatal(err)
	}
	validated, err := service.Validate(context.Background(), principal, skillworkspace.ValidateRequest{WorkspaceID: "platform", CapabilityID: draft.ID, ExpectedRevision: draft.Revision})
	if err != nil || validated.Validation == nil || !validated.Validation.Valid || validated.Revision != draft.Revision {
		t.Fatalf("Validate() = %#v, %v", validated, err)
	}
	published, err := service.Publish(context.Background(), principal, skillworkspace.PublishRequest{WorkspaceID: "platform", CapabilityID: draft.ID, ExpectedRevision: draft.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if got := published.Capability.Tags["latest"]; got != "1.0.0" {
		t.Fatalf("latest = %q", got)
	}
	if len(published.Capability.Releases) < 1 || published.Capability.Releases[0].SHA256 != validated.Validation.SHA256 {
		t.Fatalf("release = %#v validation = %#v", published.Capability.Releases, validated.Validation)
	}
}

func TestDeleteSavedSkillStopsRegistryResolution(t *testing.T) {
	blobs, err := capabilityregistry.NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	service, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository(), registry)
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", WorkspaceIDs: []string{"platform"}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	draft, err := service.Create(t.Context(), admin, skillworkspace.CreateRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "platform", Name: "review", DisplayName: "Review", Owner: "Platform"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Publish(t.Context(), admin, skillworkspace.PublishRequest{WorkspaceID: "platform", CapabilityID: draft.ID, ExpectedRevision: draft.Revision, Version: "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	changed, err := service.SaveFile(t.Context(), admin, skillworkspace.SaveFileRequest{WorkspaceID: "platform", CapabilityID: draft.ID, Path: "SKILL.md", DataBase64: base64.StdEncoding.EncodeToString([]byte("---\nname: review\ndescription: Changed draft\nversion: 1.1.0\n---\n\n# Review\n")), ExpectedRevision: draft.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Delete(t.Context(), admin, skillworkspace.DeleteRequest{WorkspaceID: "platform", CapabilityID: draft.ID, ExpectedRevision: changed.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Get(t.Context(), admin, skillworkspace.GetRequest{WorkspaceID: "platform", CapabilityID: draft.ID}); !errors.Is(err, skillworkspace.ErrNotFound) {
		t.Fatalf("Get() after discard = %v, want not found", err)
	}
	resolved, err := registry.Resolve(t.Context(), identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"platform"}}, capabilityregistry.ResolveRequest{WorkspaceID: "platform", References: []capabilityregistry.CapabilityReference{{Kind: capabilityregistry.KindSkill, Name: "review", Version: "latest"}}})
	if !errors.Is(err, capabilityregistry.ErrNotFound) {
		t.Fatalf("Resolve() after delete = %#v, %v", resolved, err)
	}
}

func TestUnpublishKeepsWorkspaceDraftButHidesFutureResolution(t *testing.T) {
	blobs, err := capabilityregistry.NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	service, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository(), registry)
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", WorkspaceIDs: []string{"platform"}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	draft, err := service.Create(t.Context(), admin, skillworkspace.CreateRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "platform", Name: "review", DisplayName: "Review", Owner: "Platform"})
	if err != nil {
		t.Fatal(err)
	}
	published, err := service.Publish(t.Context(), admin, skillworkspace.PublishRequest{WorkspaceID: "platform", CapabilityID: draft.ID, ExpectedRevision: draft.Revision, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := service.SaveFile(t.Context(), admin, skillworkspace.SaveFileRequest{WorkspaceID: "platform", CapabilityID: draft.ID, Path: "SKILL.md", DataBase64: base64.StdEncoding.EncodeToString([]byte("---\nname: review\ndescription: retained draft\nversion: 1.1.0\n---\n\n# Review\n")), ExpectedRevision: draft.Revision})
	if err != nil {
		t.Fatal(err)
	}
	current, err := registry.GetManaged(t.Context(), admin, capabilityregistry.ScopeWorkspace, "platform", capabilityregistry.KindSkill, "review")
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Unpublish(t.Context(), admin, skillworkspace.UnpublishRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "platform", Name: "review", ExpectedTagRevision: current.TagRevision}); err != nil {
		t.Fatal(err)
	}
	retained, err := service.Get(t.Context(), admin, skillworkspace.GetRequest{WorkspaceID: "platform", CapabilityID: draft.ID})
	if err != nil || retained.Revision != changed.Revision {
		t.Fatalf("Get() after Unpublish = %#v, %v", retained, err)
	}
	if _, err = registry.Resolve(t.Context(), identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"platform"}}, capabilityregistry.ResolveRequest{WorkspaceID: "platform", References: []capabilityregistry.CapabilityReference{{Kind: capabilityregistry.KindSkill, Name: "review", Version: "latest"}}}); !errors.Is(err, capabilityregistry.ErrNotFound) {
		t.Fatalf("Resolve() after Unpublish error = %v, want not found", err)
	}
	listed, err := service.List(t.Context(), admin, skillworkspace.ListRequest{WorkspaceID: "platform"})
	if err != nil || len(listed) != 1 || !listed[0].Unpublished {
		t.Fatalf("List() after Unpublish = %#v, %v", listed, err)
	}
	if err = service.Unpublish(t.Context(), admin, skillworkspace.UnpublishRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "platform", Name: "review", ExpectedTagRevision: published.Capability.TagRevision}); !errors.Is(err, skillworkspace.ErrRevisionConflict) {
		t.Fatalf("second Unpublish error = %v, want revision conflict", err)
	}
}

func TestRestoreBuildsEditableDraftFromLatestReleaseWithExecutableFiles(t *testing.T) {
	blobs, err := capabilityregistry.NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	service, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository(), registry)
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", WorkspaceIDs: []string{"platform"}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	draft, err := service.Create(t.Context(), admin, skillworkspace.CreateRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "platform", Name: "restore-review", DisplayName: "Restore review", Owner: "Platform"})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := service.SaveFile(t.Context(), admin, skillworkspace.SaveFileRequest{WorkspaceID: "platform", CapabilityID: draft.ID, Path: "scripts/check.sh", DataBase64: base64.StdEncoding.EncodeToString([]byte("#!/bin/sh\nprintf ok\n")), MediaType: "text/x-shellscript", ExpectedRevision: draft.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Publish(t.Context(), admin, skillworkspace.PublishRequest{WorkspaceID: "platform", CapabilityID: draft.ID, ExpectedRevision: changed.Revision, Version: "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	if err = skillworkspace.ServiceRepository(service).Delete(t.Context(), draft.ID, changed.Revision); err != nil {
		t.Fatal(err)
	}
	restored, err := service.Restore(t.Context(), admin, skillworkspace.RestoreRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "platform", Name: "restore-review"})
	if err != nil {
		t.Fatal(err)
	}
	if restored.Owner != "Platform" || restored.Revision != 1 {
		t.Fatalf("Restore() metadata = %#v", restored)
	}
	files := map[string]skillworkspace.File{}
	for _, file := range restored.Files {
		files[file.Path] = file
	}
	if script, ok := files["scripts/check.sh"]; !ok || script.Mode != 0o755 || string(script.Data) != "#!/bin/sh\nprintf ok\n" {
		t.Fatalf("Restore() script = %#v", script)
	}
}

func TestUploadZIPExcludesDirectoryEntriesFromDraftFiles(t *testing.T) {
	service, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, dir := range []string{"references/", "empty/"} {
		header := &zip.FileHeader{Name: dir, Method: zip.Store}
		header.SetMode(os.ModeDir | 0o755)
		if _, err = writer.CreateHeader(header); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range []struct {
		path    string
		content string
	}{
		{"SKILL.md", "---\nname: review\ndescription: Review changes\nversion: 1.0.0\n---\n\n# Review\n"},
		{"references/guide.md", "# Guide\n"},
		{"scripts/check.sh", "#!/bin/sh\nexit 0\n"},
	} {
		f, createErr := writer.Create(entry.path)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, createErr = f.Write([]byte(entry.content)); createErr != nil {
			t.Fatal(createErr)
		}
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}

	principal := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RolePlatformAdmin}, WorkspaceIDs: []string{"platform"}}
	draft, err := service.UploadZIP(t.Context(), principal, skillworkspace.UploadZIPRequest{
		Scope:         capabilityregistry.ScopeWorkspace,
		WorkspaceID:   "platform",
		Name:          "review",
		DisplayName:   "Review",
		Owner:         "Platform",
		Filename:      "review.zip",
		ArchiveBase64: base64.StdEncoding.EncodeToString(archive.Bytes()),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(draft.Files) != 3 {
		t.Fatalf("UploadZIP() files = %#v, want 3 regular files without directory entries", draft.Files)
	}
	for _, file := range draft.Files {
		if strings.HasSuffix(file.Path, "/") || os.FileMode(file.Mode).IsDir() {
			t.Fatalf("UploadZIP() retained directory entry %#v", file)
		}
	}
}

func TestDeleteFileSupportsDirectoryPathsAndRejectsInvalidDirectories(t *testing.T) {
	repository := skillworkspacetest.NewMemoryRepository()
	service, err := skillworkspace.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "admin", WorkspaceIDs: []string{"platform"}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	seed := skillworkspace.Draft{
		ID:          "workspace_private:platform:skill:security-best-practices",
		Scope:       capabilityregistry.ScopeWorkspace,
		WorkspaceID: "platform",
		OwnerUserID: principal.SubjectID,
		Name:        "security-best-practices",
		DisplayName: "Security Best Practices",
		Owner:       "Platform",
		SourceKind:  skillworkspace.SourceZIP,
		Files: []skillworkspace.File{
			{Path: "SKILL.md", Data: []byte("---\nname: security-best-practices\ndescription: Security\n---\n\n# Security\n"), Mode: 0o644},
			{Path: "references/", Mode: uint32(os.ModeDir | 0o755)},
			{Path: "references/guide.md", Data: []byte("# Guide\n"), Mode: 0o644},
			{Path: "references-2/keep.md", Data: []byte("# Keep\n"), Mode: 0o644},
		},
	}
	stored, err := repository.Store(t.Context(), seed, 0)
	if err != nil {
		t.Fatal(err)
	}

	deleted, err := service.DeleteFile(t.Context(), principal, skillworkspace.DeleteFileRequest{
		WorkspaceID:      "platform",
		CapabilityID:     stored.ID,
		Path:             "references/",
		ExpectedRevision: stored.Revision,
	})
	if err != nil || deleted.Revision != 2 || len(deleted.Files) != 2 {
		t.Fatalf("DeleteFile(references/) = %#v, %v", deleted, err)
	}
	if deleted.Files[0].Path != "SKILL.md" || deleted.Files[1].Path != "references-2/keep.md" {
		t.Fatalf("DeleteFile(references/) remaining files = %#v", deleted.Files)
	}
	if _, err := service.DeleteFile(t.Context(), principal, skillworkspace.DeleteFileRequest{
		WorkspaceID:      "platform",
		CapabilityID:     stored.ID,
		Path:             "references/",
		ExpectedRevision: deleted.Revision,
	}); !errors.Is(err, skillworkspace.ErrNotFound) {
		t.Fatalf("repeat DeleteFile(references/) error = %v, want ErrNotFound", err)
	}

	for _, invalid := range []string{"/", "/references/", "./", "../", "references//", ".git/", "SKILL.md", "SKILL.md/"} {
		if _, err := service.DeleteFile(t.Context(), principal, skillworkspace.DeleteFileRequest{
			WorkspaceID:      "platform",
			CapabilityID:     stored.ID,
			Path:             invalid,
			ExpectedRevision: deleted.Revision,
		}); !errors.Is(err, skillworkspace.ErrInvalid) {
			t.Fatalf("DeleteFile(%q) error = %v, want ErrInvalid", invalid, err)
		}
	}
}

func TestUploadZIPUsesSkillMarkdownNameIgnoresMacMetadataAndReturnsDetailedIssues(t *testing.T) {
	service, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RolePlatformAdmin}, WorkspaceIDs: []string{"team"}}

	// 1. ZIP 文件名推导的 name 与 SKILL.md 内 name 不一致，且含外层目录与 __MACOSX 元数据。
	codexArchive := testZIPWithEntries(t, []struct {
		path string
		body []byte
	}{
		{path: "grafana-readonly/SKILL.md", body: []byte("---\nname: grafana-readonly\ndescription: Read Grafana\n---\n\n# Grafana\n")},
		{path: "grafana-readonly/scripts/query.sh", body: []byte("#!/bin/sh\necho ok\n")},
		{path: "grafana-readonly/requirements.txt", body: []byte("requests==2.32.0\n")},
		{path: "__MACOSX/._SKILL.md", body: []byte("mac-resource")},
		{path: "grafana-readonly/.DS_Store", body: []byte("ds-store")},
	})
	draft, err := service.UploadZIP(t.Context(), principal, skillworkspace.UploadZIPRequest{
		Scope:         capabilityregistry.ScopeWorkspace,
		WorkspaceID:   "team",
		Name:          "grafana-v2-archive",
		DisplayName:   "grafana-v2-archive",
		Owner:         "Platform",
		Filename:      "Grafana v2 (Archive).zip",
		ArchiveBase64: base64.StdEncoding.EncodeToString(codexArchive),
	})
	if err != nil {
		t.Fatalf("UploadZIP() codex wrapped archive error = %v", err)
	}
	if draft.Name != "grafana-readonly" || draft.DisplayName != "grafana-readonly" {
		t.Fatalf("UploadZIP() name/displayName = (%q, %q), want grafana-readonly", draft.Name, draft.DisplayName)
	}
	if draft.Validation == nil || !draft.Validation.Valid {
		t.Fatalf("UploadZIP() validation = %#v, want valid", draft.Validation)
	}

	// 2. 缺少 SKILL.md 且文件名非合法标识时返回具体 BundleValidationError，而不是 ErrForbidden。
	missingSkillArchive := testZIPWithEntries(t, []struct {
		path string
		body []byte
	}{
		{path: "README.md", body: []byte("# Not a skill\n")},
	})
	_, err = service.UploadZIP(t.Context(), principal, skillworkspace.UploadZIPRequest{
		Scope:         capabilityregistry.ScopeWorkspace,
		WorkspaceID:   "team",
		Name:          "-",
		DisplayName:   "-",
		Owner:         "Platform",
		Filename:      "中文包.zip",
		ArchiveBase64: base64.StdEncoding.EncodeToString(missingSkillArchive),
	})
	if !errors.Is(err, skillworkspace.ErrInvalid) {
		t.Fatalf("UploadZIP() missing skill err = %v, want ErrInvalid", err)
	}
	var bundleErr *skillworkspace.BundleValidationError
	if !errors.As(err, &bundleErr) || len(bundleErr.Issues) == 0 {
		t.Fatalf("UploadZIP() err = %T (%v), want *BundleValidationError with issues", err, err)
	}
}

func TestUploadZIPRejectsInvalidSkillBundleWithoutLeavingOrphanDraft(t *testing.T) {
	service, _, _, author := savedSkillService(t)

	cases := []struct {
		name    string
		entries []struct {
			path string
			body []byte
		}
	}{
		{
			name: "missing-skill-md-with-valid-name",
			entries: []struct {
				path string
				body []byte
			}{{path: "README.md", body: []byte("# Not a skill\n")}},
		},
		{
			name: "invalid-frontmatter-missing-description",
			entries: []struct {
				path string
				body []byte
			}{{path: "SKILL.md", body: []byte("---\nname: broken-skill\n---\n\n# Broken\n")}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			archive := testZIPWithEntries(t, tc.entries)
			_, uploadErr := service.UploadZIP(t.Context(), author, skillworkspace.UploadZIPRequest{
				Scope:         capabilityregistry.ScopeWorkspace,
				WorkspaceID:   "team",
				Name:          "broken-skill",
				DisplayName:   "Broken Skill",
				Owner:         "Author",
				Filename:      "broken-skill.zip",
				ArchiveBase64: base64.StdEncoding.EncodeToString(archive),
			})
			if !errors.Is(uploadErr, skillworkspace.ErrInvalid) {
				t.Fatalf("UploadZIP(%s) err = %v, want ErrInvalid", tc.name, uploadErr)
			}
			var bundleErr *skillworkspace.BundleValidationError
			if !errors.As(uploadErr, &bundleErr) || len(bundleErr.Issues) == 0 {
				t.Fatalf("UploadZIP(%s) err = %T (%v), want *BundleValidationError", tc.name, uploadErr, uploadErr)
			}
		})
	}

	remaining, err := service.List(t.Context(), author, skillworkspace.ListRequest{WorkspaceID: "team"})
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 0 {
		t.Fatalf("List() = %#v, want no orphan draft persisted after failed ZIP uploads", remaining)
	}
}

func testZIPWithEntries(t *testing.T, entries []struct {
	path string
	body []byte
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for _, entry := range entries {
		w, err := writer.Create(entry.path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(entry.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
