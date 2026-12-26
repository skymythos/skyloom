package catalog

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/runtimeext"
	mcpgatewayv1 "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestListToolsBotIdentityModesAndIntrospectionFallback(t *testing.T) {
	reg, err := Compile()
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	botTools := reg.ListTools(runtimeext.CallContext{
		Mode:                  mcpgatewayv1.LarkModeCall,
		IdentityMode:          mcpgatewayv1.LarkIdentityBot,
		AppScopesIntrospected: false,
	})
	if len(botTools) == 0 {
		t.Fatal("expected bot tools when app scopes are not introspected")
	}
	for _, tool := range botTools {
		if tool.Name == ToolConnectionsList {
			t.Fatal("lark_connections_list must be hidden in bot mode")
		}
		sc, ok := reg.Lookup(tool.Name)
		if ok && !sc.SupportsBot {
			t.Fatalf("user-only tool leaked into bot mode: %s", tool.Name)
		}
	}
	if reg.AllowToolCall(ToolConnectionsList, runtimeext.CallContext{IdentityMode: mcpgatewayv1.LarkIdentityBot}) {
		t.Fatal("lark_connections_list call must be denied in bot mode")
	}

	scopedBotTools := reg.ListTools(runtimeext.CallContext{
		Mode:                  mcpgatewayv1.LarkModeDiscover,
		IdentityMode:          mcpgatewayv1.LarkIdentityBot,
		AppScopesIntrospected: true,
		AppTenantScopes:       []string{"im:message:send_as_bot"},
	})
	for _, tool := range scopedBotTools {
		sc, ok := reg.Lookup(tool.Name)
		if !ok {
			continue
		}
		if !sc.SupportsBot {
			t.Fatalf("non-bot tool leaked into scoped bot discover: %s", tool.Name)
		}
		if !scopesSatisfied(sc.BotScopes, map[string]bool{"im:message:send_as_bot": true}) {
			t.Fatalf("tool %s requires bot scopes %v outside granted tenant scopes", tool.Name, sc.BotScopes)
		}
	}

	userDiscover := reg.ListTools(runtimeext.CallContext{
		Mode:          mcpgatewayv1.LarkModeDiscover,
		AppUserScopes: []string{"docx:document:readonly"},
	})
	for _, tool := range userDiscover {
		if sc, ok := reg.Lookup(tool.Name); ok && !sc.SupportsUser {
			t.Fatalf("bot-only tool %s leaked into user discover", tool.Name)
		}
	}
}
