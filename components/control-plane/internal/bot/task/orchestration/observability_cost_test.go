package remotetask

import (
	"testing"
	"time"

	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

func TestCanonicalCostKeepsTraceCoverageCounters(t *testing.T) {
	for _, known := range []bool{true, false} {
		run := observabilityrun.Run{CostKnown: known, EstimatedCostUSD: 0.5}
		report := observability.Report{Overview: observability.Overview{StartedAt: time.Now(), Status: "completed", Cost: observability.CostSummary{Calls: 3, UnknownCalls: 2, EstimatedUSD: 0.2, Status: "partial"}}}
		got := reportWithRunLifecycle(run, report).Overview.Cost
		if got.Available != known || got.EstimatedUSD != 0.5 || got.Currency != "USD" || got.Status != "" || got.Calls != 3 || got.UnknownCalls != 2 {
			t.Fatalf("canonical amount erased trace coverage: %+v", got)
		}
	}
}
