package observability

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ContextReport 是上下文观测接口的稳定合同：请求来自 llm.call，工具来自
// tool.call，正文只以内容记录元数据引用，不在这里返回 body。
type ContextReport struct {
	TaskID       string           `json:"taskId,omitempty"`
	RunID        string           `json:"runId,omitempty"`
	TraceID      string           `json:"traceId,omitempty"`
	WorkNodeID   string           `json:"workNodeId,omitempty"`
	Attempt      int              `json:"attempt,omitempty"`
	Availability Availability     `json:"availability"`
	Coverage     ContextCoverage  `json:"coverage"`
	Requests     []ContextRequest `json:"requests"`
	Items        []ContextItem    `json:"items"`
	Events       []ContextEvent   `json:"events"`
	Warnings     []string         `json:"warnings"`
	Total        int              `json:"total"`
	Offset       int              `json:"offset"`
	Limit        int              `json:"limit"`
}

type ContextCoverage struct {
	TotalLLMCalls     int  `json:"totalLLMCalls"`
	WithContext       int  `json:"withContext"`
	WithBreakdown     int  `json:"withBreakdown"`
	WithContent       int  `json:"withContent"`
	ContentEnabled    bool `json:"contentEnabled"`
	ContentAuthorized bool `json:"contentAuthorized"`
}

type ContextRequest struct {
	RequestID       string           `json:"requestId"`
	ModelCallID     string           `json:"modelCallId,omitempty"`
	TurnSpanID      string           `json:"turnSpanId,omitempty"`
	Index           int              `json:"index"`
	StartedAt       time.Time        `json:"startedAt"`
	EndedAt         *time.Time       `json:"endedAt,omitempty"`
	Model           string           `json:"model,omitempty"`
	Provider        string           `json:"provider,omitempty"`
	SessionID       string           `json:"sessionId,omitempty"`
	WorkNodeID      string           `json:"workNodeId,omitempty"`
	Attempt         int              `json:"attempt,omitempty"`
	UsedTokens      *int64           `json:"usedTokens,omitempty"`
	CapacityTokens  *int64           `json:"capacityTokens,omitempty"`
	InputTokens     int64            `json:"inputTokens,omitempty"`
	OutputTokens    int64            `json:"outputTokens,omitempty"`
	CacheReadTokens int64            `json:"cacheReadTokens,omitempty"`
	CostUSD         *float64         `json:"costUsd,omitempty"`
	Breakdown       []ContextSegment `json:"breakdown"`
	Source          string           `json:"source"`
	Provenance      string           `json:"provenance"`
	ToolCallIDs     []string         `json:"toolCallIds"`
	ContentIDs      []string         `json:"contentIds"`
}

type ContextItem struct {
	ID         string   `json:"id"`
	RequestID  string   `json:"requestId"`
	Kind       string   `json:"kind"`
	Category   string   `json:"category,omitempty"`
	Name       string   `json:"name"`
	Meta       string   `json:"meta,omitempty"`
	Tokens     int64    `json:"tokens"`
	Status     string   `json:"status,omitempty"`
	SpanID     string   `json:"spanId,omitempty"`
	ContentID  string   `json:"contentId,omitempty"`
	ContentIDs []string `json:"contentIds,omitempty"`
	Body       string   `json:"body,omitempty"`
	Provenance string   `json:"provenance"`
}

type ContextEvent struct {
	Kind        string    `json:"kind"`
	At          time.Time `json:"at"`
	RequestID   string    `json:"requestId,omitempty"`
	DeltaTokens int64     `json:"deltaTokens"`
	Source      string    `json:"source"`
}

