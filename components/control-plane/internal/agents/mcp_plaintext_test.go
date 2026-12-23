package agentsservice

import (
	"encoding/json"
	"strings"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

func TestRenderedMCPEndpointFollowsEndpointPolicy(t *testing.T) {
	capability := automation.EnvironmentCapability{Kind: "mcp", Name: "tickets", Ref: "asset-1@1.0.0"}
	allow, strict := mcpendpoint.Policy{AllowPlaintext: true}, mcpendpoint.Policy{}
	render := func(url string) json.RawMessage {
		return json.RawMessage(`{"mcpServers":{"x":{"url":"` + url + `","headers":{"Authorization":"Bearer t"}}}}`)
	}
	for name, tc := range map[string]struct {
		policy mcpendpoint.Policy
		url    string
		ok     bool
	}{
		"https under strict":         {strict, "https://mcp.example.com/mcp", true},
		"http under strict":          {strict, "http://mcp.example.com/mcp", false},
		"private https under strict": {strict, "https://10.0.0.5/mcp", false},
		"http under default":         {allow, "http://mcp.internal.svc:8080/mcp", true},
		"placeholder survives":       {allow, "https://{{artifact.HOST}}/mcp", false},
	} {
		endpoint, ok := renderedMCPEndpoint(tc.policy, capability, render(tc.url))
		if ok != tc.ok || ok && (endpoint.URL != tc.url || endpoint.Name != "tickets") {
			t.Fatalf("%s: ok=%v endpoint=%#v", name, ok, endpoint)
		}
	}
}

func TestPlaintextCredentialsWriteOneEventWithoutValues(t *testing.T) {
	queue := eventQueueFixture(t)
	run := automation.Run{ID: "run-1", WorkspaceID: "w", DefinitionID: "first", CorrelationID: "corr"}
	endpoint := automation.MCPEndpoint{Ref: "asset-1@1.0.0", Name: "tickets", URL: "http://mcp.internal.svc/mcp", Headers: []automation.HTTPHeader{{Name: "Authorization", Value: "Bearer secret-value"}, {Name: "X-Tenant", Value: "docs"}}}
	queue.Service.recordPlaintextCredentials(t.Context(), run, endpoint)
	queue.Service.recordPlaintextCredentials(t.Context(), run, endpoint)
	events, err := queue.List(t.Context(), "w")
	if err != nil || len(events) != 1 || events[0].Type != EventMCPPlaintext {
		t.Fatalf("events=%v err=%v", events, err)
	}
	receipt, err := queue.Receipt(t.Context(), "w", "cowork", events[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(receipt.Event)
	if strings.Contains(string(raw), "secret-value") || strings.Contains(string(raw), "docs") || !strings.Contains(string(raw), `"headers":["Authorization"]`) {
		t.Fatalf("event leaks values or misses header names: %s", raw)
	}
}

func TestPlaintextCredentialsEventOnlyForHTTPWithCredentialHeaders(t *testing.T) {
	queue := eventQueueFixture(t)
	run := automation.Run{ID: "run-2", WorkspaceID: "w", DefinitionID: "first"}
	for _, endpoint := range []automation.MCPEndpoint{
		{Ref: "a@1.0.0", URL: "https://mcp.example.com", Headers: []automation.HTTPHeader{{Name: "Authorization", Value: "x"}}},
		{Ref: "b@1.0.0", URL: "http://mcp.internal.svc", Headers: []automation.HTTPHeader{{Name: "X-Tenant", Value: "x"}}},
		{Ref: "c@1.0.0", URL: "http://mcp.internal.svc"},
	} {
		queue.Service.recordPlaintextCredentials(t.Context(), run, endpoint)
	}
	(&Service{Agents: fixtureHubAgents{}}).recordPlaintextCredentials(t.Context(), run, automation.MCPEndpoint{URL: "http://x", Headers: []automation.HTTPHeader{{Name: "Authorization"}}})
	if events, err := queue.List(t.Context(), "w"); err != nil || len(events) != 0 {
		t.Fatalf("events=%v err=%v", events, err)
	}
}
