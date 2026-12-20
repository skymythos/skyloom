package observabilityrun_test

import (
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	"testing"
	"time"
)

func TestDurationSummaryEligibilityAndPercentiles(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Second)
	before := start.Add(-time.Second)
	zero := start
	ten := start.Add(10 * time.Millisecond)
	twenty := start.Add(20 * time.Millisecond)
	cases := []observabilityrun.Run{
		{Status: "completed", StartedAt: start, EndedAt: &zero, DurationMillis: 0},
		{Status: "failed", StartedAt: start, EndedAt: &twenty, DurationMillis: 20},
		{Status: "canceled", StartedAt: start, EndedAt: &ten, DurationMillis: 10},
		{Status: "running", StartedAt: start, EndedAt: &end, DurationMillis: 5},
		{Status: "completed", StartedAt: start, DurationMillis: 5},
		{Status: "completed", StartedAt: start, EndedAt: &before, DurationMillis: 5},
		{Status: "completed", StartedAt: start, EndedAt: &end, DurationMillis: -1},
		{Status: "completed", EndedAt: &end, DurationMillis: 5},
	}
	var summary observabilityrun.Summary
	for _, run := range cases {
		observabilityrun.AddSummary(&summary, run)
	}
	observabilityrun.FinalizeSummary(&summary)
	if summary.DurationKnownRuns != 3 || summary.DurationUnknownRuns != 5 || summary.Runs != 8 || summary.DurationP50Millis == nil || *summary.DurationP50Millis != 10 || summary.DurationP90Millis == nil || *summary.DurationP90Millis != 20 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	var empty observabilityrun.Summary
	observabilityrun.FinalizeSummary(&empty)
	if empty.DurationP50Millis != nil || empty.DurationP90Millis != nil {
		t.Fatal("empty sample must have nil percentiles")
	}
}

func TestDurationAggregatesBeforePagination(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	repo := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repo, func() time.Time { return from.Add(6 * time.Hour) })
	for i, value := range []int64{10, 20, 30} {
		start := from.Add(time.Duration(i+1) * time.Hour)
		end := start.Add(time.Duration(value) * time.Millisecond)
		run := observabilityrun.Run{RunID: string(rune('a' + i)), TaskID: string(rune('a' + i)), WorkspaceID: "w", OwnerUserID: "u", WorkloadKind: "assistant", WorkloadID: "s", ModelID: "m", Status: "completed", StartedAt: start, EndedAt: &end, DurationMillis: value, IndexExpiresAt: from.Add(100 * 24 * time.Hour)}
		if _, err := repo.Upsert(t.Context(), run); err != nil {
			t.Fatal(err)
		}
	}
	query := observabilityrun.Query{WorkspaceID: "w", OwnerUserID: "u", From: from, To: from.Add(24 * time.Hour), Limit: 1}
	report, err := service.Workspace(t.Context(), query, time.UTC, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.DurationKnownRuns != 3 || *report.Summary.DurationP50Millis != 20 || *report.Models[0].Summary.DurationP90Millis != 30 || *report.Buckets[1].Summary.DurationP50Millis != 10 {
		t.Fatalf("report=%+v", report)
	}
	sessions, err := service.Sessions(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions.Items) != 1 || sessions.Items[0].Summary.DurationKnownRuns != 3 || *sessions.Items[0].Summary.DurationP90Millis != 30 {
		t.Fatalf("sessions=%+v", sessions)
	}
}

func TestDurationPercentileUsesWallClockWhenReportedZero(t *testing.T) {
	start := time.Now().UTC()
	end := start.Add(time.Second)
	var summary observabilityrun.Summary
	observabilityrun.AddSummary(&summary, observabilityrun.Run{Status: "completed", StartedAt: start, EndedAt: &end, DurationMillis: 0})
	observabilityrun.FinalizeSummary(&summary)
	if summary.DurationMillis != 0 || summary.DurationKnownRuns != 1 || summary.DurationP50Millis == nil || *summary.DurationP50Millis != 1000 || summary.DurationP90Millis == nil || *summary.DurationP90Millis != 1000 {
		t.Fatalf("summary=%+v", summary)
	}
}
