package mcpgateway

const (
	BuiltinPolicyPath = "/internal/v1/builtin-mcp-policy"
)

// BuiltinPolicyRequest 由 Gateway 使用已持久化的资产身份查询企业开放策略。
type BuiltinPolicyRequest struct {
	AssetID     string           `json:"assetId"`
	ManagedCall *ManagedToolCall `json:"managedCall,omitempty"`
}

// BuiltinPolicy 返回资产在网关层的有效开放范围；
// AllowedTools 为 null 表示不额外收窄，[] 表示全禁；DeniedTools 表示显式禁用的工具名。
type BuiltinPolicy struct {
	Builtin            bool     `json:"builtin"`
	Enabled            bool     `json:"enabled"`
	AllowedTools       []string `json:"allowedTools"`
	DeniedTools        []string `json:"deniedTools,omitempty"`
	ManagedCallAllowed bool     `json:"managedCallAllowed,omitempty"`
}
