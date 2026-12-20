package mcpgateway

// ToolExecution 展示工具声明对应的执行目标，不携带地址凭据或请求头。
type ToolExecution struct {
	Type     string `json:"type"`
	BaseURL  string `json:"baseURL,omitempty"`
	Method   string `json:"method,omitempty"`
	Path     string `json:"path,omitempty"`
	ToolName string `json:"toolName,omitempty"`
}

// PreviewSource 只返回已冻结的 OpenAPI 定义；不会回显认证输入。
type PreviewSource struct {
	Type     string `json:"type"`
	URL      string `json:"url"`
	Document string `json:"document"`
}

type PreviewRequest struct {
	Source Source `json:"source"`
}

type Preview struct {
	Tools  []Tool         `json:"tools"`
	Source *PreviewSource `json:"source,omitempty"`
}

// ToolCatalog 不按个人选择过滤，允许用户重新选择曾取消的工具。
type ToolCatalog struct {
	ConnectionID string   `json:"connectionId"`
	AuthStatus   string   `json:"authStatus"`
	Tools        []Tool   `json:"tools"`
	AllowedTools []string `json:"allowedTools"`
}

// ToolPolicyRequest 的非 nil 数组是完整替换；空数组明确禁止全部工具。
type ToolPolicyRequest struct {
	Binding      BindingRequest `json:"binding"`
	AllowedTools []string       `json:"allowedTools"`
}

type ToolPolicy struct {
	ConnectionID string   `json:"connectionId"`
	AuthStatus   string   `json:"authStatus"`
	AllowedTools []string `json:"allowedTools"`
}
