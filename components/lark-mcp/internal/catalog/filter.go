package catalog

import (
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/runtimeext"
	mcpgatewayv1 "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (r *Registry) ListTools(callCtx runtimeext.CallContext) []*mcp.Tool {
	appScopes := makeScopeSet(callCtx.AppUserScopes)
	deniedSet := makeScopeSet(callCtx.DeniedTools)
	var allowedSet map[string]bool
	if callCtx.HasAllowedToolsFilter {
		allowedSet = makeScopeSet(callCtx.AllowedTools)
	}
	selected := make([]*mcp.Tool, 0, DefaultRuntimeCap)
	for _, meta := range r.metaTools {
		if metaToolVisible(meta.Name, callCtx.Shared, deniedSet, allowedSet, callCtx.HasAllowedToolsFilter) {
			copyTool := *meta
			selected = append(selected, &copyTool)
		}
	}
	applyCap := callCtx.Mode != mcpgatewayv1.LarkModeDiscover && !callCtx.HasAllowedToolsFilter && !callCtx.Shared
	for _, sc := range r.shortcuts {
		if !toolPermittedByContext(sc, appScopes, callCtx.Shared, deniedSet, allowedSet, callCtx.HasAllowedToolsFilter) {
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

func metaToolVisible(name string, shared bool, deniedSet, allowedSet map[string]bool, hasAllowed bool) bool {
	if (shared && name == ToolAPICall) || deniedSet[name] {
		return false
	}
	return !hasAllowed || allowedSet[name]
}

func (r *Registry) AllowToolCall(name string, callCtx runtimeext.CallContext) bool {
	if callCtx.Shared && name == ToolAPICall {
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
	return toolPermittedByContext(sc, makeScopeSet(callCtx.AppUserScopes), callCtx.Shared, nil, nil, false)
}

func isMetaToolName(name string) bool {
	switch name {
	case ToolConnectionsList, ToolSkillRead, ToolAPISchema, ToolAPICall:
		return true
	default:
		return false
	}
}

func toolPermittedByContext(sc CompiledShortcut, appScopes map[string]bool, shared bool, deniedSet, allowedSet map[string]bool, hasAllowed bool) bool {
	if deniedSet[sc.ToolName] {
		return false
	}
	if hasAllowed && !allowedSet[sc.ToolName] {
		return false
	}
	if shared && !sharedGroupSafeShortcut(sc) {
		return false
	}
	if len(sc.UserScopes) == 0 {
		return true
	}
	if len(appScopes) == 0 {
		return false
	}
	for _, requiredScope := range sc.UserScopes {
		if !appScopes[requiredScope] {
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
