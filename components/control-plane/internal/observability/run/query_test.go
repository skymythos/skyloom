package observabilityrun_test

import (
	"encoding/json"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceQueryFiltersPrivateRunsBeforeAggregationAndKeepsUnknownUsage(t *testing.T) {
	from := time.Date(2026, 3, 7, 0, 0, 0, 0, time.UTC)
	repository := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repository, func() time.Time { return from.Add(48 * time.Hour) })
	values := []observabilityrun.Run{
		{RunID: "a", TaskID: "a", WorkspaceID: "w", OwnerUserID: "owner", WorkloadKind: "development_machine", WorkloadID: "session-a", Status: "completed", ModelID: "m", StartedAt: from.Add(time.Hour), IndexExpiresAt: from.Add(90 * 24 * time.Hour), UsageKnown: true, InputTokens: 0},
		{RunID: "b", TaskID: "b", WorkspaceID: "w", OwnerUserID: "other", WorkloadKind: "development_machine", WorkloadID: "session-b", Status: "failed", ModelID: "m", StartedAt: from.Add(2 * time.Hour), IndexExpiresAt: from.Add(90 * 24 * time.Hour), InputTokens: 900},
		{RunID: "c", TaskID: "c", WorkspaceID: "w", WorkloadKind: "workflow", WorkloadID: "flow", Status: "completed", ModelID: "m2", StartedAt: from.Add(3 * time.Hour), IndexExpiresAt: from.Add(90 * 24 * time.Hour)},
	}
	for _, run := range values {
		if _, err := repository.Upsert(t.Context(), run); err != nil {
			t.Fatal(err)
		}
	}
	report, err := service.Workspace(t.Context(), observabilityrun.Query{WorkspaceID: "w", OwnerUserID: "owner", From: from, To: from.Add(24 * time.Hour)}, time.UTC, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.Runs != 2 || report.Summary.KnownUsageRuns != 1 || report.Summary.UnknownUsageRuns != 1 || report.Summary.Failed != 0 || len(report.Buckets) != 24 {
		t.Fatalf("report=%#v", report)
	}
}

func TestDailyBucketsFollowCalendarAcrossDST(t *testing.T) {
	location, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 3, 7, 12, 0, 0, 0, location)
	to := time.Date(2026, 3, 10, 12, 0, 0, 0, location)
	starts := observabilityrun.BucketStarts(from, to, location, 24*time.Hour)
	if len(starts) != 4 || starts[2].Hour() != 0 || starts[2].Sub(starts[1]) != 23*time.Hour {
		t.Fatalf("starts=%v", starts)
	}
}

func TestSessionsGroupByPersistentWorkloadIDBeforePagination(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	repository := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repository, func() time.Time { return from.Add(6 * time.Hour) })
	for _, run := range []observabilityrun.Run{
		{RunID: "a", TaskID: "a", WorkspaceID: "w", OwnerUserID: "u", WorkloadKind: "development_machine", WorkloadID: "conversation-a", StartedAt: from.Add(time.Hour), IndexExpiresAt: from.Add(100 * 24 * time.Hour)},
		{RunID: "b", TaskID: "b", WorkspaceID: "w", OwnerUserID: "u", WorkloadKind: "development_machine", WorkloadID: "conversation-a", StartedAt: from.Add(2 * time.Hour), IndexExpiresAt: from.Add(100 * 24 * time.Hour)},
		{RunID: "c", TaskID: "c", WorkspaceID: "w", OwnerUserID: "u", WorkloadKind: "assistant", WorkloadID: "conversation-b", StartedAt: from.Add(3 * time.Hour), IndexExpiresAt: from.Add(100 * 24 * time.Hour)},
		{RunID: "d", TaskID: "d", WorkspaceID: "w", OwnerUserID: "other", WorkloadKind: "assistant", WorkloadID: "conversation-private", StartedAt: from.Add(4 * time.Hour), IndexExpiresAt: from.Add(100 * 24 * time.Hour)},
		{RunID: "e", TaskID: "e", WorkspaceID: "w", OwnerUserID: "u", WorkloadKind: "workflow", WorkloadID: "conversation-b", StartedAt: from.Add(5 * time.Hour), IndexExpiresAt: from.Add(100 * 24 * time.Hour)},
	} {
		_, _ = repository.Upsert(t.Context(), run)
	}
	page, err := service.Sessions(t.Context(), observabilityrun.Query{WorkspaceID: "w", OwnerUserID: "u", From: from, To: from.Add(24 * time.Hour), Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0].RunCount != 1 || page.Items[0].SessionID != "conversation-b" {
		t.Fatalf("page=%#v", page)
	}
}

