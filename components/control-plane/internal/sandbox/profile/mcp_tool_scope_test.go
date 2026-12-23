package environmentconfig

import (
	"reflect"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
)

func TestAutomaticMCPToolScopePreservesMarketplaceDefaultAndPerToolPrecedence(t *testing.T) {
	market := assetlibrary.MCPAssetPolicy{
		Enabled: true, DefaultPolicy: "ask",
		ToolPolicies: map[string]assetlibrary.MCPToolExecutionPolicy{
			"allowed": "allow", "write": "allow", "destroy": "deny", "confirm": "ask",
		},
	}
	employee := map[string]string{"write": "ask", "destroy": "allow", "confirm": "allow", "unknown": "allow"}
	got := automaticMCPToolScope(nil, employee, market)
	if want := (mcpToolScope{allowed: []string{"allowed"}, restricted: true}); !reflect.DeepEqual(got, want) {
		t.Fatalf("default ask scope = %#v want %#v", got, want)
	}
	market.DefaultPolicy = "allow"
	got = automaticMCPToolScope(nil, employee, market)
	if want := (mcpToolScope{denied: []string{"confirm", "destroy", "write"}, restricted: true}); !reflect.DeepEqual(got, want) {
		t.Fatalf("default allow scope = %#v want %#v", got, want)
	}
	got = automaticMCPToolScope([]string{"allowed", "write"}, employee, market)
	if want := (mcpToolScope{allowed: []string{"allowed"}, restricted: true}); !reflect.DeepEqual(got, want) {
		t.Fatalf("allowlist scope = %#v want %#v", got, want)
	}
	if got := automaticMCPToolScope(nil, nil, assetlibrary.MCPAssetPolicy{Enabled: true}); !reflect.DeepEqual(got, mcpToolScope{}) {
		t.Fatalf("legacy scope = %#v", got)
	}
	if got := automaticMCPToolScope(nil, nil, assetlibrary.MCPAssetPolicy{}); got.allowed == nil || len(got.allowed) != 0 {
		t.Fatalf("disabled asset scope = %#v", got)
	}
}
