package application

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

const assistantActivityLimit = 64

// assistantInsightsCollector 只采集单次活跃 Runtime；人工确认前后的阶段由调用方合并。
// started/terminal 共用 CallID 去重，失败的部分用量也参加结算，原始 Content 永不读取。
type assistantInsightsCollector struct {
	mu          sync.Mutex
	model       modelconfig.FrozenModel
	startedAt   time.Time
	endedAt     time.Time
	lastModelAt time.Time
	observed    bool
	calls       map[string]*assistantInsightCall
	view        imgateway.AssistantInsights
	pricedCalls int
	unknownCost bool
}

type assistantInsightCall struct {
	terminal bool
	activity int
	started  time.Time
}

var _ agentruntime.RuntimeObserver = (*assistantInsightsCollector)(nil)

func newAssistantInsights(model modelconfig.FrozenModel) *assistantInsightsCollector {
	if model.Pricing.Prices.LongContext != nil {
		prices := *model.Pricing.Prices.LongContext
		model.Pricing.Prices.LongContext = &prices
	}
	c := &assistantInsightsCollector{model: model, startedAt: time.Now(), calls: make(map[string]*assistantInsightCall)}
	c.view.Model = c.safeText(model.Model, 160)
	if model.ContextWindowTokens > 0 {
		c.view.Context = &imgateway.AssistantContextUsage{CapacityTokens: assistantPositive(int64(model.ContextWindowTokens))}
	}
	return c
}

func (c *assistantInsightsCollector) ObserveRuntimeCall(_ context.Context, call agentruntime.RuntimeCallObservation) {
	if !assistantValidObservation(call) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observed = true
	key := string(call.Kind) + "\x00" + call.CallID
	record, exists := c.calls[key]
	if !exists {
		record = c.startCall(call)
		c.calls[key] = record
	}
	if record.terminal || call.Phase == agentruntime.RuntimeCallStarted {
		return
	}
	record.terminal = true
	if call.StartedAt.IsZero() {
		call.StartedAt = record.started
	}
	c.completeActivity(record, call)
	if call.Kind == agentruntime.RuntimeCallModel {
		c.completeModel(call)
	}
}

func assistantValidObservation(call agentruntime.RuntimeCallObservation) bool {
	validKind := call.Kind == agentruntime.RuntimeCallModel || call.Kind == agentruntime.RuntimeCallTool
	validPhase := call.Phase == agentruntime.RuntimeCallStarted || call.Phase == agentruntime.RuntimeCallCompleted || call.Phase == agentruntime.RuntimeCallFailed
	return validKind && validPhase && call.CallID != ""
}

func (c *assistantInsightsCollector) startCall(call agentruntime.RuntimeCallObservation) *assistantInsightCall {
	record := &assistantInsightCall{activity: -1, started: call.StartedAt}
	name := call.ToolName
	if call.Kind == agentruntime.RuntimeCallModel {
		c.view.ModelCalls++
		name = call.ModelID
		if name == "" {
			name = c.model.Model
		}
	}
	if len(c.view.Activities) < assistantActivityLimit {
		record.activity = len(c.view.Activities)
		c.view.Activities = append(c.view.Activities, imgateway.AssistantActivityView{
			ID: c.safeText(call.CallID, 160), Kind: string(call.Kind), Name: c.safeText(name, 160), State: "started",
		})
	}
	return record
}

func (c *assistantInsightsCollector) completeActivity(record *assistantInsightCall, call agentruntime.RuntimeCallObservation) {
	started := call.StartedAt
	if started.IsZero() {
		started = record.started
	}
	duration := assistantCallMillis(started, call.EndedAt)
	if record.activity >= 0 {
		activity := &c.view.Activities[record.activity]
		activity.State, activity.ElapsedMillis = string(call.Phase), duration
	}
	if call.Kind == agentruntime.RuntimeCallModel {
		assistantAddValue(&c.view.ModelMillis, duration)
	} else {
		assistantAddValue(&c.view.ToolMillis, duration)
	}
}

func (c *assistantInsightsCollector) completeModel(call agentruntime.RuntimeCallObservation) {
	u := assistantPricingUsage(call.Usage, call.ReasoningIncludedInOutput)
	c.addUsage(u)
	if c.lastModelAt.IsZero() || !call.StartedAt.Before(c.lastModelAt) {
		c.lastModelAt = call.StartedAt
		if c.view.Context == nil {
			c.view.Context = &imgateway.AssistantContextUsage{}
		}
		c.view.Context.UsedTokens = assistantPositive(u.Input)
	}
	cost := llmcost.Estimate(u, c.model.Pricing)
	if cost.Available && (u.Input <= 0 || u.Output <= 0) {
		cost.Status, cost.Available, cost.Reason = llmcost.StatusPartial, false, "token_usage_incomplete"
	}
	c.addCost(cost)
}

func assistantPricingUsage(u agentruntime.Usage, included bool) llmcost.Usage {
	return llmcost.Usage{Input: int64(u.InputTokens), Output: int64(u.OutputTokens),
		Reasoning: int64(u.ReasoningTokens), CacheRead: int64(u.CacheReadTokens), CacheWrite: int64(u.CacheWriteTokens),
		InputIncludesCache: true, ReasoningIncludedInOutput: included}
}

