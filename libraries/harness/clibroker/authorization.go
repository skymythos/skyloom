package clibroker

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const AuthorizationRequiredEventType = "connector.authorization_required"
const AuthorizationRequiredPath = "/_fusion/authorization-required"

// AuthorizationRequired 只携带恢复授权所需的公开事实；身份由持有短租约的服务端补齐。
// CLI 通知中的 WorkspaceID、ConnectionID、Provider 必须为空，不能指定事件归属。
type AuthorizationRequired struct {
	WorkspaceID   string   `json:"workspaceId"`
	ConnectionID  string   `json:"connectionId,omitempty"`
	Provider      string   `json:"provider,omitempty"`
	ConnectorKind string   `json:"connectorKind,omitempty"`
	ConnectorID   string   `json:"connectorId,omitempty"`
	WaitID        string   `json:"waitId,omitempty"`
	WaitState     string   `json:"waitState,omitempty"`
	Reason        string   `json:"reason"`
	MissingScopes []string `json:"missingScopes,omitempty"`
}

func (a AuthorizationRequired) Valid() bool {
	return validAuthorizationValue(a.WorkspaceID, false) &&
		validAuthorizationValue(a.ConnectionID, true) &&
		validAuthorizationIdentifier(a.ConnectorID, true) &&
		validAuthorizationIdentifier(a.WaitID, true) &&
		validConnectorKind(a.ConnectorKind) &&
		validAuthorizationProvider(a.ConnectorKind, a.Provider) &&
		validWaitState(a.WaitState) &&
		a.validReason() &&
		validMissingScopes(a.MissingScopes)
}

func validConnectorKind(kind string) bool {
	switch kind {
	case "", "git", "lark", "tracker", "custom_mcp":
		return true
	default:
		return false
	}
}

var allowedProvidersByKind = map[string][]string{
	"":           {"lark", "feishu"},
	"lark":       {"lark", "feishu"},
	"git":        {"github", "gitlab", "gitea"},
	"tracker":    {"jira", "linear"},
	"custom_mcp": {"custom", "mcp"},
}

func validAuthorizationProvider(kind, provider string) bool {
	if provider == "" {
		return true
	}
	return slices.Contains(allowedProvidersByKind[kind], provider)
}

func validWaitState(state string) bool {
	switch state {
	case "", "pending", "authorized", "expired", "cancelled":
		return true
	default:
		return false
	}
}

func validAuthorizationIdentifier(value string, optional bool) bool {
	if !validAuthorizationValue(value, optional) {
		return false
	}
	if value == "" {
		return true
	}
	return !strings.ContainsAny(value, "/\\?# \t\r\n") && !strings.Contains(value, "://")
}

func (a AuthorizationRequired) validReason() bool {
	switch a.Reason {
	case "missing_scope", "application_scope_missing", "authorization_required", "connection_unavailable":
		return true
	default:
		return false
	}
}

func validMissingScopes(scopes []string) bool {
	if len(scopes) > 64 {
		return false
	}
	seen := make(map[string]bool, len(scopes))
	for _, scope := range scopes {
		if !validAuthorizationValue(scope, false) || seen[scope] || strings.ContainsFunc(scope, unicode.IsSpace) {
			return false
		}
		seen[scope] = true
	}
	return true
}

func validAuthorizationValue(value string, optional bool) bool {
	return (optional || value != "") && len(value) <= 256 && utf8.ValidString(value) &&
		strings.TrimSpace(value) == value && !strings.ContainsFunc(value, unicode.IsControl)
}
