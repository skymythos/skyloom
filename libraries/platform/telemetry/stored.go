package observability

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

type StoredSpan struct {
	TraceID, SpanID, ParentSpanID, Name, Status string
	StartedAt, EndedAt                          time.Time
	Attributes                                  map[string]string
	Events                                      *[]SpanEvent
	Links                                       *[]SpanLink
}

func ReportFromStoredSpans(taskID, backendName string, stored []StoredSpan) (Report, error) {
	if len(stored) == 0 {
		return Report{}, ErrTelemetryNotFound
	}
	sort.SliceStable(stored, func(i, j int) bool { return stored[i].StartedAt.Before(stored[j].StartedAt) })
	traceIDs := []string{}
	seenTraces := map[string]bool{}
	for _, value := range stored {
		if value.TraceID != "" && !seenTraces[value.TraceID] {
			traceIDs = append(traceIDs, value.TraceID)
			seenTraces[value.TraceID] = true
		}
	}
	traceID := ""
	if len(traceIDs) == 1 {
		traceID = traceIDs[0]
	}
	spans := make([]Span, 0, len(stored))
	type attemptKey struct {
		workNodeID string
		attempt    int
	}
	stageByID := map[attemptKey]*StageRollup{}
	overview := Overview{TaskID: taskID, TraceID: traceID, Availability: AvailabilityAvailable, Warnings: []string{"数据来自 " + backendName + " 持久化 OpenTelemetry Trace"}}
	for _, value := range stored {
		attributes := cloneAttributes(value.Attributes)
		span := Span{
			TraceID: value.TraceID, IdentitySource: "otel", Events: value.Events, Links: value.Links,
			ModelCallID: attributes["fusion.gen_ai.call_id"], AgentID: attributes["fusion.agent.id"], AgentExecutionID: attributes["fusion.agent.execution.id"], ParentAgentExecutionID: attributes["fusion.agent.parent_execution.id"],
			ID: value.SpanID, ParentID: value.ParentSpanID, Name: value.Name, Status: normalizeStoredStatus(value.Status),
			WorkNodeID: attributes["fusion.worknode.id"], Attempt: intAttribute(attributes, "fusion.stage.attempt"),
			SessionID: attributes["fusion.session.id"], ToolCallID: attributes["fusion.tool.call_id"],
			StartedAt: value.StartedAt, DurationMS: max(value.EndedAt.Sub(value.StartedAt).Milliseconds(), 0), Attributes: attributes,
			Tokens: tokenAttributes(attributes), ProviderID: attributes["gen_ai.provider.name"], ModelID: attributes["gen_ai.request.model"], Cost: costAttributes(attributes),
		}
		if !value.EndedAt.IsZero() {
			ended := value.EndedAt
			span.EndedAt = &ended
		}
		span.TimingStatus = storedTimingStatus(span)
		if span.TimingStatus != "complete" {
			span.DurationMS = 0
		}
		spans = append(spans, span)
		if value.Name == "task.run" {
			overview.StartedAt, overview.DurationMS = value.StartedAt, span.DurationMS
			overview.FlowID, overview.FlowVersion = attributes["fusion.flow.id"], attributes["fusion.flow.version"]
			overview.Status = attributes["fusion.task.status"]
			if overview.Status == "partial" {
				overview.Availability = AvailabilityPartial
				overview.Warnings = append(overview.Warnings, "执行明细回放不完整；业务结果以持久运行索引为准")
			}
			if overview.Status == "" {
				overview.Status = taskStatusFromSpan(span.Status, span.EndedAt != nil)
			}
			if span.EndedAt != nil {
				overview.EndedAt = span.EndedAt
			}
		}
		// Global execution aggregates include native development-machine spans,
		// which deliberately have no WorkNode. WorkNode rollups below are a
		// second projection of the same spans and must not be added twice.
		switch span.Name {
		case "agent.turn":
			overview.AgentTurns++
		case "tool.call":
			overview.ToolCalls++
			if span.Status == "error" {
				overview.ToolErrors++
			}
		case "llm.call":
			modelCalls := intAttribute(attributes, "fusion.gen_ai.model_calls")
			if modelCalls < 1 {
				modelCalls = 1
			}
			overview.LLMCalls += modelCalls
			overview.ToolCalls += intAttribute(attributes, "fusion.gen_ai.tool_calls")
			overview.Tokens.Add(span.Tokens)
			overview.Cost.Add(span.Cost)
		}
		workNodeID := span.WorkNodeID
		if workNodeID == "" {
			continue
		}
		key := attemptKey{workNodeID, max(span.Attempt, 1)}
		rollup := stageByID[key]
		if rollup == nil {
			rollup = &StageRollup{WorkNodeID: workNodeID, Title: attributes["fusion.stage.title"], Attempt: max(span.Attempt, 1)}
			stageByID[key] = rollup
		}
		switch span.Name {
		case "stage.attempt":
			rollup.DurationMS += span.DurationMS
			rollup.Status = taskStatusFromSpan(span.Status, span.EndedAt != nil)
		case "agent.turn":
			rollup.AgentTurns++
		case "tool.call":
			rollup.ToolCalls++
			if span.Status == "error" {
				rollup.ToolErrors++
			}
		case "llm.call":
			modelCalls := intAttribute(attributes, "fusion.gen_ai.model_calls")
			if modelCalls < 1 {
				modelCalls = 1
			}
			rollup.LLMCalls += modelCalls
			rollup.ToolCalls += intAttribute(attributes, "fusion.gen_ai.tool_calls")
			rollup.Tokens.Add(span.Tokens)
			rollup.Cost.Add(span.Cost)
		}
	}
	keys := make([]attemptKey, 0, len(stageByID))
	for key := range stageByID {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].workNodeID == keys[j].workNodeID {
			return keys[i].attempt < keys[j].attempt
		}
		return keys[i].workNodeID < keys[j].workNodeID
	})
	latest := map[string]StageRollup{}
	for _, key := range keys {
		rollup := *stageByID[key]
		overview.WorkNodes = append(overview.WorkNodes, rollup)
		overview.Attempts++
		latest[key.workNodeID] = rollup
	}
	// 节点结果按最新 attempt 计一次；资源消耗已在全局逐调用累计，包含失败重试。
	for _, rollup := range latest {
		if rollup.Status == "completed" {
			overview.CompletedStages++
		} else if rollup.Status == "failed" {
			overview.FailedStages++
		}
	}
	metrics := Metrics{TaskID: taskID, TraceID: traceID, Availability: overview.Availability, Warnings: append([]string(nil), overview.Warnings...)}
	metrics.Series = []Series{
		{Name: "stage.duration", Unit: "ms", Points: stagePoints(overview.WorkNodes, func(v StageRollup) float64 { return float64(v.DurationMS) })},
		{Name: "agent.turns", Unit: "count", Points: stagePoints(overview.WorkNodes, func(v StageRollup) float64 { return float64(v.AgentTurns) })},
		{Name: "tool.calls", Unit: "count", Points: stagePoints(overview.WorkNodes, func(v StageRollup) float64 { return float64(v.ToolCalls) })},
		{Name: "llm.tokens", Unit: "token", Points: stagePoints(overview.WorkNodes, func(v StageRollup) float64 { return float64(v.Tokens.Total()) })},
		{Name: "llm.estimated_cost", Unit: "USD", Points: stagePoints(overview.WorkNodes, func(v StageRollup) float64 { return v.Cost.EstimatedUSD })},
	}
	return Report{Overview: overview, Trace: Trace{TaskID: taskID, TraceID: traceID, TraceIDs: traceIDs, Availability: overview.Availability, Spans: spans, Warnings: append([]string(nil), overview.Warnings...)}, Metrics: metrics}, nil
}

