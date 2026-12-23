package agentconversationv1

import "time"

type ThreadState string

const (
	ThreadPreparing ThreadState = "preparing"
	ThreadActive    ThreadState = "active"
	ThreadCleaning  ThreadState = "cleaning"
	ThreadCleaned   ThreadState = "cleaned"
	ThreadFailed    ThreadState = "failed"
)

type ThreadReviewStatus string

const (
	ThreadReviewPending  ThreadReviewStatus = "pending"
	ThreadReviewAccepted ThreadReviewStatus = "accepted"
	ThreadReviewRejected ThreadReviewStatus = "rejected"
)

// ThreadRepository 保存实际登记的仓库关联；Path 相对项目 repositories，WorktreePath 是独立绝对目录。
type ThreadRepository struct {
	RemoteURL     string `json:"remoteUrl,omitempty"`
	Branch        string `json:"branch,omitempty"`
	BaseBranch    string `json:"baseBranch,omitempty"`
	BaseHead      string `json:"baseHead,omitempty"`
	ContentDigest string `json:"contentDigest,omitempty"`
	DiffDigest    string `json:"diffDigest,omitempty"`
	Changed       bool   `json:"changed,omitempty"`
	Path          string `json:"path"`
	Name          string `json:"name"`
	Head          string `json:"head,omitempty"`
	WorktreePath  string `json:"worktreePath,omitempty"`
}

// ThreadModelRef 记录子执行的模型选择；实际模型与凭据版本在 Turn 入队时冻结。
type ThreadModelRef struct {
	GatewayID string `json:"gatewayId"`
	Model     string `json:"model"`
}

// ThreadUpstreamDelivery 冻结上游已满足条件交付的只读摘要与仓库引用，供下游 Thread 受管承接。
type ThreadUpstreamDelivery struct {
	WorkItemID     string             `json:"workItemId"`
	ThreadID       string             `json:"threadId"`
	Title          string             `json:"title,omitempty"`
	DeliveryID     string             `json:"deliveryId,omitempty"`
	DeliveryDigest string             `json:"deliveryDigest,omitempty"`
	Summary        string             `json:"summary,omitempty"`
	InheritBase    bool               `json:"inheritBaseline,omitempty"`
	Repositories   []ThreadRepository `json:"repositories,omitempty"`
}

// Thread 与同 ID 会话一起持久化；discussion 仅保存导航生命周期，execution 的 Context 冻结项目约定和有效记忆。
type Thread struct {
	SourceMessageID string `json:"sourceMessageId,omitempty"`
	// NativeLoopAllowed 是 Runner 从原始 kind 派生的只读能力；缺失默认关闭。
	// 不授予工具权限，也不代表验收通过；服务端不得信任持久或客户端自报值。
	NativeLoopAllowed    bool               `json:"nativeLoopAllowed,omitempty"`
	Source               string             `json:"source,omitempty"`
	Kind                 string             `json:"kind,omitempty"`
	WorkItemID           string             `json:"workItemId,omitempty"`
	RequirementsRevision uint64             `json:"requirementsRevision,omitempty"`
	ExecutionGeneration  uint64             `json:"executionGeneration,omitempty"`
	OperationRevision    uint64             `json:"operationRevision,omitempty"`
	AcceptanceCriteria   []string           `json:"acceptanceCriteria,omitempty"`
	Archived             bool               `json:"archived,omitempty"`
	Overview             *ThreadOverview    `json:"overview,omitempty"`
	RuntimeID            string             `json:"runtimeId,omitempty"`
	ModelRef             *ThreadModelRef    `json:"modelRef,omitempty"`
	ID                   string             `json:"id"`
	SourceTurnID         string             `json:"sourceTurnId,omitempty"`
	LastTurnStatus       string             `json:"lastTurnStatus,omitempty"`
	ActiveTurnCount      int                `json:"activeTurnCount"`
	WorkspaceID          string             `json:"workspaceId"`
	ProjectID            string             `json:"projectId"`
	ParentConversationID string             `json:"parentConversationId"`
	Name                 string             `json:"name"`
	Title                string             `json:"title"`
	Objective            string             `json:"objective"`
	Context              ProjectContext     `json:"context"`
	Repositories         []ThreadRepository       `json:"repositories"`
	UpstreamDeliveries   []ThreadUpstreamDelivery `json:"upstreamDeliveries,omitempty"`
	RootPath             string             `json:"rootPath,omitempty"`
	State                ThreadState        `json:"state"`
	ReviewStatus         ThreadReviewStatus `json:"reviewStatus,omitempty"`
	ReviewNote           string             `json:"reviewNote,omitempty"`
	Revision             uint64             `json:"revision"`
	CreatedAt            time.Time          `json:"createdAt"`
	UpdatedAt            time.Time          `json:"updatedAt"`
}

type ThreadCreate struct {
	SourceMessageID      string          `json:"sourceMessageId,omitempty"`
	RuntimeID            string          `json:"runtimeId,omitempty"`
	ModelRef             *ThreadModelRef `json:"modelRef,omitempty"`
	ParentConversationID string                   `json:"parentConversationId"`
	Title                string                   `json:"title"`
	Objective            string                   `json:"objective"`
	Repositories         []string                 `json:"repositories"`
	UpstreamDeliveries   []ThreadUpstreamDelivery `json:"upstreamDeliveries,omitempty"`
}

type ThreadReview struct {
	DeliveryID           string             `json:"deliveryId,omitempty"`
	DeliveryDigest       string             `json:"deliveryDigest,omitempty"`
	RequirementsRevision uint64             `json:"requirementsRevision,omitempty"`
	ExecutionGeneration  uint64             `json:"executionGeneration,omitempty"`
	Status               ThreadReviewStatus `json:"status"`
	Source               string             `json:"source,omitempty"`
	Note                 string             `json:"note"`
	ExpectedRevision     uint64             `json:"expectedRevision"`
}

type ThreadCleanup struct {
	DiscardChanges   bool   `json:"discardChanges"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}
