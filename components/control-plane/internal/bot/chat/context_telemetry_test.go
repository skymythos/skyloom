package workspaceagent_test

import (
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestTelemetryContextDoesNotAttributeOldDetailsToCurrentTrace(t *testing.T) {
	if workspaceagent.TelemetryContext(nil) != nil {
		t.Fatal("missing context must remain missing")
	}
	usage := &agentbotv1.ContextUsage{
		UsedTokens: 120, CapacityTokens: 1000, BreakdownStatus: "stale", BreakdownUsedTokens: 100,
		Breakdown: []agentbotv1.ContextUsageSegment{{Category: "skills", Tokens: 100}},
	}
	stale := workspaceagent.TelemetryContext(usage)
	if stale.UsedTokens != 120 || stale.CapacityTokens != 1000 || len(stale.Breakdown) != 0 {
		t.Fatalf("old details leaked into current trace: %+v", stale)
	}
	usage.BreakdownStatus, usage.UsedTokens = "available", 100
	current := workspaceagent.TelemetryContext(usage)
	if len(current.Breakdown) != 1 || current.Breakdown[0].Category != "skills" || current.Breakdown[0].Tokens != 100 {
		t.Fatalf("current details not projected: %+v", current)
	}
}
