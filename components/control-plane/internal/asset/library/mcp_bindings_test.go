package assetlibrary_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

func TestMCPStructuredBindingsAndOAuthApplicationConfig(t *testing.T) {
	for _, server := range []string{
		`{"url":"https://example.test","auth":{"type":"header"},"parameterBindings":{"headers":{"Authorization":{"kind":"literal","value":"{{env.NOT_A_REFERENCE}}"}}}}`,
		`{"url":"https://example.test","auth":{"type":"query"},"parameterBindings":{"query":{"api_key":{"kind":"envRef","key":"WEATHER_MCP_API_KEY"}}}}`,
		`{"url":"https://example.test","auth":{"type":"oauth","oauth":{"clientId":"shared-app","clientSecret":"fixed-app-secret","scopes":["read"]}}}`,
		`{"url":"https://example.test","auth":{"type":"oauth","oauth":{}}}`,
	} {
		raw := json.RawMessage(`{"mcpServers":{"weather-mcp":` + server + `}}`)
		if err := assetlibrary.ValidateMCPContent(raw, mcpendpoint.Policy{}); err != nil {
			t.Fatalf("valid source rejected %s %v", server, err)
		}
		keys, err := assetlibrary.MCPArtifactKeys(raw)
		if err != nil || len(keys) != 0 {
			t.Fatalf("typed value treated as legacy reference %v %v", keys, err)
		}
	}
	for _, server := range []string{
		`{"url":"https://example.test","auth":{"type":"none"},"parameterBindings":{"headers":{"X-Key":{"kind":"envRef","key":"WEATHER_MCP_KEY"}}}}`,
		`{"url":"https://example.test","auth":{"type":"header"},"parameterBindings":{"headers":{"X-Key":{"kind":"envRef","key":"GITHUB_MCP_KEY"}}}}`,
		`{"url":"https://example.test","auth":{"type":"header"},"headers":{"X-Key":"old"},"parameterBindings":{"headers":{"X-Key":{"kind":"literal","value":"new"}}}}`,
		`{"url":"https://example.test","auth":{"type":"header"},"parameterBindings":{"headers":{"X-Key":{"kind":"envRef","key":"WEATHER_MCP_"}}}}`,
		`{"url":"https://example.test","auth":{"type":"query"},"parameterBindings":{"query":{"key":{"kind":"literal","value":"ok","key":"MIXED"}}}}`,
	} {
		raw := json.RawMessage(`{"mcpServers":{"weather-mcp":` + server + `}}`)
		if err := assetlibrary.ValidateMCPContent(raw, mcpendpoint.Policy{}); !errors.Is(err, assetlibrary.ErrInvalid) {
			t.Fatalf("invalid accepted %s %v", server, err)
		}
	}
}

func TestLocalMCPStructuredEnvironmentPreservesStaticLockShape(t *testing.T) {
	raw := json.RawMessage(`{"mcpServers":{"tools":{"type":"local_mcp","url":"","command":"node","auth":{"type":"none"},"parameterBindings":{"env":{"TOKEN":{"kind":"envRef","key":"TOOLS_TOKEN"}},"args":[{"kind":"literal","value":"server.js"}]}}}}`)
	if err := assetlibrary.ValidateMCPContent(raw, mcpendpoint.Policy{}); err != nil {
		t.Fatal(err)
	}
	resolved, err := assetlibrary.ParseRemoteMCP(raw)
	if err != nil {
		t.Fatal(err)
	}
	if keys := resolved.Source.EnvironmentKeys(); len(keys) != 1 || keys[0] != "TOKEN" {
		t.Fatalf("static keys %v", keys)
	}
	if args := resolved.Source.StaticArguments(); len(args) != 1 || args[0] != "server.js" {
		t.Fatalf("static argv %v", args)
	}
	invalid := strings.Replace(string(raw), `{"kind":"literal","value":"server.js"}`, `{"kind":"envRef","key":"TOOLS_ARGUMENT"}`, 1)
	if err = assetlibrary.ValidateMCPContent(json.RawMessage(invalid), mcpendpoint.Policy{}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("dynamic argv accepted: %v", err)
	}
}
