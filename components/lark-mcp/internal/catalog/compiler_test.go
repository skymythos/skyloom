package catalog

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/runtimeext"
	mcpgatewayv1 "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCompileAndValidateAllShortcutTools(t *testing.T) {
	reg, err := Compile()
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	if len(reg.shortcuts) == 0 {
		t.Fatal("expected non-empty shortcuts")
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	totalBytes := 0
	var sawNestedSchema bool
	for _, sc := range reg.shortcuts {
		if excludedServices[sc.Service] || strings.HasPrefix(sc.ToolName, "lark_apps_") {
			t.Fatalf("excluded service leaked into catalog: %s (%s)", sc.Service, sc.ToolName)
		}
		if len(sc.Tool.Name) > 64 {
			t.Fatalf("tool name exceeds 64 chars: %s", sc.Tool.Name)
		}
		raw, err := json.Marshal(sc.Tool)
		if err != nil {
			t.Fatalf("marshal tool %s: %v", sc.ToolName, err)
		}
		totalBytes += len(raw)
		var schema map[string]any
		if err := json.Unmarshal(sc.Tool.InputSchema.(json.RawMessage), &schema); err != nil {
			t.Fatalf("unmarshal schema %s: %v", sc.ToolName, err)
		}
		props, _ := schema["properties"].(map[string]any)
		if _, ok := props["connection_id"]; !ok {
			t.Fatalf("missing connection_id on %s", sc.ToolName)
		}
		for _, stripped := range []string{"format", "json", "pretty", "quiet", "api_version", "as", "profile", "dry_run"} {
			if _, exists := props[stripped]; exists {
				t.Fatalf("stripped CLI flag %q leaked onto %s", stripped, sc.ToolName)
			}
		}
		for _, propVal := range props {
			pm, _ := propVal.(map[string]any)
			if pm["type"] != "object" && pm["type"] != "array" {
				continue
			}
			if _, hasNested := pm["properties"]; hasNested {
				sawNestedSchema = true
			}
		}
		srv.AddTool(sc.Tool, nil)
	}
	if !sawNestedSchema {
		t.Fatal("expected at least one shortcut to inline nested schema from PrintFlagSchema")
	}
	if len(reg.shortcuts) >= 1000 || totalBytes >= 2<<20 {
		t.Fatalf("full catalog exceeds gateway budget: count=%d bytes=%d", len(reg.shortcuts), totalBytes)
	}
}

func TestListToolsAdaptiveScopesCapAndSharedFence(t *testing.T) {
	reg, err := Compile()
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	allScopes := collectAllUserScopes(reg)
	discoverAll := reg.ListTools(runtimeext.CallContext{
		Mode:          mcpgatewayv1.LarkModeDiscover,
		AppUserScopes: allScopes,
	})
	runtimeDefault := reg.ListTools(runtimeext.CallContext{
		Mode:          mcpgatewayv1.LarkModeCall,
		AppUserScopes: allScopes,
	})
	if len(discoverAll) <= len(runtimeDefault) {
		t.Fatalf("expected discover (%d) to exceed runtime cap (%d)", len(discoverAll), len(runtimeDefault))
	}
	if len(runtimeDefault) > DefaultRuntimeCap {
		t.Fatalf("runtime default tool count = %d, want <= %d", len(runtimeDefault), DefaultRuntimeCap)
	}

	minimal := reg.ListTools(runtimeext.CallContext{
		Mode:          mcpgatewayv1.LarkModeDiscover,
		AppUserScopes: []string{"docx:document:readonly"},
	})
	for _, tool := range minimal {
		sc, ok := reg.Lookup(tool.Name)
		if !ok || len(sc.UserScopes) == 0 {
			continue
		}
		if !slices.Contains(sc.UserScopes, "docx:document:readonly") {
			t.Fatalf("tool %s exposed without matching AppUserScopes (%v)", tool.Name, sc.UserScopes)
		}
	}

	sharedTools := reg.ListTools(runtimeext.CallContext{
		Mode:          mcpgatewayv1.LarkModeCall,
		AppUserScopes: allScopes,
		Shared:        true,
	})
	for _, tool := range sharedTools {
		if tool.Name == ToolAPICall {
			t.Fatal("lark_api_call must not be exposed in shared group mode")
		}
		sc, ok := reg.Lookup(tool.Name)
		if !ok {
			continue
		}
		if !sc.ReadOnly || sc.Service != "im" {
			t.Fatalf("non-group-safe tool leaked into shared group mode: %s", tool.Name)
		}
	}
}

func collectAllUserScopes(reg *Registry) []string {
	seen := map[string]bool{}
	var out []string
	for _, sc := range reg.shortcuts {
		for _, scope := range sc.UserScopes {
			if !seen[scope] {
				seen[scope] = true
				out = append(out, scope)
			}
		}
	}
	return out
}
