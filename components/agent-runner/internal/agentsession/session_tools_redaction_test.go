package agentsession

import (
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// 容量准入前仍可能携带探针凭据，启动错误也必须脱敏而非只保护原生 MCP 列表。
func TestSessionToolsAuthorizationIsRedactedBeforeAdmission(t *testing.T) {
	t.Parallel()
	request := native.RunRequest{SessionTools: &native.SessionTools{Authorization: native.MCPServer{
		Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer private-session-probe"}},
	}}}
	result := redact("request failed: Bearer private-session-probe / private-session-probe", requestSecrets(request))
	if strings.Contains(result, "private-session-probe") {
		t.Fatal("session authorization leaked from a startup diagnostic")
	}
}
