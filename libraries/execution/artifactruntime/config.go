// Package artifactruntime defines the value-free selection and private runtime
// payload shared by execution entrypoints.
package artifactruntime

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"time"
)

type InstallationStatus string

const (
	InstallationInstalled InstallationStatus = "installed"
	InstallationFailed    InstallationStatus = "failed"
)

type InstallationRequest struct {
	OperationID string  `json:"operationId"`
	Payload     Payload `json:"payload"`
}

type Installation struct {
	OperationID string             `json:"operationId"`
	Status      InstallationStatus `json:"status"`
	Artifacts   []Binding          `json:"artifacts"`
	UpdatedAt   time.Time          `json:"updatedAt"`
	ErrorCode   string             `json:"errorCode,omitempty"`
}

type InstallationResult = Installation

type InstallationList struct {
	Installations []Installation `json:"installations"`
}

const DefaultEnvironmentID = "default"

const SecretEnvironment = "FUSION_ARTIFACT_CONFIGURATION_JSON"

type Binding struct {
	Kind            string `json:"kind"`
	ID              string `json:"id"`
	Version         string `json:"version"`
	TemplateVersion string `json:"templateVersion"`
	// AllowedTools 为单次运行附加的 MCP 工具白名单；nil 不额外收窄（省略键以兼容旧运行时），[] 禁用全部。
	AllowedTools           []string          `json:"allowedTools,omitzero"`
	MCPToolPolicies        map[string]string `json:"mcpToolPolicies,omitempty"`
	EnforceMCPToolPolicies bool              `json:"enforceMcpToolPolicies,omitempty"`
}

var allowedToolName = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// ValidateAllowedTools 校验实例级工具白名单格式与数量上限，区分 nil 与空切片。
func ValidateAllowedTools(tools []string) error {
	if tools == nil {
		return nil
	}
	if len(tools) > 1000 {
		return ErrPayload
	}
	seen := make(map[string]bool, len(tools))
	for _, name := range tools {
		if !allowedToolName.MatchString(name) || seen[name] {
			return ErrPayload
		}
		seen[name] = true
	}
	return nil
}

func (b Binding) ValidateMCPToolScope() error {
	if b.Kind != "mcp" && (b.AllowedTools != nil || b.MCPToolPolicies != nil || b.EnforceMCPToolPolicies) {
		return ErrPayload
	}
	if ValidateAllowedTools(b.AllowedTools) != nil || len(b.MCPToolPolicies) > 1000 {
		return ErrPayload
	}
	for name, policy := range b.MCPToolPolicies {
		if !allowedToolName.MatchString(name) || !validMCPToolPolicy(policy) {
			return ErrPayload
		}
	}
	return nil
}

func validMCPToolPolicy(policy string) bool {
	switch policy {
	case "allow", "ask", "deny":
		return true
	default:
		return false
	}
}

type Selection struct {
	EnvironmentID string    `json:"environmentId"`
	Artifacts     []Binding `json:"artifacts"`
}
type Configuration struct {
	// MCPGateway 标记控制面已经将源定义转换为 Gateway 绑定；不属于用户资产定义。
	MCPGateway   bool            `json:"mcpGateway,omitempty"`
	Name         string          `json:"name,omitempty"`
	Binding      Binding         `json:"binding"`
	SnapshotID   string          `json:"snapshotId"`
	Digest       string          `json:"digest"`
	SourceDigest string          `json:"sourceDigest,omitempty"`
	Content      json.RawMessage `json:"content"`
}
type Payload struct {
	EnvironmentID  string          `json:"environmentId"`
	Configurations []Configuration `json:"configurations"`
}

// MaxPayloadBytes keeps the one-time Secret lease below a single process
// environment entry limit. Larger bundles remain immutable artifact downloads.
const MaxPayloadBytes = 64 << 10

var ErrPayload = errors.New("invalid artifact runtime configuration")

// ErrCredentialsRequired 表示当前主体缺少运行所需个人凭据或 OAuth 授权。
var ErrCredentialsRequired = errors.New("artifact runtime credentials or authorization required")

func Encode(payload Payload) ([]byte, error) {
	for _, configuration := range payload.Configurations {
		if configuration.SourceDigest != "" {
			return nil, ErrPayload
		}
	}
	encoded, err := json.Marshal(payload)
	if err != nil || len(encoded) > MaxPayloadBytes {
		return nil, ErrPayload
	}
	return encoded, nil
}
func Decode(encoded []byte) (Payload, error) {
	if len(encoded) == 0 || len(encoded) > MaxPayloadBytes {
		return Payload{}, ErrPayload
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	var payload Payload
	if decoder.Decode(&payload) != nil {
		return Payload{}, ErrPayload
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF || payload.EnvironmentID == "" || len(payload.Configurations) == 0 || len(payload.Configurations) > 32 {
		return Payload{}, ErrPayload
	}
	seen := map[string]bool{}
	for _, config := range payload.Configurations {
		b := config.Binding
		if (b.Kind != "skill" && b.Kind != "mcp" && b.Kind != "agent") || b.ID == "" || b.Version == "" || b.TemplateVersion == "" || config.SnapshotID == "" || len(config.Digest) != 64 || !json.Valid(config.Content) {
			return Payload{}, ErrPayload
		}
		if b.ValidateMCPToolScope() != nil {
			return Payload{}, ErrPayload
		}
		key := b.Kind + "\x00" + b.ID + "\x00" + b.Version
		if seen[key] {
			return Payload{}, ErrPayload
		}
		seen[key] = true
	}
	return payload, nil
}
