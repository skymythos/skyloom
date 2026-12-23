// Package observability projects task-owned runtime events into a stable query
// model for the Console. Execution metadata and governed Prompt/Response
// content are separate planes: normal trace queries never return message
// bodies, while Content is loaded only by the explicit content endpoint.
package observability

import (
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

type Availability string

const (
	AvailabilityAvailable Availability = "available"
	AvailabilityPartial   Availability = "partial"
	AvailabilityDegraded  Availability = "degraded"
	AvailabilityExpired   Availability = "expired"
)

type Overview struct {
	TaskID          string        `json:"taskId"`
	TraceID         string        `json:"traceId"`
	Availability    Availability  `json:"availability"`
	Status          string        `json:"status"`
	FlowID          string        `json:"flowId"`
	FlowVersion     string        `json:"flowVersion"`
	StartedAt       time.Time     `json:"startedAt"`
	EndedAt         *time.Time    `json:"endedAt,omitempty"`
	DurationMS      int64         `json:"durationMs"`
	CompletedStages int           `json:"completedStages"`
	FailedStages    int           `json:"failedStages"`
	Attempts        int           `json:"attempts"`
	AgentTurns      int           `json:"agentTurns"`
	LLMCalls        int           `json:"llmCalls"`
	ToolCalls       int           `json:"toolCalls"`
	ToolErrors      int           `json:"toolErrors"`
	Tokens          TokenUsage    `json:"tokens"`
	Cost            CostSummary   `json:"cost"`
	WorkNodes       []StageRollup `json:"worknodes"`
	Warnings        []string      `json:"warnings"`
}

type TokenUsage struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	Unclassified int64 `json:"unclassified"`
	Reasoning    int64 `json:"reasoning"`
	CacheRead    int64 `json:"cacheRead"`
	CacheWrite   int64 `json:"cacheWrite"`
}

// CostSummary 汇总已知金额，同时保留尚未完整计价的调用数量。
type CostSummary struct {
	Available    bool    `json:"available"`
	Status       string  `json:"status,omitempty"`
	Currency     string  `json:"currency,omitempty"`
	EstimatedUSD float64 `json:"estimatedUsd,omitempty"`
	Calls        int     `json:"calls"`
	UnknownCalls int     `json:"unknownCalls"`
}

func (c *CostSummary) Add(breakdown llmcost.Breakdown) {
	if breakdown.HasAmount() {
		c.Currency = "USD"
		c.EstimatedUSD += breakdown.TotalUSD
		c.Calls++
	}
	if !breakdown.Available {
		c.UnknownCalls++
	}
	c.updateStatus()
}

func (c *CostSummary) merge(other CostSummary) {
	c.EstimatedUSD += other.EstimatedUSD
	c.Calls += other.Calls
	c.UnknownCalls += other.UnknownCalls
	if other.Currency != "" {
		c.Currency = other.Currency
	}
	c.updateStatus()
}

func (c *CostSummary) updateStatus() {
	c.Available = c.Calls > 0 && c.UnknownCalls == 0
	switch {
	case c.Available:
		c.Status = llmcost.StatusComplete
	case c.Calls > 0:
		c.Status = llmcost.StatusPartial
	default:
		c.Status = llmcost.StatusUnknown
	}
}

func (u *TokenUsage) Add(other TokenUsage) {
	u.Input += other.Input
	u.Output += other.Output
	u.Unclassified += other.Unclassified
	u.Reasoning += other.Reasoning
	u.CacheRead += other.CacheRead
	u.CacheWrite += other.CacheWrite
}

func (u TokenUsage) Total() int64 {
	// Reasoning is an informational subset of Output for Codex/OpenAI usage,
	// not an additional billable bucket. Input is normalized to exclude the two
	// cache buckets, so the remaining fields are mutually exclusive.
	return u.Input + u.Output + u.Unclassified + u.CacheRead + u.CacheWrite
}

type StageRollup struct {
	WorkNodeID string      `json:"workNodeId"`
	Title      string      `json:"title"`
	Status     string      `json:"status"`
	Attempt    int         `json:"attempt"`
	DurationMS int64       `json:"durationMs"`
	AgentTurns int         `json:"agentTurns"`
	LLMCalls   int         `json:"llmCalls"`
	ToolCalls  int         `json:"toolCalls"`
	ToolErrors int         `json:"toolErrors"`
	Tokens     TokenUsage  `json:"tokens"`
	Cost       CostSummary `json:"cost"`
	Failure    string      `json:"failure,omitempty"`
}

type Trace struct {
	TraceIDs     []string     `json:"traceIds,omitempty"`
	TaskID       string       `json:"taskId"`
	TraceID      string       `json:"traceId"`
	Availability Availability `json:"availability"`
	Spans        []Span       `json:"spans"`
	Warnings     []string     `json:"warnings"`
}

