package environmentconfig_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func TestRuntimeFreezesMultipleArtifactsAndKeepsRetryValues(t *testing.T) {
	service, _ := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	environment, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "runtime"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.SavePlatformValue(t.Context(), admin(), ec.SaveValueRequest{EnvironmentID: environment.ID, Key: "TOKEN", Value: "first-secret"})
	if err != nil {
		t.Fatal(err)
	}
	selection := &artifactruntime.Selection{EnvironmentID: environment.ID}
	for _, kind := range []ec.ArtifactKind{ec.ArtifactMCP, ec.ArtifactSkill, ec.ArtifactAgent} {
		content := json.RawMessage(`{"value":"{{platform.TOKEN}}"}`)
		if kind == ec.ArtifactMCP {
			content = json.RawMessage(`{"mcpServers":{"tools":{"url":"https://mcp.example.test","headers":{"Authorization":"Bearer {{platform.TOKEN}}"}}}}`)
		}
		tpl, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: kind, ArtifactID: string(kind), ArtifactVersion: "1", PlatformKeys: []string{"TOKEN"}, Content: content})
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.Publish(t.Context(), admin(), ec.PublishRequest{ArtifactKind: kind, ArtifactID: string(kind), ArtifactVersion: "1", Version: "1", ExpectedRevision: tpl.Revision})
		if err != nil {
			t.Fatal(err)
		}
		selection.Artifacts = append(selection.Artifacts, artifactruntime.Binding{Kind: string(kind), ID: string(kind), Version: "1", TemplateVersion: "1"})
	}
	first, err := service.ResolveRuntime(t.Context(), admin(), "workspace", "task:one", selection)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.SavePlatformValue(t.Context(), admin(), ec.SaveValueRequest{EnvironmentID: environment.ID, Key: "TOKEN", Value: "second-secret", ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	retry, err := service.ResolveRuntime(t.Context(), admin(), "workspace", "task:one", selection)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := artifactruntime.Encode(first)
	b, _ := artifactruntime.Encode(retry)
	if !bytes.Equal(a, b) || len(first.Configurations) != 3 {
		t.Fatal("retry drifted or lost an artifact")
	}
	seen := map[string]bool{}
	for _, config := range first.Configurations {
		if seen[config.SnapshotID] {
			t.Fatal("shared per-task useId collision")
		}
		seen[config.SnapshotID] = true
	}
	persisted, _ := json.Marshal(first.Snapshots())
	if bytes.Contains(persisted, []byte("secret")) {
		t.Fatal("snapshot evidence contains value")
	}
}

func TestRuntimeForwardsScopedAllowedToolsToMCPGatewayAndRejectsNonMCP(t *testing.T) {
	service, _ := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	var gotRequests []api.BindingRequest
	var restrictedLease bool
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q api.BindingRequest
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			t.Error("invalid gateway request")
		}
		gotRequests = append(gotRequests, q)
		connID := strings.Repeat("a", 64)
		lease := "Bearer scoped"
		if restrictedLease {
			lease = "Bearer v3.restricted.signature"
		}
		_ = json.NewEncoder(w).Encode(api.Prepared{
			ConnectionID: connID,
			URL:          server.URL + "/mcp/" + connID,
			Headers:      map[string]string{"Authorization": lease},
		})
	}))
	defer server.Close()
	client, _ := mcpgateway.New(server.URL, "service-token")
	service.SetMCPGateway(client)

	env, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "scoped"}})
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{
		ArtifactKind:    ec.ArtifactMCP,
		ArtifactID:      "mcp-a",
		ArtifactVersion: "1",
		Content:         json.RawMessage(`{"mcpServers":{"tools":{"type":"remote_mcp","url":"https://mcp.example.test/mcp","auth":{"type":"none"}}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Publish(t.Context(), admin(), ec.PublishRequest{
		ArtifactKind: ec.ArtifactMCP, ArtifactID: "mcp-a", ArtifactVersion: "1", Version: "1", ExpectedRevision: tpl.Revision,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. 传递显式工具白名单。
	if _, err := service.ResolveRuntime(t.Context(), admin(), "workspace", "task:scoped", &artifactruntime.Selection{
		EnvironmentID: env.ID,
		Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: "mcp-a", Version: "1", TemplateVersion: "1", AllowedTools: []string{"read"}}},
	}); err != nil {
		t.Fatal(err)
	}
	// 2. 传递空切片表示禁用全部工具。
	if _, err := service.ResolveRuntime(t.Context(), admin(), "workspace", "task:empty", &artifactruntime.Selection{
		EnvironmentID: env.ID,
		Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: "mcp-a", Version: "1", TemplateVersion: "1", AllowedTools: []string{}}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(gotRequests) != 2 || !reflect.DeepEqual(gotRequests[0].ScopedAllowedTools, []string{"read"}) || gotRequests[1].ScopedAllowedTools == nil || len(gotRequests[1].ScopedAllowedTools) != 0 {
		t.Fatalf("unexpected gateway requests: %+v", gotRequests)
	}

	binding := artifactruntime.Binding{Kind: "mcp", ID: "mcp-a", Version: "1", TemplateVersion: "1", EnforceMCPToolPolicies: true, MCPToolPolicies: map[string]string{"review": "ask", "write": "allow", "read": "allow"}}
	selection := &artifactruntime.Selection{EnvironmentID: env.ID, Artifacts: []artifactruntime.Binding{binding}}
	if _, err := service.ResolveRuntime(t.Context(), admin(), "workspace", "task:no-market-reader", selection); !errors.Is(err, ec.ErrUnavailable) {
		t.Fatalf("missing Marketplace policy reader allowed a scoped runtime: %v", err)
	}
	service.SetMCPAssetPolicyReader(staticMCPPolicyReader{assetlibrary.MCPAssetPolicy{Enabled: true, DefaultPolicy: "allow", ToolPolicies: map[string]assetlibrary.MCPToolExecutionPolicy{"write": "deny", "confirm": "ask"}}})
	if _, err := service.ResolveRuntime(t.Context(), admin(), "workspace", "task:unscoped-lease", selection); !errors.Is(err, mcpgateway.ErrUnavailable) {
		t.Fatalf("Gateway lease without required enforcement was accepted: %v", err)
	}
	restrictedLease = true
	payload, err := service.ResolveRuntime(t.Context(), admin(), "workspace", "task:employee", selection)
	if err != nil || len(payload.Configurations) != 1 || !payload.Configurations[0].MCPGateway {
		t.Fatalf("restricted Gateway runtime: %+v, %v", payload, err)
	}
	got := gotRequests[len(gotRequests)-1]
	if got.ScopedAllowedTools != nil || !reflect.DeepEqual(got.ScopedDeniedTools, []string{"confirm", "review", "write"}) {
		t.Fatalf("wrong enforcement scope for Employee MCP: %+v", got)
	}
	service.SetMCPGateway(nil)
	if _, err := service.ResolveRuntime(t.Context(), admin(), "workspace", "task:no-gateway", selection); !errors.Is(err, ec.ErrUnavailable) {
		t.Fatalf("restricted MCP started through unguarded fallback: %v", err)
	}

	// 3. 非 MCP 绑定禁止携带 AllowedTools。
	if _, err := service.ResolveRuntime(t.Context(), admin(), "workspace", "task:bad", &artifactruntime.Selection{
		EnvironmentID: env.ID,
		Artifacts:     []artifactruntime.Binding{{Kind: "skill", ID: "skill-a", Version: "1", TemplateVersion: "1", AllowedTools: []string{"read"}}},
	}); !errors.Is(err, ec.ErrInvalid) {
		t.Fatalf("non-mcp allowedTools accepted: %v", err)
	}
}

type staticMCPPolicyReader struct{ assetlibrary.MCPAssetPolicy }

func (r staticMCPPolicyReader) EffectiveMCPAssetPolicy(context.Context, string) (assetlibrary.MCPAssetPolicy, error) {
	return r.MCPAssetPolicy, nil
}

func TestManagedRuntimeRequiresSignedSessionScope(t *testing.T) {
	service, err := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	env, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "managed"}})
	if err != nil {
		t.Fatal(err)
	}
	binding := artifactruntime.Binding{Kind: "mcp", ID: "docs", Version: "1", TemplateVersion: "1"}
	tpl, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: binding.ID, ArtifactVersion: binding.Version, Content: json.RawMessage(`{"mcpServers":{"docs-prod":{"url":"https://example.test/mcp"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Publish(t.Context(), admin(), ec.PublishRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: binding.ID, ArtifactVersion: binding.Version, Version: binding.TemplateVersion, ExpectedRevision: tpl.Revision})
	if err != nil {
		t.Fatal(err)
	}
	scope := api.ManagedToolScope{WorkspaceID: "ws", SessionID: "s1", DefaultPolicy: "ask", ToolPolicies: map[string]string{"delete": "deny", "read": "allow"}}
	if _, err := service.ResolveManagedMCP(t.Context(), admin(), env.ID, binding, scope); !errors.Is(err, ec.ErrUnavailable) {
		t.Fatalf("legacy fallback: %v", err)
	}
	for _, version := range []string{"v3", "v4"} {
		t.Run(version, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request api.BindingRequest
				want := scope
				want.ServerName = "docs-prod"
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || !reflect.DeepEqual(request.ManagedScope, &want) {
					t.Errorf("scope=%+v err=%v", request.ManagedScope, err)
				}
				id := strings.Repeat("a", 64)
				_ = json.NewEncoder(w).Encode(api.Prepared{ConnectionID: id, URL: "http://" + r.Host + "/mcp/" + id, Headers: map[string]string{"Authorization": "Bearer " + version + ".payload.sig"}})
			}))
			defer server.Close()
			client, err := mcpgateway.New(server.URL, "service-token")
			if err != nil {
				t.Fatal(err)
			}
			service.SetMCPGateway(client)
			payload, err := service.ResolveManagedMCP(t.Context(), admin(), env.ID, binding, scope)
			if version == "v3" {
				if !errors.Is(err, mcpgateway.ErrUnavailable) {
					t.Fatalf("unscoped credential accepted: %v", err)
				}
				return
			}
			if err != nil || len(payload.Configurations) != 1 || !payload.Configurations[0].MCPGateway || !bytes.Contains(payload.Configurations[0].Content, []byte("Bearer v4.")) {
				t.Fatalf("v4 not materialized: %v", err)
			}
		})
	}
}