// BuildContextReport 从现有 Trace/Content 投影生成上下文页面的合同。
// 没有 seq 的持久化 span 按时间窗归并，并显式标记 reconstructed。
func BuildContextReport(report Report, workNodeID string, attempt int) ContextReport {
	result := ContextReport{
		TaskID: report.Overview.TaskID, RunID: report.Content.RunID, TraceID: report.Trace.TraceID,
		WorkNodeID: workNodeID, Attempt: attempt, Availability: report.Trace.Availability,
		Coverage: ContextCoverage{}, Requests: []ContextRequest{}, Items: []ContextItem{}, Events: []ContextEvent{},
		Warnings: dedupeStrings(append(append([]string{}, report.Trace.Warnings...), report.Content.Warnings...)),
	}
	spans := filterContextSpans(report.Trace.Spans, workNodeID, attempt)
	snapshots := make([]ContextRequest, 0)
	for _, span := range spans {
		if span.Name != "llm.call" {
			continue
		}
		used, capacity, breakdown := contextSpanValues(span)
		if used == nil {
			continue
		}
		request := ContextRequest{
			RequestID: span.ID, ModelCallID: span.ModelCallID, TurnSpanID: span.ParentID, StartedAt: span.StartedAt, EndedAt: span.EndedAt,
			Model: span.ModelID, Provider: span.ProviderID, SessionID: span.SessionID, WorkNodeID: span.WorkNodeID, Attempt: span.Attempt,
			UsedTokens: used, CapacityTokens: capacity, InputTokens: span.Tokens.Input, OutputTokens: span.Tokens.Output,
			CacheReadTokens: span.Tokens.CacheRead, Breakdown: breakdown, Source: "model", Provenance: "measured",
			ToolCallIDs: []string{}, ContentIDs: []string{},
		}
		if span.Cost.Available || span.Cost.TotalUSD != 0 {
			cost := span.Cost.TotalUSD
			request.CostUSD = &cost
		}
		snapshots = append(snapshots, request)
	}
	if len(snapshots) == 0 {
		for _, span := range spans {
			if span.Name != "agent.turn" {
				continue
			}
			used, capacity, breakdown := contextSpanValues(span)
			if used == nil {
				continue
			}
			snapshots = append(snapshots, ContextRequest{
				RequestID: span.ID, ModelCallID: span.ModelCallID, StartedAt: span.StartedAt, EndedAt: span.EndedAt,
				Model: span.ModelID, Provider: span.ProviderID, SessionID: span.SessionID, WorkNodeID: span.WorkNodeID, Attempt: span.Attempt,
				UsedTokens: used, CapacityTokens: capacity, Breakdown: breakdown, Source: "turn", Provenance: "measured",
				ToolCallIDs: []string{}, ContentIDs: []string{},
			})
		}
	}
	sort.SliceStable(snapshots, func(i, j int) bool { return snapshots[i].StartedAt.Before(snapshots[j].StartedAt) })
	for index := range snapshots {
		snapshots[index].Index = index + 1
	}
	result.Requests = snapshots
	result.Coverage.TotalLLMCalls = len(snapshots)
	result.Coverage.ContentEnabled = len(report.Content.Items) > 0
	result.Coverage.ContentAuthorized = len(report.Content.Items) > 0

	contentBySpan := map[string][]ContentRecord{}
	for _, record := range report.Content.Items {
		if record.SpanID != "" {
			contentBySpan[record.SpanID] = append(contentBySpan[record.SpanID], record)
		}
	}
	tools := make([]ContextItem, 0)
	for _, span := range spans {
		if span.Name != "tool.call" {
			continue
		}
		matched := contentBySpan[span.ID]
		contentIDs := make([]string, 0, len(matched))
		for _, record := range matched {
			contentIDs = append(contentIDs, record.ID)
		}
		// 正文只通过独立的内容接口返回，ContextReport 只保留可关联的 ID。
		tool := ContextItem{ID: span.ID + "-tool", Kind: "tool", Category: "tool_results", Name: span.Attributes["fusion.tool.name"], Status: span.Status, SpanID: span.ID, ContentIDs: contentIDs, Meta: fmt.Sprintf("%dms", span.DurationMS), Provenance: "reconstructed"}
		if len(matched) > 0 {
			tool.Provenance = "measured"
		}
		target := contextToolRequest(snapshots, span)
		if target != nil {
			tool.RequestID = target.RequestID
			target.ToolCallIDs = append(target.ToolCallIDs, span.ID)
			for _, id := range contentIDs {
				target.ContentIDs = append(target.ContentIDs, id)
			}
		}
		tools = append(tools, tool)
	}
	for index := range result.Requests {
		request := &result.Requests[index]
		if request.UsedTokens != nil {
			result.Coverage.WithContext++
		}
		if len(request.Breakdown) > 0 {
			result.Coverage.WithBreakdown++
		}
		for _, tool := range tools {
			if tool.RequestID != request.RequestID {
				continue
			}
			item := tool
			item.Tokens = contextToolTokens(*request, countTools(tools, request.RequestID))
			result.Items = append(result.Items, item)
		}
		for _, segment := range request.Breakdown {
			if segment.Category == "tool_results" {
				continue
			}
			result.Items = append(result.Items, ContextItem{
				ID: request.RequestID + "-" + segment.Category, RequestID: request.RequestID, Kind: contextItemKind(segment.Category), Category: segment.Category,
				Name: segment.Category, Tokens: segment.Tokens, Provenance: "estimated",
			})
		}
	}
	for _, record := range report.Content.Items {
		if record.Role == "tool_request" || record.Role == "tool_result" {
			continue
		}
		if target := contextContentRequest(result.Requests, record); target != nil && !containsString(target.ContentIDs, record.ID) {
			target.ContentIDs = append(target.ContentIDs, record.ID)
		}
	}
	result.Events = contextEvents(spans, result.Requests)
	result.Total = len(result.Requests)
	result.Limit = len(result.Requests)
	return result
}

func filterContextSpans(spans []Span, workNodeID string, attempt int) []Span {
	filtered := make([]Span, 0, len(spans))
	for _, span := range spans {
		if workNodeID != "" && span.WorkNodeID != workNodeID {
			continue
		}
		if attempt > 0 && span.Attempt != attempt {
			continue
		}
		filtered = append(filtered, span)
	}
	return filtered
}