// Span 使用 (TraceID, ID) 定位；Runtime 投影标识不能当作导出的 OTel 标识。
type Span struct {
	TraceID                string            `json:"traceId"`
	IdentitySource         string            `json:"identitySource"`
	TimingStatus           string            `json:"timingStatus"`
	ModelCallID            string            `json:"modelCallId,omitempty"`
	AgentID                string            `json:"agentId,omitempty"`
	AgentExecutionID       string            `json:"agentExecutionId,omitempty"`
	ParentAgentExecutionID string            `json:"parentAgentExecutionId,omitempty"`
	Events                 *[]SpanEvent      `json:"events,omitempty"`
	Links                  *[]SpanLink       `json:"links,omitempty"`
	ID                     string            `json:"id"`
	ParentID               string            `json:"parentId,omitempty"`
	Name                   string            `json:"name"`
	Status                 string            `json:"status"`
	WorkNodeID             string            `json:"workNodeId,omitempty"`
	Attempt                int               `json:"attempt,omitempty"`
	SessionID              string            `json:"sessionId,omitempty"`
	ToolCallID             string            `json:"toolCallId,omitempty"`
	StartedAt              time.Time         `json:"startedAt"`
	EndedAt                *time.Time        `json:"endedAt,omitempty"`
	DurationMS             int64             `json:"durationMs"`
	Summary                string            `json:"summary,omitempty"`
	Attributes             map[string]string `json:"attributes"`
	Tokens                 TokenUsage        `json:"tokens"`
	ProviderID             string            `json:"providerId,omitempty"`
	ModelID                string            `json:"modelId,omitempty"`
	Cost                   llmcost.Breakdown `json:"cost"`
	StartSeq               uint64            `json:"startSeq,omitempty"`
	EndSeq                 uint64            `json:"endSeq,omitempty"`
}

// SpanEvent 保留调用内部事实；Attributes 只包含观测白名单，不返回受控正文。
type SpanEvent struct {
	Name       string            `json:"name"`
	Timestamp  *time.Time        `json:"timestamp,omitempty"`
	Attributes map[string]string `json:"attributes"`
}

// SpanLink 表示跨调用因果关联，不转换成 parentId。
type SpanLink struct {
	TraceID    string            `json:"traceId"`
	SpanID     string            `json:"spanId"`
	Attributes map[string]string `json:"attributes"`
}

type Metrics struct {
	TaskID       string       `json:"taskId"`
	TraceID      string       `json:"traceId"`
	Availability Availability `json:"availability"`
	Series       []Series     `json:"series"`
	Warnings     []string     `json:"warnings"`
}

// Content is the governed Prompt/Response plane. It is deliberately separate
// from Span.Attributes so large or sensitive bodies cannot accidentally leak
// through trace lists, metrics labels or generic backend queries.
type Content struct {
	TaskID       string          `json:"taskId"`
	RunID        string          `json:"runId,omitempty"`
	TraceID      string          `json:"traceId"`
	Availability Availability    `json:"availability"`
	Items        []ContentRecord `json:"items"`
	Warnings     []string        `json:"warnings"`
}

const ContentBoundaryWarning = "仅展示 Runner 实际可证实的内容；供应商或 Agent Runtime 内部隐式 system prompt 与最终 wire envelope 不可见"

type ContentRecord struct {
	TraceID     string `json:"traceId,omitempty"`
	SpanID      string `json:"spanId,omitempty"`
	ModelCallID string `json:"modelCallId,omitempty"`

	ID           string    `json:"id"`
	RunID        string    `json:"runId,omitempty"`
	Role         string    `json:"role"`
	Source       string    `json:"source"`
	MessageID    string    `json:"messageId,omitempty"`
	ContentType  string    `json:"contentType,omitempty"`
	WorkNodeID   string    `json:"workNodeId,omitempty"`
	SessionID    string    `json:"sessionId,omitempty"`
	Attempt      int       `json:"attempt,omitempty"`
	Sequence     uint64    `json:"sequence"`
	Body         string    `json:"body"`
	SizeBytes    int64     `json:"sizeBytes"`
	SHA256       string    `json:"sha256,omitempty"`
	Truncated    bool      `json:"truncated"`
	CapturedAt   time.Time `json:"capturedAt"`
	WorkloadKind string    `json:"workloadKind,omitempty"`
	WorkloadID   string    `json:"workloadId,omitempty"`
}

type Series struct {
	Name   string  `json:"name"`
	Unit   string  `json:"unit"`
	Points []Point `json:"points"`
}

type Point struct {
	Attempt    int     `json:"attempt,omitempty"`
	Label      string  `json:"label"`
	Value      float64 `json:"value"`
	WorkNodeID string  `json:"workNodeId,omitempty"`
}

type Report struct {
	Overview Overview `json:"overview"`
	Trace    Trace    `json:"trace"`
	Metrics  Metrics  `json:"metrics"`
	Content  Content  `json:"content"`
}
