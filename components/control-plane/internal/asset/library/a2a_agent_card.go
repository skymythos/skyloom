package assetlibrary

import (
	"encoding/base64"
	"encoding/json"
	"mime"
	"net/url"
	"regexp"
	"strings"
)

const A2AProtocolVersion = "1.0"

// AgentCard is the A2A v1.0.1 discovery contract stored by an Agent Release.
// Marketplace identity, scope, release and user memory deliberately live on
// the surrounding Asset aggregate instead of being added to this structure.
type AgentCard struct {
	Name                 string                     `json:"name"`
	Description          string                     `json:"description"`
	SupportedInterfaces  []AgentInterface           `json:"supportedInterfaces"`
	Provider             *AgentProvider             `json:"provider,omitempty"`
	Version              string                     `json:"version"`
	DocumentationURL     string                     `json:"documentationUrl,omitempty"`
	IconURL              string                     `json:"iconUrl,omitempty"`
	Capabilities         *AgentCapabilities         `json:"capabilities"`
	SecuritySchemes      map[string]json.RawMessage `json:"securitySchemes,omitempty"`
	SecurityRequirements []json.RawMessage          `json:"securityRequirements,omitempty"`
	DefaultInputModes    []string                   `json:"defaultInputModes"`
	DefaultOutputModes   []string                   `json:"defaultOutputModes"`
	Skills               []AgentSkill               `json:"skills"`
	Signatures           []AgentCardSignature       `json:"signatures,omitempty"`
}

type AgentProvider struct {
	Organization string `json:"organization"`
	URL          string `json:"url"`
}

type AgentInterface struct {
	URL             string `json:"url"`
	ProtocolBinding string `json:"protocolBinding"`
	ProtocolVersion string `json:"protocolVersion"`
	Tenant          string `json:"tenant,omitempty"`
}

type AgentCapabilities struct {
	Streaming         bool             `json:"streaming,omitempty"`
	PushNotifications bool             `json:"pushNotifications,omitempty"`
	ExtendedAgentCard bool             `json:"extendedAgentCard,omitempty"`
	Extensions        []AgentExtension `json:"extensions,omitempty"`
}

type AgentExtension struct {
	URI         string          `json:"uri"`
	Description string          `json:"description,omitempty"`
	Required    bool            `json:"required,omitempty"`
	Params      json.RawMessage `json:"params,omitempty"`
}

type AgentSkill struct {
	ID                   string            `json:"id"`
	Name                 string            `json:"name"`
	Description          string            `json:"description"`
	Tags                 []string          `json:"tags"`
	Examples             []string          `json:"examples,omitempty"`
	InputModes           []string          `json:"inputModes,omitempty"`
	OutputModes          []string          `json:"outputModes,omitempty"`
	SecurityRequirements []json.RawMessage `json:"securityRequirements,omitempty"`
}

type AgentCardSignature struct {
	Protected string          `json:"protected"`
	Signature string          `json:"signature"`
	Header    json.RawMessage `json:"header,omitempty"`
}

// ParseAgentCard validates the required A2A v1.0.1 discovery surface while
// preserving the original normalized JSON as the release authority. Unknown
// non-secret fields remain forward compatible with protocol extensions.
func ParseAgentCard(content []byte) (AgentCard, error) {
	var fields map[string]json.RawMessage
	var card AgentCard
	if len(content) == 0 || json.Unmarshal(content, &fields) != nil || json.Unmarshal(content, &card) != nil {
		return AgentCard{}, ErrInvalidAgentCard
	}
	for _, forbidden := range []string{"credentials", "credential", "secrets", "secret", "tokens", "token"} {
		if _, exists := fields[forbidden]; exists {
			return AgentCard{}, ErrInvalidAgentCard
		}
	}
	if !requiredAgentCardFields(fields) || blank(card.Name) || blank(card.Description) || blank(card.Version) || card.Capabilities == nil || len(card.SupportedInterfaces) == 0 || len(card.DefaultInputModes) == 0 || len(card.DefaultOutputModes) == 0 || len(card.Skills) == 0 {
		return AgentCard{}, ErrInvalidAgentCard
	}
	for _, item := range card.SupportedInterfaces {
		if !validHTTPSURLTemplate(item.URL) || blank(item.ProtocolBinding) || item.ProtocolVersion != A2AProtocolVersion || strings.TrimSpace(item.Tenant) != item.Tenant {
			return AgentCard{}, ErrInvalidAgentCard
		}
	}
	if card.Provider != nil && (blank(card.Provider.Organization) || !validHTTPSURL(card.Provider.URL)) {
		return AgentCard{}, ErrInvalidAgentCard
	}
	if card.DocumentationURL != "" && !validHTTPSURL(card.DocumentationURL) || card.IconURL != "" && !validHTTPSURL(card.IconURL) {
		return AgentCard{}, ErrInvalidAgentCard
	}
	if !validMediaTypes(card.DefaultInputModes) || !validMediaTypes(card.DefaultOutputModes) || !validCapabilities(*card.Capabilities) || !validSecurity(card.SecuritySchemes, card.SecurityRequirements) || !validSignatures(card.Signatures) {
		return AgentCard{}, ErrInvalidAgentCard
	}
	ids := map[string]struct{}{}
	for _, skill := range card.Skills {
		if blank(skill.ID) || blank(skill.Name) || blank(skill.Description) || len(skill.Tags) == 0 || !validNonBlankStrings(skill.Tags) || !validNonBlankStrings(skill.Examples) || !validMediaTypes(skill.InputModes) || !validMediaTypes(skill.OutputModes) || !validSecurityRequirements(skill.SecurityRequirements) {
			return AgentCard{}, ErrInvalidAgentCard
		}
		if _, exists := ids[skill.ID]; exists {
			return AgentCard{}, ErrInvalidAgentCard
		}
		ids[skill.ID] = struct{}{}
	}
	return card, nil
}

