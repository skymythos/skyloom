package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// ProjectThreadDispatchRequest 表达一个稳定工作项的执行版本；身份和 SourceTurnID 由可信入口绑定。
// 同 workItemId/operationRevision 的请求内容必须相同；expectedRevision 只参与新操作的 CAS。
type ProjectThreadDispatchRequest struct {
	WorkspaceID          string                   `json:"workspaceId"`
	ProjectID            string                   `json:"projectId"`
	ParentConversationID string                   `json:"parentConversationId"`
	WorkItemID           string                   `json:"workItemId"`
	OperationRevision    uint64                   `json:"operationRevision"`
	ExpectedRevision     uint64                   `json:"expectedRevision"`
	Title                string                   `json:"title"`
	Objective            string                   `json:"objective"`
	Context              string                   `json:"context,omitempty"`
	AcceptanceCriteria   []string                 `json:"acceptanceCriteria"`
	Repositories         []string                 `json:"repositories"`
	Priority             int                      `json:"priority,omitempty"`
	Dependencies         []api.WorkItemDependency `json:"dependencies,omitempty"`
	RuntimeID            string                   `json:"runtimeId,omitempty"`
	ModelRef             *api.ThreadModelRef      `json:"modelRef,omitempty"`
	ExistingThreadID     string                   `json:"existingThreadId,omitempty"`
	RequestID            string                   `json:"requestId,omitempty"`
	SourceTurnID         string                   `json:"-"`
}

// ProjectThreadDispatchDecision 绑定批准时实际看到的版本与摘要，模型工具不能调用批准入口。
type ProjectThreadDispatchDecision struct {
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

// ProjectThreadDispatchOperation 是持久意图及投递回执；accepted 不表示执行或验收完成。
// FrozenRequest 和执行定位仅由服务端读取，公开结果不携带运行权限凭据。
type ProjectThreadDispatchOperation struct {
	ProjectThreadDispatchRequest
	ID                  string                        `json:"id"`
	OrganizationID      string                        `json:"organizationId"`
	UserID              string                        `json:"userId"`
	Revision            uint64                        `json:"revision"`
	RequestSHA256       string                        `json:"requestSha256"`
	Phase               string                        `json:"phase"`
	ThreadID            string                        `json:"threadId,omitempty"`
	TurnID              string                        `json:"turnId,omitempty"`
	ExecutionGeneration uint64                        `json:"executionGeneration,omitempty"`
	ApprovedRevision    uint64                        `json:"approvedRevision,omitempty"`
	ApprovedSHA256      string                        `json:"approvedSha256,omitempty"`
	FailureCode         string                        `json:"failureCode,omitempty"`
	FailureMessage      string                        `json:"failureMessage,omitempty"`
	CancelRequested     bool                          `json:"cancelRequested,omitempty"`
	CreatedAt           time.Time                     `json:"createdAt"`
	UpdatedAt           time.Time                     `json:"updatedAt"`
	SourceTurn          string                        `json:"-"`
	Target              environment.RuntimeConstraint `json:"-"`
	MachineID           string                        `json:"-"`
	Submission          *SubmitTurnRequest            `json:"-"`
	// 内部文档序列化通过 dispatchRecord 保存不可公开的恢复资料。
}

type dispatchRecord struct {
	Commands              map[string]string              `json:"commands,omitempty"`
	ResumePhase           string                         `json:"resumePhase,omitempty"`
	InputSHA256           string                         `json:"inputSha256"`
	EnvironmentGeneration uint64                         `json:"environmentGeneration"`
	Operation             ProjectThreadDispatchOperation `json:"operation"`
	RequirementsRevision  uint64                         `json:"requirementsRevision,omitempty"`
	SourceTurn            string                         `json:"sourceTurn"`
	SourceMessageID       string                         `json:"sourceMessageId,omitempty"`
	Target                environment.RuntimeConstraint  `json:"target"`
	MachineID             string                         `json:"machineId"`
	Submission            *SubmitTurnRequest             `json:"submission,omitempty"`
	AcceptedAt            time.Time                      `json:"acceptedAt,omitzero"`
	Fence                 uint64                         `json:"fence"`
	LeaseUntil            time.Time                      `json:"leaseUntil"`
	AvailableAt           time.Time                      `json:"availableAt"`
}

type ProjectDispatchPrincipalResolver interface {
	ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
}

// ProjectDispatchRepository 将工作身份、意图与 outbox 作为单个事务提交；领取与写回均受 fence 保护。
type ProjectDispatchRepository interface {
	CreateDispatch(context.Context, dispatchRecord) (dispatchRecord, error)
	GetDispatch(context.Context, string) (dispatchRecord, error)
	ListDispatches(context.Context, string, string, string, string) ([]dispatchRecord, error)
	ClaimDispatch(context.Context, time.Time, time.Duration) (dispatchRecord, error)
	SaveDispatch(context.Context, dispatchRecord, uint64, uint64, bool) (dispatchRecord, error)
}

func dispatchHash(value any) string {
	data, _ := json.Marshal(value)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func dispatchWorkKey(o ProjectThreadDispatchOperation) string {
	return dispatchHash([]string{o.OrganizationID, o.UserID, o.WorkspaceID, o.ProjectID, o.ParentConversationID, o.WorkItemID})
}
func dispatchTerminal(phase string) bool {
	return phase == "settled" || phase == "cancelled" || phase == "rejected"
}
func dispatchRunnable(phase string) bool {
	return phase != "awaiting_approval" && phase != "planned" && !dispatchTerminal(phase)
}

// dispatchSaveRevision 将调度租约与业务事实分开；无变化轮询不能使用户看到的 CAS 版本失效。
// worker 仅续租/安排下次读取时保留公开版本和业务更新时间，真实状态或用户命令仍推进版本。
func dispatchSaveRevision(next *dispatchRecord, previous dispatchRecord, revision, fence uint64) {
	before, after := previous.Operation, next.Operation
	before.Revision, after.Revision = 0, 0
	before.UpdatedAt, after.UpdatedAt = time.Time{}, time.Time{}
	if fence > 0 && dispatchHash(before) == dispatchHash(after) {
		next.Operation.Revision = previous.Operation.Revision
		next.Operation.UpdatedAt = previous.Operation.UpdatedAt
		return
	}
	next.Operation.Revision = revision + 1
	next.Operation.UpdatedAt = time.Now().UTC()
}
