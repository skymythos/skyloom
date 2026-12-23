package groupchathttp

import (
	"context"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

// ExecuteRequest 只引用本人的定向消息和确定水位；消息正文从服务端可信查询填入。
// Root 同样使用真实 EmployeeID，避免将显示名或 sentinel 当作调用身份。
type ExecuteRequest struct {
	SkillReferences   []chat.SkillReference `json:"skillReferences,omitempty"`
	WorkingRepository string                `json:"workingRepository,omitempty"`
	Materials         []string              `json:"materials,omitempty"`
	WorkspaceID       string                `json:"workspaceId,omitempty"`
	GroupChatID       string                `json:"groupChatId"`
	TopicID           string                `json:"topicId"`
	MessageID         string                `json:"messageId"`
	SnapshotID        string                `json:"snapshotId"`
	CutoffSeq         int64                 `json:"cutoffSeq"`
	EmployeeID        string                `json:"employeeId"`
	ConversationID    string                `json:"conversationId,omitempty"`
	ProjectID         string                `json:"projectId,omitempty"`
	RuntimeID         string                `json:"runtimeId,omitempty"`
	ModelRef          *chat.ModelRef        `json:"modelRef,omitempty"`
	ActionMode        chat.ActionMode       `json:"actionMode,omitempty"`
	WorkMode          chat.WorkMode         `json:"workMode,omitempty"`
	Message           gc.Event              `json:"-"`
}

// ExecutionPort 由原 Work 入口装配；实现负责 Prepare→Runner持久Apply→ACK→Admit→SubmitTurn。
// 返回普通聊天受理或浏览器自报水位不能代替此屏障。
type ExecutionPort interface {
	Execute(context.Context, iam.Principal, string, ExecuteRequest) (any, error)
}

func NewWithExecution(s *domain.Service, roleUse RoleAuthorizer, execution ExecutionPort) (*Handler, error) {
	h, e := New(s, roleUse)
	if e != nil {
		return nil, e
	}
	h.execution = execution
	return h, nil
}
