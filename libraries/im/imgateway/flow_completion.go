package imgateway

// FlowCompletionView 是终态 Automation 通知的渠道中性投影；结果链接仍通过 Console 鉴权。
// Duration 和 Cost 已按运行记录格式化，空值表示历史事件未记录对应统计。
type FlowCompletionView struct {
	RunID     string                   `json:"runId"`
	Title     string                   `json:"title"`
	Status    string                   `json:"status"`
	Result    string                   `json:"result,omitempty"`
	Failure   string                   `json:"failure,omitempty"`
	Duration  string                   `json:"duration,omitempty"`
	Cost      string                   `json:"cost,omitempty"`
	RunURL    string                   `json:"runUrl,omitempty"`
	Truncated bool                     `json:"truncated,omitempty"`
	Artifacts []FlowCompletionArtifact `json:"artifacts,omitempty"`
}

// FlowCompletionArtifact 只包含产物名称与需登录的 Console 链接，不包含存储凭据。
type FlowCompletionArtifact struct {
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}
