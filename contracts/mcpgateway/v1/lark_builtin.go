package mcpgateway

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	AuthTypeEnterpriseConnector  = "enterprise_connector"
	BuiltinLarkPath              = "/internal/v1/builtin-mcp-lark"
	LarkFileBridgePath           = "/internal/v1/lark-file-bridge"
	LarkSharedGroupPurposePrefix = "lark-shared-group:"
	LarkContextHeader            = "X-Fusion-Lark-Context"
	LarkModeDiscover             = "discover"
	LarkModeCall                 = "call"
)

type BuiltinLarkRequest struct {
	Mode          string              `json:"mode"`
	AssetID       string              `json:"assetId"`
	OwnerUserID   string              `json:"ownerUserId,omitempty"`
	WorkspaceID   string              `json:"workspaceId,omitempty"`
	EnvironmentID string              `json:"environmentId,omitempty"`
	Purpose       string              `json:"purpose,omitempty"`
	ToolName      string              `json:"toolName,omitempty"`
	ConnectionID  string              `json:"connectionId,omitempty"`
	ManagedCall   *ManagedToolCall    `json:"managedCall,omitempty"`
	Caller        *LarkCallerIdentity `json:"caller,omitempty"`
}

type BuiltinLarkConnectionSummary struct {
	ID               string   `json:"id"`
	Provider         string   `json:"provider"`
	AppID            string   `json:"appId"`
	ExternalSubject  string   `json:"externalSubject"`
	ExternalTenantID string   `json:"externalTenantId"`
	GrantedScopes    []string `json:"grantedScopes,omitempty"`
	Ready            bool     `json:"ready"`
	Active           bool     `json:"active"`
}

type BuiltinLarkGrant struct {
	Enabled               bool                           `json:"enabled"`
	ManagedCallAllowed    bool                           `json:"managedCallAllowed,omitempty"`
	AllowedTools          []string                       `json:"allowedTools,omitempty"`
	DeniedTools           []string                       `json:"deniedTools,omitempty"`
	IdentityMode          string                         `json:"identityMode,omitempty"`
	Provider              string                         `json:"provider,omitempty"`
	AppID                 string                         `json:"appId,omitempty"`
	AppUserScopes         []string                       `json:"appUserScopes,omitempty"`
	AppTenantScopes       []string                       `json:"appTenantScopes,omitempty"`
	AppScopesIntrospected bool                           `json:"appScopesIntrospected,omitempty"`
	WorkspaceID           string                         `json:"workspaceId,omitempty"`
	OwnerUserID           string                         `json:"ownerUserId,omitempty"`
	Shared                bool                           `json:"shared,omitempty"`
	GroupChatID           string                         `json:"groupChatId,omitempty"`
	BoundExternalChatID   string                         `json:"boundExternalChatId,omitempty"`
	ExternalTenantID      string                         `json:"externalTenantId,omitempty"`
	SelectedConnectionID  string                         `json:"selectedConnectionId,omitempty"`
	UserAccessToken       string                         `json:"userAccessToken,omitempty"`
	TenantAccessToken     string                         `json:"tenantAccessToken,omitempty"`
	GrantedScopes         []string                       `json:"grantedScopes,omitempty"`
	Connections           []BuiltinLarkConnectionSummary `json:"connections,omitempty"`
	AuthorizationGuidance string                         `json:"authorizationGuidance,omitempty"`
	FileBridgeURL         string                         `json:"fileBridgeUrl,omitempty"`
	FileBridgeToken       string                         `json:"fileBridgeToken,omitempty"`
	AuthRequiredReason    string                         `json:"authRequiredReason,omitempty"`
	MissingScopes         []string                       `json:"missingScopes,omitempty"`
	Caller                *LarkCallerIdentity            `json:"caller,omitempty"`
}

func FormatLarkSharedGroupPurpose(provider, tenantID, groupChatID string) string {
	provider = strings.TrimSpace(provider)
	tenantID = strings.TrimSpace(tenantID)
	groupChatID = strings.TrimSpace(groupChatID)
	if provider == "" || tenantID == "" || groupChatID == "" {
		return ""
	}
	return LarkSharedGroupPurposePrefix + provider + ":" + tenantID + ":" + groupChatID
}