func TestSessionQueryRequiresOwner(t *testing.T) {
	_, err := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now).Sessions(t.Context(), observabilityrun.Query{WorkspaceID: "w", From: time.Now().Add(-time.Hour), To: time.Now()})
	if err == nil {
		t.Fatal("expected owner validation error")
	}
}

func TestKnownZeroAndUnknownRemainDistinct(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return from })
	service.Facts = &factStub{values: map[string]observability.FactSummary{"known": {Calls: 1, UsageKnown: true}}}
	known, _ := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "w", TaskID: "known"})
	unknown, _ := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "w", TaskID: "unknown"})
	_, err := service.MarkTerminal(t.Context(), "w", known.TaskID, "completed", from)
	if err != nil {
		t.Fatal(err)
	}
	report, err := service.Workspace(t.Context(), observabilityrun.Query{WorkspaceID: "w", From: from.Add(-time.Hour), To: from.Add(time.Hour)}, time.UTC, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.KnownUsageRuns != 1 || report.Summary.UnknownUsageRuns != 1 || report.Summary.InputTokens != 0 {
		t.Fatalf("summary=%#v unknown=%#v", report.Summary, unknown)
	}
}

func TestPartialBackendRefreshPreservesOwnerRecordedTotals(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
	service.Facts = &factStub{values: map[string]observability.FactSummary{"t": {Calls: 1, UsageKnown: true, InputTokens: 100, OutputTokens: 20}}}
	run, _ := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "w", TaskID: "t"})
	ended := now.Add(time.Minute)
	run, err := service.MarkTerminal(t.Context(), "w", run.TaskID, "completed", ended)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := service.UpdateTrace(t.Context(), "w", run.RunID, observabilityrun.TraceUpdate{Partial: true})
	if err != nil {
		t.Fatal(err)
	}
	if updated.InputTokens != 100 || updated.OutputTokens != 20 || !updated.UsageKnown || updated.CostKnown {
		t.Fatalf("updated=%#v", updated)
	}
}

// 已退役的 Agent Cowork 助手留下的历史 Run 仍在工作区索引中可见并计入费用，
// 但不按个人会话分组。
func TestHistoricalAgentCoworkRunsStayInTheWorkspaceIndexButNotInSessions(t *testing.T) {
	from := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	repository := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repository, func() time.Time { return from.Add(6 * time.Hour) })
	for _, run := range []observabilityrun.Run{
		{RunID: "a", TaskID: "turn-a", WorkspaceID: "w", OwnerUserID: "svc-helper", WorkloadKind: "agent_cowork", WorkloadID: "chat-1", ExternalChatID: "oc_1", Status: "completed", UsageKnown: true, InputTokens: 10, OutputTokens: 5, EstimatedCostUSD: 0.5, CostKnown: true, StartedAt: from.Add(time.Hour), IndexExpiresAt: from.Add(90 * 24 * time.Hour)},
		{RunID: "c", TaskID: "turn-c", WorkspaceID: "w", OwnerUserID: "u", WorkloadKind: observabilityrun.WorkloadKindDevelopmentMachine, WorkloadID: "conversation-u", Status: "completed", UsageKnown: true, StartedAt: from.Add(3 * time.Hour), IndexExpiresAt: from.Add(90 * 24 * time.Hour)},
	} {
		if _, err := repository.Upsert(t.Context(), run); err != nil {
			t.Fatal(err)
		}
	}
	window := observabilityrun.Query{WorkspaceID: "w", OwnerUserID: "u", From: from, To: from.Add(24 * time.Hour)}
	page, err := service.Query(t.Context(), window)
	if err != nil || page.Total != 2 {
		t.Fatalf("a member must see the historical assistant Run: total=%d err=%v", page.Total, err)
	}
	report, err := service.Workspace(t.Context(), window, time.UTC, 24*time.Hour)
	if err != nil || report.Summary.Runs != 2 || report.Summary.EstimatedCostUSD != 0.5 {
		t.Fatalf("workspace cost=%#v err=%v", report.Summary, err)
	}
	sessions, err := service.Sessions(t.Context(), window)
	if err != nil || sessions.Total != 1 || sessions.Items[0].SessionID != "conversation-u" {
		t.Fatalf("assistant Runs must not appear as personal Sessions: %#v %v", sessions, err)
	}
}

