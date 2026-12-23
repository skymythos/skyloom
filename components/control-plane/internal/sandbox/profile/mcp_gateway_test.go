package environmentconfig_test

import (
	"encoding/json"
	"errors"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPrepareMCPSharesNoUpstreamCredentialsAcrossOwners(t *testing.T) {
	var requests []api.BindingRequest
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q api.BindingRequest
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			t.Error("invalid request")
		}
		requests = append(requests, q)
		if err := json.NewEncoder(w).Encode(api.Prepared{ConnectionID: strings.Repeat(q.OwnerUserID[:1], 64), URL: server.URL + "/mcp/" + strings.Repeat(q.OwnerUserID[:1], 64), Headers: map[string]string{"Authorization": "Bearer lease-" + q.OwnerUserID}}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client, _ := mcpgateway.New(server.URL, "service-token")
	service := &ec.Service{}
	service.SetMCPGateway(client)
	for _, owner := range []string{"alice", "bob"} {
		raw := json.RawMessage(`{"mcpServers":{"tools":{"url":"https://upstream.example.test","headers":{"Authorization":"Bearer upstream-secret"}}}}`)
		output, gateway, err := service.PrepareMCP(t.Context(), iam.Principal{SubjectID: owner}, "workspace", "dev", "asset", "1", raw)
		if err != nil || !gateway || !strings.Contains(string(output), "lease-"+owner) || strings.Contains(string(output), "upstream") {
			t.Fatalf("gateway=%v output=%s err=%v", gateway, output, err)
		}
	}
	if len(requests) != 2 || requests[0].OwnerUserID == requests[1].OwnerUserID || requests[0].Source.Headers["Authorization"] != "Bearer upstream-secret" {
		t.Fatalf("requests=%v", requests)
	}
}
func TestPrepareMCPRequiresGatewayForNewSources(t *testing.T) {
	service := &ec.Service{}
	for _, raw := range []string{
		`{"mcpServers":{"tools":{"type":"remote_mcp","url":"https://upstream.example"}}}`,
		`{"mcpServers":{"tools":{"type":"openapi","document":"openapi: 3.1.0"}}}`,
		`{"mcpServers":{"tools":{"url":"https://upstream.example","auth":{"type":"oauth"}}}}`,
	} {
		if _, _, err := service.PrepareMCP(t.Context(), iam.Principal{SubjectID: "alice"}, "workspace", "dev", "asset", "1", []byte(raw)); !errors.Is(err, ec.ErrUnavailable) {
			t.Fatalf("source=%s err=%v", raw, err)
		}
	}
	legacy := json.RawMessage(`{"mcpServers":{"tools":{"url":"https://upstream.example"}}}`)
	if raw, gateway, err := service.PrepareMCP(t.Context(), iam.Principal{SubjectID: "alice"}, "workspace", "dev", "asset", "1", legacy); err != nil || gateway || string(raw) != string(legacy) {
		t.Fatal("legacy compatibility broken", err)
	}
	service.SetRequireMCPGateway(true)
	withSecretHeader := json.RawMessage(`{"mcpServers":{"tools":{"url":"https://upstream.example","headers":{"Authorization":"Bearer raw-secret"}}}}`)
	if _, _, err := service.PrepareMCP(t.Context(), iam.Principal{SubjectID: "alice"}, "workspace", "dev", "asset", "1", withSecretHeader); !errors.Is(err, ec.ErrUnavailable) {
		t.Fatalf("strict mode without gateway must block secret-bearing MCP, got %v", err)
	}
	if _, _, err := service.PrepareMCP(t.Context(), iam.Principal{SubjectID: "alice"}, "workspace", "dev", "asset", "1", legacy); !errors.Is(err, ec.ErrUnavailable) {
		t.Fatalf("strict mode without gateway must reject all remote MCPs, got %v", err)
	}
}

func TestPrepareMCPRejectsMalformedSourceAndGatewayFailures(t *testing.T) {
	service := &ec.Service{}
	if _, _, err := service.PrepareMCP(t.Context(), iam.Principal{SubjectID: "alice"}, "workspace", "dev", "asset", "1", json.RawMessage(`{}`)); !errors.Is(err, ec.ErrInvalid) {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	client, _ := mcpgateway.New(gateway.URL, "service-token")
	gateway.Close()
	service.SetMCPGateway(client)
	if service.MCPGateway() != client {
		t.Fatal("gateway client not installed")
	}
	source := json.RawMessage(`{"mcpServers":{"tools":{"url":"https://upstream.example"}}}`)
	if _, _, err := service.PrepareMCP(t.Context(), iam.Principal{SubjectID: "alice"}, "workspace", "dev", "asset", "1", source); err == nil {
		t.Fatal("Gateway failure fell back to upstream")
	}
}
