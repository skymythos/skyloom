package mcpgateway

import (
	"encoding/json"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestSourceTransportRoundTripAndGatewayRequirement(t *testing.T) {
	for _, kind := range []string{"", "remote_mcp"} {
		for _, mode := range []string{"", "auto", "streamable-http", "sse"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				source := api.Source{Type: kind, URL: "https://tools.example.test/mcp", Transport: mode}
				raw, err := json.Marshal(Definition{Servers: map[string]api.Source{"tools": source}})
				if err != nil {
					t.Fatal(err)
				}
				name, parsed, err := ParseSource(raw)
				if err != nil || name != "tools" || parsed.Transport != mode || parsed.Type != "remote_mcp" || parsed.Auth.Type != "none" {
					t.Fatalf("name=%s source=%+v err=%v", name, parsed, err)
				}
				if got, want := RequiresGateway(raw), kind != "" || mode != ""; got != want {
					t.Fatalf("RequiresGateway=%v want %v", got, want)
				}
				encoded, err := json.Marshal(parsed)
				if err != nil {
					t.Fatal(err)
				}
				var restored api.Source
				if err := json.Unmarshal(encoded, &restored); err != nil || restored.Transport != mode {
					t.Fatalf("restored=%+v err=%v", restored, err)
				}
			})
		}
	}
}

func TestSourceCompatibilityAndInvalidDefinitions(t *testing.T) {
	for _, raw := range []string{`{`, `{}`, `{"mcpServers":{}}`, `{"mcpServers":{"a":{},"b":{}}}`} {
		if _, _, err := ParseSource(json.RawMessage(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
		if !RequiresGateway(json.RawMessage(raw)) {
			t.Fatalf("invalid definition bypasses gateway: %s", raw)
		}
	}
	raw := json.RawMessage(`{"mcpServers":{"old":{"url":"https://tools.example.test","headers":{"Authorization":"Bearer token"}}}}`)
	_, source, err := ParseSource(raw)
	if err != nil || source.Auth.Type != "header" || RequiresGateway(raw) {
		t.Fatalf("source=%+v err=%v", source, err)
	}
	queryRaw := json.RawMessage(`{"mcpServers":{"tools":{"url":"https://tools.example.test","auth":{"type":"query"},"query":{"api_key":"{{artifact.TOKEN}}"}}}}`)
	_, querySource, err := ParseSource(queryRaw)
	if err != nil || querySource.Auth.Type != "query" || querySource.Query["api_key"] != "{{artifact.TOKEN}}" || !RequiresGateway(queryRaw) {
		t.Fatalf("query source=%+v err=%v", querySource, err)
	}
	for _, extra := range []string{`"auth":{"type":"oauth"}`, `"auth":{"type":"query"}`, `"query":{"api_key":"{{artifact.TOKEN}}"}`, `"document":"openapi: 3.1.0"`, `"documentUrl":"https://tools.example.test/api"`, `"allowedTools":[]`} {
		if !RequiresGateway(json.RawMessage(`{"mcpServers":{"tools":{"url":"https://tools.example.test",` + extra + `}}}`)) {
			t.Fatalf("missing gateway requirement: %s", extra)
		}
	}
}

func TestRuntimeContentDropsUpstreamTransport(t *testing.T) {
	raw, err := RuntimeContent("tools", api.Prepared{URL: "https://gateway.example.test/mcp/connection", Headers: map[string]string{"Authorization": "Bearer lease"}})
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]map[string]map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	server := value["mcpServers"]["tools"]
	if len(server) != 2 || server["url"] != "https://gateway.example.test/mcp/connection" || server["transport"] != nil {
		t.Fatalf("runtime=%s", raw)
	}
}
