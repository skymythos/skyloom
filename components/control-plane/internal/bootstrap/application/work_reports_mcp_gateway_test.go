package application

import (
	"encoding/json"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestReportMCPGatewayKeepsPersonalBindingAndNeverFallsBack(t *testing.T) {
	t.Parallel()
	var actual api.BindingRequest
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&actual); err != nil {
			t.Error(err)
		}
		if err := json.NewEncoder(w).Encode(api.Discovery{ConnectionID: "conn", Tools: []api.Tool{{Name: "report", InputSchema: json.RawMessage(`{"type":"object"}`)}}}); err != nil {
			t.Error(err)
		}
	}))
	defer gateway.Close()
	client, _ := mcpgateway.New(gateway.URL, "service-token")
	caller := reportMCPCaller{reports: &workReports{gateway: client}, scope: nativereport.Scope{OwnerID: "alice", WorkspaceID: "workspace"}, connection: nativereport.Connection{AssetID: "asset", Version: "1", EnvironmentID: "dev"}}
	content := json.RawMessage(`{"mcpServers":{"tools":{"url":"https://upstream.example.test","headers":{"Authorization":"Bearer personal-token"}}}}`)
	tools, err := caller.tools(t.Context(), reportMCPConfiguration{Content: content, CredentialRevisions: map[string]uint64{"artifact.TOKEN": 7}})
	if err != nil || len(tools) != 1 || actual.OwnerUserID != "alice" || actual.AssetID != "asset" || actual.EnvironmentID != "dev" || actual.Source.Headers["Authorization"] != "Bearer personal-token" || actual.CredentialRevisions["artifact.TOKEN"] != 7 {
		t.Fatalf("binding=%v tools=%v err=%v", actual, tools, err)
	}
	if _, err := caller.gatewayBinding(reportMCPConfiguration{Content: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("invalid source accepted")
	}
	if _, err := caller.tools(t.Context(), reportMCPConfiguration{Content: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("invalid gateway content accepted")
	}
	caller.reports.gateway = nil
	if _, err := caller.tools(t.Context(), reportMCPConfiguration{Content: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("invalid legacy content accepted")
	}
	policy := json.RawMessage(`{"mcpServers":{"tools":{"url":"https://upstream.example.test","allowedTools":[]}}}`)
	if _, err := caller.tools(t.Context(), reportMCPConfiguration{Content: policy}); !errors.Is(err, mcpgateway.ErrUnavailable) {
		t.Fatal("policy source bypassed Gateway", err)
	}
	if _, err := caller.call(t.Context(), reportMCPConfiguration{Content: policy}, "report", map[string]any{}); !errors.Is(err, mcpgateway.ErrUnavailable) {
		t.Fatal("policy call bypassed Gateway", err)
	}
}

func TestReportMCPRegionalSourcePreservesPublishedPolicyAndIdentity(t *testing.T) {
	t.Parallel()
	for _, tools := range [][]string{nil, {}, {"docx_builtin_import"}} {
		source := api.Source{Type: "remote_mcp", URL: "https://mcp.example.test/mcp", Headers: map[string]string{"Authorization": "Bearer user-fixture"}, Auth: api.Authentication{Type: "header"}, AllowedTools: tools}
		raw, err := json.Marshal(map[string]any{"mcpServers": map[string]api.Source{"lark": source}})
		if err != nil {
			t.Fatal(err)
		}
		snapshot := personalReportSnapshot()
		snapshot.RenderedContent = raw
		personal, err := personalLarkConfiguration(snapshot, "owner")
		if err != nil {
			t.Fatal(err)
		}
		regional, err := reportRegionalConfiguration(personal, "https://open.feishu.cn")
		if err != nil {
			t.Fatal(err)
		}
		caller := reportMCPCaller{scope: nativereport.Scope{OwnerID: "owner", WorkspaceID: "workspace", APIDomain: "https://open.feishu.cn"}, connection: nativereport.Connection{AssetID: "asset", Version: "1", EnvironmentID: "dev"}}
		report, err := caller.gatewayBinding(reportMCPConfiguration{Content: regional, CredentialRevisions: map[string]uint64{"artifact.LARK_USER_ACCESS_TOKEN": 9}})
		if err != nil {
			t.Fatal(err)
		}
		_, marketSource, err := mcpgateway.ParseSource(raw)
		if err != nil {
			t.Fatal(err)
		}
		market := api.BindingRequest{OwnerUserID: "owner", WorkspaceID: "workspace", EnvironmentID: "dev", AssetID: "asset", Version: "1", Source: marketSource}
		if report.CredentialRevisions["artifact.LARK_USER_ACCESS_TOKEN"] != 9 || report.Purpose != "work-report:feishu" || market.Purpose != "" || report.Source.URL == market.Source.URL {
			t.Fatalf("report/market definition identity mixed: %v %v", report, market)
		}
		if report.Source.Type != "remote_mcp" || report.Source.Auth.Type != "header" || !reflect.DeepEqual(report.Source.AllowedTools, tools) {
			t.Fatalf("source policy was lost: %v expected=%v", report.Source, tools)
		}
	}
	if _, err := reportGatewayPurpose("https://attacker.example.test"); err == nil {
		t.Fatal("untrusted region became execution purpose")
	}
	if global, err := reportGatewayPurpose(""); err != nil || global != "work-report:lark" {
		t.Fatalf("default purpose=%s err=%v", global, err)
	}
}
