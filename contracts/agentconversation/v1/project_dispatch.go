package agentconversationv1

import (
	"encoding/json"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

const (
	ProjectDispatchVersion = 1
	DispatchActivate       = "project.dispatch.activate"
	DispatchCreate         = "project.dispatch.create"
	DispatchGet            = "project.dispatch.get"
	DispatchList           = "project.dispatch.list"
	DispatchDecide         = "project.dispatch.decide"
	DispatchCancel         = "project.dispatch.cancel"
	DispatchClaim          = "project.dispatch.preparation.claim"
	DispatchPrepared       = "project.dispatch.preparation.complete"
	DispatchSources        = "project.dispatch.sources"
	DispatchStopSource     = "project.dispatch.source.stop"
)

// ProjectDispatchAuthority 固定整个主会话的派发归属，不能按单次请求回退到另一账本。
type ProjectDispatchAuthority = native.ProjectDispatchAuthority

// ProjectDispatchRequest 以业务工作身份及操作版本标识执行，来源轮次由可信入口另行绑定。
type ProjectDispatchRequest struct {
	WorkspaceID          string               `json:"workspaceId"`
	ProjectID            string               `json:"projectId"`
	ParentConversationID string               `json:"parentConversationId"`
	WorkItemID           string               `json:"workItemId"`
	OperationRevision    uint64               `json:"operationRevision"`
	ExpectedRevision     uint64               `json:"expectedRevision"`
	Title                string               `json:"title"`
	Objective            string               `json:"objective"`
	Context              string               `json:"context,omitempty"`
	AcceptanceCriteria   []string             `json:"acceptanceCriteria"`
	Repositories         []string             `json:"repositories"`
	Priority             int                  `json:"priority,omitempty"`
	Dependencies         []WorkItemDependency `json:"dependencies,omitempty"`
	RuntimeID            string               `json:"runtimeId,omitempty"`
	ModelRef             *ThreadModelRef      `json:"modelRef,omitempty"`
	ExistingThreadID     string               `json:"existingThreadId,omitempty"`
	RequestID            string               `json:"requestId,omitempty"`
	SourceTurnID         string               `json:"-"`
}

// ProjectDispatchOperation 保持现有派发公开合同；accepted 只表示受理，不能当作执行或验收完成。
type ProjectDispatchOperation struct {
	ProjectDispatchRequest
	ID                  string    `json:"id"`
	OrganizationID      string    `json:"organizationId"`
	UserID              string    `json:"userId"`
	Revision            uint64    `json:"revision"`
	RequestSHA256       string    `json:"requestSha256"`
	Phase               string    `json:"phase"`
	ThreadID            string    `json:"threadId,omitempty"`
	TurnID              string    `json:"turnId,omitempty"`
	ExecutionGeneration uint64    `json:"executionGeneration,omitempty"`
	ApprovedRevision    uint64    `json:"approvedRevision,omitempty"`
	ApprovedSHA256      string    `json:"approvedSha256,omitempty"`
	FailureCode         string    `json:"failureCode,omitempty"`
	FailureMessage      string    `json:"failureMessage,omitempty"`
	CancelRequested     bool      `json:"cancelRequested,omitempty"`
	CreatedAt           time.Time `json:"createdAt"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

// ProjectDispatchDecision 只能经平台受管入口发送，模型工具不具备批准能力。
type ProjectDispatchDecision struct {
	WorkspaceID          string `json:"workspaceId"`
	ProjectID            string `json:"projectId"`
	ParentConversationID string `json:"parentConversationId"`
	WorkItemID           string `json:"workItemId"`
	OperationRevision    uint64 `json:"operationRevision"`
	ExpectedRevision     uint64 `json:"expectedRevision"`
	RequestSHA256        string `json:"requestSha256"`
	Decision             string `json:"decision"`
	RequestID            string `json:"requestId,omitempty"`
}

// ProjectDispatchRecord 是 Runner 的持久恢复资料；不允许包含模型密钥或本轮 MCP 租约。
type ProjectDispatchRecord struct {
	Authority             ProjectDispatchAuthority `json:"authority"`
	Operation             ProjectDispatchOperation `json:"operation"`
	Input                 ProjectDispatchRequest   `json:"input"`
	InputSHA256           string                   `json:"inputSha256"`
	EnvironmentGeneration uint64                   `json:"environmentGeneration"`
	SourceTurn            string                   `json:"sourceTurn"`
	SourceMessageID       string                   `json:"sourceMessageId,omitempty"`
	Commands              map[string]string        `json:"commands,omitempty"`
	ResumePhase           string                   `json:"resumePhase,omitempty"`
	SubmitKey             string                   `json:"submitKey"`
	PreparationKind       string                   `json:"preparationKind,omitempty"`
	AuthorizedUntil       time.Time                `json:"authorizedUntil,omitzero"`
	Fence                 uint64                   `json:"fence"`
	LeaseUntil            time.Time                `json:"leaseUntil,omitzero"`
	AvailableAt           time.Time                `json:"availableAt"`
	AcceptedAt            time.Time                `json:"acceptedAt,omitzero"`
	Target                json.RawMessage          `json:"target,omitempty"`
}

// ProjectDispatchClaim 将平台准备绑定当前本地租约，迟到的准备不能启动新执行。
type ProjectDispatchClaim struct {
	AuthorityEpoch uint64 `json:"authorityEpoch"`
	OperationID    string `json:"operationId"`
	Fence          uint64 `json:"fence"`
}

// ProjectDispatchPreparation 由 Runner 在领取事务后交给平台；平台只处理授权与执行材料。
type ProjectDispatchPreparation struct {
	Record ProjectDispatchRecord `json:"record"`
	Claim  ProjectDispatchClaim  `json:"claim"`
	Kind   string                `json:"kind"`
}

// ProjectDispatchPrepared 只传递本地阶段需要的授权结果，不持久化任何执行凭据。
type ProjectDispatchPrepared struct {
	Claim       ProjectDispatchClaim `json:"claim"`
	Disposition string               `json:"disposition"`
	FailureCode string               `json:"failureCode,omitempty"`
	Message     string               `json:"message,omitempty"`
}

// ProjectDispatchCommand 是已有 owner/generation RPC 上的具名业务操作输入。
type ProjectDispatchCommand struct {
	Authority         ProjectDispatchAuthority `json:"authority"`
	Record            *ProjectDispatchRecord   `json:"record,omitempty"`
	Decision          *ProjectDispatchDecision `json:"decision,omitempty"`
	Prepared          *ProjectDispatchPrepared `json:"prepared,omitempty"`
	WorkItemID        string                   `json:"workItemId,omitempty"`
	OperationRevision uint64                   `json:"operationRevision,omitempty"`
	SourceTurnID      string                   `json:"sourceTurnId,omitempty"`
}

// ProjectDispatchCycleRecord 只携带工作台周期计算所需事实，快照不复制任务正文和模型资料。
type ProjectDispatchCycleRecord struct {
	OperationID       string    `json:"operationId"`
	WorkItemID        string    `json:"workItemId"`
	OperationRevision uint64    `json:"operationRevision"`
	Revision          uint64    `json:"revision"`
	Phase             string    `json:"phase"`
	AcceptedAt        time.Time `json:"acceptedAt,omitzero"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}
