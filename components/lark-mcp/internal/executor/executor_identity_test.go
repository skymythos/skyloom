package executor

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/runtimeext"
	mcpgatewayv1 "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestBotIdentityHelpers(t *testing.T) {
	botCtx := runtimeext.CallContext{
		IdentityMode:        mcpgatewayv1.LarkIdentityBot,
		Provider:            "feishu",
		AppID:               "cli_agent_bot",
		TenantAccessToken:   "tat-secret-value",
		BoundExternalChatID: "oc_bound_group",
	}
	if got := identityFlagValue(botCtx); got != "bot" {
		t.Fatalf("identityFlagValue = %q, want bot", got)
	}
	access := proxyAccessForCall(botCtx)
	if access.Token != "tat-secret-value" || access.BoundChatID != "oc_bound_group" || access.Shared {
		t.Fatalf("unexpected bot proxy access: %+v", access)
	}
	if res := ensureBotOrUserAuthorized(botCtx); res != nil {
		t.Fatalf("expected authorized bot context, got %+v", res)
	}
	if code := permissionErrorCode(botCtx); code != "lark_bot_permission_required" {
		t.Fatalf("permissionErrorCode = %q", code)
	}
	if got := redactSecrets("token=tat-secret-value", botCtx); got != "token=[REDACTED]" {
		t.Fatalf("redactSecrets failed: %q", got)
	}
	rawArgs, errMsg := buildRawAPICLIArgs(apiCallArgs{Method: "GET", Path: "/open-apis/docx/v1/documents/d1"}, identityFlagValue(botCtx))
	if errMsg != "" {
		t.Fatalf("buildRawAPICLIArgs error: %s", errMsg)
	}
	foundAsBot := false
	for i := 0; i+1 < len(rawArgs); i++ {
		if rawArgs[i] == "--as" && rawArgs[i+1] == "bot" {
			foundAsBot = true
			break
		}
	}
	if !foundAsBot {
		t.Fatalf("expected --as bot in argv, got %v", rawArgs)
	}
}
