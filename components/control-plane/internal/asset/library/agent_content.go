package assetlibrary

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	"github.com/google/uuid"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/avatarpreset"
)

// AgentExecutionKind identifies how a Marketplace Agent Release is executed.
// A2A remains the compatibility default for cards without an agentKind field.
type AgentExecutionKind string

const (
	AgentExecutionA2A         AgentExecutionKind = "external_a2a"
	AgentExecutionManagedRole AgentExecutionKind = "fusion_managed_role"
	managedRoleSchemaVersion                     = "v1"
)

// ManagedCapabilityReference is an exact, non-floating reference to the
// existing Capability Registry. Digest uses the Runner's sha256:<hex> form.
// The Marketplace Agent aggregate deliberately does not become a second
// Skill/MCP authority.
type ManagedCapabilityReference struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
	// AssetID 指向 Marketplace 资产 UUID；留空时仍按 kind+name 解析旧注册表引用。
	AssetID string `json:"assetId,omitempty"`
	// 未声明的历史引用是基础必需能力；只有新发布明确 required=false 才能由个人配置关闭。
	Required *bool `json:"required,omitempty"`
}

func (r ManagedCapabilityReference) IsRequired() bool { return r.Required == nil || *r.Required }

type ManagedModelRecommendation struct {
	GatewayID string `json:"gatewayId"`
	Model     string `json:"model"`
}

// ManagedRoleSpec is the Fusion-owned Role Agent release contract. Its
// capability references are verified against the Capability Registry at
// promotion and again when a Role Agent Release is locked for use.
type ManagedRoleSpec struct {
	MCPToolPolicies map[string]map[string]string `json:"mcpToolPolicies,omitempty"`
	AgentKind       AgentExecutionKind           `json:"agentKind"`
	SchemaVersion   string                       `json:"schemaVersion"`
	Name            string                       `json:"name"`
	AvatarPreset    string                       `json:"avatarPreset,omitempty"`
	DisplayName     string                       `json:"displayName,omitempty"`
	Description     string                       `json:"description"`
	Version         string                       `json:"version"`
	Instructions    string                       `json:"instructions"`
	CapabilityRefs  []ManagedCapabilityReference `json:"capabilityRefs,omitempty"`
	// Roles is optional in v1. A nil slice represents a legacy content document
	// without roles, whereas a non-nil empty slice represents an explicit empty
	// selection. Asset content remains JSON bytes, so neither form is rewritten
	// while saving or publishing a version.
	Roles        []string                    `json:"roles"`
	DefaultModel *ManagedModelRecommendation `json:"defaultModel,omitempty"`
}

// MarshalJSON preserves the three v1 roles states when a parsed role is
// embedded in another persisted object, such as a role-agent lock. A plain
// []string field would serialize a legacy nil value as roles:null, which is
// not a valid managed-role content value. A pointer permits omitting nil while
// still emitting an explicitly selected empty array.
func (spec ManagedRoleSpec) MarshalJSON() ([]byte, error) {
	roles := spec.Roles
	var rolesValue *[]string
	if roles != nil {
		rolesValue = &roles
	}
	type managedRoleSpecJSON struct {
		MCPToolPolicies map[string]map[string]string `json:"mcpToolPolicies,omitempty"`
		AgentKind       AgentExecutionKind           `json:"agentKind"`
		SchemaVersion   string                       `json:"schemaVersion"`
		Name            string                       `json:"name"`
		AvatarPreset    string                       `json:"avatarPreset,omitempty"`
		DisplayName     string                       `json:"displayName,omitempty"`
		Description     string                       `json:"description"`
		Version         string                       `json:"version"`
		Instructions    string                       `json:"instructions"`
		CapabilityRefs  []ManagedCapabilityReference `json:"capabilityRefs,omitempty"`
		Roles           *[]string                    `json:"roles,omitempty"`
		DefaultModel    *ManagedModelRecommendation  `json:"defaultModel,omitempty"`
	}
	return json.Marshal(managedRoleSpecJSON{
		MCPToolPolicies: spec.MCPToolPolicies,
		AgentKind:       spec.AgentKind,
		SchemaVersion:   spec.SchemaVersion,
		Name:            spec.Name,
		AvatarPreset:    spec.AvatarPreset,
		DisplayName:     spec.DisplayName,
		Description:     spec.Description,
		Version:         spec.Version,
		Instructions:    spec.Instructions,
		CapabilityRefs:  spec.CapabilityRefs,
		Roles:           rolesValue,
		DefaultModel:    spec.DefaultModel,
	})
}

// AgentContent is the union stored in an Agent Asset Draft or Release.
// Exactly one member is populated after ParseAgentContent succeeds.
type AgentContent struct {
	ExecutionKind AgentExecutionKind
	A2A           *AgentCard
	ManagedRole   *ManagedRoleSpec
}

var managedDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ParseAgentContent preserves the established external A2A contract when no
// discriminator is supplied. Fusion-owned roles must opt in explicitly, so an
// ordinary A2A extension cannot silently switch execution behavior.
func ParseAgentContent(content []byte) (AgentContent, error) {
	var fields map[string]json.RawMessage
	if len(content) == 0 || json.Unmarshal(content, &fields) != nil {
		return AgentContent{}, ErrInvalidAgentCard
	}
	if _, exists := fields["agentKind"]; !exists {
		card, err := ParseAgentCard(content)
		if err != nil {
			return AgentContent{}, err
		}
		return AgentContent{ExecutionKind: AgentExecutionA2A, A2A: &card}, nil
	}
	var spec ManagedRoleSpec
	decoder := json.NewDecoder(strings.NewReader(string(content)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&spec) != nil || !validManagedRole(spec) || !validManagedRoleRoles(fields, spec.Roles) || !validOptionalDescription(fields) || !validManagedRoleAvatarField(fields, spec.AvatarPreset) {
		return AgentContent{}, ErrInvalidAgentCard
	}
	return AgentContent{ExecutionKind: AgentExecutionManagedRole, ManagedRole: &spec}, nil
}

var agentRoleTagIDPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

const maxManagedRoleRoles = 64

// ValidAgentRoleTagID reports whether id is a valid Marketplace Agent role tag
// identifier (1..64 lowercase kebab-case characters, excluding reserved filter keys).
func ValidAgentRoleTagID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	switch id {
	case "all", "uncategorized", "mine":
		return false
	}
	return agentRoleTagIDPattern.MatchString(id)
}

// validManagedRoleRoles keeps the absence of roles backward compatible while
// requiring an explicit roles member to be a non-null JSON string array of
// distinct valid role IDs. The raw member check is necessary because both
// an absent member and JSON null decode to a nil Go slice.
func validManagedRoleRoles(fields map[string]json.RawMessage, roles []string) bool {
	raw, exists := fields["roles"]
	if !exists {
		return roles == nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || roles == nil || len(roles) > maxManagedRoleRoles {
		return false
	}
	seen := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		if !ValidAgentRoleTagID(role) {
			return false
		}
		if _, duplicate := seen[role]; duplicate {
			return false
		}
		seen[role] = struct{}{}
	}
	return true
}

func validManagedRoleAvatarField(fields map[string]json.RawMessage, preset string) bool {
	_, present := fields["avatarPreset"]
	return !present || preset != "" && avatarpreset.ValidPreset(preset)
}

func validManagedRole(spec ManagedRoleSpec) bool {
	if !avatarpreset.ValidPreset(spec.AvatarPreset) {
		return false
	}

	if spec.AgentKind != AgentExecutionManagedRole || spec.SchemaVersion != managedRoleSchemaVersion || blank(spec.Name) || blank(spec.Version) || blank(spec.Instructions) || len(spec.Instructions) > 64<<10 || !semverPattern.MatchString(spec.Version) {
		return false
	}
	selectedMCP := make(map[string]bool)
	seenNames := make(map[string]struct{}, len(spec.CapabilityRefs))
	seenAssets := make(map[string]struct{}, len(spec.CapabilityRefs))
	for _, reference := range spec.CapabilityRefs {
		if reference.Kind == "mcp" {
			selectedMCP[mcpassetpolicy.BindingKey(reference.AssetID, reference.Name, reference.Version)] = true
		}
		if (reference.Kind != "skill" && reference.Kind != "mcp") || !namePattern.MatchString(reference.Name) || !semverPattern.MatchString(reference.Version) || !managedDigestPattern.MatchString(reference.Digest) {
			return false
		}
		if reference.AssetID != "" {
			if _, err := uuid.Parse(reference.AssetID); err != nil {
				return false
			}
			if _, duplicate := seenAssets[reference.AssetID]; duplicate {
				return false
			}
			seenAssets[reference.AssetID] = struct{}{}
		}
		if reference.Kind == "skill" || reference.AssetID == "" {
			key := reference.Kind + "\x00" + reference.Name
			if _, exists := seenNames[key]; exists {
				return false
			}
			seenNames[key] = struct{}{}
		}
	}
	if mcpassetpolicy.ValidateBindings(spec.MCPToolPolicies, selectedMCP) != nil {
		return false
	}
	if spec.DefaultModel != nil && !validManagedModelRecommendation(*spec.DefaultModel) {
		return false
	}
	return true
}

func validManagedModelRecommendation(value ManagedModelRecommendation) bool {
	return value.GatewayID == strings.TrimSpace(value.GatewayID) && value.GatewayID != "" && len(value.GatewayID) <= 255 && value.Model == strings.TrimSpace(value.Model) && value.Model != "" && len(value.Model) <= 255
}

// validOptionalDescription 允许省略或空简介；JSON null/非字符串仍属协议错误。
func validOptionalDescription(fields map[string]json.RawMessage) bool {
	raw, exists := fields["description"]
	if !exists {
		return true
	}
	var value string
	return !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) && json.Unmarshal(raw, &value) == nil
}

// freezeManagedDisplayName 将友好名称放进受摘要保护的发布正文；A2A 内容不改写。
func freezeManagedDisplayName(kind Kind, content []byte, displayName string) ([]byte, error) {
	if kind != KindAgent || len(content) == 0 {
		return content, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(content, &fields); err != nil {
		return nil, ErrInvalidAgentCard
	}
	if !hasManagedRoleKind(fields) {
		return content, nil
	}
	name := strings.TrimSpace(displayName)
	if name == "" {
		return content, nil
	}
	fields["displayName"], _ = json.Marshal(name)
	return json.Marshal(fields)
}

func hasManagedRoleKind(fields map[string]json.RawMessage) bool {
	var kind AgentExecutionKind
	return json.Unmarshal(fields["agentKind"], &kind) == nil && kind == AgentExecutionManagedRole
}