func ParseLarkSharedGroupPurpose(purpose string) (provider, tenantID, groupChatID string, ok bool) {
	trimmed, found := strings.CutPrefix(strings.TrimSpace(purpose), LarkSharedGroupPurposePrefix)
	if !found {
		return "", "", "", false
	}
	parts := strings.SplitN(trimmed, ":", 3)
	if len(parts) != 3 {
		return "", "", "", false
	}
	provider, tenantID, groupChatID = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2])
	if provider == "" || tenantID == "" || groupChatID == "" {
		return "", "", "", false
	}
	return provider, tenantID, groupChatID, true
}

func ValidLarkEnterpriseBindingPurpose(purpose string) bool {
	if strings.TrimSpace(purpose) == "" {
		return true
	}
	if _, _, _, ok := ParseLarkSharedGroupPurpose(purpose); ok {
		return true
	}
	_, _, _, ok := ParseLarkAgentBotPurpose(purpose)
	return ok
}

func UnmarshalLarkGrant(raw []byte) (BuiltinLarkGrant, error) {
	var g BuiltinLarkGrant
	if err := json.Unmarshal(raw, &g); err != nil {
		return BuiltinLarkGrant{}, err
	}
	return g, nil
}

type LarkContextPayload struct {
	Mode                  string                         `json:"mode,omitempty"`
	IdentityMode          string                         `json:"identityMode,omitempty"`
	Provider              string                         `json:"provider,omitempty"`
	AppID                 string                         `json:"appId,omitempty"`
	AppUserScopes         []string                       `json:"appUserScopes,omitempty"`
	AppTenantScopes       []string                       `json:"appTenantScopes,omitempty"`
	AppScopesIntrospected bool                           `json:"appScopesIntrospected,omitempty"`
	WorkspaceID           string                         `json:"workspaceId,omitempty"`
	OwnerUserID           string                         `json:"ownerUserId,omitempty"`
	Shared                bool                           `json:"shared,omitempty"`
	GroupChatID           string                         `json:"groupChatId,omitempty"`
	BoundExternalChatID   string                         `json:"boundExternalChatId,omitempty"`
	ExternalTenantID      string                         `json:"externalTenantId,omitempty"`
	SelectedConnectionID  string                         `json:"selectedConnectionId,omitempty"`
	UserAccessToken       string                         `json:"userAccessToken,omitempty"`
	TenantAccessToken     string                         `json:"tenantAccessToken,omitempty"`
	GrantedScopes         []string                       `json:"grantedScopes,omitempty"`
	Connections           []BuiltinLarkConnectionSummary `json:"connections,omitempty"`
	AllowedTools          []string                       `json:"allowedTools,omitempty"`
	DeniedTools           []string                       `json:"deniedTools,omitempty"`
	HasAllowedToolsFilter bool                           `json:"hasAllowedToolsFilter,omitempty"`
	AuthorizationGuidance string                         `json:"authorizationGuidance,omitempty"`
	FileBridgeURL         string                         `json:"fileBridgeUrl,omitempty"`
	FileBridgeToken       string                         `json:"fileBridgeToken,omitempty"`
	AuthRequiredReason    string                         `json:"authRequiredReason,omitempty"`
	MissingScopes         []string                       `json:"missingScopes,omitempty"`
	Caller                *LarkCallerIdentity            `json:"caller,omitempty"`
}

func EncodeLarkContextHeader(payload LarkContextPayload) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func DecodeLarkContextHeader(header string) (LarkContextPayload, error) {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return LarkContextPayload{}, fmt.Errorf("missing context header")
	}
	raw, err := base64.RawURLEncoding.DecodeString(trimmed)
	if err != nil {
		return LarkContextPayload{}, err
	}
	var payload LarkContextPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return LarkContextPayload{}, err
	}
	return payload, nil
}
