package observabilityrun_test

import (
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresQueryPaginationOwnerFilteringAndSessionAggregation(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := observabilityrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), "TRUNCATE observability_runs"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	expires := now.Add(30 * 24 * time.Hour)
	fixtures := []observabilityrun.Run{
		{RunID: "run-owner-new", TaskID: "turn-owner-new", WorkspaceID: "w", OwnerUserID: "owner", WorkloadKind: "development_machine", WorkloadID: "conversation-owner", ModelID: "model-a", Status: "completed", StartedAt: now.Add(-time.Hour), IndexExpiresAt: expires, UsageKnown: true, InputTokens: 10},
		{RunID: "run-owner-old", TaskID: "turn-owner-old", WorkspaceID: "w", OwnerUserID: "owner", WorkloadKind: "development_machine", WorkloadID: "conversation-owner", ModelID: "model-a", Status: "completed", StartedAt: now.Add(-time.Hour), IndexExpiresAt: expires, UsageKnown: true, InputTokens: 20},
		{RunID: "run-other", TaskID: "turn-other", WorkspaceID: "w", OwnerUserID: "other", WorkloadKind: "development_machine", WorkloadID: "conversation-other", ModelID: "model-a", Status: "completed", StartedAt: now.Add(-3 * time.Hour), IndexExpiresAt: expires, UsageKnown: true, InputTokens: 1000},
		{RunID: "run-workflow", TaskID: "task-workflow", WorkspaceID: "w", OwnerUserID: "other", WorkloadKind: "workflow", WorkloadID: "flow-a", ModelID: "model-b", Status: "failed", StartedAt: now.Add(-4 * time.Hour), IndexExpiresAt: expires},
		{RunID: "run-assistant-owner", TaskID: "turn-assistant-owner", WorkspaceID: "w", OwnerUserID: "owner", WorkloadKind: "assistant", WorkloadID: "conversation-assistant", ModelID: "model-a", Status: "completed", StartedAt: now.Add(-6 * time.Hour), IndexExpiresAt: expires},
		{RunID: "run-assistant-other", TaskID: "turn-assistant-other", WorkspaceID: "w", OwnerUserID: "other", WorkloadKind: "assistant", WorkloadID: "conversation-other-assistant", ModelID: "model-a", Status: "completed", StartedAt: now.Add(-7 * time.Hour), IndexExpiresAt: expires},
		{RunID: "run-workflow-collision", TaskID: "task-workflow-collision", WorkspaceID: "w", OwnerUserID: "owner", WorkloadKind: "workflow", WorkloadID: "conversation-assistant", ModelID: "model-b", Status: "completed", StartedAt: now.Add(-8 * time.Hour), IndexExpiresAt: expires},
		{RunID: "run-outside", TaskID: "outside", WorkspaceID: "w", WorkloadKind: "workflow", WorkloadID: "flow-b", ModelID: "model-a", Status: "completed", StartedAt: now.Add(-10 * 24 * time.Hour), IndexExpiresAt: expires},
		{RunID: "run-expired", TaskID: "expired", WorkspaceID: "w", WorkloadKind: "workflow", WorkloadID: "flow-c", ModelID: "model-a", Status: "completed", StartedAt: now.Add(-5 * time.Hour), IndexExpiresAt: now.Add(-time.Minute)},
	}
	for _, run := range fixtures {
		if _, err = repository.Upsert(t.Context(), run); err != nil {
			t.Fatal(err)
		}
	}
	service := observabilityrun.NewService(repository, func() time.Time { return now })
	values := map[string]observability.FactSummary{}
	for _, run := range fixtures {
		values[run.TaskID] = observability.FactSummary{InputTokens: run.InputTokens, UsageKnown: run.UsageKnown}
	}
	service.Facts = &factStub{values: values}
	base := observabilityrun.Query{WorkspaceID: "w", OwnerUserID: "owner", From: now.Add(-24 * time.Hour), To: now, AsOf: now}
	page, err := service.Query(t.Context(), observabilityrun.Query{WorkspaceID: base.WorkspaceID, OwnerUserID: base.OwnerUserID, WorkloadKind: "development_machine", ModelID: "model-a", Status: "completed", From: base.From, To: base.To, Offset: 1, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	// Equal timestamps use run_id DESC as a stable cursor-independent order:
	// run-owner-old is first, so offset 1 returns run-owner-new.
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0].RunID != "run-owner-new" {
		t.Fatalf("page=%#v", page)
	}
	sessions, err := service.Sessions(t.Context(), observabilityrun.Query{WorkspaceID: "w", OwnerUserID: "owner", From: base.From, To: base.To, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if sessions.Total != 2 || len(sessions.Items) != 2 || sessions.Items[0].SessionID != "conversation-owner" || sessions.Items[0].RunCount != 2 || sessions.Items[0].Summary.InputTokens != 30 || sessions.Items[1].SessionID != "conversation-assistant" || sessions.Items[1].RunCount != 1 {
		t.Fatalf("sessions=%#v", sessions)
	}
	detail, err := service.Query(t.Context(), observabilityrun.Query{WorkspaceID: "w", OwnerUserID: "owner", SessionOnly: true, WorkloadID: "conversation-assistant", From: base.From, To: base.To, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if detail.Total != 1 || len(detail.Items) != 1 || detail.Items[0].RunID != "run-assistant-owner" {
		t.Fatalf("session detail=%#v", detail)
	}
	report, err := service.Workspace(t.Context(), base, time.UTC, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.Runs != 6 || report.Summary.Completed != 5 || report.Summary.Failed != 1 || report.Summary.InputTokens != 30 {
		t.Fatalf("report=%#v", report)
	}
}
