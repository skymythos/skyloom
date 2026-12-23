package runnerv1

// TaskCLIRequest 绑定本次运行节点；连接选择由控制面读取冻结记录，调用方不能覆盖。
type TaskCLIRequest struct {
	WorkspaceID         string `json:"workspaceId"`
	TaskID              string `json:"taskId"`
	WorkNodeID          string `json:"workNodeId"`
	Attempt             int    `json:"attempt"`
	RuntimeGeneration   int    `json:"runtimeGeneration"`
	ExecutionGeneration int    `json:"executionGeneration"`
	SessionID           string `json:"sessionId,omitempty"`
	MessageID           string `json:"messageId,omitempty"`
}

func (r TaskCLIRequest) Valid() bool {
	return r.WorkspaceID != "" && r.TaskID != "" && r.WorkNodeID != "" && r.Attempt > 0 && r.RuntimeGeneration > 0 && r.ExecutionGeneration > 0 &&
		(r.SessionID == "") == (r.MessageID == "") && len(r.SessionID) <= 256 && len(r.MessageID) <= 128
}
