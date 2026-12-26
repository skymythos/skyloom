package executor

import (
	"encoding/json"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/runtimeext"
	cliapi "github.com/SkyMythos-ai/fusion-harness/libraries/im/larkcli"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func identityFlagValue(callCtx runtimeext.CallContext) string {
	if callCtx.IsBotIdentity() {
		return "bot"
	}
	return "user"
}

func proxyAccessForCall(callCtx runtimeext.CallContext) cliapi.Access {
	if callCtx.IsBotIdentity() {
		return cliapi.Access{
			Provider:    callCtx.Provider,
			Token:       callCtx.TenantAccessToken,
			BoundChatID: callCtx.BoundExternalChatID,
			Shared:      false,
		}
	}
	return cliapi.Access{
		Provider:    callCtx.Provider,
		Token:       callCtx.UserAccessToken,
		GroupChatID: callCtx.GroupChatID,
		Shared:      callCtx.Shared,
	}
}

func ensureBotOrUserAuthorized(callCtx runtimeext.CallContext) *mcp.CallToolResult {
	if callCtx.IsBotIdentity() {
		if strings.TrimSpace(callCtx.TenantAccessToken) != "" && strings.TrimSpace(callCtx.AppID) != "" {
			return nil
		}
		payload := authRequiredPayload{
			Error:                 "lark_bot_authorization_required",
			Reason:                callCtx.AuthRequiredReason,
			AuthorizationGuidance: callCtx.AuthorizationGuidance,
		}
		raw, _ := json.MarshalIndent(payload, "", "  ")
		return textResult(string(raw), true)
	}
	if strings.TrimSpace(callCtx.UserAccessToken) != "" && strings.TrimSpace(callCtx.AppID) != "" {
		return nil
	}
	payload := authRequiredPayload{
		Error:                 "lark_authorization_required",
		Reason:                callCtx.AuthRequiredReason,
		Connections:           callCtx.Connections,
		AuthorizationGuidance: callCtx.AuthorizationGuidance,
	}
	raw, _ := json.MarshalIndent(payload, "", "  ")
	return textResult(string(raw), true)
}

func permissionErrorCode(callCtx runtimeext.CallContext) string {
	if callCtx.IsBotIdentity() {
		return "lark_bot_permission_required"
	}
	return "lark_permission_required"
}

func authErrorCode(callCtx runtimeext.CallContext) string {
	if callCtx.IsBotIdentity() {
		return "lark_bot_authentication_required"
	}
	return "lark_authentication_required"
}
