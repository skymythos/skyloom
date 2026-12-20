package executionrun

import "time"

// ToolContent 是经过脱敏和大小限制的工具正文；Truncated 明确表示没有保留完整原文。
type ToolContent struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
}

// ToolCall 是一次 Attempt 内工具调用的最新事实。ID 包含 Attempt 和 Session 身份，
// 同名工具并行或节点重试不会合并。列表省略 Input/Output，显式正文读取才返回它们。
type ToolCall struct {
	ID                string       `json:"id"`
	NodeID            string       `json:"nodeId"`
	AttemptID         string       `json:"attemptId"`
	Attempt           int          `json:"attempt"`
	Generation        uint64       `json:"generation"`
	RuntimeGeneration uint64       `json:"runtimeGeneration"`
	SessionID         string       `json:"sessionId"`
	ToolCallID        string       `json:"toolCallId"`
	Name              string       `json:"name"`
	Kind              string       `json:"kind"`
	Status            string       `json:"status"`
	Sequence          uint64       `json:"sequence"`
	StartedAt         *time.Time   `json:"startedAt,omitempty"`
	FinishedAt        *time.Time   `json:"finishedAt,omitempty"`
	ObservedAt        time.Time    `json:"observedAt"`
	UpdatedAt         time.Time    `json:"updatedAt"`
	Input             *ToolContent `json:"input,omitempty"`
	Output            *ToolContent `json:"output,omitempty"`
}

// ToolSyncPage 是 Worker 的增量快照页。Next 是已返回的最后修订号；
// 更新同一调用会分配更大的修订号，所以翻页期间发生的更新仍能被下一次同步看到。
type ToolSyncPage struct {
	Calls   []ToolCall `json:"calls"`
	Next    uint64     `json:"next"`
	HasMore bool       `json:"hasMore"`
}

// ToolSyncLimit 限制一页工具正文的最大传输体积。
const ToolSyncLimit = 20
