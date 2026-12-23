package capabilityhttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestMCPDiscoveryReportsSafeGatewayDiagnostics(t *testing.T) {
	for _, fault := range []api.Fault{
		{Code: "upstream_http_error", UpstreamStatus: 401},
		{Code: "upstream_http_error", UpstreamStatus: 403},
		{Code: "upstream_http_error", UpstreamStatus: 503},
		{Code: "upstream_protocol_error", RPCCode: -32601},
		{Code: "upstream_timeout"},
		{Code: "upstream_dns_error"},
		{Code: "upstream_tls_error"},
		{Code: "upstream_connection_failed"},
		{Code: "upstream_invalid_response"},
		{Code: "upstream_limit_exceeded"},
	} {
		t.Run(fault.Code+http.StatusText(fault.UpstreamStatus), func(t *testing.T) {
			fault.Info = "provider-secret https://user:password@private.test?token=secret"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(fault)
			}))
			defer server.Close()
			client, _ := mcpgateway.New(server.URL, "token")
			handler, owner, body := gatewayMarketFixture(t, client)
			result := serveCapability(handler, http.MethodPost, mcpDiscoveryPath, body, owner, "discover-failure")
			var envelope struct {
				Code string `json:"code"`
				Info string `json:"info"`
				Data struct {
					UpstreamStatus int `json:"upstreamStatus"`
					RPCCode        int `json:"rpcCode"`
				} `json:"data"`
			}
			if json.Unmarshal(result.Body.Bytes(), &envelope) != nil || result.Code != 502 || envelope.Code != "marketplace.mcp."+fault.Code || envelope.Data.UpstreamStatus != fault.UpstreamStatus || envelope.Data.RPCCode != fault.RPCCode {
				t.Fatalf("diagnostics lost: %d %s", result.Code, result.Body)
			}
			if strings.Contains(result.Body.String(), "provider-secret") || strings.Contains(result.Body.String(), "private.test") || envelope.Info == "MCP connection could not be resolved." {
				t.Fatal("known cause was replaced or unsafe diagnostic escaped", result.Body)
			}
		})
	}
}

func TestMCPMissingKeysAndLocalDiscoveryKeepDistinctReasons(t *testing.T) {
	handler := New(Config{})
	w := httptest.NewRecorder()
	handler.mcpConnectionFailure(w, httptest.NewRequest(http.MethodPost, "/", nil), &environmentconfig.MissingKeysError{Keys: []string{"MCP_WEATHER_API_KEY"}})
	if w.Code != 422 || !strings.Contains(w.Body.String(), `"missingKeys":["MCP_WEATHER_API_KEY"]`) || !strings.Contains(w.Body.String(), "marketplace.mcp.missing_parameters") {
		t.Fatal("missing parameter details lost", w.Body)
	}
	info, data := mcpFailureDetails(&mcpgateway.Failure{Code: "upstream_http_error", UpstreamStatus: 900}, "upstream_http_error")
	if data != nil || strings.Contains(info, "900") {
		t.Fatal("invalid HTTP diagnostics accepted", info, data)
	}
	for _, code := range []string{"upstream_protocol_error", "unknown"} {
		if info, _ := mcpFailureDetails(nil, code); info == "" {
			t.Fatal("missing safe fallback", code)
		}
	}
	source := `{"mcpServers":{"tools":{"type":"local_mcp","command":"npx","args":["-y","server"],"auth":{"type":"none"}}}}`
	local, owner, body, configuration := reviewCurrentMCPHTTPFixture(t, source, nil)
	result := serveCapability(local, http.MethodPost, mcpDiscoveryPath, body, owner, "local-discover")
	if result.Code != 422 || !strings.Contains(result.Body.String(), "local_discovery_unsupported") || len(configuration.requests) != 0 {
		t.Fatal("local discovery changed", result.Code, result.Body)
	}
}
