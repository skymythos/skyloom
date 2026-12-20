package agentbotv1

import (
	"encoding/json"
	"testing"
)

func sessionToolsFixture() SessionTools {
	return SessionTools{Version: SessionToolsVersion, Tools: []string{SessionToolPresentUI, SessionToolSkillRead}, Authorization: MCPServer{
		Name: SessionToolsAuthorizationServerName, URL: "https://platform.example/internal/session/lease",
		Headers: []HTTPHeader{{Name: "Authorization", Value: "Bearer test-lease"}},
	}}
}

// 平台许可不能被扩展为任意工具或本机命令；畸形声明须在执行前拒绝。
func TestSessionToolsRejectsExpandedAuthority(t *testing.T) {
	tests := []struct {
		name   string
		change func(*SessionTools)
	}{
		{"unknown protocol", func(v *SessionTools) { v.Version = 99 }},
		{"empty tools", func(v *SessionTools) { v.Tools = nil }},
		{"unknown tool", func(v *SessionTools) { v.Tools = []string{"shell_execute__v1"} }},
		{"duplicate tool", func(v *SessionTools) { v.Tools[1] = v.Tools[0] }},
		{"wrong endpoint", func(v *SessionTools) { v.Authorization.Name = "skymythos-platform" }},
		{"stdio endpoint", func(v *SessionTools) { v.Authorization.Type = "stdio" }},
		{"injected command", func(v *SessionTools) { v.Authorization.Command = "shell" }},
		{"injected arguments", func(v *SessionTools) { v.Authorization.Args = []string{"unsafe"} }},
		{"injected environment", func(v *SessionTools) { v.Authorization.Env = map[string]string{"KEY": "value"} }},
		{"asset endpoint", func(v *SessionTools) { v.Authorization.CapabilityID = "asset" }},
		{"invalid URL", func(v *SessionTools) { v.Authorization.URL = "://bad" }},
		{"missing host", func(v *SessionTools) { v.Authorization.URL = "http:/path" }},
		{"URL userinfo", func(v *SessionTools) { v.Authorization.URL = "https://user:pass@host/mcp" }},
		{"URL query", func(v *SessionTools) { v.Authorization.URL += "?token=lease" }},
		{"URL fragment", func(v *SessionTools) { v.Authorization.URL += "#fragment" }},
		{"missing bearer", func(v *SessionTools) { v.Authorization.Headers = nil }},
		{"empty bearer", func(v *SessionTools) { v.Authorization.Headers[0].Value = "Bearer " }},
		{"duplicate header", func(v *SessionTools) {
			v.Authorization.Headers = append(v.Authorization.Headers, HTTPHeader{Name: "authorization", Value: "Bearer second"})
		}},
		{"header injection", func(v *SessionTools) { v.Authorization.Headers[0].Value += "\r\nInjected: value" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value := sessionToolsFixture()
			test.change(&value)
			if ValidSessionTools(&value) {
				t.Fatal("expanded session tool authority was accepted")
			}
		})
	}
}

func TestSessionToolsRoundTripPreservesExplicitOptIn(t *testing.T) {
	if ValidSessionTools(nil) {
		t.Fatal("missing grant cannot enable local tools")
	}
	grant := sessionToolsFixture()
	raw, err := json.Marshal(RunRequest{SessionTools: &grant})
	if err != nil {
		t.Fatal(err)
	}
	var decoded RunRequest
	if err = json.Unmarshal(raw, &decoded); err != nil || !ValidSessionTools(decoded.SessionTools) {
		t.Fatal("session tool grant did not survive native request transport")
	}
	if err = json.Unmarshal([]byte(`{"workspaceId":"workspace"}`), &decoded); err != nil {
		t.Fatal(err)
	}
	var legacy RunRequest
	if err = json.Unmarshal([]byte(`{"workspaceId":"workspace"}`), &legacy); err != nil || legacy.SessionTools != nil {
		t.Fatal("legacy request unexpectedly enabled local tools")
	}
}

func TestSessionToolsProjectVersionBounds(t *testing.T) {
	grant := sessionToolsFixture()
	grant.Tools = append(grant.Tools, SessionToolProjectThreadGet)
	if ValidSessionTools(&grant) {
		t.Fatal("v1 accepted a project tool")
	}
	grant.Version = SessionToolsProjectVersion
	grant.Tools = []string{SessionToolPresentUI, SessionToolSkillRead, SessionToolAskUser,
		SessionToolProjectMemoryRecall, SessionToolProjectMemoryRemember, SessionToolProjectThreadGet,
		SessionToolProjectThreadDeliveryGet, SessionToolProjectThreadDeliveryCapture, SessionToolProjectThreadReview}
	if !ValidSessionTools(&grant) {
		t.Fatal("v2 rejected its complete tool set")
	}
	grant.Tools = append(grant.Tools, SessionToolProjectThreadReview)
	if ValidSessionTools(&grant) {
		t.Fatal("v2 accepted excessive or duplicate tools")
	}
}

func TestBrowserVersionRetainsDispatchCompatibility(t *testing.T) {
	grant := &SessionTools{Version: SessionToolsBrowserVersion, Tools: []string{SessionToolBrowser, SessionToolProjectThreadDispatch}, Authorization: MCPServer{Name: SessionToolsAuthorizationServerName, URL: "https://example.test/mcp", Headers: []HTTPHeader{{Name: "Authorization", Value: "Bearer token"}}}, Dispatch: &ProjectDispatchAuthority{OrganizationID: "org", UserID: "user", WorkspaceID: "workspace", ProjectID: "project", ParentConversationID: "conversation", Epoch: 1}}
	if !ValidSessionTools(grant) {
		t.Fatal("v4 dispatch grant rejected")
	}
	grant.Version = SessionToolsDispatchVersion
	if ValidSessionTools(grant) {
		t.Fatal("old version accepted browser tool")
	}
}
