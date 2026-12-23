package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

func TestHealthcheckUsesLoopbackEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/healthz" {
			t.Fatalf("path = %q", request.URL.Path)
		}
		_, _ = writer.Write([]byte(`{"status":"ok"}`))
	}))
	t.Cleanup(server.Close)
	parsed, _ := url.Parse(server.URL)
	environment := map[string]string{"FUSION_MCP_PROXY_LISTEN": "127.0.0.1:" + parsed.Port()}
	if err := healthcheck(func(name string) string { return environment[name] }); err != nil {
		t.Fatal(err)
	}
}

func TestRunRejectsMissingControlledEgressBeforeListening(t *testing.T) {
	environment := map[string]string{
		"FUSION_MCP_PROXY_LISTEN":             "127.0.0.1:18082",
		"FUSION_MCP_PROXY_UPSTREAM":           "https://git.example.com",
		"FUSION_MCP_PROXY_HEALTH_PATH":        "/healthz",
		"FUSION_MCP_PROXY_CREDENTIAL_HEADERS": `{}`,
	}
	err := run(func(name string) string { return environment[name] })
	if err == nil || !strings.Contains(err.Error(), "controlled egress") {
		t.Fatalf("run() error = %v", err)
	}
}

func TestValidUpstreamFollowsEndpointPolicy(t *testing.T) {
	allow, strict := mcpendpoint.Policy{AllowPlaintext: true}, mcpendpoint.Policy{}
	for name, tc := range map[string]struct {
		policy mcpendpoint.Policy
		raw    string
		ok     bool
	}{
		"https under strict":         {strict, "https://mcp.example.com/mcp", true},
		"cluster http under strict":  {strict, "http://fusion-control-plane.fusion.svc.cluster.local:8080/internal/enterprise-docs/mcp", true},
		"public http under strict":   {strict, "http://mcp.example.com/mcp", false},
		"private https under strict": {strict, "https://10.0.0.5/mcp", false},
		"public http under default":  {allow, "http://mcp.example.com/mcp", true},
		"private http under default": {allow, "http://10.0.0.5:8080/mcp", true},
		"query is rejected":          {allow, "http://mcp.example.com/mcp?token=x", false},
		"cluster http with query":    {strict, "http://fusion-control-plane.fusion.svc.cluster.local:8080/mcp?token=x", false},
		"userinfo is rejected":       {allow, "https://user:pw@mcp.example.com/mcp", false},
		"cluster http with userinfo": {strict, "http://user:pw@a.svc/mcp", false},
	} {
		parsed, _ := url.Parse(tc.raw)
		if validUpstream(tc.policy, parsed) != tc.ok {
			t.Fatalf("%s: validUpstream(%q) != %v", name, tc.raw, tc.ok)
		}
	}
	if validUpstream(allow, nil) {
		t.Fatal("nil upstream accepted")
	}
}

func TestRunRejectsInvalidPlaintextSwitch(t *testing.T) {
	environment := map[string]string{"FUSION_MCP_ALLOW_PLAINTEXT": "maybe", "FUSION_MCP_PROXY_LISTEN": "127.0.0.1:18082"}
	if err := run(func(name string) string { return environment[name] }); err == nil || !strings.Contains(err.Error(), "FUSION_MCP_ALLOW_PLAINTEXT") {
		t.Fatalf("run() error = %v", err)
	}
}
