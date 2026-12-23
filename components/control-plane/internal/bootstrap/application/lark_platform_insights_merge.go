package application

import (
	"fmt"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// mergeAssistantInsights 合并同一用户回合的活跃阶段；等待人工确认的间隔不计时。
// Context 和公开推理仅采用最新阶段，不将历史资源信息带入新的查询结果。
func mergeAssistantInsights(previous, current *imgateway.AssistantInsights) *imgateway.AssistantInsights {
	if previous == nil {
		return assistantCloneInsights(current)
	}
	if current == nil {
		return assistantCloneInsights(previous)
	}
	merged := assistantCloneInsights(current)
	if merged.Model == "" {
		merged.Model = previous.Model
	}
	merged.ModelCalls += previous.ModelCalls
	assistantAddValue(&merged.ElapsedMillis, previous.ElapsedMillis)
	assistantAddValue(&merged.ModelMillis, previous.ModelMillis)
	assistantAddValue(&merged.ToolMillis, previous.ToolMillis)
	merged.Tokens = assistantMergeTokens(previous.Tokens, merged.Tokens)
	merged.Activities = assistantMergeActivities(previous.Activities, current.Activities)
	merged.Cost = assistantMergeCosts(previous, current)
	return merged
}

func assistantMergeTokens(previous, current *imgateway.AssistantTokenUsage) *imgateway.AssistantTokenUsage {
	if previous == nil {
		return current
	}
	if current == nil {
		return assistantCopyTokens(previous)
	}
	assistantAddValue(&current.Input, previous.Input)
	assistantAddValue(&current.Output, previous.Output)
	assistantAddValue(&current.Reasoning, previous.Reasoning)
	assistantAddValue(&current.CacheRead, previous.CacheRead)
	assistantAddValue(&current.CacheWrite, previous.CacheWrite)
	return current
}

func assistantMergeActivities(previous, current []imgateway.AssistantActivityView) []imgateway.AssistantActivityView {
	activities := make([]imgateway.AssistantActivityView, 0, min(len(previous)+len(current), assistantActivityLimit))
	currentKeep := min(len(current), assistantActivityLimit)
	previousKeep := min(len(previous), assistantActivityLimit-currentKeep)
	for _, phase := range [][]imgateway.AssistantActivityView{previous[len(previous)-previousKeep:], current[len(current)-currentKeep:]} {
		for _, activity := range phase {
			if !strings.HasPrefix(activity.ID, "confirmed-operation:") {
				activity.ID = fmt.Sprintf("activity-%d", len(activities)+1)
			}
			activity.ElapsedMillis = assistantCopyInt(activity.ElapsedMillis)
			activities = append(activities, activity)
		}
	}
	return activities
}

func assistantMergeCosts(previous, current *imgateway.AssistantInsights) *llmcost.Breakdown {
	if previous.Cost == nil && current.Cost == nil && previous.ModelCalls+current.ModelCalls == 0 {
		return nil
	}
	total := &llmcost.Breakdown{Status: llmcost.StatusUnknown, Source: "unknown"}
	complete, hasAmount := true, false
	for _, phase := range []*imgateway.AssistantInsights{previous, current} {
		phaseComplete, phaseAmount := assistantMergeCostPhase(total, phase)
		complete, hasAmount = complete && phaseComplete, hasAmount || phaseAmount
	}
	assistantCostStatus(total, complete, hasAmount)
	return total
}

func assistantMergeCostPhase(total *llmcost.Breakdown, phase *imgateway.AssistantInsights) (bool, bool) {
	cost := phase.Cost
	if cost == nil {
		return phase.ModelCalls == 0, false
	}
	if cost.HasAmount() {
		assistantAddCostAmount(total, cost)
	}
	for _, bucket := range cost.MissingPrices {
		if !slices.Contains(total.MissingPrices, bucket) {
			total.MissingPrices = append(total.MissingPrices, bucket)
		}
	}
	if cost.Reason != "" {
		total.Reason = cost.Reason
	}
	return cost.Status == llmcost.StatusComplete, cost.HasAmount()
}

func assistantCostStatus(total *llmcost.Breakdown, complete, hasAmount bool) {
	switch {
	case complete:
		total.Status, total.Available, total.Reason = llmcost.StatusComplete, true, ""
	case hasAmount:
		total.Status = llmcost.StatusPartial
	}
	if !complete && total.Reason == "" {
		total.Reason = "per_call_usage_unavailable"
	}
}

func assistantAddCostAmount(total, cost *llmcost.Breakdown) {
	total.Source, total.Currency, total.ReleaseID = cost.Source, cost.Currency, cost.ReleaseID
	total.LongContext = total.LongContext || cost.LongContext
	total.InputUSD += cost.InputUSD
	total.OutputUSD += cost.OutputUSD
	total.ReasoningUSD += cost.ReasoningUSD
	total.CacheReadUSD += cost.CacheReadUSD
	total.CacheWriteUSD += cost.CacheWriteUSD
	total.TotalUSD += cost.TotalUSD
}

func assistantCloneInsights(source *imgateway.AssistantInsights) *imgateway.AssistantInsights {
	if source == nil {
		return nil
	}
	view := *source
	view.ElapsedMillis = assistantCopyInt(view.ElapsedMillis)
	view.ModelMillis, view.ToolMillis = assistantCopyInt(view.ModelMillis), assistantCopyInt(view.ToolMillis)
	view.Tokens = assistantCopyTokens(view.Tokens)
	view.Activities = append([]imgateway.AssistantActivityView(nil), view.Activities...)
	for i := range view.Activities {
		view.Activities[i].ElapsedMillis = assistantCopyInt(view.Activities[i].ElapsedMillis)
	}
	if view.Context != nil {
		context := *view.Context
		context.UsedTokens, context.CapacityTokens = assistantCopyInt(context.UsedTokens), assistantCopyInt(context.CapacityTokens)
		context.Breakdown = append([]imgateway.AssistantContextBucket(nil), context.Breakdown...)
		view.Context = &context
	}
	if view.Cost != nil {
		cost := *view.Cost
		cost.MissingPrices = append([]string(nil), cost.MissingPrices...)
		view.Cost = &cost
	}
	return &view
}
