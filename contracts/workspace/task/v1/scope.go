// Package taskworkspace 定义当前 Task 阶段工作区的精确绑定，不携带客户端目录。
package taskworkspace

// Scope 的每个字段都参与比较；空 SessionID 表示阶段尚无会话，并非忽略会话检查。
type Scope struct {
	WorkspaceID         string `json:"workspaceId"`
	TaskID              string `json:"taskId"`
	WorkNodeID          string `json:"workNodeId"`
	Attempt             int    `json:"attempt"`
	ExecutionGeneration int    `json:"executionGeneration"`
	RuntimeGeneration   int    `json:"runtimeGeneration"`
	SessionID           string `json:"sessionId"`
}

// Valid 检查完整绑定；例如 attempt=0 或缺少运行时代次都不是当前阶段。
func (s Scope) Valid() bool {
	return s.WorkspaceID != "" && s.TaskID != "" && s.WorkNodeID != "" && s.Attempt > 0 && s.ExecutionGeneration > 0 && s.RuntimeGeneration > 0
}
