package capabilityhttp

import (
	"context"
	"net/http"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

const mcpDiscoveryPath = "/api/v1/marketplace/mcp-discover"

type recordingMCPConfiguration struct {
	requests []environmentconfig.ResolveRequest
	err      error
}

func (r *recordingMCPConfiguration) ResolveForUse(_ context.Context, _ iam.Principal, request environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error) {
	r.requests = append(r.requests, request)
	return environmentconfig.UseSnapshot{}, r.err
}

func TestMCPDiscoveryRejectsBeforeConfigurationOrRemoteAccess(t *testing.T) {
	owner := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace-a", "workspace-b"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}, {WorkspaceID: "workspace-b", Role: iam.WorkspaceMember}}}
	other := iam.Principal{SubjectID: "other", WorkspaceIDs: []string{"workspace-b"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-b", Role: iam.WorkspaceMember}}}
	marketplace, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	workspaceDraft, err := marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{Kind: assetlibrary.KindMCP, Name: "workspace-tools", DisplayName: "Workspace Tools", Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a", Content: []byte(`{"mcpServers":{"workspace-tools":{"url":"https://mcp.example.test/mcp"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	workspaceRelease, err := marketplace.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: workspaceDraft.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "Initial release", ExpectedRevision: workspaceDraft.Revision})
	if err != nil {
		t.Fatal(err)
	}
	created, err := marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a",
		Kind: assetlibrary.KindMCP, Name: "private-tools", DisplayName: "Private Tools",
		Content: []byte(`{"mcpServers":{"private-tools":{"url":"https://mcp.example.test/mcp"}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	published, err := marketplace.Publish(t.Context(), owner, assetlibrary.PublishRequest{
		AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "Initial release", ExpectedRevision: created.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	wrongKind, err := marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindFlow, Name: "flow", DisplayName: "Flow", Content: []byte(`{"nodes":[]}`)})
	if err != nil {
		t.Fatal(err)
	}
	unreleased, err := marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "draft-tools", DisplayName: "Draft Tools", Content: []byte(`{"mcpServers":{"draft-tools":{"url":"https://mcp.example.test/mcp"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	configuration := &recordingMCPConfiguration{err: environmentconfig.ErrMissingKeys}
	handler := New(Config{Marketplace: marketplace, MCPConfiguration: configuration})
	request := func(assetID, workspaceID, version, environmentID string) string {
		return `{"assetId":"` + assetID + `","workspaceId":"` + workspaceID + `","version":"` + version + `","environmentId":"` + environmentID + `"}`
	}

	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, mcpDiscoveryPath, request(published.ID, "workspace-a", "1.0.0", "dev"), iam.Principal{}, "request-1"), http.StatusUnauthorized, "auth.unauthenticated")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, mcpDiscoveryPath, request(published.ID, "workspace-a", "1.0.0", "dev"), owner, ""), http.StatusBadRequest, "request.idempotency_key_required")
	for _, test := range []struct {
		name   string
		body   string
		actor  iam.Principal
		status int
		code   string
	}{
		{name: "missing workspace", body: request(published.ID, "", "1.0.0", "dev"), actor: owner, status: http.StatusBadRequest, code: "http.invalid_request"},
		{name: "foreign workspace", body: request(published.ID, "workspace-c", "1.0.0", "dev"), actor: owner, status: http.StatusBadRequest, code: "http.invalid_request"},
		{name: "foreign workspace asset", body: request(published.ID, "workspace-b", "1.0.0", "dev"), actor: other, status: http.StatusForbidden, code: "auth.forbidden"},
		{name: "workspace release in another workspace", body: request(workspaceRelease.ID, "workspace-b", "1.0.0", "dev"), actor: owner, status: http.StatusBadRequest, code: "http.invalid_request"},
		{name: "missing asset ID", body: request("", "workspace-a", "1.0.0", "dev"), actor: owner, status: http.StatusBadRequest, code: "http.invalid_request"},
		{name: "blank asset ID", body: request("  ", "workspace-a", "1.0.0", "dev"), actor: owner, status: http.StatusBadRequest, code: "http.invalid_request"},
		{name: "non MCP asset", body: request(wrongKind.ID, "workspace-a", "1.0.0", "dev"), actor: owner, status: http.StatusBadRequest, code: "http.invalid_request"},
		{name: "unreleased asset", body: request(unreleased.ID, "workspace-a", "1.0.0", "dev"), actor: owner, status: http.StatusBadRequest, code: "http.invalid_request"},
		{name: "unreleased version", body: request(published.ID, "workspace-a", "2.0.0", "dev"), actor: owner, status: http.StatusBadRequest, code: "http.invalid_request"},
		{name: "draft version", body: request(published.ID, "workspace-a", "draft", "dev"), actor: owner, status: http.StatusBadRequest, code: "http.invalid_request"},
		{name: "missing version", body: request(published.ID, "workspace-a", "", "dev"), actor: owner, status: http.StatusBadRequest, code: "http.invalid_request"},
		{name: "missing environment", body: request(published.ID, "workspace-a", "1.0.0", ""), actor: owner, status: http.StatusBadRequest, code: "http.invalid_request"},
		{name: "unknown field", body: strings.TrimSuffix(request(published.ID, "workspace-a", "1.0.0", "dev"), "}") + `,"toolName":"execute"}`, actor: owner, status: http.StatusBadRequest, code: "http.invalid_request"},
	} {
		t.Run(test.name, func(t *testing.T) {
			assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, mcpDiscoveryPath, test.body, test.actor, "request-1"), test.status, test.code)
		})
	}
	if len(configuration.requests) != 0 {
		t.Fatalf("rejected requests reached configuration resolver: %#v", configuration.requests)
	}
}

func TestMCPDiscoveryPinsReleasedVersionAndRejectsMissingPersonalParameters(t *testing.T) {
	owner := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace-a"}}
	marketplace, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	created, err := marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a",
		Kind: assetlibrary.KindMCP, Name: "workspace-tools", DisplayName: "Workspace Tools",
		Content: []byte(`{"mcpServers":{"workspace-tools":{"url":"https://mcp.example.test/mcp","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	published, err := marketplace.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "Initial release", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	latest, err := marketplace.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "2.0.0", Notes: "New release", ExpectedRevision: published.Revision})
	if err != nil || latest.LatestVersion != "2.0.0" {
		t.Fatalf("new release = %#v, err = %v", latest, err)
	}
	configuration := &recordingMCPConfiguration{err: environmentconfig.ErrMissingKeys}
	handler := New(Config{Marketplace: marketplace, MCPConfiguration: configuration})
	body := `{"assetId":"` + published.ID + `","workspaceId":"workspace-a","version":"1.0.0","environmentId":"dev"}`
	result := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, mcpDiscoveryPath, body, owner, "request-1"), http.StatusUnprocessableEntity, "marketplace.mcp.missing_parameters")
	if strings.Contains(result.Info, "TOKEN") || len(configuration.requests) != 1 {
		t.Fatalf("missing parameters disclosed secret or skipped resolver: result=%#v calls=%d", result, len(configuration.requests))
	}
	request := configuration.requests[0]
	if request.ArtifactKind != environmentconfig.ArtifactMCP || request.ArtifactID != published.ID || request.ArtifactVersion != "1.0.0" || request.TemplateVersion != "1.0.0" || request.WorkspaceID != "workspace-a" || request.EnvironmentID != "dev" || !strings.HasPrefix(request.UseID, "mcp-discovery:") {
		t.Fatalf("discovery did not pin the requested release and environment: %#v", request)
	}
}

func TestMCPDiscoveryAllowsPublicReleaseInAnotherAuthorizedWorkspace(t *testing.T) {
	publisher := iam.Principal{SubjectID: "publisher", Roles: []iam.Role{iam.RoleSystemAdmin}, WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	reader := iam.Principal{SubjectID: "reader", WorkspaceIDs: []string{"workspace-b"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-b", Role: iam.WorkspaceMember}}}
	marketplace, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	draft, err := marketplace.Create(t.Context(), publisher, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Scope: assetlibrary.ScopePublic, Name: "public-tools", DisplayName: "Public Tools", Content: []byte(`{"mcpServers":{"public-tools":{"url":"https://mcp.example.test/mcp"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	public, err := marketplace.Publish(t.Context(), publisher, assetlibrary.PublishRequest{AssetID: draft.ID, Scope: assetlibrary.ScopePublic, Version: "1.0.0", Notes: "Public release", ExpectedRevision: draft.Revision})
	if err != nil {
		t.Fatal(err)
	}
	configuration := &recordingMCPConfiguration{err: environmentconfig.ErrMissingKeys}
	handler := New(Config{Marketplace: marketplace, MCPConfiguration: configuration})
	body := `{"assetId":"` + public.ID + `","workspaceId":"workspace-b","version":"1.0.0","environmentId":"dev"}`
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, mcpDiscoveryPath, body, reader, "request-1"), http.StatusUnprocessableEntity, "marketplace.mcp.missing_parameters")
	if len(configuration.requests) != 1 || configuration.requests[0].WorkspaceID != "workspace-b" || configuration.requests[0].ArtifactVersion != "1.0.0" {
		t.Fatalf("public release was not resolved in reader workspace: %#v", configuration.requests)
	}
}

type splitModeMCPConfiguration struct {
	personalCalls  int
	workspaceCalls int
	personalErr    error
	workspaceErr   error
}

func (s *splitModeMCPConfiguration) ResolvePersonalForUse(_ context.Context, _ iam.Principal, _ environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error) {
	s.personalCalls++
	return environmentconfig.UseSnapshot{}, s.personalErr
}

func (s *splitModeMCPConfiguration) ResolveForUse(_ context.Context, _ iam.Principal, _ environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error) {
	s.workspaceCalls++
	return environmentconfig.UseSnapshot{}, s.workspaceErr
}

func TestMCPDiscoveryWorkspaceCredentialModeUsesWorkspaceEnvironmentResolver(t *testing.T) {
	owner := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace-a"}}
	marketplace, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	created, err := marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{
		WorkspaceID: "workspace-a",
		Kind:        assetlibrary.KindMCP,
		Name:        "shared-billing-mcp",
		DisplayName: "Shared Billing MCP",
		Content:     []byte(`{"mcpServers":{"shared-billing-mcp":{"url":"https://mcp.example.test/mcp","headers":{"Authorization":"Bearer {{artifact.ERP_TOKEN}}"}}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	published, err := marketplace.Publish(t.Context(), owner, assetlibrary.PublishRequest{
		AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "Initial release", ExpectedRevision: created.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	config := &splitModeMCPConfiguration{
		personalErr:  environmentconfig.ErrMissingKeys,
		workspaceErr: environmentconfig.ErrUnavailable,
	}
	handler := New(Config{Marketplace: marketplace, MCPConfiguration: config})

	wsBody := `{"assetId":"` + published.ID + `","workspaceId":"workspace-a","version":"1.0.0","environmentId":"env-shared","credentialMode":"workspace"}`
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, mcpDiscoveryPath, wsBody, owner, "req-ws"), http.StatusServiceUnavailable, "marketplace.mcp.unavailable")
	if config.workspaceCalls != 1 || config.personalCalls != 0 {
		t.Fatalf("expected workspace credential mode to bypass personal resolver, got workspace=%d personal=%d", config.workspaceCalls, config.personalCalls)
	}

	oboBody := `{"assetId":"` + published.ID + `","workspaceId":"workspace-a","version":"1.0.0","environmentId":"default","credentialMode":"obo"}`
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, mcpDiscoveryPath, oboBody, owner, "req-obo"), http.StatusUnprocessableEntity, "marketplace.mcp.missing_parameters")
	if config.personalCalls != 1 {
		t.Fatalf("expected obo credential mode to use personal resolver, got personal=%d", config.personalCalls)
	}

	badBody := `{"assetId":"` + published.ID + `","workspaceId":"workspace-a","version":"1.0.0","environmentId":"env-shared","credentialMode":"unknown"}`
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, mcpDiscoveryPath, badBody, owner, "req-bad"), http.StatusBadRequest, "http.invalid_request")
}
