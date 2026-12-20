// Package workspaceedit 定义云工作区编辑控制与文件命令的传输合同。
// 授权主体、目录和运行时代次由服务端解析；这些结构不构成授权证明。
package workspaceedit

import "time"

const (
	PhaseReserved  = "reserved"
	PhaseApplying  = "applying"
	PhaseApplied   = "applied"
	PhaseCompleted = "completed"
	PhaseUnknown   = "unknown"
	PhaseRejected  = "rejected"
)

// ControlRequest 标识一个浏览器编辑意图；Query 不延长租约。
// ClientID 仅区分同一用户的标签，不能指定用户、文件系统路径或授权主体。
type ControlRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	ClientID       string `json:"clientId"`
	GrantID        string `json:"grantId,omitempty"`
	Fence          uint64 `json:"fence,omitempty"`
}

// Control 是 Runner 的当前观测，不是客户端可以回写的权限快照。
// ready 表示可以对当前来源发起文件操作；历史租约字段仅用于兼容读取。
type Control struct {
	ResourceID       string    `json:"resourceId"`
	Generation       uint64    `json:"generation"`
	SourceFence      string    `json:"sourceFence"`
	State            string    `json:"state"`
	HolderID         string    `json:"holderId,omitempty"`
	ClientID         string    `json:"clientId,omitempty"`
	GrantID          string    `json:"grantId,omitempty"`
	Fence            uint64    `json:"fence"`
	ExpiresAt        time.Time `json:"expiresAt"`
	Reason           string    `json:"reason,omitempty"`
	PendingRequestID string    `json:"pendingRequestId,omitempty"`
}

// FileEditRequest 是不可变文件意图与当前目录来源；用户和资源由服务端授权解析。
// 超时后以原 RequestID 查询回执；不同内容必须使用新意图，不能改写原命令。
type FileEditRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	Scope          string `json:"scope"`
	Action         string `json:"action"`
	Path           string `json:"path"`
	Destination    string `json:"destination,omitempty"`
	Revision       string `json:"revision,omitempty"`
	ContentBase64  string `json:"contentBase64,omitempty"`
	ClientID       string `json:"clientId"`
	RequestID      string `json:"requestId"`
	GrantID        string `json:"grantId,omitempty"`
	Fence          uint64 `json:"fence,omitempty"`
	Generation     uint64 `json:"generation"`
	SourceFence    string `json:"sourceFence"`
}

// StatusRequest 只定位原命令，查询仍须通过当前会话和用户授权。
type StatusRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	ClientID       string `json:"clientId"`
	Scope          string `json:"scope"`
	RequestID      string `json:"requestId"`
}

// ReconcileRequest 默认只重新核对磁盘；绝不重放原文件动作。
// adopt_current 仅用于用户明确接受当前磁盘，保留原 unknown 结果与核对记录。
type ReconcileRequest struct {
	StatusRequest
	Resolution  string `json:"resolution,omitempty"`
	ResourceID  string `json:"resourceId,omitempty"`
	Generation  uint64 `json:"generation,omitempty"`
	SourceFence string `json:"sourceFence,omitempty"`
}

// FileEditResult 是持久回执的公开投影；只有 completed 才确认原命令成功。
// unknown 可以核对为 matched/not_applied/conflict/adopted，adopted 不追改原结果。
// not_applied 仅表示当前状态等于 before，不能证明原动作从未执行。
type FileEditResult struct {
	RequestID      string    `json:"requestId"`
	ResourceID     string    `json:"resourceId"`
	Phase          string    `json:"phase"`
	Path           string    `json:"path"`
	Revision       string    `json:"revision,omitempty"`
	Code           string    `json:"code,omitempty"`
	Reconciliation string    `json:"reconciliation,omitempty"`
	UpdatedAt      time.Time `json:"updatedAt"`
}