// A Workspace with no Run in the range is an empty report, not a null one: the
// Console renders the model/cost table from this field and a JSON null there
// blanks the whole observability page.
func TestWorkspaceReportWithoutRunsSerializesModelsAsEmptyArray(t *testing.T) {
	from := time.Date(2026, 3, 7, 0, 0, 0, 0, time.UTC)
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return from.Add(48 * time.Hour) })
	report, err := service.Workspace(t.Context(), observabilityrun.Query{WorkspaceID: "empty", From: from, To: from.Add(24 * time.Hour)}, time.UTC, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if report.Models == nil {
		t.Fatal("Models must be an empty slice, not nil")
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"models":[]`) {
		t.Fatalf("report JSON=%s", encoded)
	}
}

func TestSummaryRetainsPartialCostWithoutClaimingCompleteCoverage(t *testing.T) {
	var summary observabilityrun.Summary
	observabilityrun.AddSummary(&summary, observabilityrun.Run{UsageKnown: true, EstimatedCostUSD: .002, CostKnown: false})
	if summary.EstimatedCostUSD != .002 || summary.KnownCostRuns != 0 || summary.UnknownCostRuns != 1 {
		t.Fatalf("summary=%+v", summary)
	}
}

func TestSearchAppliesBeforePaginationAndKeepsPrivacy(t *testing.T) {
	from := time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC)
	repository := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repository, func() time.Time { return from.Add(6 * time.Hour) })
	for _, item := range []observabilityrun.Run{
		{RunID: "old", Title: "Retry 100%", TraceID: "abcdef0123456789abcdef0123456789", WorkloadKind: "workflow", OwnerUserID: "u"},
		{RunID: "new", Title: "retry 100%", WorkloadKind: "workflow", OwnerUserID: "u"},
		{RunID: "private", Title: "retry 100%", WorkloadKind: "development_machine", OwnerUserID: "other"},
		{RunID: "unrelated", Title: "different", WorkloadKind: "workflow", OwnerUserID: "u"},
	} {
		item.TaskID, item.WorkspaceID, item.StartedAt, item.IndexExpiresAt = item.RunID, "w", from.Add(time.Hour), from.Add(30*24*time.Hour)
		if _, err := repository.Upsert(t.Context(), item); err != nil {
			t.Fatal(err)
		}
	}
	query := observabilityrun.Query{WorkspaceID: "w", OwnerUserID: "u", From: from, To: from.Add(24 * time.Hour), Search: "RETRY 100%", Limit: 1}
	page, err := service.Query(t.Context(), query)
	if err != nil || page.Total != 2 || len(page.Items) != 1 {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	query.Search, query.TraceID = "", "abcdef0123456789abcdef0123456789"
	page, err = service.Query(t.Context(), query)
	if err != nil || page.Total != 1 || page.Items[0].RunID != "old" {
		t.Fatalf("trace search=%+v err=%v", page, err)
	}
	query.Search = "invalid\nsearch"
	if _, err := service.Query(t.Context(), query); err == nil {
		t.Fatal("expected invalid search error")
	}
}

func TestMatchesQueryTeamAndProject(t *testing.T) {
	now := time.Now().UTC()
	query := observabilityrun.Query{WorkspaceID: "w", From: now.Add(-time.Hour), To: now.Add(time.Hour), OwnerUserID: "me", ExcludePersonal: true, ProjectID: "p"}
	base := observabilityrun.Run{WorkspaceID: "w", StartedAt: now, ProjectID: "p", WorkloadKind: observabilityrun.WorkloadKindWorkflow}
	cases := []struct {
		name string
		run  observabilityrun.Run
		want bool
	}{
		{"shared", base, true},
		{"unclassified", func() observabilityrun.Run { r := base; r.WorkloadKind = ""; return r }(), false},
		{"own personal", func() observabilityrun.Run {
			r := base
			r.WorkloadKind = observabilityrun.WorkloadKindDevelopmentMachine
			r.OwnerUserID = "me"
			return r
		}(), false},
		{"other personal", func() observabilityrun.Run {
			r := base
			r.WorkloadKind = observabilityrun.WorkloadKindDevelopmentMachine
			r.OwnerUserID = "other"
			return r
		}(), false},
		{"other project", func() observabilityrun.Run { r := base; r.ProjectID = "other"; return r }(), false},
		{"no project", func() observabilityrun.Run { r := base; r.ProjectID = ""; return r }(), false},
		{"other workspace", func() observabilityrun.Run { r := base; r.WorkspaceID = "other"; return r }(), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := observabilityrun.MatchesQuery(tc.run, query); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}
