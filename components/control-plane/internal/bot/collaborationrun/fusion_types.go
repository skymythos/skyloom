package collaborationrun

import (
	"time"
)

// Enrollment 是一次可恢复的招募意图。preparing 已经阻止 Root 收尾。
type Enrollment struct {
	ReplacementOf string
	RootID        string
	CommandID     string
	AgentID       string
	ReleaseID     string
	ReleaseDigest string
	ProfileDigest string
	SessionID     string
	State         string
	DispatchState string
	SetRevision   int64
	ContentDigest string
	Reason        string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// EnrollmentInput 开始一条招募。Assign 为真时，加入后保持待派发，直到委派准入。
type EnrollmentInput struct {
	ReplacementOf string
	RootID        string
	CommandID     string
	AgentID       string
	ReleaseID     string
	ReleaseDigest string
	ProfileDigest string
	ContentDigest string
	Assign        bool
	Blocked       bool
	Reason        string
}

// PrepareEnrollmentInput 把 Runner 已准备的会话写回原意图，此时仍没有执行授权。
type PrepareEnrollmentInput struct {
	RootID        string
	CommandID     string
	SessionID     string
	ContentDigest string
}

// JoinEnrollmentInput 在 Root 锁内追加当前绑定。集合版本冲突必须整笔重试。
type JoinEnrollmentInput struct {
	RootID              string
	CommandID           string
	ExpectedSetRevision int64
	ContentDigest       string
	Participant         Participant
}

// WorkChange 记录一次已应用的需求变更。正文留在原会话，这里只保存版本和摘要。
type WorkChange struct {
	RootID                      string
	CommandID                   string
	SourceKind                  string
	ActorUserID                 string
	TargetSessionID             string
	ExpectedRequirementRevision int64
	AppliedRequirementRevision  int64
	ContentDigest               string
	State                       string
	CreatedAt                   time.Time
	UpdatedAt                   time.Time
}

// WorkChangeInput 用期望的需求版本做 CAS。同命令同摘要重放，同命令不同摘要冲突。
type WorkChangeInput struct {
	RootID                      string
	CommandID                   string
	SourceKind                  string
	ActorUserID                 string
	TargetSessionID             string
	ExpectedRequirementRevision int64
	ContentDigest               string
}

// ReviewReceipt 把审查结论绑到确定的需求版本和产物摘要。
type ReviewReceipt struct {
	ID                  string
	RootID              string
	DelegationID        string
	RequirementRevision int64
	ArtifactDigest      string
	CommitSHA           string
	Conclusion          string
	EvidenceRef         string
	Tested              bool
	CurrentValidity     string
	CreatedAt           time.Time
}

// ReviewInput 写入一条审查。需求或产物已不是当前版本时，当前有效性直接为 stale。
type ReviewInput struct {
	RootID              string
	DelegationID        string
	RequirementRevision int64
	ArtifactDigest      string
	CommitSHA           string
	Conclusion          string
	EvidenceRef         string
	Tested              bool
}

// DeliveryJudgment 是 Main 对当前需求和最终产物的交付判定，不是模型口头完成。
type DeliveryJudgment struct {
	RootID              string
	RequirementRevision int64
	ArtifactDigest      string
	ReviewReceiptID     string
	Tested              bool
	EvidenceNote        string
}

// DeliveryInput 覆盖该 Root 的当前交付判定。tested 为真时必须能对上当前审查。
type DeliveryInput struct {
	ExpectedRequirementRevision int64
	RootID                      string
	ArtifactDigest              string
	ReviewReceiptID             string
	Tested                      bool
	EvidenceNote                string
}

// RoleUseProfile 是某个使用者对发布角色的能力选择。连接字段只保存引用。
type RoleUseProfile struct {
	EmployeeID         string
	ID                 string
	OwnerUserID        string
	OrganizationID     string
	WorkspaceID        string
	ProjectID          string
	AgentID            string
	ReleaseID          string
	Revision           int64
	ExpectedRevision   int64
	ProfileDigest      string
	CapabilityDigest   string
	CapabilityRefs     []CapabilityRef
	ConnectionRevision uint64
	ConnectionRef      string
	CreatedAt          time.Time
}

// CapabilityRef 是发布物里的一项 Skill 或 MCP。Digest 必须是发布时的 sha256，不含 Secret。
type CapabilityRef struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
	AssetID string `json:"assetId,omitempty"`
}

