package assetlibrary_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

const testSkillManifest = "---\nname: e2e-mark\ndescription: Prints a marker.\nversion: 1.0.0\n---\n# Mark\n"

func testCLIManifest(platform string) string {
	return "---\nname: e2e-count\ndescription: Counts lines.\nversion: 1.0.0\nplatform: " + platform + "\n---\n# Count\n"
}

type memoryBlobs struct {
	mu    sync.Mutex
	blobs map[string][]byte
	fail  error
}

func (m *memoryBlobs) Put(_ context.Context, source io.Reader, _ int64) (capabilityregistry.Blob, error) {
	if m.fail != nil {
		return capabilityregistry.Blob{}, m.fail
	}
	content, err := io.ReadAll(source)
	if err != nil {
		return capabilityregistry.Blob{}, err
	}
	sum := sha256.Sum256(content)
	digest := hex.EncodeToString(sum[:])
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.blobs == nil {
		m.blobs = map[string][]byte{}
	}
	m.blobs[digest] = content
	return capabilityregistry.Blob{SHA256: digest, Size: int64(len(content))}, nil
}

func (m *memoryBlobs) Open(_ context.Context, digest string) (io.ReadCloser, capabilityregistry.Blob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	content, ok := m.blobs[digest]
	if !ok {
		return nil, capabilityregistry.Blob{}, capabilityregistry.ErrBlobNotFound
	}
	return io.NopCloser(bytes.NewReader(content)), capabilityregistry.Blob{SHA256: digest, Size: int64(len(content))}, nil
}

type zipEntry struct{ name, body string }

func zipOf(t *testing.T, modified time.Time, entries ...zipEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate, Modified: modified}
		file, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func skillZIP(t *testing.T) []byte {
	return zipOf(t, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), zipEntry{"SKILL.md", testSkillManifest}, zipEntry{"scripts/mark.sh", "echo mark\n"})
}

func cliZIP(t *testing.T, platform string) []byte {
	return zipOf(t, time.Now(), zipEntry{"CLI.md", testCLIManifest(platform)}, zipEntry{"bin/e2e-count", "#!/bin/sh\nwc -l\n"})
}

func packageService(t *testing.T) (*assetlibrary.Service, *memoryBlobs) {
	t.Helper()
	service, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	blobs := &memoryBlobs{}
	if err = service.SetPackageStore(blobs); err != nil {
		t.Fatal(err)
	}
	return service, blobs
}

