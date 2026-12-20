package skybotpersonal

import (
	"math"
	"testing"
	"time"

	resource "github.com/SkyMythos-ai/fusion-harness/contracts/skybotpersonal/v1"
)

func TestNativePersonalAdmissionNeverUsesAnotherRuntimeOrAutomation(t *testing.T) {
	for _, runtime := range []string{RuntimeClaude, RuntimeQwen, RuntimeDeepSeek} {
		model := resource.NativeModelID(runtime+"-subscription", "model")
		for _, usage := range []string{UsageChat, UsageTask} {
			request := Inference{Usage: usage, Runtime: runtime, Model: model, Prompt: "hello"}
			if !validInference(request) {
				t.Fatalf("rejected %s/%s", usage, runtime)
			}
			request.Runtime = RuntimePi
			if validInference(request) {
				t.Fatalf("native model fell back to Pi: %+v", request)
			}
		}
		if validInference(Inference{Usage: "automation", Runtime: runtime, Model: model, Prompt: "hello"}) {
			t.Fatal("Automation accepted a personal resource")
		}
	}
}

func TestUsagePreservesRealZeroAndRejectsFabricatedData(t *testing.T) {
	now := time.Now().UTC()
	input := resource.Usage{State: "available", Source: "claude-code", UpdatedAt: &now, Windows: []resource.Window{
		{ID: "five_hour", UsedPercentage: 0, ResetsAt: now.Add(time.Hour)},
		{ID: "seven_day", UsedPercentage: math.NaN(), ResetsAt: now.Add(time.Hour)},
		{ID: "secret", UsedPercentage: 30, ResetsAt: now.Add(time.Hour)},
	}}
	got := normalizeUsage("claude", input, now)
	if got.State != "available" || len(got.Windows) != 1 || got.Windows[0].UsedPercentage != 0 {
		t.Fatalf("zero or invalid windows mishandled: %+v", got)
	}
	if got := normalizeUsage("qwen", input, now); got.State != "unknown" || len(got.Windows) > 0 {
		t.Fatalf("unverified provider acquired quota: %+v", got)
	}
	input.Windows = nil
	if got := normalizeUsage("claude", input, now); got.State != "unknown" {
		t.Fatalf("missing quota became available: %+v", got)
	}
}

func TestBalanceDecimalsRemainExactAndErrorsRemainDistinct(t *testing.T) {
	now := time.Now().UTC()
	input := resource.Usage{State: "available", Source: "deepseek-api", UpdatedAt: &now, Balances: []resource.Balance{
		{Currency: "CNY", Total: "0.000000000000000001"}, {Currency: "USD", Total: "0"},
		{Currency: "secret", Total: "100"}, {Currency: "USD", Total: "api-key"},
	}}
	got := normalizeUsage("deepseek", input, now)
	if got.State != "available" || len(got.Balances) != 2 || got.Balances[0].Total != input.Balances[0].Total {
		t.Fatalf("balance changed: %+v", got)
	}
	input.State = "error"
	if normalizeUsage("deepseek", input, now).State != "error" {
		t.Fatal("query failure hidden")
	}
	input.State = "unsupported"
	if got := normalizeUsage("deepseek", input, now); len(got.Balances) > 0 {
		t.Fatal("unsupported quota presented a balance")
	}
}

func TestResourceProjectionRejectsCrossProviderAndRuntimeIdentities(t *testing.T) {
	input := []resource.Resource{
		{ID: "claude-subscription", Provider: "claude", AuthMode: "subscription", State: "configured", Usage: resource.Usage{State: "unknown"}},
		{ID: "claude-subscription", Provider: "deepseek", AuthMode: "subscription", State: "configured"},
	}
	got := normalizeResources(input)
	if len(got) != 1 {
		t.Fatalf("invalid resource survived: %+v", got)
	}
	id := resource.NativeModelID("claude-subscription", "model")
	models := snapshotModels([]Model{{ID: id, ResourceID: "claude-subscription", Runtimes: []string{RuntimeClaude, RuntimePi}}}, got)
	if len(models) != 1 || len(models[0].Runtimes) != 1 || models[0].Runtimes[0] != RuntimeClaude {
		t.Fatalf("runtime projection widened: %+v", models)
	}
	if len(snapshotModels(models, nil)) != 0 {
		t.Fatal("native model lacked its declared resource")
	}
}
