package runnerv1

import "time"

// BrowserPreviewPrefix 是独立人工浏览器的内部控制与固定画面代理入口。
const BrowserPreviewPrefix = "/internal/v1/browser-preview"

// BrowserPreviewStatus 只暴露生命周期事实，不含浏览器 CDP 地址、私有路径或凭据。
type BrowserPreviewStatus struct {
	State               string    `json:"state"`
	Revision            uint64    `json:"revision"`
	Installed           bool      `json:"installed"`
	DownloadedBytes     int64     `json:"downloadedBytes"`
	TotalBytes          int64     `json:"totalBytes"`
	SessionID           string    `json:"sessionId,omitempty"`
	ErrorCode           string    `json:"errorCode,omitempty"`
	AgentSupported      bool      `json:"agentSupported"`
	ResizeSupported     bool      `json:"resizeSupported,omitempty"`
	AgentControl        bool      `json:"agentControl"`
	AgentViewOnly       bool      `json:"agentViewOnly"`
	AgentWorkspaceID    string    `json:"agentWorkspaceId,omitempty"`
	AgentConversationID string    `json:"agentConversationId,omitempty"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

// BrowserPreviewCommand 控制本人环境的独立人工浏览器；file 的会话归属须由控制面授权。
// start/stop 使用版本 CAS；其他动作须提供当前 SessionID，不能恢复已关闭的会话。
type BrowserPreviewCommand struct {
	Action           string `json:"action"`
	OperationID      string `json:"operationId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	SessionID        string `json:"sessionId,omitempty"`
	URL              string `json:"url,omitempty"`
	Text             string `json:"text,omitempty"`
	WorkspaceID      string `json:"workspaceId,omitempty"`
	ConversationID   string `json:"conversationId,omitempty"`
	Scope            string `json:"scope,omitempty"`
	Path             string `json:"path,omitempty"`
}