func createPackageAsset(t *testing.T, service *assetlibrary.Service, admin identity.Principal, kind assetlibrary.Kind, name string) assetlibrary.Asset {
	t.Helper()
	created, err := service.Create(t.Context(), admin, assetlibrary.CreateRequest{Kind: kind, Name: name, DisplayName: name, Content: []byte(`{}`), Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a"})
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func uploadAndPublish(t *testing.T, service *assetlibrary.Service, admin identity.Principal, asset assetlibrary.Asset, archive []byte, version string) assetlibrary.Asset {
	t.Helper()
	uploaded, err := service.UploadPackage(t.Context(), admin, assetlibrary.UploadPackageRequest{AssetID: asset.ID, Scope: asset.Scope, Archive: archive, ExpectedRevision: asset.Revision})
	if err != nil {
		t.Fatal(err)
	}
	published, err := service.Publish(t.Context(), admin, assetlibrary.PublishRequest{AssetID: asset.ID, Scope: asset.Scope, Version: version, Notes: "release", ExpectedRevision: uploaded.Revision})
	if err != nil {
		t.Fatal(err)
	}
	return published
}

func TestSkillPackagePublishesZipDigestAndRepublishKeepsIt(t *testing.T) {
	service, blobs := packageService(t)
	admin := principal("admin", "workspace-a", identity.WorkspaceAdmin)
	asset := createPackageAsset(t, service, admin, assetlibrary.KindSkill, "e2e-mark")
	first := uploadAndPublish(t, service, admin, asset, skillZIP(t), "1.0.0")
	digest := first.Releases[0].Digest
	stored, ok := blobs.blobs[digest]
	if !ok || !assetlibrary.ValidDigest(digest) {
		t.Fatalf("release digest %q is not a stored blob", digest)
	}
	sum := sha256.Sum256(stored)
	if hex.EncodeToString(sum[:]) != digest {
		t.Fatal("release digest is not the ZIP SHA-256")
	}
	reordered := zipOf(t, time.Now(), zipEntry{"scripts/mark.sh", "echo mark\n"}, zipEntry{"SKILL.md", testSkillManifest})
	second := uploadAndPublish(t, service, admin, first, reordered, "1.0.1")
	if second.Releases[1].Digest != digest {
		t.Fatalf("same content got digest %s, want %s", second.Releases[1].Digest, digest)
	}
	content, err := assetlibrary.ParsePackageContent(second.Releases[1].Content)
	if err != nil || content.Name != "e2e-mark" || content.FileCount != 2 || content.Size != int64(len(stored)) {
		t.Fatalf("package content = %#v, %v", content, err)
	}
}

func TestCLIPackageRecordsPlatformAndResolves(t *testing.T) {
	service, _ := packageService(t)
	admin := principal("admin", "workspace-a", identity.WorkspaceAdmin)
	asset := createPackageAsset(t, service, admin, assetlibrary.KindCLI, "e2e-count")
	published := uploadAndPublish(t, service, admin, asset, cliZIP(t, "linux/arm64"), "2.0.0")
	resolved, err := service.ResolveCapability(t.Context(), admin, "workspace-a", automation.CapabilityRef{Kind: automation.CapabilityCLI, AssetID: asset.ID, Version: "2.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	want := assetlibrary.ResolvedCapability{Ref: automation.CapabilityRef{Kind: automation.CapabilityCLI, AssetID: asset.ID, Version: "2.0.0"}, Name: "e2e-count", Digest: published.Releases[0].Digest, Platform: "linux/arm64"}
	if resolved.Ref != want.Ref || resolved.Name != want.Name || resolved.Digest != want.Digest || resolved.Platform != want.Platform || resolved.MCP != nil {
		t.Fatalf("resolved = %#v", resolved)
	}
}

func TestUploadPackageReportsClearErrors(t *testing.T) {
	service, _ := packageService(t)
	admin := principal("admin", "workspace-a", identity.WorkspaceAdmin)
	cli := createPackageAsset(t, service, admin, assetlibrary.KindCLI, "e2e-count")
	skill := createPackageAsset(t, service, admin, assetlibrary.KindSkill, "other-name")
	cases := map[string]struct {
		asset   assetlibrary.Asset
		archive []byte
		code    string
	}{
		"missing commands": {cli, zipOf(t, time.Now(), zipEntry{"CLI.md", testCLIManifest("any")}), skillbundle.CodeMissingCommands},
		"missing platform": {cli, zipOf(t, time.Now(), zipEntry{"CLI.md", "---\nname: e2e-count\ndescription: d\nversion: 1.0.0\n---\n"}, zipEntry{"bin/x", "x"}), skillbundle.CodeInvalidFrontmatter},
		"not a zip":        {cli, []byte("plain text"), skillbundle.CodeInvalidArchive},
		"name mismatch":    {skill, skillZIP(t), "name_mismatch"},
		"missing skill":    {skill, zipOf(t, time.Now(), zipEntry{"README.md", "x"}), skillbundle.CodeMissingSkill},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := service.UploadPackage(t.Context(), admin, assetlibrary.UploadPackageRequest{AssetID: test.asset.ID, Scope: assetlibrary.ScopeWorkspace, Archive: test.archive, ExpectedRevision: test.asset.Revision})
			var packageErr *assetlibrary.PackageError
			if !errors.As(err, &packageErr) || !errors.Is(err, assetlibrary.ErrInvalidPackage) || packageErr.Issues[0].Code != test.code || packageErr.Error() == assetlibrary.ErrInvalidPackage.Error() {
				t.Fatalf("UploadPackage() error = %v, want issue %s", err, test.code)
			}
		})
	}
}

func TestPackageAssetsRejectDirectDraftsAndEmptyPublish(t *testing.T) {
	service, blobs := packageService(t)
	admin := principal("admin", "workspace-a", identity.WorkspaceAdmin)
	skill := createPackageAsset(t, service, admin, assetlibrary.KindSkill, "e2e-mark")
	if _, err := service.SaveDraft(t.Context(), admin, assetlibrary.SaveDraftRequest{AssetID: skill.ID, Scope: assetlibrary.ScopeWorkspace, Content: []byte(`{"digest":"` + hex.EncodeToString(make([]byte, 32)) + `","name":"e2e-mark"}`), ExpectedRevision: skill.Revision}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	_, err := service.Publish(t.Context(), admin, assetlibrary.PublishRequest{AssetID: skill.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "n", ExpectedRevision: skill.Revision})
	var packageErr *assetlibrary.PackageError
	if !errors.As(err, &packageErr) || packageErr.Issues[0].Code != "missing_package" {
		t.Fatalf("Publish() without package error = %v", err)
	}
	if _, err = service.Create(t.Context(), admin, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindSkill, Name: "bad", DisplayName: "Bad", Content: []byte(`{"files":{}}`)}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("Create() with free content error = %v", err)
	}
	mcp, _ := service.Create(t.Context(), admin, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "search", DisplayName: "Search", Content: []byte(`{"mcpServers":{"search":{"url":"https://mcp.example/search"}}}`)})
	if _, err = service.UploadPackage(t.Context(), admin, assetlibrary.UploadPackageRequest{AssetID: mcp.ID, Scope: assetlibrary.ScopeWorkspace, Archive: skillZIP(t), ExpectedRevision: mcp.Revision}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("UploadPackage() for MCP error = %v", err)
	}
	blobs.fail = errors.New("store down")
	if _, err = service.UploadPackage(t.Context(), admin, assetlibrary.UploadPackageRequest{AssetID: skill.ID, Scope: assetlibrary.ScopeWorkspace, Archive: skillZIP(t), ExpectedRevision: skill.Revision}); err == nil || errors.Is(err, assetlibrary.ErrInvalidPackage) {
		t.Fatalf("UploadPackage() with failing store error = %v", err)
	}
	blobs.fail = nil
	member := principal("member", "workspace-a", identity.WorkspaceMember)
	edited, err := service.UploadPackage(t.Context(), member, assetlibrary.UploadPackageRequest{AssetID: skill.ID, Scope: assetlibrary.ScopeWorkspace, Archive: skillZIP(t), ExpectedRevision: skill.Revision})
	if err != nil || edited.AuthorUserID != skill.AuthorUserID || edited.UpdatedBy != member.SubjectID {
		t.Fatalf("UploadPackage() by other member = %#v, %v", edited, err)
	}
	if _, err = service.UploadPackage(t.Context(), admin, assetlibrary.UploadPackageRequest{AssetID: skill.ID, Scope: assetlibrary.ScopeWorkspace, Archive: skillZIP(t), ExpectedRevision: edited.Revision}); err != nil {
		t.Fatalf("UploadPackage() by workspace admin error = %v", err)
	}
}

func TestUploadPackageRequiresStore(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if _, err := service.UploadPackage(t.Context(), principal("a", "workspace-a", identity.WorkspaceAdmin), assetlibrary.UploadPackageRequest{}); !errors.Is(err, assetlibrary.ErrPackageStoreUnavailable) {
		t.Fatalf("UploadPackage() error = %v", err)
	}
	if service.SetPackageStore(nil) == nil || service.SetRegistrySkills(nil) == nil {
		t.Fatal("setters accepted nil")
	}
}

func TestValidatePackageContent(t *testing.T) {
	digest := hex.EncodeToString(make([]byte, 32))
	for raw, valid := range map[string]bool{
		`{}`: true,
		`{"digest":"` + digest + `","name":"tool","platform":"any"}`: true,
		`{"name":"tool"}`:                                              false,
		`{"digest":"ABC","name":"tool"}`:                               false,
		`{"digest":"` + digest + `","name":"Tool"}`:                    false,
		`{"digest":"` + digest + `","name":"tool","platform":"linux"}`: false,
		`{"digest":"` + digest + `","name":"tool","extra":true}`:       false,
		`{"digest":"` + digest + `","name":"tool"} {}`:                 false,
	} {
		if err := assetlibrary.ValidatePackageContent([]byte(raw)); (err == nil) != valid {
			t.Fatalf("assetlibrary.ValidatePackageContent(%s) = %v", raw, err)
		}
	}
	if assetlibrary.PackageDigest([]byte(`not json`)) != "" {
		t.Fatal("assetlibrary.PackageDigest accepted invalid content")
	}
	if err := assetlibrary.ValidatePackageRelease("tool", "1.0.0", []byte(`[]`)); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("assetlibrary.ValidatePackageRelease() error = %v", err)
	}
}

func TestCreateRejectsPackageContentForPackageKinds(t *testing.T) {
	service, _ := packageService(t)
	admin := principal("admin", "workspace-a", identity.WorkspaceAdmin)
	claimed := []byte(`{"digest":"` + hex.EncodeToString(make([]byte, 32)) + `","name":"e2e-mark","platform":"any"}`)
	for _, kind := range []assetlibrary.Kind{assetlibrary.KindSkill, assetlibrary.KindCLI} {
		if _, err := service.Create(t.Context(), admin, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: kind, Name: "e2e-mark", DisplayName: "Mark", Content: claimed}); !errors.Is(err, assetlibrary.ErrInvalid) {
			t.Fatalf("Create(%s) with a claimed digest error = %v", kind, err)
		}
	}
	if _, err := service.Create(t.Context(), admin, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindSkill, Name: "e2e-mark", DisplayName: "Mark", Content: []byte(`{}`)}); err != nil {
		t.Fatalf("Create() with empty content error = %v", err)
	}
}

