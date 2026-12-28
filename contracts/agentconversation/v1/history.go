package agentconversationv1

import native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"

const OperationDetailPage = "get.page"
const OperationEventHistory = "events.page"
const OperationConversationState = "conversation.state"

// MessageCursor 定位同一会话内的稳定消息排序；下一页严格读取比它更旧的消息。
type MessageCursor struct {
	Ordinal int64  `json:"ordinal"`
	ID      string `json:"id"`
}

// HistoryQuery 缺省读取最近50条；Before、MessageID与TurnID互斥。
// MessageID定位页包含目标及其更早消息；活跃Turn的源消息额外保留，不改变翻页游标。
type HistoryQuery struct {
	Limit     int            `json:"limit,omitempty"`
	Before    *MessageCursor `json:"before,omitempty"`
	MessageID string         `json:"messageId,omitempty"`
	TurnID    string         `json:"turnId,omitempty"`
}

// HistoryMetadata 明确区分有界消息页和完整历史，不能把空Events解释为没有执行过程。
// SnapshotCursor与消息在同一事务读取；实时订阅从该游标续接，历史补读固定ThroughCursor。
type HistoryMetadata struct {
	Version          int            `json:"version"`
	SnapshotCursor   uint64         `json:"snapshotCursor"`
	NextBefore       *MessageCursor `json:"nextBefore,omitempty"`
	PageMessageIDs   []string       `json:"pageMessageIds"`
	HasNewerMessages bool           `json:"hasNewerMessages"`
	HasOlderMessages bool           `json:"hasOlderMessages"`
	EventsComplete   bool           `json:"eventsComplete"`
	NextEventCursor  *uint64        `json:"nextEventCursor,omitempty"`
	SourceEpoch      string         `json:"sourceEpoch,omitempty"`
}

// EventHistoryQuery 固定历史上界，避免分页追赶正在追加的输出。
// TurnIDs省略表示全部；非空数组只读指定Turn，显式空数组被拒绝。
type EventHistoryQuery struct {
	AfterCursor   uint64   `json:"afterCursor"`
	ThroughCursor uint64   `json:"throughCursor"`
	Limit         int      `json:"limit,omitempty"`
	TurnIDs       []string `json:"turnIds"`
}

// EventHistoryPage 的续页只针对本次过滤集合；无匹配时HasMore=false且无NextCursor。
type EventHistoryPage struct {
	Events        []Event `json:"events"`
	ThroughCursor uint64  `json:"throughCursor"`
	HasMore       bool    `json:"hasMore"`
	NextCursor    *uint64 `json:"nextCursor,omitempty"`
}

// HistoryObservations 只提供读侧用量投影证据，不参与消息历史或实时事件游标。
// Events不含正文、工具参数或输出；Turns只含身份、状态及权限核验需要的冻结来源。
// 控制面复用现有权限过滤后输出RuntimeUsage，不将这些内部证据直接暴露给浏览器。
type HistoryObservations struct {
	Version      int                  `json:"version"`
	ContextUsage *native.ContextUsage `json:"contextUsage,omitempty"`
	Events       []Event              `json:"events"`
	Turns        []Turn               `json:"turns"`
}