func TestResolveManagedMCPWrapsMissingKeysAndUnauthorizedOAuthAsCredentialsRequired(t *testing.T) {
	service, err := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	binding := artifactruntime.Binding{Kind: "mcp", ID: "docs-secret", Version: "1", TemplateVersion: "1"}
	tpl, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{
		ArtifactKind: ec.ArtifactMCP, ArtifactID: binding.ID, ArtifactVersion: binding.Version,
		OwnKeys: []string{"API_KEY"},
		Content: json.RawMessage(`{"mcpServers":{"docs":{"url":"https://example.test/mcp","headers":{"Authorization":"Bearer {{artifact.API_KEY}}"}}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Publish(t.Context(), admin(), ec.PublishRequest{
		ArtifactKind: ec.ArtifactMCP, ArtifactID: binding.ID, ArtifactVersion: binding.Version, Version: binding.TemplateVersion, ExpectedRevision: tpl.Revision,
	}); err != nil {
		t.Fatal(err)
	}
	scope := api.ManagedToolScope{WorkspaceID: "ws", SessionID: "s-missing", DefaultPolicy: "allow"}
	if _, err := service.ResolveManagedMCP(t.Context(), admin(), artifactruntime.DefaultEnvironmentID, binding, scope); !errors.Is(err, artifactruntime.ErrCredentialsRequired) || !errors.Is(err, ec.ErrMissingKeys) {
		t.Fatalf("missing personal keys err = %v, want ErrCredentialsRequired + ErrMissingKeys", err)
	}

	// OAuth MCP with unauthorized authStatus must return ErrCredentialsRequired.
	oauthBinding := artifactruntime.Binding{Kind: "mcp", ID: "docs-oauth", Version: "1", TemplateVersion: "1"}
	oauthTpl, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{
		ArtifactKind: ec.ArtifactMCP, ArtifactID: oauthBinding.ID, ArtifactVersion: oauthBinding.Version,
		Content: json.RawMessage(`{"mcpServers":{"docs-oauth":{"url":"https://example.test/mcp","auth":{"type":"oauth"}}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Publish(t.Context(), admin(), ec.PublishRequest{
		ArtifactKind: ec.ArtifactMCP, ArtifactID: oauthBinding.ID, ArtifactVersion: oauthBinding.Version, Version: oauthBinding.TemplateVersion, ExpectedRevision: oauthTpl.Revision,
	}); err != nil {
		t.Fatal(err)
	}
	gwServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.Repeat("b", 64)
		_ = json.NewEncoder(w).Encode(api.Prepared{
			ConnectionID: id,
			URL:          "http://" + r.Host + "/mcp/" + id,
			Headers:      map[string]string{"Authorization": "Bearer v4.payload.sig"},
			AuthStatus:   "unauthorized",
		})
	}))
	defer gwServer.Close()
	client, err := mcpgateway.New(gwServer.URL, "service-token")
	if err != nil {
		t.Fatal(err)
	}
	service.SetMCPGateway(client)
	if _, err := service.ResolveManagedMCP(t.Context(), admin(), artifactruntime.DefaultEnvironmentID, oauthBinding, api.ManagedToolScope{WorkspaceID: "ws", SessionID: "s-oauth", DefaultPolicy: "allow"}); !errors.Is(err, artifactruntime.ErrCredentialsRequired) {
		t.Fatalf("unauthorized oauth err = %v, want ErrCredentialsRequired", err)
	}
}
