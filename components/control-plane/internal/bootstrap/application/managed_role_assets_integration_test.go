package application

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assets "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	worknodes "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	provision "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

// 覆盖真实新资产发布、Agent保存验证、个人参数渲染、运行锁与Skill包下载。
// 不依赖PostgreSQL，不调用外部MCP；证明控制面接入链路而非真实提供商业务验收。
func TestManagedMarketplaceAssetsSaveAndPrepareWithPersonalParameters(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	owner := identity.Principal{SubjectID: "owner", Memberships: []identity.Membership{{WorkspaceID: "ws", Role: identity.WorkspaceMember}}, WorkspaceIDs: []string{"ws"}}
	blobs := &managedAssetBlobs{values: map[string][]byte{}}
	legacy, err := registry.New(registry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := assets.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if err = catalog.SetPackageStore(blobs); err != nil {
		t.Fatal(err)
	}
	validator := managedRoleCapabilities{registry: legacy, assets: catalog}
	if err = catalog.SetAgentCapabilityValidator(validator); err != nil {
		t.Fatal(err)
	}
	mcp := publishManagedTestAsset(t, catalog, owner, assets.KindMCP, "issues", []byte(`{"mcpServers":{"issues":{"url":"https://mcp.example.test/mcp","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`), nil)
	skill := publishManagedTestAsset(t, catalog, owner, assets.KindSkill, "review", []byte(`{}`), managedTestSkillZIP(t))
	refs := []assets.ManagedCapabilityReference{
		{Kind: "mcp", AssetID: mcp.ID, Name: mcp.Name, Version: "1.0.0", Digest: "sha256:" + mcp.Releases[0].Digest},
		{Kind: "skill", AssetID: skill.ID, Name: skill.Name, Version: "1.0.0", Digest: "sha256:" + skill.Releases[0].Digest},
	}
	role := assets.ManagedRoleSpec{AgentKind: assets.AgentExecutionManagedRole, SchemaVersion: "v1", Name: "reviewer", Description: "Reviews requests with marketplace assets.", Version: "1.0.0", Instructions: "Review the request", CapabilityRefs: refs}
	content, _ := json.Marshal(role)
	agent, err := catalog.Create(ctx, owner, assets.CreateRequest{WorkspaceID: "ws", Kind: assets.KindAgent, Name: "reviewer", DisplayName: "Reviewer", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	published, err := catalog.Publish(ctx, owner, assets.PublishRequest{AssetID: agent.ID, Scope: assets.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: agent.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if needs, err := validator.RequiresConnector(ctx, owner, "ws", refs); err != nil || needs {
		t.Fatalf("Marketplace personal parameters wrongly require legacy connector: %v %v", needs, err)
	}
	parsed, err := assets.ParseAgentContent(published.Releases[0].Content)
	if err != nil || parsed.ManagedRole.CapabilityRefs[0].AssetID != mcp.ID {
		t.Fatalf("saved reference lost: %v", err)
	}
	cipher, err := gateway.NewAESKeyProvider("test", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	parameters, err := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher, appenv.ArtifactAuthorizer{Agents: catalog})
	if err != nil {
		t.Fatal(err)
	}
	parameters.SetMCPAssetPolicyReader(catalog)
	if err = parameters.SetMCPTemplateSource(appenv.MarketplaceMCPTemplateSource{Assets: catalog}); err != nil {
		t.Fatal(err)
	}
	p, err := provision.New(provision.Config{WorkNodes: worknodes.NewMemory(), Capabilities: legacy, Blobs: blobs, TokenKey: bytes.Repeat([]byte("k"), 32), RegistryBaseURL: "https://registry.example", EgressProxyURL: "http://egress.example"})
	if err != nil {
		t.Fatal(err)
	}
	preparer := managedRoleCapabilityPreparer{provisioner: p, assets: managedRoleAssetDependencies{catalog: catalog, configurations: parameters}}
	request := managedRolePreparationRequest{TaskID: "task-marketplace", WorkspaceID: "ws", ReleaseID: published.Releases[0].ID, ReleaseDigest: published.Releases[0].Digest, Role: parsed.ManagedRole}
	if _, err = preparer.Prepare(ctx, owner, request); err == nil {
		t.Fatal("MCP without required personal parameters started")
	}
	_, err = parameters.SaveArtifactValue(ctx, owner, environmentconfig.SaveValueRequest{EnvironmentID: artifactruntime.DefaultEnvironmentID, ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: mcp.ID, ArtifactVersion: "1.0.0", Key: "TOKEN", Value: "owner-token"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := preparer.Prepare(ctx, owner, request)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Lock.Skills) != 1 || len(result.Lock.RemoteMCP) != 1 || len(result.Lock.StageProfiles) != 1 {
		t.Fatalf("incomplete runtime lock: %#v", result.Lock)
	}
	remote := result.Lock.RemoteMCP[0]
	if string(result.MCPSecrets[mcp.ID][remote.CredentialHeaders["Authorization"]]) != "Bearer owner-token" {
		t.Fatal("MCP header from user parameters not rendered")
	}
	encoded, _ := json.Marshal(result.Lock)
	if bytes.Contains(encoded, []byte("owner-token")) {
		t.Fatal("secret leaked into lock")
	}
	download := httptest.NewRequest(http.MethodGet, "/internal/capabilities/"+skill.Releases[0].Digest, nil)
	download.Header.Set("Authorization", "Bearer "+result.DownloadToken)
	response := httptest.NewRecorder()
	p.DownloadHandler().ServeHTTP(response, download)
	downloadDigest := sha256.Sum256(response.Body.Bytes())
	if response.Code != http.StatusOK || hex.EncodeToString(downloadDigest[:]) != skill.Releases[0].Digest {
		t.Fatalf("Skill bundle delivery: status=%d", response.Code)
	}
	other := identity.Principal{SubjectID: "other", WorkspaceIDs: []string{"ws"}}
	if _, err = preparer.Prepare(ctx, other, request); err == nil {
		t.Fatal("another user resolved the owner's credentials")
	}
	groupValidator := managedRoleCapabilities{assets: catalog}
	if reason := groupValidator.sharedGroupCapabilities(ctx, owner, "ws", []assets.ManagedCapabilityReference{refs[0]}); reason != "" {
		t.Fatalf("shared UUID incorrectly sent to absent legacy registry: %s", reason)
	}
	refs[1].Digest = "sha256:" + strings.Repeat("f", 64)
	if err = validator.ValidateManagedRoleCapabilities(ctx, owner, "ws", refs); err == nil {
		t.Fatal("wrong Skill digest accepted for Agent save")
	}
}

func publishManagedTestAsset(t *testing.T, catalog *assets.Service, p identity.Principal, kind assets.Kind, name string, content, archive []byte) assets.Asset {
	t.Helper()
	value, err := catalog.Create(t.Context(), p, assets.CreateRequest{WorkspaceID: "ws", Kind: kind, Name: name, DisplayName: name, Content: content})
	if err != nil {
		t.Fatal(err)
	}
	if archive != nil {
		value, err = catalog.UploadPackage(t.Context(), p, assets.UploadPackageRequest{AssetID: value.ID, Scope: assets.ScopeWorkspace, Archive: archive, ExpectedRevision: value.Revision})
		if err != nil {
			t.Fatal(err)
		}
	}
	value, err = catalog.Publish(t.Context(), p, assets.PublishRequest{AssetID: value.ID, Scope: assets.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: value.Revision})
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func managedTestSkillZIP(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	entry, err := z.Create("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.WriteString(entry, "---\nname: review\ndescription: Review changes\nversion: 1.0.0\n---\n\nReview the requested change.\n")
	if err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// managedAssetBlobs 是测试存储；生产继续复用接线中的 S3 BlobStore。
type managedAssetBlobs struct{ values map[string][]byte }

func (b *managedAssetBlobs) Put(_ context.Context, r io.Reader, limit int64) (registry.Blob, error) {
	content, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return registry.Blob{}, err
	}
	if int64(len(content)) > limit {
		return registry.Blob{}, registry.ErrBlobTooLarge
	}
	sum := sha256.Sum256(content)
	digest := hex.EncodeToString(sum[:])
	b.values[digest] = content
	return registry.Blob{SHA256: digest, Size: int64(len(content))}, nil
}
func (b *managedAssetBlobs) Open(_ context.Context, digest string) (io.ReadCloser, registry.Blob, error) {
	content, ok := b.values[digest]
	if !ok {
		return nil, registry.Blob{}, registry.ErrBlobNotFound
	}
	return io.NopCloser(bytes.NewReader(content)), registry.Blob{SHA256: digest, Size: int64(len(content))}, nil
}
