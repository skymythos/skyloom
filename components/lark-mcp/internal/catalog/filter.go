package catalog

import (
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/runtimeext"
	mcpgatewayv1 "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (r *Registry) ListTools(callCtx runtimeext.CallContext) []*mcp.Tool {
	deniedSet := makeScopeSet(callCtx.DeniedTools)
	var allowedSet map[string]bool
	if callCtx.HasAllowedToolsFilter {
		allowedSet = makeScopeSet(callCtx.AllowedTools)
	}
	selected := make([]*mcp.Tool, 0, DefaultRuntimeCap)
	for _, meta := range r.metaTools {
		if metaToolVisible(meta.Name, callCtx, deniedSet, allowedSet) {
			copyTool := *meta
			selected = append(selected, &copyTool)
		}
	}
	applyCap := callCtx.Mode != mcpgatewayv1.LarkModeDiscover && !callCtx.HasAllowedToolsFilter && !callCtx.Shared
	for _, sc := range r.shortcuts {
		if !toolPermittedForCallContext(sc, callCtx, deniedSet, allowedSet) {
			continue
		}
		if applyCap && len(selected) >= DefaultRuntimeCap {
			break
		}
		copyTool := *sc.Tool
		selected = append(selected, &copyTool)
	}
	return selected
}

func metaToolVisible(name string, callCtx runtimeext.CallContext, deniedSet, allowedSet map[string]bool) bool {
	if (callCtx.Shared && name == ToolAPICall) || (callCtx.IsBotIdentity() && name == ToolConnectionsList) || deniedSet[name] {
		return false
	}
	return !callCtx.HasAllowedToolsFilter || allowedSet[name]
}

func (r *Registry) AllowToolCall(name string, callCtx runtimeext.CallContext) bool {
	if (callCtx.Shared && name == ToolAPICall) || (callCtx.IsBotIdentity() && name == ToolConnectionsList) {
		return false
	}
	if slices.Contains(callCtx.DeniedTools, name) {
		return false
	}
	if callCtx.HasAllowedToolsFilter && !slices.Contains(callCtx.AllowedTools, name) {
		return false
	}
	if isMetaToolName(name) {
		return true
	}
	sc, ok := r.byName[name]
	if !ok {
		return false
	}
	return toolPermittedForCallContext(sc, callCtx, nil, nil)
}

func isMetaToolName(name string) bool {
	switch name {
	case ToolConnectionsList, ToolSkillRead, ToolAPISchema, ToolAPICall:
		return true
	default:
		return false
	}
}

func toolPermittedForCallContext(sc CompiledShortcut, callCtx runtimeext.CallContext, deniedSet, allowedSet map[string]bool) bool {
	if deniedSet[sc.ToolName] {
		return false
	}
	if callCtx.HasAllowedToolsFilter && !allowedSet[sc.ToolName] {
		return false
	}
	if callCtx.IsBotIdentity() {
		return botToolPermitted(sc, callCtx)
	}
	if !sc.SupportsUser {
		return false
	}
	if callCtx.Shared && !sharedGroupSafeShortcut(sc) {
		return false
	}
	return scopesSatisfied(sc.UserScopes, makeScopeSet(callCtx.AppUserScopes))
}

func botToolPermitted(sc CompiledShortcut, callCtx runtimeext.CallContext) bool {
	if !sc.SupportsBot {
		return false
	}
	if !callCtx.AppScopesIntrospected {
		return true
	}
	return scopesSatisfied(sc.BotScopes, makeScopeSet(callCtx.AppTenantScopes))
}

func scopesSatisfied(required []string, granted map[string]bool) bool {
	if len(required) == 0 {
		return true
	}
	if len(granted) == 0 {
		return false
	}
	for _, scope := range required {
		if !granted[scope] {
			return false
		}
	}
	return true
}

func sharedGroupSafeShortcut(sc CompiledShortcut) bool {
	if !sc.ReadOnly || sc.Service != "im" {
		return false
	}
	switch sc.Command {
	case "+chat-messages-list", "+messages-search", "+messages-mget", "+threads-messages-list":
		return true
	default:
		return false
	}
}

func makeScopeSet(values []string) map[string]bool {
	if len(values) == 0 {
		return nil
	}
	set := make(map[string]bool, len(values))
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			set[trimmed] = true
		}
	}
	return set
}
