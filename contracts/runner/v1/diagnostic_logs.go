package runnerv1

import "errors"

const MaxDiagnosticLogBytes = 16 << 10

var ErrDiagnosticLogsUnavailable = errors.New("task diagnostic logs unavailable")

// DiagnosticLogsRequest 只选择任务内的已知日志来源，不接受文件路径或命令。
// Attempt/Generation=0 选择当前尝试；原生日志共享 WorkNode HOME，仅支持当前尝试。
type DiagnosticLogsRequest struct {
	WorkspaceID string `json:"workspaceId"`
	TaskID      string `json:"taskId"`
	WorkNodeID  string `json:"workNodeId"`
	Attempt     int    `json:"attempt"`
	Generation  int    `json:"generation"`
	Source      string `json:"source"`
	Limit       int    `json:"limit"`
}

func (request DiagnosticLogsRequest) Valid() bool {
	return request.WorkspaceID != "" && request.TaskID != "" && request.WorkNodeID != "" &&
		request.Attempt >= 0 && request.Generation >= 0 && request.Limit > 0 && request.Limit <= MaxDiagnosticLogBytes &&
		(request.Source == "attempt_error" || request.Source == "claude_debug" || request.Source == "codex_log")
}

// DiagnosticLogs 返回读取时的任务身份；Logs 为空表示该来源尚未生成日志。
type DiagnosticLogs struct {
	TaskID     string          `json:"taskId"`
	WorkNodeID string          `json:"workNodeId"`
	Attempt    int             `json:"attempt"`
	Generation int             `json:"generation"`
	Logs       []DiagnosticLog `json:"logs"`
}

// DiagnosticLog 是已脱敏且限量的正文。Scope=worknode_runtime 时日志可能跨尝试，
// 必须结合时间与 Session 标识判断归属；Truncated=true 不能声称已读完整日志。
type DiagnosticLog struct {
	Source     string `json:"source"`
	Name       string `json:"name"`
	Scope      string `json:"scope"`
	Text       string `json:"text"`
	Truncated  bool   `json:"truncated"`
	ModifiedAt string `json:"modifiedAt,omitempty"`
}
