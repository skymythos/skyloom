package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

func TestChatResolvesWorkspaceMarketplaceSkillPackage(t *testing.T) {
	t.Parallel()
	assets, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	blobs := &chatMemoryBlobs{}
	if err := assets.SetPackageStore(blobs); err != nil {
		t.Fatal(err)
	}
	owner := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace"}, Memberships: []identity.Membership{{WorkspaceID: "workspace", Role: identity.WorkspaceMember}}}
	request := assetlibrary.CreateRequest{Kind: assetlibrary.KindSkill, Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace", SaveCurrent: true, Name: "local-skill", DisplayName: "Local Skill", Content: []byte(`{}`)}
	asset, err := assets.Create(t.Context(), owner, request)
	if err != nil {
		t.Fatal(err)
	}
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := compiler.Compile([]skillbundle.File{
		{Path: "SKILL.md", Mode: 0o644, Content: []byte("---\nname: local-skill\ndescription: A locally authored skill\n---\nUse the local skill.\n")},
		{Path: "scripts/echo.sh", Mode: 0o755, Content: []byte("#!/bin/sh\necho skill\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	asset, err = assets.UploadPackage(t.Context(), owner, assetlibrary.UploadPackageRequest{SaveCurrent: true, AssetID: asset.ID, Scope: request.Scope, WorkspaceID: request.WorkspaceID, ExpectedRevision: asset.Revision, Archive: compiled.Archive})
	if err != nil {
		t.Fatal(err)
	}
	legacy := &chatBundleStub{}
	resolver := chatSkillResolver{Registry: legacy, Marketplace: assets}
	refs := []workspaceagent.SkillReference{{CapabilityID: asset.ID, ReleaseVersion: asset.LatestVersion}}
	got, err := resolver.ResolveChatSkills(t.Context(), owner, "workspace", refs)
	if err != nil || len(got) != 1 || got[0].Digest != compiled.SHA256 || len(got[0].Files) != 2 || !got[0].Files[1].Executable || !strings.Contains(got[0].Content, "Use the local skill.") {
		t.Fatalf("loaded Skill = %#v, %v", got, err)
	}
	other := identity.Principal{SubjectID: "other", WorkspaceIDs: []string{"workspace"}}
	if _, err = resolver.ResolveChatSkills(t.Context(), other, "workspace", refs); err != nil {
		t.Fatalf("workspace member cannot resolve shared Skill: %v", err)
	}
	if legacy.request.CapabilityID != "" {
		t.Fatal("Marketplace access unexpectedly fell back to the legacy registry")
	}
}

func TestChatWorkspaceMarketplaceMCPUsesCurrentUsersCredentials(t *testing.T) {
	t.Parallel()
	assets, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace", "other-workspace"}, Memberships: []identity.Membership{{WorkspaceID: "workspace", Role: identity.WorkspaceMember}}}
	content := []byte(`{"mcpServers":{"personal-tools":{"type":"remote_mcp","url":"https://mcp.example.test","auth":{"type":"query"},"parameterBindings":{"query":{"key":{"kind":"envRef","key":"PERSONAL_TOOLS_MCP_TOKEN"}}}}}}`)
	create := assetlibrary.CreateRequest{Kind: assetlibrary.KindMCP, Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace", SaveCurrent: true, Name: "personal-tools", DisplayName: "Personal Tools", Content: content}
	asset, err := assets.Create(t.Context(), owner, create)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := gateway.NewAESKeyProvider("test", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	config, err := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher, appenv.ArtifactAuthorizer{Agents: assets})
	if err != nil {
		t.Fatal(err)
	}
	if err = config.SetMCPTemplateSource(appenv.MarketplaceMCPTemplateSource{Assets: assets}); err != nil {
		t.Fatal(err)
	}
	selection := &artifactruntime.Selection{EnvironmentID: artifactruntime.DefaultEnvironmentID, Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: asset.ID, Version: asset.LatestVersion, TemplateVersion: asset.LatestVersion}}}
	r := chatMCPResolver{configurations: config}
	if _, err = r.ResolveSelectedMCP(t.Context(), owner, "workspace", "before-value", selection); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("missing envRef credential = %v", err)
	}
	personal, err := config.PersonalEnvironment(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	value := "owner-test-value"
	key := "PERSONAL_TOOLS_MCP_TOKEN"
	if _, err = config.SaveVariable(t.Context(), owner, environmentconfig.SaveVariableRequest{EnvironmentID: personal.ID, Key: key, Secret: true, Binding: binding.Value{Kind: "literal", Value: &value}}); err != nil {
		t.Fatal(err)
	}
	request := environmentconfig.ResolveRequest{EnvironmentID: artifactruntime.DefaultEnvironmentID, ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: asset.ID, ArtifactVersion: asset.LatestVersion, TemplateVersion: asset.LatestVersion, WorkspaceID: "workspace", UseID: "explicit-platform"}
	if _, err = config.ResolveForUse(t.Context(), owner, request); err == nil {
		t.Fatalf("platform environment resolved a personal connection: %v", err)
	}
	request.EnvironmentID = personal.ID
	preview, err := config.Preview(t.Context(), owner, request)
	if err != nil || !preview.Ready {
		t.Fatalf("personal environment preview = %#v, %v", preview, err)
	}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q api.BindingRequest
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if q.OwnerUserID != owner.SubjectID || q.EnvironmentID != personal.ID || q.AssetID != asset.ID || q.Source.Query["key"] != value || q.CredentialRevisions["env."+key] != 1 {
			t.Errorf("wrong personal credential binding: %#v", q)
		}
		id := strings.Repeat("a", 64)
		if err := json.NewEncoder(w).Encode(api.Prepared{ConnectionID: id, URL: server.URL + "/mcp/" + id, Headers: map[string]string{"Authorization": "Bearer gateway-lease"}}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client, err := mcpgateway.New(server.URL, "service-token")
	if err != nil {
		t.Fatal(err)
	}
	config.SetMCPGateway(client)
	got, err := r.ResolveSelectedMCP(t.Context(), owner, "workspace", "after-value", selection)
	if err != nil || len(got) != 1 || len(got[0].Headers) != 1 || got[0].Headers[0].Value != "Bearer gateway-lease" || got[0].CapabilityID != asset.ID {
		t.Fatalf("SkyBot selected MCP = %#v, %v", got, err)
	}
	other := identity.Principal{SubjectID: "other", WorkspaceIDs: []string{"workspace"}}
	if _, err := r.ResolveSelectedMCP(t.Context(), other, "workspace", "foreign", selection); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("foreign MCP = %v", err)
	}
	if _, err := r.ResolveSelectedMCP(t.Context(), owner, "other-workspace", "cross-workspace", selection); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("MCP resolved outside its workspace: %v", err)
	}
}

// chatMemoryBlobs stores the uploaded package for the resolver integration test.
type chatMemoryBlobs struct {
	content []byte
	digest  string
}

func (b *chatMemoryBlobs) Put(_ context.Context, source io.Reader, limit int64) (capabilityregistry.Blob, error) {
	content, err := io.ReadAll(io.LimitReader(source, limit+1))
	if err != nil {
		return capabilityregistry.Blob{}, err
	}
	if int64(len(content)) > limit {
		return capabilityregistry.Blob{}, capabilityregistry.ErrBlobTooLarge
	}
	sum := sha256.Sum256(content)
	b.content, b.digest = content, hex.EncodeToString(sum[:])
	return capabilityregistry.Blob{SHA256: b.digest, Size: int64(len(content))}, nil
}

func (b *chatMemoryBlobs) Open(_ context.Context, digest string) (io.ReadCloser, capabilityregistry.Blob, error) {
	if digest != b.digest || b.content == nil {
		return nil, capabilityregistry.Blob{}, capabilityregistry.ErrBlobNotFound
	}
	return io.NopCloser(bytes.NewReader(b.content)), capabilityregistry.Blob{SHA256: b.digest, Size: int64(len(b.content))}, nil
}
