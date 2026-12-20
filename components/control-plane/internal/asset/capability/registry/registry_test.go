package capabilityregistry

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

var _ MetadataRepository = (*Memory)(nil)
var _ MetadataRepository = (*PostgresRepository)(nil)
var _ Service = (*Registry)(nil)

func TestPublicAndWorkspacePrivatePermissions(t *testing.T) {
	t.Parallel()
	registry := newTestRegistry(t)
	admin := identity.Principal{SubjectID: "system", Roles: []identity.Role{identity.RolePlatformAdmin}}
	member := identity.Principal{SubjectID: "member", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"engineering"}}
	workspaceAdmin := identity.Principal{SubjectID: "workspace-admin", Roles: []identity.Role{identity.RoleWorkspaceMember, identity.RoleWorkspaceAdmin}, WorkspaceIDs: []string{"engineering"}}

	if _, err := registry.SaveDraft(context.Background(), member, newSkillDraft(ScopePublic, "", "public-skill", "1.0.0", 0)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member public SaveDraft error = %v, want forbidden", err)
	}
	if _, err := registry.SaveDraft(context.Background(), workspaceAdmin, newSkillDraft(ScopeWorkspace, "engineering", "private-skill", "1.0.0", 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SaveDraft(context.Background(), admin, newSkillDraft(ScopePublic, "", "public-skill", "1.0.0", 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SaveDraft(context.Background(), admin, newSkillDraft(ScopeWorkspace, "engineering", "admin-private-skill", "1.0.0", 0)); err != nil {
		t.Fatalf("platform admin private SaveDraft error = %v", err)
	}
	visible, err := registry.List(context.Background(), member, ListRequest{WorkspaceID: "engineering"})
	if err != nil || len(visible) != 3 {
		t.Fatalf("List() = %#v, %v, want public and private capabilities", visible, err)
	}
	if _, err := registry.List(context.Background(), member, ListRequest{WorkspaceID: "other"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-workspace List error = %v, want forbidden", err)
	}
}

func TestCapabilityNameIsUniqueWithinKindAcrossScopes(t *testing.T) {
	t.Parallel()
	registry := newTestRegistry(t)
	platformAdmin := platformAdmin()
	workspaceAdmin := identity.Principal{SubjectID: "workspace-admin", Roles: []identity.Role{identity.RoleWorkspaceAdmin}, WorkspaceIDs: []string{"engineering"}}

	if _, err := registry.SaveDraft(context.Background(), platformAdmin, newSkillDraft(ScopePublic, "", "code-review", "1.0.0", 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SaveDraft(context.Background(), workspaceAdmin, newSkillDraft(ScopeWorkspace, "engineering", "code-review", "1.0.0", 0)); !errors.Is(err, ErrNameExists) {
		t.Fatalf("workspace Skill duplicate error = %v, want ErrNameExists", err)
	}

	if _, err := registry.SaveDraft(context.Background(), workspaceAdmin, newMCPDraft(ScopeWorkspace, "engineering", "code-review", "1.0.0", 0)); err != nil {
		t.Fatalf("workspace MCP with the same Skill name = %v, want allowed", err)
	}
	if _, err := registry.SaveDraft(context.Background(), platformAdmin, newMCPDraft(ScopePublic, "", "code-review", "1.0.0", 0)); !errors.Is(err, ErrNameExists) {
		t.Fatalf("public MCP duplicate error = %v, want ErrNameExists", err)
	}
}

func TestPublishedReleaseIsImmutableAndYankMovesLatest(t *testing.T) {
	t.Parallel()
	registry := newTestRegistry(t)
	admin := platformAdmin()
	first, err := registry.SaveDraft(context.Background(), admin, newSkillDraft(ScopePublic, "", "review-skill", "1.0.0", 0))
	if err != nil {
		t.Fatal(err)
	}
	published, err := registry.Publish(context.Background(), admin, PublishRequest{Scope: ScopePublic, Kind: KindSkill, Name: "review-skill", Version: "1.0.0", ExpectedRevision: first.Draft.Revision, ExpectedTagRevision: 0, UpdateLatest: true})
	if err != nil || published.Tags["latest"] != "1.0.0" {
		t.Fatalf("Publish() = %#v, %v", published, err)
	}
	second, err := registry.SaveDraft(context.Background(), admin, newSkillDraft(ScopePublic, "", "review-skill", "1.1.0", 0))
	if err != nil {
		t.Fatal(err)
	}
	published, err = registry.Publish(context.Background(), admin, PublishRequest{Scope: ScopePublic, Kind: KindSkill, Name: "review-skill", Version: "1.1.0", ExpectedRevision: second.Draft.Revision, ExpectedTagRevision: published.TagRevision, UpdateLatest: true})
	if err != nil || published.Tags["latest"] != "1.1.0" {
		t.Fatalf("second Publish() = %#v, %v", published, err)
	}
	if _, err := registry.SaveDraft(context.Background(), admin, newSkillDraft(ScopePublic, "", "review-skill", "1.0.0", 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Publish(context.Background(), admin, PublishRequest{Scope: ScopePublic, Kind: KindSkill, Name: "review-skill", Version: "1.0.0", ExpectedRevision: 1, ExpectedTagRevision: published.TagRevision, UpdateLatest: false}); !errors.Is(err, ErrVersionExists) {
		t.Fatalf("re-publish error = %v, want ErrVersionExists", err)
	}
	yanked, err := registry.Yank(context.Background(), admin, MutationRequest{Scope: ScopePublic, Kind: KindSkill, Name: "review-skill", Version: "1.1.0", ExpectedTagRevision: published.TagRevision})
	if err != nil || yanked.Tags["latest"] != "1.0.0" || yanked.Releases[0].YankedAt == nil {
		t.Fatalf("Yank() = %#v, %v", yanked, err)
	}
}

func TestDeleteRemovesCapabilityFromDiscoveryButPreservesExactReleaseEvidence(t *testing.T) {
	t.Parallel()
	registry := newTestRegistry(t)
	admin := platformAdmin()
	drafted, err := registry.SaveDraft(context.Background(), admin, newSkillDraft(ScopePublic, "", "delete-skill", "1.0.0", 0))
	if err != nil {
		t.Fatal(err)
	}
	published, err := registry.Publish(context.Background(), admin, PublishRequest{Scope: ScopePublic, Kind: KindSkill, Name: "delete-skill", Version: "1.0.0", ExpectedRevision: drafted.Draft.Revision, ExpectedTagRevision: 0, UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	member := identity.Principal{SubjectID: "member", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"engineering"}}
	request := DeleteRequest{Scope: ScopePublic, Kind: KindSkill, Name: "delete-skill", ExpectedTagRevision: published.TagRevision}
	if err := registry.Delete(context.Background(), member, request); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member Delete error = %v, want forbidden", err)
	}
	stale := request
	stale.ExpectedTagRevision++
	if err := registry.Delete(context.Background(), admin, stale); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale Delete error = %v, want revision conflict", err)
	}
	if err := registry.Delete(context.Background(), admin, request); err != nil {
		t.Fatal(err)
	}
	visible, err := registry.List(context.Background(), member, ListRequest{WorkspaceID: "engineering", Kind: KindSkill})
	if err != nil || len(visible) != 0 {
		t.Fatalf("visible after Delete = %#v, %v", visible, err)
	}
	archived, err := registry.List(context.Background(), member, ListRequest{WorkspaceID: "engineering", Kind: KindSkill, IncludeDeprecated: true})
	if err != nil || len(archived) != 1 || archived[0].Draft != nil || len(archived[0].Tags) != 0 || archived[0].Releases[0].YankedAt == nil {
		t.Fatalf("archived after Delete = %#v, %v", archived, err)
	}
	if _, err := registry.Resolve(context.Background(), member, ResolveRequest{WorkspaceID: "engineering", References: []CapabilityReference{{Kind: KindSkill, Name: "delete-skill", Version: "latest"}}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Resolve latest after Delete error = %v, want not found", err)
	}
	bundle, err := registry.GetReleaseBundle(context.Background(), member, ReleaseBundleRequest{WorkspaceID: "engineering", CapabilityID: published.ID, Version: "1.0.0"})
	if err != nil || bundle.Release.Version != "1.0.0" {
		t.Fatalf("exact release evidence after Delete = %#v, %v", bundle, err)
	}
}

func TestDeletePhysicallyRemovesUnpublishedDraft(t *testing.T) {
	t.Parallel()
	registry := newTestRegistry(t)
	admin := platformAdmin()
	drafted, err := registry.SaveDraft(context.Background(), admin, newSkillDraft(ScopePublic, "", "draft-only-skill", "1.0.0", 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Delete(context.Background(), admin, DeleteRequest{Scope: ScopePublic, Kind: KindSkill, Name: "draft-only-skill", ExpectedDraftRevision: drafted.Draft.Revision, ExpectedTagRevision: drafted.TagRevision}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.metadata.Load(context.Background(), drafted.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Load after deleting unpublished Draft error = %v, want not found", err)
	}
}

func TestGetReleaseBundleReadsExactVisibleImmutableSkillTree(t *testing.T) {
	t.Parallel()
	registry := newTestRegistry(t)
	admin := platformAdmin()
	request := newSkillDraft(ScopePublic, "", "bundle-view", "1.0.0", 0)
	request.BlobBase64 = base64.StdEncoding.EncodeToString(makeZip(t, map[string]zipEntry{
		"manifest.yaml":               {body: skillManifest("bundle-view", "1.0.0")},
		"SKILL.md":                    {body: "---\nname: bundle-view\ndescription: Bundle read test\nversion: 1.0.0\n---\n\n# Bundle View\n"},
		"references/checklist.md":     {body: "# Checklist\n"},
		"references/empty/":           {mode: os.ModeDir},
		"scripts/verify.sh":           {body: "#!/bin/sh\necho verified\n"},
		"assets/logo.bin":             {body: string([]byte{0x00, 0xff, 0x01})},
		"references/nested/guide.txt": {body: "guide"},
	}))
	drafted, err := registry.SaveDraft(context.Background(), admin, request)
	if err != nil {
		t.Fatal(err)
	}
	published, err := registry.Publish(context.Background(), admin, PublishRequest{Scope: ScopePublic, Kind: KindSkill, Name: "bundle-view", Version: "1.0.0", ExpectedRevision: drafted.Draft.Revision, ExpectedTagRevision: 0, UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	member := identity.Principal{SubjectID: "member", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"engineering"}}
	bundle, err := registry.GetReleaseBundle(context.Background(), member, ReleaseBundleRequest{WorkspaceID: "engineering", CapabilityID: published.ID, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Release != published.Releases[0] || bundle.Summary.SHA256 != published.Releases[0].SHA256 || bundle.Summary.Metadata.Name != "bundle-view" || len(bundle.Files) != 7 {
		t.Fatalf("GetReleaseBundle() = %#v", bundle)
	}
	files := map[string]ReleaseBundleFile{}
	for _, file := range bundle.Files {
		files[file.Path] = file
	}
	if file := files["SKILL.md"]; file.Kind != "file" || !file.Text || !strings.Contains(file.Content, "# Bundle View") || file.Size == 0 || file.Mode != 0o644 {
		t.Fatalf("SKILL.md = %#v", file)
	}
	if file := files["scripts/verify.sh"]; !file.Text || file.Mode != 0o755 || !strings.Contains(file.Content, "verified") {
		t.Fatalf("script = %#v", file)
	}
	if file := files["assets/logo.bin"]; file.Text || file.Content != "" || file.Size != 3 {
		t.Fatalf("binary file = %#v", file)
	}
	if file := files["references/empty/"]; file.Kind != "directory" || file.Text || file.Size != 0 || file.Mode != 0o755 || file.Content != "" {
		t.Fatalf("directory = %#v", file)
	}
	if _, err := registry.GetReleaseBundle(context.Background(), member, ReleaseBundleRequest{WorkspaceID: "engineering", CapabilityID: published.ID, Version: "1.1.0"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing exact release error = %v, want not found", err)
	}
	other := identity.Principal{SubjectID: "other", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"other"}}
	if _, err := registry.GetReleaseBundle(context.Background(), other, ReleaseBundleRequest{WorkspaceID: "engineering", CapabilityID: published.ID, Version: "1.0.0"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-workspace read error = %v, want forbidden", err)
	}
}

func TestGetInstallableSkillBundlePreservesExecutableAndBinarySource(t *testing.T) {
	t.Parallel()
	registry := newTestRegistry(t)
	admin := platformAdmin()
	request := newSkillDraft(ScopePublic, "", "installable-source", "1.0.0", 0)
	request.BlobBase64 = base64.StdEncoding.EncodeToString(makeZip(t, map[string]zipEntry{
		"manifest.yaml":   {body: skillManifest("installable-source", "1.0.0")},
		"SKILL.md":        {body: "---\nname: installable-source\ndescription: Installable source\nversion: 1.0.0\n---\n\n# Source\n"},
		"scripts/run.sh":  {body: "#!/bin/sh\nprintf source\n"},
		"assets/logo.bin": {body: string([]byte{0x00, 0xff, 0x01})},
	}))
	drafted, err := registry.SaveDraft(context.Background(), admin, request)
	if err != nil {
		t.Fatal(err)
	}
	published, err := registry.Publish(context.Background(), admin, PublishRequest{Scope: ScopePublic, Kind: KindSkill, Name: "installable-source", Version: "1.0.0", ExpectedRevision: drafted.Draft.Revision, ExpectedTagRevision: drafted.TagRevision, UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	member := identity.Principal{SubjectID: "member", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"engineering"}}
	bundle, err := registry.GetInstallableSkillBundle(context.Background(), member, ReleaseBundleRequest{WorkspaceID: "engineering", CapabilityID: published.ID, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Name != "installable-source" || bundle.SHA256 != published.Releases[0].SHA256 {
		t.Fatalf("bundle identity = %q@%q, want %q@%q", bundle.Name, bundle.SHA256, "installable-source", published.Releases[0].SHA256)
	}
	files := map[string]skillbundle.File{}
	for _, file := range bundle.Files {
		files[file.Path] = file
	}
	if file := files["SKILL.md"]; string(file.Content) == "" || !file.Mode.IsRegular() {
		t.Fatalf("SKILL.md = %#v", file)
	}
	if file := files["scripts/run.sh"]; file.Mode.Perm() != 0o755 || string(file.Content) != "#!/bin/sh\nprintf source\n" {
		t.Fatalf("script = %#v", file)
	}
	if file := files["assets/logo.bin"]; !bytes.Equal(file.Content, []byte{0x00, 0xff, 0x01}) || file.Mode.Perm() != 0o644 {
		t.Fatalf("binary = %#v", file)
	}
	if _, err := registry.Yank(context.Background(), admin, MutationRequest{Scope: ScopePublic, Kind: KindSkill, Name: "installable-source", Version: "1.0.0", ExpectedTagRevision: published.TagRevision}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.GetInstallableSkillBundle(context.Background(), member, ReleaseBundleRequest{WorkspaceID: "engineering", CapabilityID: published.ID, Version: "1.0.0"}); !errors.Is(err, ErrYanked) {
		t.Fatalf("yanked bundle error = %v, want ErrYanked", err)
	}
}

func TestGetReleaseBundleReadsLegacyNonCanonicalArchive(t *testing.T) {
	t.Parallel()
	registry := newTestRegistry(t)
	manifestRaw := skillManifest("legacy-bundle", "1.0.0")
	archive, err := builtinSkillBundle(manifestRaw, "legacy-bundle", "Keep the original release bytes auditable.")
	if err != nil {
		t.Fatal(err)
	}
	blob, err := registry.blobs.Put(context.Background(), bytes.NewReader(archive), MaxBundleBytes)
	if err != nil {
		t.Fatal(err)
	}
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	files, err := compiler.FilesFromZIP(archive)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := compiler.Compile(files)
	if err != nil {
		t.Fatal(err)
	}
	if canonical.SHA256 == blob.SHA256 {
		t.Fatal("legacy fixture must differ from the current canonical archive")
	}
	capability := Capability{
		ID:          capabilityKey(ScopePublic, "", KindSkill, "legacy-bundle"),
		Scope:       ScopePublic,
		Kind:        KindSkill,
		Name:        "legacy-bundle",
		DisplayName: "Legacy Bundle",
		Owner:       "Platform Engineering",
		Releases: []Release{{
			Version: "1.0.0",
			SHA256:  blob.SHA256,
			Size:    blob.Size,
			Manifest: Manifest{
				APIVersion: "fusion.io/v1alpha1",
				Kind:       KindSkill,
				Name:       "legacy-bundle",
				Owner:      "Platform Engineering",
				Version:    "1.0.0",
				Raw:        manifestRaw,
			},
			PublishedAt: time.Date(2026, time.August, 11, 0, 0, 0, 0, time.UTC),
		}},
		Tags:        map[string]string{"latest": "1.0.0"},
		TagRevision: 1,
	}
	if err := registry.metadata.Store(context.Background(), capability, ExpectedRevisions{}); err != nil {
		t.Fatal(err)
	}
	member := identity.Principal{SubjectID: "member", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"engineering"}}
	bundle, err := registry.GetReleaseBundle(context.Background(), member, ReleaseBundleRequest{WorkspaceID: "engineering", CapabilityID: capability.ID, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Summary.SHA256 != blob.SHA256 {
		t.Fatalf("summary SHA = %q, want original release SHA %q", bundle.Summary.SHA256, blob.SHA256)
	}
	if len(bundle.Files) != 2 || bundle.Files[0].Path != "SKILL.md" || !strings.Contains(bundle.Files[0].Content, "# legacy-bundle") {
		t.Fatalf("legacy files = %#v", bundle.Files)
	}
}

func builtinSkillBundle(manifest, name, guidance string) ([]byte, error) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, file := range []struct{ name, content string }{
		{"manifest.yaml", manifest},
		{"SKILL.md", "---\nname: " + name + "\ndescription: Fusion built-in " + name + " execution guidance\n---\n\n# " + name + "\n\n" + guidance + "\n"},
	} {
		entry, err := writer.Create(file.name)
		if err != nil {
			_ = writer.Close()
			return nil, err
		}
		if _, err := entry.Write([]byte(file.content)); err != nil {
			_ = writer.Close()
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func TestResolveLocksExactVersionAndRejectsConflicts(t *testing.T) {
	t.Parallel()
	registry := newTestRegistry(t)
	admin := platformAdmin()
	publishTestSkill(t, registry, admin, "code-review", "1.0.0")
	publishTestSkill(t, registry, admin, "code-review", "1.2.0")
	member := identity.Principal{SubjectID: "member", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"engineering"}}
	resolved, err := registry.Resolve(context.Background(), member, ResolveRequest{WorkspaceID: "engineering", References: []CapabilityReference{{Kind: KindSkill, Name: "code-review", Version: "^1.0.0", Required: true, RefreshSkillOnRework: true}}})
	if err != nil || len(resolved.Locks) != 1 || resolved.Locks[0].Version != "1.2.0" || resolved.Locks[0].SHA256 == "" || !resolved.Locks[0].RefreshSkillOnRework {
		t.Fatalf("Resolve() = %#v, %v", resolved, err)
	}
	_, err = registry.Resolve(context.Background(), member, ResolveRequest{WorkspaceID: "engineering", References: []CapabilityReference{{Kind: KindSkill, Name: "code-review", Version: "1.0.0"}, {Kind: KindSkill, Name: "code-review", Version: "latest"}}})
	if !errors.Is(err, ErrResolution) {
		t.Fatalf("conflicting Resolve error = %v, want ErrResolution", err)
	}
	published := capability(t, registry, admin, "code-review")
	_, err = registry.Deprecate(context.Background(), admin, MutationRequest{Scope: ScopePublic, Kind: KindSkill, Name: "code-review", Version: "1.2.0", ExpectedTagRevision: published.TagRevision})
	resolved, err = registry.Resolve(context.Background(), member, ResolveRequest{WorkspaceID: "engineering", References: []CapabilityReference{{Kind: KindSkill, Name: "code-review", Version: "latest"}}})
	if err != nil || len(resolved.Warnings) != 1 {
		t.Fatalf("deprecated Resolve() = %#v, %v", resolved, err)
	}
	resolved, err = registry.Resolve(context.Background(), member, ResolveRequest{WorkspaceID: "engineering", References: []CapabilityReference{{Kind: KindSkill, Name: "code-review", Version: ">=1.0.0 <1.2.0"}}})
	if err != nil || len(resolved.Locks) != 1 || resolved.Locks[0].Version != "1.0.0" {
		t.Fatalf("comparator Resolve() = %#v, %v", resolved, err)
	}
}

func TestResolveNamesCapabilityAndConstraintWhenReleaseIsUnavailable(t *testing.T) {
	t.Parallel()
	registry := newTestRegistry(t)
	admin := platformAdmin()
	publishTestSkill(t, registry, admin, "code-review", "1.0.0")
	published := capability(t, registry, admin, "code-review")
	if _, err := registry.Yank(context.Background(), admin, MutationRequest{Scope: ScopePublic, Kind: KindSkill, Name: "code-review", Version: "1.0.0", ExpectedTagRevision: published.TagRevision}); err != nil {
		t.Fatal(err)
	}
	member := identity.Principal{SubjectID: "member", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"engineering"}}
	_, err := registry.Resolve(context.Background(), member, ResolveRequest{WorkspaceID: "engineering", References: []CapabilityReference{{Kind: KindSkill, Name: "code-review", Version: "1.0.0"}}})
	if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "skill/code-review@1.0.0") {
		t.Fatalf("Resolve error = %v, want named unavailable release", err)
	}
}

func TestSkillBundleRejectsTraversalSymlinkAndMissingSkill(t *testing.T) {
	t.Parallel()
	registry := newTestRegistry(t)
	admin := platformAdmin()
	for name, files := range map[string]map[string]zipEntry{
		"traversal": {"manifest.yaml": {body: skillManifest("evil-skill", "1.0.0")}, "SKILL.md": {body: "ok"}, "../escape": {body: "no"}},
		"symlink":   {"manifest.yaml": {body: skillManifest("evil-skill", "1.0.0")}, "SKILL.md": {body: "ok"}, "link": {body: "target", mode: os.ModeSymlink}},
		"missing":   {"manifest.yaml": {body: skillManifest("evil-skill", "1.0.0")}},
	} {
		t.Run(name, func(t *testing.T) {
			request := newSkillDraft(ScopePublic, "", "evil-skill", "1.0.0", 0)
			request.BlobBase64 = base64.StdEncoding.EncodeToString(makeZip(t, files))
			if _, err := registry.SaveDraft(context.Background(), admin, request); !errors.Is(err, ErrInvalid) {
				t.Fatalf("SaveDraft malicious %s error = %v, want invalid", name, err)
			}
		})
	}
}

func TestFileBlobStoreHashesAndEnforcesLimit(t *testing.T) {
	t.Parallel()
	store, err := NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Put(context.Background(), strings.NewReader("12345"), 4); !errors.Is(err, ErrBlobTooLarge) {
		t.Fatalf("Put oversized error = %v", err)
	}
	blob, err := store.Put(context.Background(), strings.NewReader("content"), 16)
	if err != nil || blob.SHA256 == "" {
		t.Fatalf("Put() = %#v, %v", blob, err)
	}
	opened, metadata, err := store.Open(context.Background(), blob.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	got, _ := io.ReadAll(opened)
	if string(got) != "content" || metadata != blob {
		t.Fatalf("Open() = %q %#v", got, metadata)
	}
}

func TestRegistryConcurrentDraftSaveUsesMetadataCAS(t *testing.T) {
	t.Parallel()
	registry := newTestRegistry(t)
	admin := platformAdmin()
	first, err := registry.SaveDraft(context.Background(), admin, newSkillDraft(ScopePublic, "", "cas-skill", "1.0.0", 0))
	if err != nil {
		t.Fatal(err)
	}
	requests := []SaveDraftRequest{
		newSkillDraft(ScopePublic, "", "cas-skill", "1.0.0", first.Draft.Revision),
		newSkillDraft(ScopePublic, "", "cas-skill", "1.0.0", first.Draft.Revision),
	}
	errorsByWrite := make(chan error, len(requests))
	for _, request := range requests {
		go func(request SaveDraftRequest) {
			_, err := registry.SaveDraft(context.Background(), admin, request)
			errorsByWrite <- err
		}(request)
	}
	succeeded, conflicted := 0, 0
	for range requests {
		err := <-errorsByWrite
		if err == nil {
			succeeded++
		} else if errors.Is(err, ErrRevisionConflict) {
			conflicted++
		} else {
			t.Fatalf("concurrent SaveDraft error = %v", err)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("CAS outcomes succeeded=%d conflicted=%d", succeeded, conflicted)
	}
}

func TestCapabilityMetadataMigrationDefinesImmutableReleaseStore(t *testing.T) {
	t.Parallel()
	for _, required := range []string{"capability_registry_capabilities", "capability_registry_releases", "capability_registry_tags", "PRIMARY KEY (capability_id, version)", "UNIQUE INDEX capability_registry_kind_name", "(kind, name)"} {
		if !strings.Contains(capabilityRegistryMigration+capabilityRegistryScopeMigration, required) {
			t.Fatalf("migration is missing %q", required)
		}
	}
}

func newTestRegistry(t *testing.T) *Registry {
	t.Helper()
	store, err := NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	registry, err := New(NewMemory(), store)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}
func platformAdmin() identity.Principal {
	return identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RolePlatformAdmin}, WorkspaceIDs: []string{"engineering"}}
}
func capability(t *testing.T, registry *Registry, principal identity.Principal, name string) Capability {
	t.Helper()
	visible, err := registry.List(context.Background(), principal, ListRequest{WorkspaceID: "engineering", IncludeDeprecated: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range visible {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("capability %q not found", name)
	return Capability{}
}
func publishTestSkill(t *testing.T, registry *Registry, admin identity.Principal, name, version string) {
	t.Helper()
	draft, err := registry.SaveDraft(context.Background(), admin, newSkillDraft(ScopePublic, "", name, version, 0))
	if err != nil {
		t.Fatal(err)
	}
	current := capability(t, registry, admin, name)
	_, err = registry.Publish(context.Background(), admin, PublishRequest{Scope: ScopePublic, Kind: KindSkill, Name: name, Version: version, ExpectedRevision: draft.Draft.Revision, ExpectedTagRevision: current.TagRevision, UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
}
func TestPersonalSkillScopeIsRejectedAndNeverResolved(t *testing.T) {
	r := newTestRegistry(t)
	author := capabilityMember("author", "team", identity.WorkspaceMember)
	for _, workspaceID := range []string{"", "team"} {
		request := newSkillDraft("self", workspaceID, "review", "1.0.0", 0)
		if _, err := r.SaveDraft(t.Context(), author, request); !errors.Is(err, ErrInvalid) {
			t.Fatalf("save self in %q: %v", workspaceID, err)
		}
	}
	created, err := r.SaveDraft(t.Context(), author, newSkillDraft(ScopeWorkspace, "team", "review", "1.0.0", 0))
	if err != nil {
		t.Fatal(err)
	}
	released, err := r.Publish(t.Context(), author, PublishRequest{Scope: ScopeWorkspace, WorkspaceID: "team", Kind: KindSkill, Name: "review", Version: "1.0.0", ExpectedRevision: created.Draft.Revision, UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	memory := r.metadata.(*Memory)
	delete(memory.capabilities, released.ID)
	for _, test := range []struct {
		id, workspaceID string
		scope           Scope
	}{
		{"legacy-personal", "", "self"},
		{"self:author:skill:review", "team", ScopeWorkspace},
	} {
		stored := released
		stored.ID, stored.Scope, stored.WorkspaceID = test.id, test.scope, test.workspaceID
		memory.capabilities[stored.ID] = &stored
		if _, err := r.GetReleaseBundle(t.Context(), author, ReleaseBundleRequest{WorkspaceID: "team", CapabilityID: stored.ID, Version: "1.0.0"}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("read old release: %v", err)
		}
		if err := memory.Store(t.Context(), stored, ExpectedRevisions{}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("store old identity: %v", err)
		}
	}
	if listed, err := r.List(t.Context(), author, ListRequest{WorkspaceID: "team", Kind: KindSkill}); err != nil || len(listed) != 0 {
		t.Fatalf("old Skill listed: %#v, %v", listed, err)
	}
	if _, err := r.GetManaged(t.Context(), author, ScopeWorkspace, "team", KindSkill, "review"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old Skill managed as workspace Skill: %v", err)
	}
	_, err = r.Resolve(t.Context(), author, ResolveRequest{WorkspaceID: "team", References: []CapabilityReference{{Kind: KindSkill, Name: "review", Version: "latest"}}})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("old Skill resolved: %v", err)
	}
}

func newSkillDraft(scope Scope, workspaceID, name, version string, revision uint64) SaveDraftRequest {
	manifest := skillManifest(name, version)
	skill := "---\nname: " + name + "\ndescription: Test Skill\nversion: " + version + "\n---\n\n# Skill\n"
	return SaveDraftRequest{Scope: scope, WorkspaceID: workspaceID, Kind: KindSkill, Name: name, DisplayName: strings.Title(strings.ReplaceAll(name, "-", " ")), Manifest: manifest, BlobBase64: base64.StdEncoding.EncodeToString(makeZip(nil, map[string]zipEntry{"manifest.yaml": {body: manifest}, "SKILL.md": {body: skill}})), ExpectedRevision: revision}
}
func newMCPDraft(scope Scope, workspaceID, name, version string, revision uint64) SaveDraftRequest {
	return SaveDraftRequest{Scope: scope, WorkspaceID: workspaceID, Kind: KindMCP, Name: name, DisplayName: strings.Title(strings.ReplaceAll(name, "-", " ")), Manifest: mcpManifest(name, version), ExpectedRevision: revision}
}
func skillManifest(name, version string) string {
	return "apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: " + name + "\n  owner: Platform Engineering\n  version: " + version + "\n"
}
func mcpManifest(name, version string) string {
	return "apiVersion: fusion.io/v1alpha1\nkind: MCP\nmetadata:\n  name: " + name + "\n  owner: Platform Engineering\n  version: " + version + "\n"
}

type zipEntry struct {
	body string
	mode os.FileMode
}

func makeZip(t *testing.T, files map[string]zipEntry) []byte {
	if t != nil {
		t.Helper()
	}
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, entry := range files {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		if entry.mode != 0 {
			header.SetMode(entry.mode)
		}
		file, err := writer.CreateHeader(header)
		if err != nil {
			if t != nil {
				t.Fatal(err)
			}
			panic(err)
		}
		if _, err := file.Write([]byte(entry.body)); err != nil {
			if t != nil {
				t.Fatal(err)
			}
			panic(err)
		}
	}
	if err := writer.Close(); err != nil {
		if t != nil {
			t.Fatal(err)
		}
		panic(err)
	}
	return buffer.Bytes()
}

func TestCapabilityIDSupportsCurrentIdentitiesAndRejectsUnknownScopes(t *testing.T) {
	const gitID = "skill_0123456789abcdef0123456789abcdef"
	const suffix = ":12345678-1234-4123-8123-123456789abc"
	for _, id := range []string{"opaque", "public::skill:review", "workspace_private:team:skill:review", gitID, gitID + suffix, gitID + suffix + suffix} {
		if !ValidCapabilityID(id) {
			t.Errorf("valid capability ID rejected: %q", id)
		}
	}
	for _, id := range []string{"", " ", "public:", "self:user:skill:review", "self" + suffix, "unknown:team:skill:review", "unknown" + suffix, gitID + ":unknown"} {
		if ValidCapabilityID(id) {
			t.Errorf("invalid capability ID accepted: %q", id)
		}
	}
}

func TestListExcludesEmployeeInternalSkillsByDefault(t *testing.T) {
	t.Parallel()
	r := newTestRegistry(t)
	admin := identity.Principal{SubjectID: "workspace-admin", Roles: []identity.Role{identity.RoleWorkspaceMember, identity.RoleWorkspaceAdmin}, WorkspaceIDs: []string{"engineering"}}
	member := identity.Principal{SubjectID: "member", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"engineering"}}

	if _, err := r.SaveDraft(t.Context(), admin, newSkillDraft(ScopeWorkspace, "engineering", "grafana-readonly", "1.0.0", 0)); err != nil {
		t.Fatal(err)
	}
	internalOrigin := newSkillDraft(ScopeWorkspace, "engineering", "custom-helper", "1.0.0", 0)
	internalOriginManifest := "apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: custom-helper\n  owner: workspace-admin\n  version: 1.0.0\n  origin: employee_internal\n"
	internalOrigin.Manifest = internalOriginManifest
	internalOrigin.BlobBase64 = base64.StdEncoding.EncodeToString(makeZip(t, map[string]zipEntry{
		"manifest.yaml": {body: internalOriginManifest},
		"SKILL.md":      {body: "---\nname: custom-helper\ndescription: internal\nversion: 1.0.0\n---\n\n# Internal\n"},
	}))
	if _, err := r.SaveDraft(t.Context(), admin, internalOrigin); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Publish(t.Context(), admin, PublishRequest{Scope: ScopeWorkspace, WorkspaceID: "engineering", Kind: KindSkill, Name: "custom-helper", Version: "1.0.0", ExpectedRevision: 1, UpdateLatest: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SaveDraft(t.Context(), admin, newSkillDraft(ScopeWorkspace, "engineering", "employee-12345678-cultivation-abcdef12", "1.0.0", 0)); err != nil {
		t.Fatal(err)
	}
	legacyOwner := newSkillDraft(ScopeWorkspace, "engineering", "legacy-employee-method", "1.0.0", 0)
	legacyManifest := "apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: legacy-employee-method\n  owner: employee-2604d362\n  version: 1.0.0\n"
	legacyOwner.Manifest = legacyManifest
	legacyOwner.BlobBase64 = base64.StdEncoding.EncodeToString(makeZip(t, map[string]zipEntry{
		"manifest.yaml": {body: legacyManifest},
		"SKILL.md":      {body: "---\nname: legacy-employee-method\ndescription: legacy\nversion: 1.0.0\n---\n\n# Legacy\n"},
	}))
	if _, err := r.SaveDraft(t.Context(), admin, legacyOwner); err != nil {
		t.Fatal(err)
	}

	listed, err := r.List(t.Context(), member, ListRequest{WorkspaceID: "engineering", Kind: KindSkill})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Name != "grafana-readonly" {
		t.Fatalf("default List() = %+v, want only grafana-readonly", listed)
	}

	withInternal, err := r.List(t.Context(), admin, ListRequest{WorkspaceID: "engineering", Kind: KindSkill, IncludeInternal: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(withInternal) != 4 {
		t.Fatalf("IncludeInternal List() len = %d, want 4", len(withInternal))
	}
}

func TestSaveCurrentPreservesExistingTagsAndSyncsDescription(t *testing.T) {
	t.Parallel()
	r := newTestRegistry(t)
	admin := identity.Principal{SubjectID: "workspace-admin", Roles: []identity.Role{identity.RoleWorkspaceMember, identity.RoleWorkspaceAdmin}, WorkspaceIDs: []string{"engineering"}}
	files := []skillbundle.File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("---\nname: grafana-readonly\ndescription: Query Grafana dashboards safely\n---\n\n# Grafana\n")}}
	created, err := r.SaveCurrent(t.Context(), admin, SaveCurrentRequest{
		CapabilityID: "workspace_private:engineering:skill:grafana-readonly",
		Scope:        ScopeWorkspace,
		WorkspaceID:  "engineering",
		OwnerUserID:  admin.SubjectID,
		Name:         "grafana-readonly",
		DisplayName:  "Grafana Readonly",
		Owner:        "Admin",
		Revision:     1,
		Files:        files,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Tags["description"] != "Query Grafana dashboards safely" {
		t.Fatalf("Tags[description] = %q, want synced description", created.Tags["description"])
	}
	// Tag non-latest metadata like featured should survive subsequent SaveCurrent calls.
	created.Tags["featured"] = "true"
	if err := r.metadata.Store(t.Context(), created, ExpectedRevisions{Tag: &created.TagRevision}); err != nil {
		t.Fatal(err)
	}
	updatedFiles := []skillbundle.File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("---\nname: grafana-readonly\ndescription: Updated description\n---\n\n# Grafana\n")}}
	updated, err := r.SaveCurrent(t.Context(), admin, SaveCurrentRequest{
		CapabilityID: created.ID,
		Scope:        ScopeWorkspace,
		WorkspaceID:  "engineering",
		OwnerUserID:  admin.SubjectID,
		Name:         "grafana-readonly",
		DisplayName:  "Grafana Readonly",
		Owner:        "Admin",
		Revision:     2,
		Files:        updatedFiles,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Tags["featured"] != "true" || updated.Tags["description"] != "Updated description" {
		t.Fatalf("updated Tags = %#v", updated.Tags)
	}
}
