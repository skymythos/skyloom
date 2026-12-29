// Package mcpgateway 定义控制面与独立 MCP Gateway 的内部 HTTP 合同。
// 只有控制面可以创建绑定；运行时只接收绑定专用的 MCP 地址和短期凭据。
package mcpgateway

import (
	"encoding/json"
	valuebinding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
)

// Source 是一个发布版本的上游定义。Document 支持 OpenAPI JSON/YAML。
// AllowedTools=nil 表示全部；空数组表示禁止全部。凭据只允许出现在内部传输中。
// ParameterBindings 保存结构化参数声明；渲染后转换为对应字符串参数，不下发给 Gateway。
type ParameterBindings struct {
	Headers map[string]valuebinding.Value `json:"headers,omitempty"`
	Query   map[string]valuebinding.Value `json:"query,omitempty"`
	Env     map[string]valuebinding.Value `json:"env,omitempty"`
	Args    []valuebinding.Value          `json:"args,omitempty"`
}

type Source struct {
	ParameterBindings *ParameterBindings `json:"parameterBindings,omitempty"`
	Type              string             `json:"type"`
	URL               string             `json:"url"`
	// Command、Args 和 Env 仅用于 local_mcp；个人值在使用者沙箱内临时注入。
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	// Transport 只用于 remote_mcp；缺省与 auto 同义，自动协商不重放工具调用。
	Transport   string            `json:"transport,omitempty"`
	Document    string            `json:"document,omitempty"`
	DocumentURL string            `json:"documentUrl,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	// Query 是认证查询参数，值在定义中必须是完整的个人参数引用，运行时由 Gateway 注入实际请求。
	// 它不参与 URL 拼接，也不得出现在日志、错误或预览返回的公开地址中。
	Query        map[string]string `json:"query,omitempty"`
	Auth         Authentication    `json:"auth"`
	AllowedTools []string          `json:"allowedTools"`
}

// Authentication 显式区分无鉴权、静态请求头、查询参数和 OAuth。
// Header 凭据由 Headers 提供，查询参数凭据由 Query 提供，两者不能同时出现。
type Authentication struct {
	Type  string       `json:"type"`
	OAuth *OAuthConfig `json:"oauth,omitempty"`
}

// OAuthConfig 支持预注册客户端，也支持按 MCP 元数据发现授权服务器。
// ClientSecret 是内部渲染值，不能进入市场发布内容或 Agent 配置。
type OAuthConfig struct {
	ClientSecretConfigured bool     `json:"clientSecretConfigured,omitempty"`
	ClientSecretAction     string   `json:"clientSecretAction,omitempty"`
	ClientID               string   `json:"clientId,omitempty"`
	ClientSecret           string   `json:"clientSecret,omitempty"`
	Scopes                 []string `json:"scopes,omitempty"`
	AuthorizationURL       string   `json:"authorizationUrl,omitempty"`
	TokenURL               string   `json:"tokenUrl,omitempty"`
}

// BindingRequest 固定当前用户、Workspace、逻辑环境和资产版本，禁止跨主体共用凭据。
type BindingRequest struct {
	OwnerUserID   string `json:"ownerUserId"`
	WorkspaceID   string `json:"workspaceId"`
	EnvironmentID string `json:"environmentId"`
	AssetID       string `json:"assetId"`
	Version       string `json:"version"`
	// Purpose 由可信消费者标识确定性执行变体；普通市场与 Runner 绑定留空。
	Purpose string `json:"purpose,omitempty"`
	// CredentialRevisions 防止任务恢复或乱序请求回写旧个人凭据，不参与连接身份。
	CredentialRevisions map[string]uint64 `json:"credentialRevisions,omitempty"`
	// ScopedAllowedTools 为单次绑定租约附加的瞬态工具白名单；nil 表示不额外收窄，空切片禁用全部。
	ScopedAllowedTools []string                `json:"scopedAllowedTools"`
	ScopedDeniedTools  []string                `json:"scopedDeniedTools,omitempty"`
	ManagedScope       *ManagedToolScope       `json:"managedScope,omitempty"`
	CallerIdentity     *VerifiedCallerIdentity `json:"callerIdentity,omitempty"`
	Source             Source                  `json:"source"`
}

// Prepared 仅携带 Gateway 凭据，上游 OAuth/Header 密钥不会下发给 Agent。
type Prepared struct {
	ConnectionID string            `json:"connectionId"`
	URL          string            `json:"url"`
	Headers      map[string]string `json:"headers"`
	AuthStatus   string            `json:"authStatus"`
}

// Tool 保存标准 MCP 工具声明，Schema 与扩展字段保持 JSON 语义。
type Tool struct {
	Name         string          `json:"name"`
	Title        string          `json:"title,omitempty"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	Annotations  json.RawMessage `json:"annotations,omitempty"`
	Execution    *ToolExecution  `json:"execution,omitempty"`
}

type Discovery struct {
	ConnectionID string `json:"connectionId"`
	Tools        []Tool `json:"tools"`
	AuthStatus   string `json:"authStatus"`
}

type CallRequest struct {
	Binding   BindingRequest  `json:"binding"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type OAuthBeginRequest struct {
	ConnectionID string `json:"connectionId"`
	CallbackURL  string `json:"callbackUrl"`
	ReturnTo     string `json:"returnTo"`
}

type OAuthBegin struct {
	URL string `json:"url"`
}
type OAuthCallback struct {
	State string `json:"state"`
	Code  string `json:"code"`
	Error string `json:"error,omitempty"`
}
type OAuthFinished struct {
	ReturnTo string `json:"returnTo"`
}
type ConnectionRequest struct {
	ConnectionID string `json:"connectionId"`
}

// PolicyRequest 控制当前连接的工具集合；调用路径也必须执行同一策略。
type PolicyRequest struct {
	ConnectionID string   `json:"connectionId"`
	AllowedTools []string `json:"allowedTools"`
	Enabled      bool     `json:"enabled"`
}

// Fault 是稳定的失败码，Info 不应包含上游响应正文或凭据。
type Fault struct {
	Code           string `json:"code"`
	Info           string `json:"info"`
	UpstreamStatus int    `json:"upstreamStatus,omitempty"`
	RPCCode        int    `json:"rpcCode,omitempty"`
}
