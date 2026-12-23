package automation

import "time"

// Event is the common ingress envelope. Routing state is persisted separately.
type Event struct {
	// DeliveryDigest 是验签后原始投递的摘要，只用于全局入口去重。
	DeliveryDigest string         `json:"deliveryDigest,omitempty"`
	ID             string         `json:"id"`
	WorkspaceID    string         `json:"workspaceId"`
	Source         string         `json:"source"`
	Type           string         `json:"type"`
	Subject        string         `json:"subject,omitempty"`
	OccurredAt     time.Time      `json:"occurredAt"`
	Data           map[string]any `json:"data"`
	CorrelationID  string         `json:"correlationId"`
	CausationID    string         `json:"causationId,omitempty"`
	Depth          int            `json:"depth"`
	ReceivedAt     time.Time      `json:"receivedAt"`
}

type Subscription struct {
	Origin       *MessageOrigin `json:"origin,omitempty"`
	ID           string         `json:"id"`
	WorkspaceID  string         `json:"workspaceId"`
	Generation   uint64         `json:"generation"`
	Enabled      bool           `json:"enabled"`
	Source       string         `json:"source"`
	Type         string         `json:"type"`
	Subject      string         `json:"subject,omitempty"`
	Filters      *EventFilters  `json:"filters,omitempty"`
	DefinitionID string         `json:"definitionId"`
	Revision     uint64         `json:"revision"`
	CreatedBy    string         `json:"createdBy"`
	// Inputs contains constants; Mapping maps parameter names to dot paths in event.data.
	Inputs  map[string]any    `json:"inputs"`
	Mapping map[string]string `json:"mapping"`
	// Derived 表示订阅由 Automation 的 event 触发器派生，而不是用户手工创建。
	// 同步集合时只停用带这个标记（或分配在 flow-<definitionId>-evt- 前缀下）的订阅，
	// 手工订阅即使指向同一定义也不受影响。旧数据的标记缺省为 false。
	Derived bool `json:"derived,omitempty"`
	// 已退役的 Agent Cowork 助手的触发器还存了 agentCoworkId 和 causation；解码时忽略它们。
}

type EventReceipt struct {
	Event  Event        `json:"event"`
	Status string       `json:"status"`
	Routes []EventRoute `json:"routes"`
}

type EventRoute struct {
	ID             string `json:"id"`
	SubscriptionID string `json:"subscriptionId"`
	// Status 是 pending、admitted、rejected、canceled、expired 或 skipped。
	// skipped 是终态：定义忙且忙时策略为 skip，本次触发不创建 Run。
	Status   string `json:"status"`
	RunID    string `json:"runId,omitempty"`
	Failure  string `json:"failure,omitempty"`
	Attempts int    `json:"attempts"`
}