func (c *assistantInsightsCollector) addUsage(u llmcost.Usage) {
	if u.Input <= 0 && u.Output <= 0 && u.Reasoning <= 0 && u.CacheRead <= 0 && u.CacheWrite <= 0 {
		return
	}
	output := u.Output
	if normalized, err := llmcost.Normalize(u); err == nil {
		output = normalized.OutputTotal
	}
	if c.view.Tokens == nil {
		c.view.Tokens = &imgateway.AssistantTokenUsage{}
	}
	tokens := c.view.Tokens
	assistantAddValue(&tokens.Input, assistantPositive(u.Input))
	assistantAddValue(&tokens.Output, assistantPositive(output))
	assistantAddValue(&tokens.Reasoning, assistantPositive(u.Reasoning))
	assistantAddValue(&tokens.CacheRead, assistantPositive(u.CacheRead))
	assistantAddValue(&tokens.CacheWrite, assistantPositive(u.CacheWrite))
}

// finish 接收供应商公开展示字段；即使 Runtime 返回 error，调用方也须传入部分 result。
// 无事件来源时只保留 aggregate 的明确正值，不把累计输入套入单调用价格档。
func (c *assistantInsightsCollector) finish(result agentruntime.RuntimeResult) *imgateway.AssistantInsights {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.endedAt.IsZero() {
		c.endedAt = time.Now()
		if !c.observed {
			c.addUsage(assistantPricingUsage(result.Usage, true))
			c.view.ModelCalls = max(result.Usage.ModelCalls, 0)
			c.view.Cost = &llmcost.Breakdown{Status: llmcost.StatusUnknown, Source: "unknown", Reason: "per_call_usage_unavailable"}
			if result.LastInputTokens > 0 {
				if c.view.Context == nil {
					c.view.Context = &imgateway.AssistantContextUsage{}
				}
				c.view.Context.UsedTokens = assistantPositive(int64(result.LastInputTokens))
			}
		}
	}
	if result.Presentation.Reasoning != "" {
		c.view.ThinkingSummary = c.safeText(result.Presentation.Reasoning, 4096)
	}
	return c.snapshotLocked()
}

func (c *assistantInsightsCollector) snapshot() *imgateway.AssistantInsights {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

func assistantCallMillis(started, ended time.Time) *int64 {
	if started.IsZero() || ended.IsZero() || ended.Before(started) {
		return nil
	}
	value := ended.Sub(started).Milliseconds()
	return &value
}

func assistantPositive(value int64) *int64 {
	if value <= 0 {
		return nil
	}
	return &value
}

func assistantAddValue(target **int64, value *int64) {
	if value == nil {
		return
	}
	if *target == nil {
		copyValue := *value
		*target = &copyValue
		return
	}
	**target += *value
}

func (c *assistantInsightsCollector) safeText(text string, limit int) string {
	if c.model.APIKey != "" {
		text = strings.ReplaceAll(text, c.model.APIKey, "[REDACTED]")
	}
	text = strings.ToValidUTF8(text, "")
	if len(text) > limit {
		text = strings.ToValidUTF8(text[:limit], "")
	}
	return strings.TrimSpace(text)
}

func (c *assistantInsightsCollector) addCost(cost llmcost.Breakdown) {
	if c.view.Cost == nil {
		c.view.Cost = &llmcost.Breakdown{Status: llmcost.StatusUnknown, Source: "unknown"}
	}
	total := c.view.Cost
	if cost.HasAmount() {
		c.pricedCalls++
		assistantAddCostAmount(total, &cost)
	}
	total.LongContext = total.LongContext || cost.LongContext
	c.unknownCost = c.unknownCost || !cost.Available
	for _, bucket := range cost.MissingPrices {
		if !slices.Contains(total.MissingPrices, bucket) {
			total.MissingPrices = append(total.MissingPrices, bucket)
		}
	}
	if cost.Reason != "" {
		total.Reason = c.safeText(cost.Reason, 160)
	}
}

func (c *assistantInsightsCollector) snapshotLocked() *imgateway.AssistantInsights {
	view := assistantCloneInsights(&c.view)
	ended := c.endedAt
	if ended.IsZero() {
		ended = time.Now()
	}
	view.ElapsedMillis = assistantCallMillis(c.startedAt, ended)
	view.Cost = c.costSnapshot()
	return view
}

func (c *assistantInsightsCollector) costSnapshot() *llmcost.Breakdown {
	if c.view.Cost == nil && c.view.ModelCalls == 0 {
		return nil
	}
	cost := llmcost.Breakdown{Status: llmcost.StatusUnknown, Source: "unknown", Reason: "per_call_usage_unavailable"}
	if c.view.Cost != nil {
		cost = *c.view.Cost
		cost.MissingPrices = append([]string(nil), cost.MissingPrices...)
	}
	if !c.observed {
		return &cost
	}
	complete := !c.unknownCost && c.pricedCalls == c.view.ModelCalls
	assistantCostStatus(&cost, complete, c.pricedCalls > 0)
	return &cost
}

func assistantCopyInt(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func assistantCopyTokens(value *imgateway.AssistantTokenUsage) *imgateway.AssistantTokenUsage {
	if value == nil {
		return nil
	}
	copyValue := *value
	copyValue.Input, copyValue.Output = assistantCopyInt(value.Input), assistantCopyInt(value.Output)
	copyValue.Reasoning = assistantCopyInt(value.Reasoning)
	copyValue.CacheRead, copyValue.CacheWrite = assistantCopyInt(value.CacheRead), assistantCopyInt(value.CacheWrite)
	return &copyValue
}