// ProfileQuery 按显式版本、项目配置、工作区默认和发布默认的顺序解析。
type ProfileQuery struct {
	EmployeeID           string
	OwnerUserID          string
	WorkspaceID          string
	ProjectID            string
	AgentID              string
	ExplicitRevision     int64
	FrozenDigest         string
	CapabilityDigest     string
	ReleaseDefaultDigest string
}

// ProfileResolution 区分本人快照和发布默认。缺失必要能力时 Status 为 blocked。
type ProfileResolution struct {
	Status  string
	Profile RoleUseProfile
	Source  string
}

// WorkRouteQuery 只用已验证的本人、会话和显式 Root 定位，不接受全局 agentId。
type WorkRouteQuery struct {
	OwnerUserID    string
	WorkspaceID    string
	ConversationID string
	RootID         string
}

// BusinessReceiptInput 按连接和外部事件只受理一次。跨连接不能靠正文合并。
type BusinessReceiptInput struct {
	ConnectionID    string
	ExternalEventID string
	OwnerUserID     string
	RootID          string
	CommandDigest   string
}

// BusinessReceipt 是一次已受理的跨入口命令。
type BusinessReceipt struct {
	ConnectionID    string
	ExternalEventID string
	OwnerUserID     string
	RootID          string
	CommandDigest   string
	CreatedAt       time.Time
}

// ChannelParticipation 把受信 Bot 端点绑到本人的 Work，不合并连接命名空间。
type ChannelParticipation struct {
	ID                string
	RootID            string
	OwnerUserID       string
	Provider          string
	InstallationKey   string
	ConnectionID      string
	ExternalBotID     string
	ExternalChatID    string
	ExternalThreadID  string
	BindingGeneration int64
	State             string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// ChannelRouteQuery 在同一安装和连接内找回 Work。
type ChannelRouteQuery struct {
	OwnerUserID      string
	Provider         string
	InstallationKey  string
	ConnectionID     string
	ExternalChatID   string
	ExternalThreadID string
}

// PresenceObservation 是适配器已经核对的成员事实。未知不能写成已入群。
type PresenceObservation struct {
	HasBot    bool
	InChat    bool
	CanJoin   bool
	Forbidden bool
	Unknown   bool
}

// ReplacementInput 在旧委派真实结束后切换同一角色槽。
type ReplacementInput struct {
	EnrollmentCommandID string
	RootID              string
	OldSessionID        string
	ExpectedSetRevision int64
	Replacement         Participant
}

type windowCurrencyMismatchEvent struct {
	Currency      string `json:"currency"`
	Workspace     string `json:"workspace,omitempty"`
	PolicyVersion int64  `json:"policyVersion,omitempty"`
}

type rootOpenedEvent struct {
	PolicyVersion int64  `json:"policyVersion"`
	Source        string `json:"source"`
}

type rootStateEvent struct {
	State string `json:"state"`
}

type rootStoppingEvent struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

type rootControlEvent struct {
	ActorID       string    `json:"actorId"`
	PreviousState RootState `json:"previousState"`
	Revision      int64     `json:"revision"`
}

type continuationRegisteredEvent struct {
	ID      string `json:"id"`
	Results int    `json:"results"`
}

type nativeContinuationEvent struct {
	ActivationID   string `json:"activationId"`
	ContinuationID string `json:"continuationId"`
}

type enrollmentEvent struct {
	AgentID       string `json:"agentId"`
	State         string `json:"state,omitempty"`
	SessionID     string `json:"sessionId,omitempty"`
	DispatchState string `json:"dispatch,omitempty"`
}

type workChangedEvent struct {
	RequirementRevision int64 `json:"requirementRevision"`
}

type delegationAdmittedEvent struct {
	Target string `json:"target"`
	Kind   string `json:"kind"`
}

type delegationAbandonedEvent struct {
	Reason string `json:"reason"`
}

type delegationStateEvent struct {
	From        DelegationState `json:"from"`
	State       DelegationState `json:"state"`
	Reason      string          `json:"reason"`
	ExecutionID string          `json:"executionId"`
}

type delegationLateResultEvent struct {
	State         string `json:"state"`
	ReportedState string `json:"reportedState"`
}

type delegationCompletedEvent struct {
	State        string `json:"state"`
	CompletionID string `json:"completionId"`
	UsageKnown   bool   `json:"usageKnown"`
	Anomaly      string `json:"anomaly"`
}

type delegationUsageAnomalyEvent struct {
	Anomaly            string `json:"anomaly"`
	ReportedCurrency   string `json:"reportedCurrency"`
	RootCurrency       string `json:"rootCurrency"`
	ReportedTokens     int64  `json:"reportedTokens"`
	ReportedCostMicros int64  `json:"reportedCostMicros"`
}
