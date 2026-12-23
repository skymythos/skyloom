package automation

// Notification 将流程的结果事件映射到获授权的通知连接，不保存地址或密钥。
type Notification struct {
	ConnectionID string            `json:"connectionId"`
	Events       []string          `json:"events"`
	Export       map[string]string `json:"export"`
}

// NotificationSnapshot 固定本次运行采用的目标版本；签名密钥始终由投递器读取。
type NotificationSnapshot struct {
	Notification
	ConnectionRevision uint64 `json:"connectionRevision"`
}