type failingOpenBlobs struct{ memoryBlobs }

func (*failingOpenBlobs) Open(context.Context, string) (io.ReadCloser, capabilityregistry.Blob, error) {
	return nil, capabilityregistry.Blob{}, errors.New("store down")
}

func TestPublishRequiresStoredPackage(t *testing.T) {
	admin := principal("admin", "workspace-a", identity.WorkspaceAdmin)
	service, blobs := packageService(t)
	asset := createPackageAsset(t, service, admin, assetlibrary.KindSkill, "e2e-mark")
	asset, err := service.UploadPackage(t.Context(), admin, assetlibrary.UploadPackageRequest{AssetID: asset.ID, Scope: asset.Scope, Archive: skillZIP(t), ExpectedRevision: asset.Revision})
	if err != nil {
		t.Fatal(err)
	}
	publish := func() error {
		_, publishErr := service.Publish(t.Context(), admin, assetlibrary.PublishRequest{AssetID: asset.ID, Scope: asset.Scope, Version: "1.0.0", Notes: "n", ExpectedRevision: asset.Revision})
		return publishErr
	}
	blobs.blobs = map[string][]byte{}
	var packageErr *assetlibrary.PackageError
	if err = publish(); !errors.As(err, &packageErr) || packageErr.Issues[0].Code != "package_not_stored" {
		t.Fatalf("Publish() with a missing blob error = %v", err)
	}
	if err = service.SetPackageStore(&failingOpenBlobs{}); err != nil {
		t.Fatal(err)
	}
	if err = publish(); err == nil || errors.Is(err, assetlibrary.ErrInvalidPackage) {
		t.Fatalf("Publish() with a failing store error = %v", err)
	}
	assetlibrary.SetPackageStoreRaw(service, nil)
	if err = publish(); !errors.Is(err, assetlibrary.ErrPackageStoreUnavailable) {
		t.Fatalf("Publish() without a store error = %v", err)
	}
}

func TestPromoteRequiresStoredPackage(t *testing.T) {
	service, blobs := packageService(t)
	owner := principal("owner", "workspace-a", identity.WorkspaceAdmin)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindSkill, Name: "e2e-mark", DisplayName: "Mark", Content: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	uploaded, err := service.UploadPackage(t.Context(), owner, assetlibrary.UploadPackageRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Archive: skillZIP(t), ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	blobs.blobs = map[string][]byte{}
	_, err = service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: uploaded.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "n", ExpectedRevision: uploaded.Revision})
	var packageErr *assetlibrary.PackageError
	if !errors.As(err, &packageErr) || packageErr.Issues[0].Code != "package_not_stored" {
		t.Fatalf("Promote() with a missing blob error = %v", err)
	}
}
