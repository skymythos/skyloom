package agentconversationv1

import "time"

// WorkItemDependency 绑定指定上游版本；不能以标题、最新成功或旧验收替代该证据。
type WorkItemDependency struct {
	WorkItemID           string `json:"workItemId"`
	OperationRevision    uint64 `json:"operationRevision"`
	RequirementsRevision uint64 `json:"requirementsRevision"`
	Condition            string `json:"condition"`
	InheritBaseline      bool   `json:"inheritBaseline,omitempty"`
}

type WorkItemDependencyState struct {
	WorkItemDependency
	DownstreamWorkItemID string `json:"downstreamWorkItemId"`
	State                string `json:"state"`
	Reason               string `json:"reason,omitempty"`
	ThreadID             string `json:"threadId,omitempty"`
	TurnID               string `json:"turnId,omitempty"`
	DeliveryID           string `json:"deliveryId,omitempty"`
}

// ProjectCapacity 是执行器资源池事实；本项目数量与全资源池占用分开，不由看板列推算。
type ProjectCapacity struct {
	Known         bool      `json:"known"`
	Limit         int       `json:"limit"`
	Live          int       `json:"live"`
	Busy          int       `json:"busy"`
	Starting      int       `json:"starting"`
	Waiting       int       `json:"waiting"`
	Available     int       `json:"available"`
	ProjectBusy   int       `json:"projectBusy"`
	ProjectQueued int       `json:"projectQueued"`
	Source        string    `json:"source"`
	ObservedAt    time.Time `json:"observedAt"`
}

// DurationTotal 只累计有持久起止证据的闭合区间；开放区间由客户端按同一当前时间显示。
// 未知历史用UnknownIntervals表达，不填造零耗时；所有数量单位为毫秒。
type DurationTotal struct {
	Milliseconds     int64       `json:"milliseconds"`
	OpenSince        []time.Time `json:"openSince"`
	UnknownIntervals int         `json:"unknownIntervals"`
	Status           string      `json:"status"`
}

type ProjectCycleMetrics struct {
	Queued         DurationTotal `json:"queued"`
	Executing      DurationTotal `json:"executing"`
	Blocked        DurationTotal `json:"blocked"`
	AwaitingReview DurationTotal `json:"awaitingReview"`
}

// RuntimeCost 是运行时报告费用，不是账单或结算；缺失金额必须保持unknown/partial。
type RuntimeCost struct {
	Currency       string   `json:"currency"`
	Status         string   `json:"status"`
	KnownAmountUSD *float64 `json:"knownAmountUsd"`
	KnownSamples   int      `json:"knownSamples"`
	UnknownSamples int      `json:"unknownSamples"`
	Source         string   `json:"source"`
}

type ProjectTokenUsage struct {
	InputTokens      int64  `json:"inputTokens"`
	OutputTokens     int64  `json:"outputTokens"`
	ReasoningTokens  int64  `json:"reasoningTokens"`
	CacheReadTokens  int64  `json:"cacheReadTokens"`
	CacheWriteTokens int64  `json:"cacheWriteTokens"`
	Status           string `json:"status"`
}

type ThreadAnalytics struct {
	ThreadID string              `json:"threadId"`
	Turns    int                 `json:"turns"`
	Cost     RuntimeCost         `json:"cost"`
	Tokens   ProjectTokenUsage   `json:"tokens"`
	Cycle    ProjectCycleMetrics `json:"cycle"`
}

type ProjectAnalytics struct {
	From         *time.Time          `json:"from"`
	To           *time.Time          `json:"to"`
	ObservedAt   time.Time           `json:"observedAt"`
	Cost         RuntimeCost         `json:"cost"`
	AcceptedCost RuntimeCost         `json:"acceptedCost"`
	Tokens       ProjectTokenUsage   `json:"tokens"`
	Cycle        ProjectCycleMetrics `json:"cycle"`
	Threads      []ThreadAnalytics   `json:"threads"`
}

// ProjectSourceEvent 是Runner本地事务事件；跨服务项目顺序由控制面的只读投影日志分配。
type ProjectSourceEvent struct {
	DispatchID           string    `json:"dispatchId,omitempty"`
	DispatchRevision     uint64    `json:"dispatchRevision,omitempty"`
	SchemaVersion        int       `json:"schemaVersion"`
	WorkspaceID          string    `json:"workspaceId"`
	ProjectID            string    `json:"projectId"`
	ParentConversationID string    `json:"parentConversationId,omitempty"`
	Sequence             uint64    `json:"sequence"`
	EventID              string    `json:"eventId"`
	Type                 string    `json:"type"`
	ThreadID             string    `json:"threadId,omitempty"`
	WorkItemID           string    `json:"workItemId,omitempty"`
	ThreadRevision       uint64    `json:"threadRevision,omitempty"`
	ExecutionGeneration  uint64    `json:"executionGeneration,omitempty"`
	RequirementsRevision uint64    `json:"requirementsRevision,omitempty"`
	TurnID               string    `json:"turnId,omitempty"`
	OccurredAt           time.Time `json:"occurredAt"`
	CausationID          string    `json:"causationId"`
}

