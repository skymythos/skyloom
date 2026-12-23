package imgateway

import "encoding/json"

// ConversationView 是已经授权的显示投影；卡片 ID、目标与版本仍须由服务端核验。
// 每张控制卡和问题卡使用独立 Reply 与投递检查点，不能共用回答流的生命周期。
type ConversationView struct {
	Assistant *AssistantTurnView  `json:"assistant,omitempty"`
	Control   *SessionControlView `json:"control,omitempty"`
	Answer    *AnswerView         `json:"answer,omitempty"`
	Question  *UserQuestionView   `json:"question,omitempty"`
	TaskDraft *TaskDraftView      `json:"taskDraft,omitempty"`
	AgentRun  *AgentRunView       `json:"agentRun,omitempty"`
}

// Task 草稿卡片状态。confirming 绑定 Revision；creating 表示确认已被接受、后台创建中，卡片只读；
// failed 表示创建被明确拒绝，Notice 给出指引，只能返回修改或丢弃；timed_out 表示等待超时、结果未确认，
// 可用同一修订号重新确认，也可返回修改或丢弃；submitted 与 discarded 是关闭态。
const (
	TaskDraftEditing    = "editing"
	TaskDraftConfirming = "confirming"
	TaskDraftCreating   = "creating"
	TaskDraftFailed     = "failed"
	TaskDraftTimedOut   = "timed_out"
	TaskDraftSubmitted  = "submitted"
	TaskDraftDiscarded  = "discarded"
)

// TaskDraftView 是一份 Task 草稿的已授权展示投影，不含凭据或原始错误。
// Version 是卡片单调版本，只用于覆盖旧快照；Revision 是草稿修订号，回调据此做 CAS。
// 候选只是展示与选择提示，回调取值仍由服务端按实时候选重新校验。
type TaskDraftView struct {
	Version     uint64               `json:"version"`
	DraftID     string               `json:"draftId"`
	Revision    uint64               `json:"revision"`
	WorkspaceID string               `json:"workspaceId"`
	State       string               `json:"state"`
	Done        int                  `json:"done"`
	Total       int                  `json:"total"`
	Missing     []string             `json:"missing,omitempty"`
	Summary     []string             `json:"summary,omitempty"`
	Title       string               `json:"title,omitempty"`
	Requirement string               `json:"requirement,omitempty"`
	Knowledge   TaskDraftFieldView   `json:"knowledge"`
	Git         TaskDraftFieldView   `json:"git"`
	Repository  TaskDraftFieldView   `json:"repository"`
	Branch      TaskDraftFieldView   `json:"branch"`
	Flow        TaskDraftFieldView   `json:"flow"`
	FlowVersion TaskDraftFieldView   `json:"flowVersion"`
	Model       TaskDraftFieldView   `json:"model"`
	Inputs      []TaskDraftInputView `json:"inputs,omitempty"`
	Cleared     []string             `json:"cleared,omitempty"`
	Notes       []string             `json:"notes,omitempty"`
	Notice      string               `json:"notice,omitempty"`
	TaskID      string               `json:"taskId,omitempty"`
}

// TaskDraftFieldView 是一个可选字段。Values 是当前取值（知识库为多选集合）；
// Options 是截取后的候选，Total 是关键词过滤后、截取前的数量，Keyword 是本次搜索词。
// Notice 在无法读取或没有候选时给出原因；Disabled 表示前置字段尚未选择。
type TaskDraftFieldView struct {
	Current  string            `json:"current,omitempty"`
	Values   []string          `json:"values,omitempty"`
	Options  []TaskDraftOption `json:"options,omitempty"`
	Total    int               `json:"total,omitempty"`
	Keyword  string            `json:"keyword,omitempty"`
	Notice   string            `json:"notice,omitempty"`
	Disabled bool              `json:"disabled,omitempty"`
}

// TaskDraftOption 的 Blocked 表示候选可见但需先在 Console 完成授权或凭据配置。
type TaskDraftOption struct {
	Value   string `json:"value"`
	Label   string `json:"label"`
	Blocked bool   `json:"blocked,omitempty"`
}