func cloneAttributes(value map[string]string) map[string]string {
	result := make(map[string]string, len(value))
	for key, item := range value {
		result[key] = item
	}
	return result
}

func intAttribute(attributes map[string]string, key string) int {
	value, _ := strconv.Atoi(attributes[key])
	return value
}

func tokenAttributes(attributes map[string]string) TokenUsage {
	read := func(key string) int64 { value, _ := strconv.ParseInt(attributes[key], 10, 64); return value }
	return TokenUsage{Input: read("gen_ai.usage.input_tokens"), Output: read("gen_ai.usage.output_tokens"), Unclassified: read("fusion.gen_ai.usage.unclassified_tokens"), Reasoning: read("fusion.gen_ai.usage.reasoning_tokens"), CacheRead: read("fusion.gen_ai.usage.cache_read_tokens"), CacheWrite: read("fusion.gen_ai.usage.cache_write_tokens")}
}

func costAttributes(attributes map[string]string) llmcost.Breakdown {
	read := func(key string) float64 { value, _ := strconv.ParseFloat(attributes[key], 64); return value }
	status := attributes["fusion.gen_ai.cost.status"]
	source := attributes["fusion.gen_ai.cost.source"]
	if status == "" {
		status = llmcost.StatusUnknown
		if source != "" && source != "unknown" {
			status = llmcost.StatusComplete
		}
	}
	if source == "" {
		source = "unknown"
	}
	var missing []string
	if raw := attributes["fusion.gen_ai.cost.missing_prices"]; raw != "" {
		missing = strings.Split(raw, ",")
	}
	// 调用总价与事实表使用同一美元微单位，保证逐条相加能与执行总额对账。
	return llmcost.Breakdown{Available: status == llmcost.StatusComplete, Status: status, Reason: attributes["fusion.gen_ai.cost.reason"], MissingPrices: missing, Source: source, Currency: attributes["fusion.gen_ai.cost.currency"], ReleaseID: attributes["fusion.gen_ai.cost.release_id"], InputUSD: read("fusion.gen_ai.cost.input_usd"), OutputUSD: read("fusion.gen_ai.cost.output_usd"), ReasoningUSD: read("fusion.gen_ai.cost.reasoning_usd"), CacheReadUSD: read("fusion.gen_ai.cost.cache_read_usd"), CacheWriteUSD: read("fusion.gen_ai.cost.cache_write_usd"), TotalUSD: math.Round(read("fusion.gen_ai.cost.total_usd")*1e6) / 1e6}
}

func normalizeStoredStatus(value string) string {
	value = strings.ToLower(value)
	if strings.Contains(value, "error") || value == "2" {
		return "error"
	}
	if strings.Contains(value, "ok") || value == "1" {
		return "ok"
	}
	return "running"
}

func taskStatusFromSpan(status string, ended bool) string {
	if status == "error" {
		return "failed"
	}
	if ended {
		return "completed"
	}
	return "running"
}

// storedTimingStatus 对历史等时刻 LLM Span 保守返回 unknown：旧生产者曾以结束时间伪造开始时间。
func storedTimingStatus(span Span) string {
	if status := span.Attributes["fusion.timing.status"]; status == "unknown" || status == "invalid" {
		return status
	}
	if span.StartedAt.IsZero() {
		return "unknown"
	}
	if span.EndedAt == nil {
		return "running"
	}
	if span.EndedAt.Before(span.StartedAt) {
		return "invalid"
	}
	if span.Name == "llm.call" && span.EndedAt.Equal(span.StartedAt) && span.Attributes["fusion.timing.status"] != "complete" {
		return "unknown"
	}
	return "complete"
}
