package skybotcapabilities_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"sync"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotcapabilities"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type memoryBlobs struct {
	mu    sync.Mutex
	blobs map[string][]byte
}

func (m *memoryBlobs) Put(_ context.Context, source io.Reader, _ int64) (capabilityregistry.Blob, error) {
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

type fakeSandboxReconciler struct {
	state      string
	status     artifactruntime.ReconcileStatus
	reconciles []artifactruntime.ReconcileRequest
}

func (f *fakeSandboxReconciler) ReconcileStatus(_ context.Context, _ identity.Principal) (artifactruntime.ReconcileStatus, string, error) {
	return f.status, f.state, nil
}

func (f *fakeSandboxReconciler) ReconcileArtifacts(_ context.Context, _ identity.Principal, req artifactruntime.ReconcileRequest) (artifactruntime.ReconcileStatus, string, error) {
	f.reconciles = append(f.reconciles, req)
	if f.state == skybotcapabilities.SyncPendingSandbox || f.state == skybotcapabilities.SyncNoSandbox {
		return artifactruntime.ReconcileStatus{}, f.state, nil
	}
	f.status = artifactruntime.ReconcileStatus{
		Revision:      req.Revision,
		AppliedDigest: req.DesiredDigest,
		Status:        artifactruntime.InstallationInstalled,
	}
	return f.status, skybotcapabilities.SyncSynced, nil
}

type envAuthorizer struct{ assets *assetlibrary.Service }

func (a envAuthorizer) AuthorizeArtifact(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef, _ environmentconfig.Action) error {
	_, err := a.assets.GetActive(ctx, p, ref.ID)
	return err
}

type envMCPTemplateSource struct{ assets *assetlibrary.Service }

func (s envMCPTemplateSource) GetMCPTemplate(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef) (environmentconfig.Template, error) {
	asset, err := s.assets.GetActive(ctx, p, ref.ID)
	if err != nil {
		return environmentconfig.Template{}, err
	}
	content := asset.Releases[len(asset.Releases)-1].Content
	keys, _ := assetlibrary.MCPArtifactKeys(content)
	return environmentconfig.Template{Artifact: ref, Content: content, OwnKeys: keys, Revision: max(uint64(1), asset.Revision)}, nil
}

func (s envMCPTemplateSource) GetMCPRelease(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef, version string) (environmentconfig.Release, error) {
	asset, err := s.assets.GetActive(ctx, p, ref.ID)
	if err != nil {
		return environmentconfig.Release{}, err
	}
	content := asset.Releases[len(asset.Releases)-1].Content
	keys, _ := assetlibrary.MCPArtifactKeys(content)
	return environmentconfig.Release{Artifact: ref, Version: version, Content: content, OwnKeys: keys}, nil
}

func (s envMCPTemplateSource) ListMCPReleases(ctx context.Context, p identity.Principal, ref environmentconfig.ArtifactRef) ([]environmentconfig.Release, error) {
	rel, err := s.GetMCPRelease(ctx, p, ref, ref.Version)
	if err != nil {
		return nil, err
	}
	return []environmentconfig.Release{rel}, nil
}

func buildSkillZIP(t *testing.T, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("---\nname: " + name + "\ndescription: test skill " + name + "\n---\n# " + name + "\n"))
	_ = zw.Close()
	return buf.Bytes()
}