func requiredAgentCardFields(fields map[string]json.RawMessage) bool {
	for _, name := range []string{"name", "description", "supportedInterfaces", "version", "capabilities", "defaultInputModes", "defaultOutputModes", "skills"} {
		if _, exists := fields[name]; !exists {
			return false
		}
	}
	return true
}

func validCapabilities(value AgentCapabilities) bool {
	seen := map[string]struct{}{}
	for _, extension := range value.Extensions {
		parsed, err := url.Parse(strings.TrimSpace(extension.URI))
		if err != nil || parsed.Scheme == "" || parsed.String() != extension.URI {
			return false
		}
		if _, exists := seen[extension.URI]; exists {
			return false
		}
		seen[extension.URI] = struct{}{}
		if len(extension.Params) > 0 && !json.Valid(extension.Params) {
			return false
		}
	}
	return true
}

func validSecurity(schemes map[string]json.RawMessage, requirements []json.RawMessage) bool {
	for name, definition := range schemes {
		if blank(name) || !jsonObject(definition) {
			return false
		}
	}
	return validSecurityRequirements(requirements)
}

func validSecurityRequirements(requirements []json.RawMessage) bool {
	for _, requirement := range requirements {
		if !jsonObject(requirement) {
			return false
		}
	}
	return true
}

func validSignatures(signatures []AgentCardSignature) bool {
	for _, signature := range signatures {
		if blank(signature.Protected) || blank(signature.Signature) {
			return false
		}
		if _, err := base64.RawURLEncoding.DecodeString(signature.Protected); err != nil {
			return false
		}
		if _, err := base64.RawURLEncoding.DecodeString(signature.Signature); err != nil {
			return false
		}
		if len(signature.Header) > 0 && !jsonObject(signature.Header) {
			return false
		}
	}
	return true
}

func validMediaTypes(values []string) bool {
	for _, value := range values {
		if blank(value) {
			return false
		}
		if _, _, err := mime.ParseMediaType(value); err != nil {
			return false
		}
	}
	return true
}

func validNonBlankStrings(values []string) bool {
	for _, value := range values {
		if blank(value) {
			return false
		}
	}
	return true
}

func validHTTPSURL(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil && parsed.String() == value
}

var endpointVariablePattern = regexp.MustCompile(`\{\{\s*((?:platform|artifact)\.[A-Z][A-Z0-9_]{0,127})\s*\}\}`)

// validHTTPSURLTemplate permits optional environment variables only on A2A
// operation endpoints. Other Agent Card URLs remain concrete HTTPS URLs.
func validHTTPSURLTemplate(value string) bool {
	if !strings.ContainsAny(value, "{}") {
		return validHTTPSURL(value)
	}
	matches := endpointVariablePattern.FindAllStringSubmatchIndex(value, -1)
	if len(matches) == 0 || strings.TrimSpace(value) != value {
		return false
	}
	stripped := endpointVariablePattern.ReplaceAllString(value, "")
	if strings.ContainsAny(stripped, "{}") {
		return false
	}
	resolved := endpointVariablePattern.ReplaceAllString(value, "agent-variable.invalid")
	if len(matches) == 1 && matches[0][0] == 0 && matches[0][1] == len(value) {
		resolved = "https://agent-variable.invalid/a2a"
	}
	return validHTTPSURL(resolved)
}

func jsonObject(value json.RawMessage) bool {
	var object map[string]json.RawMessage
	return len(value) > 0 && json.Unmarshal(value, &object) == nil && object != nil
}

func blank(value string) bool {
	return strings.TrimSpace(value) == "" || strings.TrimSpace(value) != value
}
