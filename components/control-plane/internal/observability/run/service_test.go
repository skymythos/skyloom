package observabilityrun_test

import (
	"errors"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	"testing"
	"time"
)

func TestRunRemainsReadableAfterTaskDeletion(t *testing.T) {
	now := time.Date(2026, 8, 16, 2, 0, 0, 0, time.UTC)
	repository := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repository, func() time.Time { return now })
	run, err := service.Ensure(t.Context(), observabilityrun.EnsureRequest{
		WorkspaceID: "platform-engineering", TaskID: "task-1", OwnerUserID: "user-a", Title: "Trace survives deletion",
		Repository: "SkyMythos-ai/fusion-harness", FlowID: "feature-delivery", FlowVersion: "1.4.2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if run.OwnerUserID != "user-a" {
		t.Fatalf("OwnerUserID = %q, want user-a", run.OwnerUserID)
	}
	if err := service.MarkTaskDeleted(t.Context(), "platform-engineering", "task-1"); err != nil {
		t.Fatal(err)
	}
	got, err := service.Get(t.Context(), "platform-engineering", run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TaskID != "task-1" || got.DeletedAt == nil || got.Availability != observabilityrun.AvailabilityPartial {
		t.Fatalf("deleted run = %#v", got)
	}
	if _, err := service.Get(t.Context(), "another-workspace", run.RunID); !errors.Is(err, observabilityrun.ErrRunNotFound) {
		t.Fatalf("cross-workspace Get() error = %v, want %v", err, observabilityrun.ErrRunNotFound)
	}
}

func TestListHidesExpiredIndexButKeepsExpiredDetailsExplicit(t *testing.T) {
	now := time.Date(2026, 8, 16, 2, 0, 0, 0, time.UTC)
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
	run, err := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "workspace-a", TaskID: "task-a", Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(8 * 24 * time.Hour)
	got, err := service.Get(t.Context(), "workspace-a", run.RunID)
	if err != nil || got.Availability != observabilityrun.AvailabilityExpired {
		t.Fatalf("Get() = %#v, %v", got, err)
	}
	now = now.Add(83 * 24 * time.Hour)
	if values, err := service.List(t.Context(), "workspace-a"); err != nil || len(values) != 0 {
		t.Fatalf("List() = %#v, %v", values, err)
	}
}

func TestPurgeRetainsAuditTombstone(t *testing.T) {
	now := time.Date(2026, 8, 16, 2, 0, 0, 0, time.UTC)
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
	run, err := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "workspace-a", TaskID: "task-a", Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Purge(t.Context(), "workspace-a", run.RunID, "admin-a"); err != nil {
		t.Fatal(err)
	}
	got, err := service.Get(t.Context(), "workspace-a", run.RunID)
	if err != nil || got.Availability != observabilityrun.AvailabilityPurged || got.PurgedAt == nil || got.PurgedByUserID != "admin-a" {
		t.Fatalf("purged run = %#v, %v", got, err)
	}
}

func TestEnsureBackfillsWorkloadIdentityForHistoricalRun(t *testing.T) {
	now := time.Date(2026, 8, 26, 2, 0, 0, 0, time.UTC)
	repository := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repository, func() time.Time { return now })
	run, err := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "workspace-a", TaskID: "task-a", FlowID: "flow-a"})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "workspace-a", TaskID: "task-a", FlowID: "flow-a", WorkloadKind: "workflow", WorkloadID: "flow-a"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.RunID != run.RunID || updated.WorkloadKind != "workflow" || updated.WorkloadID != "flow-a" {
		t.Fatalf("backfilled run = %#v", updated)
	}
}

// Ensure is called once per Turn and must be idempotent on retry.
func TestEnsureIsIdempotentPerTurn(t *testing.T) {
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
	request := observabilityrun.EnsureRequest{WorkspaceID: "w", TaskID: "turn-1", OwnerUserID: "u", WorkloadKind: observabilityrun.WorkloadKindDevelopmentMachine, WorkloadID: "chat-1"}
	run, err := service.Ensure(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	again, err := service.Ensure(t.Context(), request)
	if err != nil || again.RunID != run.RunID {
		t.Fatalf("ensure must be idempotent per Turn: run=%#v err=%v", again, err)
	}
}

func TestRecordUsagePersistsManagedAgentTokensAndTrace(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
	_, err := service.Ensure(t.Context(), observabilityrun.EnsureRequest{
		WorkspaceID: "ws-1", TaskID: "mrun-1", Title: "排查 502 告警",
		WorkloadKind: observabilityrun.WorkloadKindManagedAgent, WorkloadID: "ma-1", FlowID: "ma-1", ModelID: "claude-sonnet-4",
	})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := service.RecordUsage(t.Context(), "ws-1", "mrun-1", observabilityrun.UsageUpdate{
		InputTokens: 1200, OutputTokens: 350, CacheReadTokens: 2400, CacheWriteTokens: 180,
		Turns: 2, DurationMillis: 4500, TraceID: "0123456789abcdef0123456789abcdef",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.UsageKnown || updated.InputTokens != 1200 || updated.CacheReadTokens != 2400 || updated.Turns != 2 || updated.TraceID != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("RecordUsage = %+v", updated)
	}
	got, err := service.GetByTask(t.Context(), "ws-1", "mrun-1")
	if err != nil || !got.UsageKnown || got.OutputTokens != 350 || got.CacheWriteTokens != 180 {
		t.Fatalf("GetByTask after RecordUsage = %+v, err=%v", got, err)
	}
}
