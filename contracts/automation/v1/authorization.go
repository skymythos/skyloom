package automation

// AttemptAuthorization 是仅供 Worker 父进程使用的临时准入凭据。
// 每个节点和每次重试前都必须向控制面复核；不得传给 Agent CLI 或持久化。
type AttemptAuthorization struct {
	URL   string `json:"url"`
	Token Secret `json:"token"`
}

// AttemptAuthorizationCheck 将 Worker 正在执行的冻结计划与授权令牌绑定。
type AttemptAuthorizationCheck struct {
	NodeID string `json:"nodeId"`
	RunID  string `json:"runId"`
	Digest string `json:"digest"`
}