type ProjectThreadSnapshot struct {
	DispatchAuthority    *ProjectDispatchAuthority    `json:"dispatchAuthority,omitempty"`
	Dispatches           []ProjectDispatchCycleRecord `json:"dispatches,omitempty"`
	WorkItems            []ProjectWorkItem            `json:"workItems,omitempty"`
	SchemaVersion        int                          `json:"schemaVersion"`
	WorkspaceID          string                       `json:"workspaceId"`
	ProjectID            string                       `json:"projectId"`
	ParentConversationID string                       `json:"parentConversationId"`
	Watermark            uint64                       `json:"watermark"`
	RetainedAfter        uint64                       `json:"retainedAfter"`
	ObservedAt           time.Time                    `json:"observedAt"`
	Threads              []Thread                     `json:"threads"`
	Capacity             ProjectCapacity              `json:"capacity"`
	Analytics            ProjectAnalytics             `json:"analytics"`
}

type ProjectSourceEvents struct {
	SchemaVersion int                  `json:"schemaVersion"`
	Events        []ProjectSourceEvent `json:"events"`
	NextCursor    uint64               `json:"nextCursor"`
	Watermark     uint64               `json:"watermark"`
	ResetRequired bool                 `json:"resetRequired"`
}

type ProjectWorkbenchScope struct {
	Key                  string `json:"key"`
	WorkspaceID          string `json:"workspaceId"`
	ProjectID            string `json:"projectId"`
	ParentConversationID string `json:"parentConversationId"`
	RuntimeGeneration    uint64 `json:"runtimeGeneration"`
	MachineID            string `json:"machineId,omitempty"`
}

type ProjectWorkItem struct {
	ID                   string                    `json:"id"`
	OperationID          string                    `json:"operationId"`
	OperationRevision    uint64                    `json:"operationRevision"`
	RequirementsRevision uint64                    `json:"requirementsRevision"`
	ThreadID             string                    `json:"threadId,omitempty"`
	TurnID               string                    `json:"turnId,omitempty"`
	Title                string                    `json:"title"`
	Phase                string                    `json:"phase"`
	Priority             int                       `json:"priority"`
	FailureCode          string                    `json:"failureCode,omitempty"`
	FailureMessage       string                    `json:"failureMessage,omitempty"`
	Dependencies         []WorkItemDependencyState `json:"dependencies"`
	CreatedAt            time.Time                 `json:"createdAt"`
	UpdatedAt            time.Time                 `json:"updatedAt"`
}

// ProjectWorkbenchSnapshot 是已观察到的源版本的一致读取投影；不是跨PG/SQLite原子执行事务。
type ProjectWorkbenchSnapshot struct {
	SchemaVersion int                   `json:"schemaVersion"`
	Scope         ProjectWorkbenchScope `json:"scope"`
	Watermark     uint64                `json:"watermark"`
	SourceCursor  uint64                `json:"sourceCursor"`
	ObservedAt    time.Time             `json:"observedAt"`
	Stale         bool                  `json:"stale"`
	StaleReason   string                `json:"staleReason,omitempty"`
	Threads       []Thread              `json:"threads"`
	WorkItems     []ProjectWorkItem     `json:"workItems"`
	Capacity      ProjectCapacity       `json:"capacity"`
	Analytics     ProjectAnalytics      `json:"analytics"`
}

type ProjectWorkbenchEvent struct {
	SchemaVersion   int                       `json:"schemaVersion"`
	ScopeKey        string                    `json:"scopeKey"`
	ProjectSequence uint64                    `json:"projectSequence"`
	EventID         string                    `json:"eventId"`
	Type            string                    `json:"type"`
	OccurredAt      time.Time                 `json:"occurredAt"`
	CausationID     string                    `json:"causationId"`
	ThreadID        string                    `json:"threadId,omitempty"`
	ThreadRevision  uint64                    `json:"threadRevision,omitempty"`
	Generation      uint64                    `json:"executionGeneration,omitempty"`
	WorkItemID      string                    `json:"workItemId,omitempty"`
	TurnID          string                    `json:"turnId,omitempty"`
	Snapshot        *ProjectWorkbenchSnapshot `json:"snapshot,omitempty"`
}

type ProjectWorkbenchEvents struct {
	Snapshot      *ProjectWorkbenchSnapshot `json:"snapshot,omitempty"`
	SchemaVersion int                       `json:"schemaVersion"`
	Scope         ProjectWorkbenchScope     `json:"scope"`
	Events        []ProjectWorkbenchEvent   `json:"events"`
	NextCursor    uint64                    `json:"nextCursor"`
	Watermark     uint64                    `json:"watermark"`
	ResetRequired bool                      `json:"resetRequired"`
}