func TestSkybotCapabilitiesInstallFaultIsolationToggleAndUninstall(t *testing.T) {
	t.Parallel()
	blobs := &memoryBlobs{}
	assets, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if err := assets.SetPackageStore(blobs); err != nil {
		t.Fatal(err)
	}
	owner := identity.Principal{
		SubjectID:    "user-1",
		Memberships:  []identity.Membership{{WorkspaceID: "ws-1", Role: identity.WorkspaceMember}},
		WorkspaceIDs: []string{"ws-1"},
	}

	// Create reserved skill and normal skill.
	reservedSkill, err := assets.Create(t.Context(), owner, assetlibrary.CreateRequest{
		SaveCurrent: true, Kind: assetlibrary.KindSkill, Name: "skymythos-codegraph", DisplayName: "Codegraph", WorkspaceID: "ws-1", Content: []byte(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	normalSkill, err := assets.Create(t.Context(), owner, assetlibrary.CreateRequest{
		SaveCurrent: true, Kind: assetlibrary.KindSkill, Name: "release-check", DisplayName: "Release Check", WorkspaceID: "ws-1", Content: []byte(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	normalSkill, err = assets.UploadPackage(t.Context(), owner, assetlibrary.UploadPackageRequest{
		SaveCurrent: true, AssetID: normalSkill.ID, Scope: assetlibrary.ScopeWorkspace, Archive: buildSkillZIP(t, "release-check"), ExpectedRevision: normalSkill.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create ready MCP and auth-required MCP.
	readyMCP, err := assets.Create(t.Context(), owner, assetlibrary.CreateRequest{
		SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "docs-mcp", DisplayName: "Docs MCP", WorkspaceID: "ws-1", Scope: assetlibrary.ScopePublic,
		Content: []byte(`{"mcpServers":{"default":{"url":"https://docs.example/mcp"}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	authMCP, err := assets.Create(t.Context(), owner, assetlibrary.CreateRequest{
		SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "jira-mcp", DisplayName: "Jira MCP", WorkspaceID: "ws-1",
		Content: []byte(`{"mcpServers":{"default":{"url":"https://jira.example/mcp","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	cipher, _ := gateway.NewAESKeyProvider("test", []byte("01234567890123456789012345678901"))
	envSvc, _ := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher, envAuthorizer{assets: assets})
	_ = envSvc.SetMCPTemplateSource(envMCPTemplateSource{assets: assets})
	sandbox := &fakeSandboxReconciler{state: skybotcapabilities.SyncPendingSandbox}

	svc, err := skybotcapabilities.New(skybotcapabilities.Config{
		Repository: skybotcapabilities.NewMemoryRepository(),
		Assets:     assets,
		MCPRuntime: envSvc,
		Sandbox:    sandbox,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Reserved skill must be rejected.
	if _, err := svc.Install(t.Context(), owner, skybotcapabilities.InstallRequest{Kind: skybotcapabilities.KindSkill, ID: reservedSkill.ID, WorkspaceID: "ws-1"}); !errors.Is(err, skybotcapabilities.ErrReservedSkill) {
		t.Fatalf("expected ErrReservedSkill, got %v", err)
	}

	// Install skill, ready MCP, and unconfigured MCP while sandbox is stopped (pending_sandbox).
	for _, item := range []struct{ kind, id string }{
		{skybotcapabilities.KindSkill, normalSkill.ID},
		{skybotcapabilities.KindMCP, readyMCP.ID},
		{skybotcapabilities.KindMCP, authMCP.ID},
	} {
		snap, installErr := svc.Install(t.Context(), owner, skybotcapabilities.InstallRequest{Kind: item.kind, ID: item.id, WorkspaceID: "ws-1"})
		if installErr != nil || snap.SyncStatus != skybotcapabilities.SyncPendingSandbox {
			t.Fatalf("install %s: snap=%+v err=%v", item.id, snap, installErr)
		}
	}

	// ResolveActiveForRuntime must soft-skip authMCP without blocking readyMCP or normalSkill.
	res, err := svc.ResolveActiveForRuntime(t.Context(), owner, "ws-1", "turn-1")
	if err != nil {
		t.Fatalf("ResolveActiveForRuntime failed: %v", err)
	}
	if len(res.MCPServers) != 1 || res.MCPServers[0].Name != "docs-mcp" {
		t.Fatalf("unexpected active MCPServers: %+v", res.MCPServers)
	}
	if len(res.SkippedMCPs) != 1 || res.SkippedMCPs[0].Status != skybotcapabilities.StatusAuthRequired {
		t.Fatalf("expected 1 auth_required skipped MCP, got %+v", res.SkippedMCPs)
	}
	if len(res.SkillBundles) != 1 || res.SkillBundles[0].Name != "release-check" {
		t.Fatalf("expected 1 skill bundle, got %+v", res.SkillBundles)
	}

	// Search must reflect installed status.
	matches, err := svc.Search(t.Context(), owner, "ws-1", "docs", "")
	if err != nil || len(matches) != 1 || !matches[0].Installed {
		t.Fatalf("search=%+v err=%v", matches, err)
	}

	// Toggle ready MCP off and verify it is excluded from active runtime.
	sandbox.state = skybotcapabilities.SyncSynced
	snap, err := svc.Toggle(t.Context(), owner, skybotcapabilities.KindMCP, readyMCP.ID, false, "ws-1")
	if err != nil || snap.SyncStatus != skybotcapabilities.SyncSynced {
		t.Fatalf("toggle=%+v err=%v", snap, err)
	}
	res, err = svc.ResolveActiveForRuntime(t.Context(), owner, "ws-1", "turn-2")
	if err != nil || len(res.MCPServers) != 0 {
		t.Fatalf("disabled MCP still resolved: %+v err=%v", res.MCPServers, err)
	}

	// Uninstall skill and verify list shrinks.
	snap, err = svc.Uninstall(t.Context(), owner, skybotcapabilities.KindSkill, normalSkill.ID, "ws-1")
	if err != nil || len(snap.Items) != 2 {
		t.Fatalf("uninstall=%+v err=%v", snap, err)
	}
}

func TestSetSandboxValidatesAndRejectsReinstall(t *testing.T) {
	t.Parallel()
	svc, err := skybotcapabilities.New(skybotcapabilities.Config{Repository: skybotcapabilities.NewMemoryRepository()})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetSandbox(nil); !errors.Is(err, skybotcapabilities.ErrInvalid) {
		t.Fatalf("SetSandbox(nil) = %v, want ErrInvalid", err)
	}
	if err := svc.SetSandbox(&fakeSandboxReconciler{}); err != nil {
		t.Fatalf("first SetSandbox failed: %v", err)
	}
	if err := svc.SetSandbox(&fakeSandboxReconciler{}); !errors.Is(err, skybotcapabilities.ErrInvalid) {
		t.Fatalf("duplicate SetSandbox = %v, want ErrInvalid", err)
	}
}

type strictUUIDAssetReader struct {
	skybotcapabilities.AssetReader
}

func (r strictUUIDAssetReader) GetActive(ctx context.Context, principal identity.Principal, assetID string) (assetlibrary.Asset, error) {
	return assetlibrary.Asset{}, errors.New("unexpected non-uuid asset lookup: " + assetID)
}

func TestSkybotCapabilitiesInstallListAndSyncNonUUIDRegistrySkill(t *testing.T) {
	t.Parallel()
	blobs := &memoryBlobs{}
	assets, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	reg, err := capabilityregistry.New(capabilityregistry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	skillSvc, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository(), reg)
	if err != nil {
		t.Fatal(err)
	}
	owner := identity.Principal{
		SubjectID:    "user-1",
		Roles:        []identity.Role{identity.RoleWorkspaceAdmin},
		Memberships:  []identity.Membership{{WorkspaceID: "ws-1", Role: identity.WorkspaceAdmin}},
		WorkspaceIDs: []string{"ws-1"},
	}
	draft, err := skillSvc.UploadZIP(t.Context(), owner, skillworkspace.UploadZIPRequest{
		Scope:         capabilityregistry.ScopeWorkspace,
		WorkspaceID:   "ws-1",
		Name:          "grafana-readonly",
		DisplayName:   "Grafana Readonly",
		Owner:         "Platform",
		Filename:      "grafana-readonly.zip",
		ArchiveBase64: base64.StdEncoding.EncodeToString(buildSkillZIP(t, "grafana-readonly")),
	})
	if err != nil {
		t.Fatal(err)
	}
	sandbox := &fakeSandboxReconciler{state: skybotcapabilities.SyncSynced}
	svc, err := skybotcapabilities.New(skybotcapabilities.Config{
		Repository:   skybotcapabilities.NewMemoryRepository(),
		Assets:       strictUUIDAssetReader{AssetReader: assets},
		Capabilities: reg,
		Sandbox:      sandbox,
	})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := svc.Install(t.Context(), owner, skybotcapabilities.InstallRequest{
		Kind:        skybotcapabilities.KindSkill,
		ID:          draft.ID,
		WorkspaceID: "ws-1",
	})
	if err != nil || len(snap.Items) != 1 || snap.Items[0].ID != draft.ID || snap.Items[0].SourceType != skybotcapabilities.SourceCapability {
		t.Fatalf("Install non-UUID registry skill failed: snap=%+v err=%v", snap, err)
	}
	listed, err := svc.List(t.Context(), owner, "ws-1")
	if err != nil || len(listed.Items) != 1 || listed.Items[0].Status != skybotcapabilities.StatusReady {
		t.Fatalf("List non-UUID registry skill failed: snap=%+v err=%v", listed, err)
	}
	synced, err := svc.Sync(t.Context(), owner, "ws-1")
	if err != nil || synced.SyncStatus != skybotcapabilities.SyncSynced || len(synced.Items) != 1 {
		t.Fatalf("Sync non-UUID registry skill failed: snap=%+v err=%v", synced, err)
	}
	res, err := svc.ResolveActiveForRuntime(t.Context(), owner, "ws-1", "turn-non-uuid")
	if err != nil || len(res.SkillBundles) != 1 || res.SkillBundles[0].Name != "grafana-readonly" {
		t.Fatalf("ResolveActiveForRuntime non-UUID skill failed: res=%+v err=%v", res, err)
	}
}
