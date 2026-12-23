package agentconversationv1

const (
	// OperationMemberInvocationResumeClaim 由控制面拉取当前宿主下待恢复的协作成员执行并加租约。
	OperationMemberInvocationResumeClaim = "member.invocation.resume.claim"
)

// MemberInvocationResumeClaim 描述等待跨重启恢复的受管协作成员执行定位与租约围栏。
type MemberInvocationResumeClaim struct {
	InvocationID   string `json:"invocationId"`
	ExecutionID    string `json:"executionId"`
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	ParentTurnID   string `json:"parentTurnId"`
	MemberID       string `json:"memberId"`
	Fence          uint64 `json:"fence"`
}
