package agentconversationv1

import "time"

// ThreadOverview 是当前代次的读取投影；客户端不能以看板列修改执行事实。
type ThreadOverview struct {
	Progress             *ThreadProgress   `json:"progress,omitempty"`
	LastProgressAt       *time.Time        `json:"lastProgressAt,omitempty"`
	ExecutionState       string            `json:"executionState,omitempty"`
	ReviewState          string            `json:"reviewState,omitempty"`
	BoardColumn          string            `json:"boardColumn,omitempty"`
	Blocker              *ThreadBlocker    `json:"blocker,omitempty"`
	ExecutionGeneration  uint64             `json:"executionGeneration,omitempty"`
	RequirementsRevision uint64             `json:"requirementsRevision,omitempty"`
	LatestDelivery       *DeliveryRevision  `json:"latestDelivery,omitempty"`
	LinkedTasks          []ThreadLinkedTask `json:"linkedTasks,omitempty"`
}

type ThreadLinkedTask struct {
	TaskID string `json:"taskId"`
	Title  string `json:"title,omitempty"`
	Status string `json:"status,omitempty"`
	Link   string `json:"link,omitempty"`
}
type ThreadBlocker struct {
	Code         string     `json:"code,omitempty"`
	Reason       string     `json:"reason,omitempty"`
	Owner        string     `json:"owner,omitempty"`
	NextAction   string     `json:"nextAction,omitempty"`
	WaitingSince *time.Time `json:"waitingSince,omitempty"`
}

// ThreadOperationBinding 在没有活动执行时绑定新业务代次，同一版本重放不递增。
type ThreadOperationBinding struct {
	WorkItemID         string   `json:"workItemId"`
	OperationRevision  uint64   `json:"operationRevision"`
	Objective          string   `json:"objective"`
	AcceptanceCriteria []string `json:"acceptanceCriteria"`
	ExpectedRevision   uint64   `json:"expectedRevision"`
}

// DeliveryRevision 保存平台观察到的执行证据；验证未运行不能被文本升级成通过。
type DeliveryRevision struct {
	OutputRef            string                 `json:"outputRef,omitempty"`
	OutputDigest         string                 `json:"outputDigest,omitempty"`
	Summary              string                 `json:"summary,omitempty"`
	HasRepositoryChanges *bool                  `json:"hasRepositoryChanges,omitempty"`
	EvidenceSource       string                 `json:"evidenceSource,omitempty"`
	MissingEvidence      []string               `json:"missingEvidence,omitempty"`
	ID                   string                 `json:"id"`
	Digest               string                 `json:"digest"`
	WorkItemID           string                 `json:"workItemId,omitempty"`
	ThreadID             string                 `json:"threadId"`
	TurnID               string                 `json:"turnId"`
	RequirementsRevision uint64                 `json:"requirementsRevision,omitempty"`
	ExecutionGeneration  uint64                 `json:"executionGeneration,omitempty"`
	ExecutionStatus      string                 `json:"executionStatus"`
	Verification         []DeliveryVerification `json:"verification"`
	Repositories         []ThreadRepository     `json:"repositories,omitempty"`
	CreatedAt            time.Time              `json:"createdAt"`
}
type DeliveryVerification struct {
	Name        string `json:"name"`
	Status      string `json:"status"`
	EvidenceRef string `json:"evidenceRef,omitempty"`
}

// ThreadProgress 仅引用持久业务转移；token、心跳和普通更新时间不是进展证据。
type ThreadProgress struct {
	Summary    string    `json:"summary"`
	SourceRef  string    `json:"sourceRef"`
	Kind       string    `json:"kind"`
	OccurredAt time.Time `json:"occurredAt"`
}
