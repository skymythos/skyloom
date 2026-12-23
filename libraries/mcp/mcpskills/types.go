// Package mcpskills 实现 SEP-2640（Skills over MCP）共享协议模型、URI 校验、SHA-256 摘要校验与传输/脚本策略门禁。
package mcpskills

import "errors"

const (
	// ExtensionID 是 SEP-2640 在 MCP capabilities 中宣告的扩展标识。
	ExtensionID = "io.modelcontextprotocol/skills"
	// MaxResourceBytes 限制单个 Skill 资源文件最大体积（1 MiB）。
	MaxResourceBytes = 1 << 20
	// MaxSkillFiles 限制单个 Skill 清单最多包含的资源文件数。
	MaxSkillFiles = 64
)

// Transport 表示当前 MCP 连接使用的底层传输协议。
type Transport string

const (
	// TransportStreamableHTTP 表示支持自定义扩展的 Streamable HTTP（/mcp/{id}）传输。
	TransportStreamableHTTP Transport = "streamable-http"
	// TransportLegacySSE 表示旧版 HTTP+SSE（/sse/{id}）传输，严禁宣告 SEP-2640 扩展。
	TransportLegacySSE Transport = "legacy-sse"
)

// Policy 描述单个 MCP 连接的 Skills 能力与脚本透传策略。
type Policy struct {
	SkillsEnabled bool
	AllowScripts  bool
}

// DefaultPolicy 返回已对齐的默认策略：启用 Skills 并默认透传 scripts/（执行由沙盒审批与防火墙兜底）。
func DefaultPolicy() Policy {
	return Policy{SkillsEnabled: true, AllowScripts: true}
}

// ResourceDescriptor 描述一个 Skill 清单中声明的可读文件及其校验摘要。
type ResourceDescriptor struct {
	URI       string `json:"uri"`
	Path      string `json:"path"`
	MediaType string `json:"mediaType,omitempty"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size,omitempty"`
}

// SkillManifest 描述通过 SEP-2640 暴露的单个 Skill 元数据与文件清单。
type SkillManifest struct {
	Name        string               `json:"name"`
	Description string               `json:"description,omitempty"`
	Version     string               `json:"version,omitempty"`
	Resources   []ResourceDescriptor `json:"resources"`
}

var (
	// ErrSkillsDisabled 表示当前连接未启用 SEP-2640 Skills 扩展。
	ErrSkillsDisabled = errors.New("mcpskills: skills extension is disabled")
	// ErrInvalidSkillURI 表示 Skill URI 不符合 skill://<name>/<path> 安全约束。
	ErrInvalidSkillURI = errors.New("mcpskills: invalid skill URI")
	// ErrScriptBlocked 表示管理员在当前连接关闭了 scripts/ 透传开关。
	ErrScriptBlocked = errors.New("mcpskills: script resource is blocked by connection policy")
	// ErrDigestMismatch 表示资源内容 SHA-256 与清单声明不匹配。
	ErrDigestMismatch = errors.New("mcpskills: content SHA-256 digest mismatch")
	// ErrResourceTooLarge 表示资源体积超过单文件上限。
	ErrResourceTooLarge = errors.New("mcpskills: resource exceeds size limit")
	// ErrInvalidManifest 表示 Skill 清单违反文件数或字段约束。
	ErrInvalidManifest = errors.New("mcpskills: invalid skill manifest")
)

// AdvertiseExtension 判定在给定传输与策略下是否允许宣告 io.modelcontextprotocol/skills 能力。
// 当且仅当传输为 Streamable HTTP 且策略启用时返回 true；旧版 /sse/{id} 恒返回 false。
func AdvertiseExtension(transport Transport, policy Policy) bool {
	return transport == TransportStreamableHTTP && policy.SkillsEnabled
}
