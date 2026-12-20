package agentbotv1

import (
	"strings"
	"testing"
)

func TestValidateLarkCLIConnectionsRejectsUnsafeLeaseMetadata(t *testing.T) {
	valid := LarkCLIConnection{ID: "connection", Provider: "feishu", AppID: "app", ExternalSubject: "subject", ExternalTenantID: "tenant", URL: "https://control.example/internal/v1/agent-cli/lease", Token: "lease-token", GrantedScopes: []string{"im:message"}}
	if err := ValidateLarkCLIConnections([]LarkCLIConnection{valid}); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*LarkCLIConnection){
		func(c *LarkCLIConnection) { c.URL = "https://evil.example/path?token=1" },
		func(c *LarkCLIConnection) { c.URL = "https://user:pass@control.example/path" },
		func(c *LarkCLIConnection) { c.Provider = "external" },
		func(c *LarkCLIConnection) { c.Token = "" },
		func(c *LarkCLIConnection) { c.GrantedScopes = []string{"im:message", "im:message"} },
	} {
		copy := valid
		change(&copy)
		if err := ValidateLarkCLIConnections([]LarkCLIConnection{copy}); err == nil {
			t.Fatalf("unsafe lease accepted: %+v", copy)
		}
	}
	if err := ValidateLarkCLIConnections([]LarkCLIConnection{valid, valid}); err == nil {
		t.Fatal("duplicate connection accepted")
	}
}

func TestLarkCLIConnectionSummaryExcludesLeaseSecrets(t *testing.T) {
	summary := LarkCLIConnectionSummary([]LarkCLIConnection{{ID: "connection", Provider: "lark", ExternalTenantID: "tenant", URL: "https://control.example/lease", Token: "private-token", GrantedScopes: []string{"scope"}}})
	if !strings.Contains(summary, "connection") || !strings.Contains(summary, "tenant") || strings.Contains(summary, "private-token") || strings.Contains(summary, "control.example") {
		t.Fatalf("unsafe CLI connection summary: %s", summary)
	}
}

func TestLarkAuthorizationGuidanceWithBaseURL(t *testing.T) {
	rel := LarkCLIAuthorizationGuidance("ws 1")
	if !strings.Contains(rel, "[前往授权](/w/ws%201/connectors?type=enterprise)") {
		t.Fatalf("expected relative path in fallback guidance, got %q", rel)
	}
	if !strings.Contains(rel, "「连接器」") || !strings.Contains(rel, "「允许 Agent 使用内置飞书/Lark 工具」") {
		t.Fatalf("expected updated guidance labels, got %q", rel)
	}
	if strings.Contains(rel, "连接与授权") || strings.Contains(rel, "允许 Agent 使用 Lark CLI") {
		t.Fatalf("unexpected legacy guidance labels in %q", rel)
	}

	abs := LarkAuthorizationGuidanceWithBaseURL("https://console.example.com///", "ws-1")
	if !strings.Contains(abs, "[前往授权](https://console.example.com/w/ws-1/connectors?type=enterprise)") {
		t.Fatalf("expected full URL in guidance, got %q", abs)
	}
}
