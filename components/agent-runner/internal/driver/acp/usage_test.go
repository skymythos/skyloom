package acpdriver

import (
	"encoding/json"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	acp "github.com/coder/acp-go-sdk"
)

func usageUpdate(cost *acp.Cost) acp.SessionUpdate {
	meta := map[string]any{"fusion/usage": map[string]any{"schemaVersion": 1, "scope": "model_call", "inputTokens": 100, "outputTokens": 20, "cacheReadTokens": 0, "cacheWriteTokens": 1000}}
	return acp.SessionUpdate{UsageUpdate: &acp.SessionUsageUpdate{Meta: meta, Used: 1120, Size: 200000, Cost: cost}}
}

func TestUsageFromUpdateEstimatesCostWithModelPricing(t *testing.T) {
	resolved := model.Resolved{Pricing: llmcost.Freeze("apigo@1", llmcost.Prices{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75})}
	got, ok := usageFromUpdate(usageUpdate(nil), resolved)
	// 100*3 + 20*15 + 1000*3.75 = 4350 微美元。缓存写入 Token 计入输入。
	want := automation.Usage{InputTokens: 1100, OutputTokens: 20, CostMicros: 4350, CostKnown: true}
	if !ok || got != want {
		t.Fatalf("estimated usage = %+v, %v", got, ok)
	}
}

func TestUsageFromUpdatePrefersProviderCost(t *testing.T) {
	got, ok := usageFromUpdate(usageUpdate(&acp.Cost{Amount: 0.0125, Currency: "usd"}), model.Resolved{})
	if !ok || got.CostMicros != 12500 || !got.CostKnown || got.InputTokens != 1100 {
		t.Fatalf("provider usage = %+v, %v", got, ok)
	}
}

func TestUsageFromUpdateMarksUnpricedCostUnknown(t *testing.T) {
	got, ok := usageFromUpdate(usageUpdate(&acp.Cost{Amount: 1, Currency: "EUR"}), model.Resolved{})
	if !ok || got.CostKnown || got.CostMicros != 0 || got.OutputTokens != 20 {
		t.Fatalf("unpriced usage = %+v, %v", got, ok)
	}
}

func TestUsageFromUpdateIgnoresUpdatesWithoutCallUsage(t *testing.T) {
	for _, update := range []acp.SessionUpdate{
		{},
		{UsageUpdate: &acp.SessionUsageUpdate{Used: 10, Size: 100, Cost: &acp.Cost{Amount: 2, Currency: "USD"}}},
		{UsageUpdate: &acp.SessionUsageUpdate{Meta: map[string]any{"fusion/usage": map[string]any{"schemaVersion": 1, "inputTokens": -1}}}},
		{UsageUpdate: &acp.SessionUsageUpdate{Meta: map[string]any{"fusion/usage": "invalid"}}},
	} {
		if got, ok := usageFromUpdate(update, model.Resolved{}); ok {
			t.Fatalf("update without call usage reported %+v", got)
		}
	}
}

func FuzzACPUpdateUsageAndPlanDecode(f *testing.F) {
	f.Add([]byte(`{"sessionId":"s1","update":{"usageUpdate":{"meta":{"fusion/usage":{"schemaVersion":1,"scope":"model_call","inputTokens":10,"outputTokens":5}},"used":15,"size":100,"cost":{"amount":0.01,"currency":"USD"}}}}`))
	f.Add([]byte(`{"sessionId":"s2","update":{"currentModeUpdate":{"currentModeId":"plan"}}}`))
	f.Fuzz(func(_ *testing.T, raw []byte) {
		var notification acp.SessionNotification
		if json.Unmarshal(raw, &notification) != nil {
			return
		}
		_, _ = usageFromUpdate(notification.Update, model.Resolved{})
	})
}
