package agentconversationv1

import "time"

const (
	// OperationThreadPassStateGet 查询指定 Turn 的多 Pass 持久检查点。
	OperationThreadPassStateGet = "thread.pass.state.get"
	// OperationThreadPassResumeClaim 由控制面拉取当前宿主下待恢复的 Thread Pass 检查点并加租约。
	OperationThreadPassResumeClaim = "thread.pass.resume.claim"
	// OperationThreadPassResumeStart 携带新鲜短租约执行凭据恢复运行指定 Thread Pass。
	OperationThreadPassResumeStart = "thread.pass.resume.start"
)

// ThreadPassState 记录 Project Execution Thread 单轮内多 Pass 自检的持久检查点。
type ThreadPassState struct {
	TurnID          string    `json:"turnId"`
	ConversationID  string    `json:"conversationId"`
	WorkspaceID     string    `json:"workspaceId"`
	CurrentPass     int       `json:"currentPass"`
	CompletedPasses int       `json:"completedPasses"`
	MaxPasses       int       `json:"maxPasses"`
	NativeSessionID string    `json:"nativeSessionId"`
	LastTaskStatus  string    `json:"lastTaskStatus,omitempty"`
	ResumePending   bool      `json:"resumePending"`
	ResumeCount     int       `json:"resumeCount"`
	Fence           uint64    `json:"fence"`
	LeaseUntil      time.Time `json:"leaseUntil,omitzero"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// ThreadPassResumeClaim 是 Runner 签发给控制面的待恢复 Pass 凭据申请负载。
type ThreadPassResumeClaim struct {
	State        ThreadPassState `json:"state"`
	Conversation Conversation    `json:"conversation"`
	Turn         Turn            `json:"turn"`
	Message      Message         `json:"message"`
}

// ThreadPassResumeStart 携带租约围栏用于确认并启动检查点恢复。
type ThreadPassResumeStart struct {
	Fence uint64 `json:"fence"`
}
