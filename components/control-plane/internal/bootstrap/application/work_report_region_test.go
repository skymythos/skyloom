package application

import (
	"encoding/json"
	"strings"
	"testing"

	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
)

func TestLegacyRoleReportRegionRejectsRetiredRoleBotAndKeepsPlatformDefault(t *testing.T) {
	t.Parallel()
	r := &workReports{auto: &roleAutoRuntime{}}
	if _, err := r.sourceAPIDomain(t.Context(), groups.InvocationSource{ManagedAgentID: "role-bot"}); err == nil {
		t.Fatal("retired role bot source should be rejected")
	}
	if domain, err := r.sourceAPIDomain(t.Context(), groups.InvocationSource{}); err != nil || domain != "https://open.larksuite.com" {
		t.Fatal(domain, err)
	}
	if domain, err := r.sourceAPIDomain(t.Context(), groups.InvocationSource{Issuer: "https://open.feishu.cn"}); err != nil || domain != "https://open.feishu.cn" {
		t.Fatal("frozen region changed", domain, err)
	}
}

func TestLarkReportRegionIsFrozenByInstallation(t *testing.T) {
	t.Parallel()
	raw := json.RawMessage(`{"mcpServers":{"lark":{"url":"https://mcp.example.com/mcp?tokenMode=user_access_token&domain=https%3A%2F%2Fopen.larksuite.com"}}}`)
	for _, domain := range []string{"https://open.feishu.cn", "https://open.larksuite.com", ""} {
		result, err := reportRegionalConfiguration(raw, domain)
		if err != nil || !strings.Contains(string(result), "tokenMode=user_access_token") {
			t.Fatal(string(result), err)
		}
	}
	if _, err := reportRegionalConfiguration(raw, "https://untrusted.example.com"); err == nil {
		t.Fatal("untrusted API domain admitted")
	}
	if _, err := reportRegionalConfiguration(json.RawMessage(`{}`), "https://open.feishu.cn"); err == nil {
		t.Fatal("ambiguous configuration admitted")
	}
}
