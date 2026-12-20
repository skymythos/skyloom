package observability

import (
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// PlanningFacts 把创建 Sandbox 之前的直接调用纳入相同计量合同。
func PlanningFacts(call PlanningCall) ([]observation.Fact, error) {
	usage := llmcost.Usage{Input: int64(call.InputTokens), Output: int64(call.OutputTokens), Reasoning: int64(call.ReasoningTokens), CacheRead: int64(call.CacheReadTokens), CacheWrite: int64(call.CacheWriteTokens), InputIncludesCache: true, ReasoningIncludedInOutput: call.ReasoningIncludedInOutput}
	normalized, err := llmcost.Normalize(usage)
	if err != nil {
		return nil, err
	}
	view := EventView{Type: "session.usage", WorkNodeID: "__planning__", SessionID: call.Phase, ModelCallID: call.CallID, ModelID: call.ModelID, At: call.EndedAt, InputTokens: normalized.Input, OutputTokens: normalized.OutputTotal, ReasoningTokens: normalized.Reasoning, CacheRead: normalized.CacheRead, CacheWrite: normalized.CacheWrite, Cost: llmcost.Estimate(usage, call.Pricing)}
	if call.Kind == "tool" {
		view.Type = "session.tool.started"
		view.ToolCallID = call.CallID
		view.At = call.StartedAt
	}
	view.UnclassifiedTokens = int64(max(call.TotalTokens-call.InputTokens-call.OutputTokens, 0))
	facts := ObservationFacts(SnapshotView{WorkspaceID: call.WorkspaceID, TaskID: call.TaskID}, []EventView{view})
	for i := range facts {
		if facts[i].Kind == "usage" && normalized.Total == 0 {
			facts[i].UsageKnown = false
		}
	}
	return facts, nil
}