func contextSpanValues(span Span) (*int64, *int64, []ContextSegment) {
	usedValue, ok := span.Attributes[contextUsedAttribute]
	if !ok {
		return nil, nil, nil
	}
	used, err := strconv.ParseInt(strings.TrimSpace(usedValue), 10, 64)
	if err != nil || used < 0 {
		return nil, nil, nil
	}
	var capacity *int64
	if value, ok := span.Attributes[contextCapacityAttribute]; ok {
		if parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil && parsed > 0 {
			capacity = &parsed
		}
	}
	breakdown := make([]ContextSegment, 0)
	if value := span.Attributes[contextBreakdownAttribute]; value != "" {
		valid, total := true, int64(0)
		for _, part := range strings.Split(value, ",") {
			category, tokenValue, found := strings.Cut(strings.TrimSpace(part), ":")
			tokens, err := strconv.ParseInt(strings.TrimSpace(tokenValue), 10, 64)
			if !found || category == "" || err != nil || tokens <= 0 {
				valid = false
				break
			}
			total += tokens
			breakdown = append(breakdown, ContextSegment{Category: category, Tokens: tokens})
		}
		if !valid || total != used {
			breakdown = []ContextSegment{}
		}
	}
	return &used, capacity, breakdown
}

func contextToolRequest(requests []ContextRequest, span Span) *ContextRequest {
	targetTime := span.StartedAt
	if span.EndedAt != nil {
		targetTime = *span.EndedAt
	}
	for index := range requests {
		if requests[index].StartedAt.After(targetTime) {
			return &requests[index]
		}
	}
	if len(requests) > 0 {
		return &requests[len(requests)-1]
	}
	return nil
}

func contextContentRequest(requests []ContextRequest, record ContentRecord) *ContextRequest {
	if record.ModelCallID != "" {
		for index := range requests {
			if requests[index].ModelCallID == record.ModelCallID {
				return &requests[index]
			}
		}
	}
	if record.SpanID != "" {
		for index := range requests {
			if requests[index].TurnSpanID == record.SpanID {
				return &requests[index]
			}
		}
	}
	at := record.CapturedAt
	for index := range requests {
		if record.Role == "prompt" && requests[index].StartedAt.After(at) {
			return &requests[index]
		}
	}
	for index := len(requests) - 1; index >= 0; index-- {
		if !requests[index].StartedAt.After(at) {
			return &requests[index]
		}
	}
	return nil
}

func contextItemKind(category string) string {
	switch category {
	case "system_prompt":
		return "system"
	case "messages", "user_messages", "assistant_messages":
		return "message"
	default:
		return "injection"
	}
}

func contextEvents(spans []Span, requests []ContextRequest) []ContextEvent {
	events := make([]ContextEvent, 0)
	for _, span := range spans {
		if span.Events == nil {
			continue
		}
		for _, event := range *span.Events {
			kind := ""
			if strings.Contains(event.Name, "compact") {
				kind = "compact"
			} else if strings.Contains(event.Name, "prune") || strings.Contains(event.Name, "cleanup") {
				kind = "prune"
			}
			if kind == "" {
				continue
			}
			at := span.StartedAt
			if event.Timestamp != nil {
				at = *event.Timestamp
			}
			delta, _ := strconv.ParseInt(event.Attributes["fusion.context.delta_tokens"], 10, 64)
			events = append(events, ContextEvent{Kind: kind, At: at, RequestID: span.ID, DeltaTokens: delta, Source: "event"})
		}
	}
	for index := 1; index < len(requests); index++ {
		previous, current := requests[index-1], requests[index]
		if previous.UsedTokens == nil || current.UsedTokens == nil {
			continue
		}
		delta := *current.UsedTokens - *previous.UsedTokens
		if delta > -5000 || *current.UsedTokens > *previous.UsedTokens*85/100 {
			continue
		}
		measured := false
		for _, event := range events {
			if event.Source == "event" && event.At.Sub(current.StartedAt).Abs() < 10*time.Second {
				measured = true
			}
		}
		if !measured {
			events = append(events, ContextEvent{Kind: "compact", At: current.StartedAt, RequestID: current.RequestID, DeltaTokens: delta, Source: "inferred"})
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].At.Before(events[j].At) })
	return events
}

func contextToolTokens(request ContextRequest, count int) int64 {
	if count < 1 {
		return 0
	}
	for _, segment := range request.Breakdown {
		if segment.Category == "tool_results" {
			return segment.Tokens / int64(count)
		}
	}
	return 0
}

func countTools(tools []ContextItem, requestID string) int {
	count := 0
	for _, tool := range tools {
		if tool.RequestID == requestID {
			count++
		}
	}
	return count
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func dedupeStrings(values []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}