// TaskDraftInputView 是所选 Flow 版本的一个参数定义与当前值；ReadOnly 参数由服务端派生。
type TaskDraftInputView struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required,omitempty"`
	ReadOnly bool   `json:"readOnly,omitempty"`
	Value    string `json:"value,omitempty"`
}

type ModelRef struct {
	GatewayID string `json:"gatewayId"`
	Model     string `json:"model"`
}
type ModelOption struct {
	ID    string   `json:"id"`
	Label string   `json:"label"`
	Ref   ModelRef `json:"ref"`
}
type ContextUsageView struct {
	UsedTokens     int  `json:"usedTokens"`
	CapacityTokens int  `json:"capacityTokens"`
	Estimated      bool `json:"estimated"`
}
type AgentOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type AgentMemberView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	State     string `json:"state"`
	Task      string `json:"task,omitempty"`
	Revision  uint64 `json:"revision"`
	CanLeave  bool   `json:"canLeave,omitempty"`
	CanDecide bool   `json:"canDecide,omitempty"`
}
type SessionControlView struct {
	Revision         uint64            `json:"revision"`
	Mode             string            `json:"mode"`
	Target           string            `json:"target"`
	ConversationID   string            `json:"conversationId"`
	Model            *ModelRef         `json:"model,omitempty"`
	Models           []ModelOption     `json:"models,omitempty"`
	ContextUsage     *ContextUsageView `json:"contextUsage,omitempty"`
	Members          []AgentMemberView `json:"members,omitempty"`
	Agents           []AgentOption     `json:"agents,omitempty"`
	PendingQuestions int               `json:"pendingQuestions,omitempty"`
	CanClear         bool              `json:"canClear,omitempty"`
	CanNew           bool              `json:"canNew,omitempty"`
	Notice           string            `json:"notice,omitempty"`
}
type AnswerView struct {
	Agent         string `json:"agent"`
	Model         string `json:"model,omitempty"`
	State         string `json:"state"`
	TurnID        string `json:"turnId,omitempty"`
	CanRegenerate bool   `json:"canRegenerate,omitempty"`
}
type UserQuestionView struct {
	TurnID        string          `json:"turnId"`
	ID            string          `json:"id"`
	Revision      uint64          `json:"revision"`
	Agent         string          `json:"agent"`
	Message       string          `json:"message"`
	Schema        json.RawMessage `json:"schema"`
	State         string          `json:"state"`
	WaitState     string          `json:"waitState,omitempty"`
	DeliveryState string          `json:"deliveryState,omitempty"`
	CanDecline    bool            `json:"canDecline,omitempty"`
}

// ControlAction 只表达选择。Value 是投影中的受控选项 ID，Text 是用户显式派发的任务。
// Values 是批量派发的完整选项集合，与 Value 互斥。
// 问题答案保留 Schema JSON，绝不转成普通聊天输入。
// Task 草稿操作用 DraftID+Revision 定位草稿修订，Field 是所改字段，Inputs 是表单原值；
// ViewVersion 只区分同一张卡片的不同渲染，使重新渲染后的按钮拥有独立回执。
type ControlAction struct {
	MemberRevision   uint64            `json:"memberRevision,omitempty"`
	Revision         uint64            `json:"revision"`
	Values           []string          `json:"values,omitempty"`
	Value            string            `json:"value,omitempty"`
	Text             string            `json:"text,omitempty"`
	QuestionID       string            `json:"questionId,omitempty"`
	QuestionRevision uint64            `json:"questionRevision,omitempty"`
	Answers          json.RawMessage   `json:"answers,omitempty"`
	DraftID          string            `json:"draftId,omitempty"`
	ViewVersion      uint64            `json:"viewVersion,omitempty"`
	Field            string            `json:"field,omitempty"`
	Inputs           map[string]string `json:"inputs,omitempty"`
}
