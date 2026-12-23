package observabilityrun_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func snapshotFixture() api.ObservabilitySnapshot {
	started := time.Date(2026, 10, 26, 1, 0, 0, 0, time.UTC)
	return api.ObservabilitySnapshot{SchemaVersion: 1, SourceEpoch: "epoch-1", Revision: 1,
		WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn", RunID: api.ObservabilityRunID("ws", "turn"),
		Status: "running", CreatedAt: started.Add(-time.Second), StartedAt: started, InputTokens: 3, UsageKnown: true}
}

func TestSourceSnapshotMemoryReordersRejectsForeignEpochAndPreservesDetail(t *testing.T) {
	repository := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repository, time.Now)
	first := snapshotFixture()
	if _, err := service.ApplySourceSnapshot(t.Context(), "owner", first); err != nil {
		t.Fatal(err)
	}
	newer := first
	newer.Revision, newer.Status, newer.InputTokens = 2, "succeeded", 12
	ended := newer.StartedAt.Add(time.Minute)
	newer.EndedAt = &ended
	if _, err := service.ApplySourceSnapshot(t.Context(), "owner", newer); err != nil {
		t.Fatal(err)
	}
	stale, _ := repository.Get(t.Context(), first.RunID)
	stale.TraceID, stale.Availability = "trace", observabilityrun.AvailabilityAvailable
	if _, err := repository.Upsert(t.Context(), stale); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() { _, _ = service.ApplySourceSnapshot(t.Context(), "owner", first) })
	}
	wg.Wait()
	got, _ := repository.Get(t.Context(), first.RunID)
	if got.Status != "completed" || got.InputTokens != 12 || got.SourceRevision != 2 || got.TraceID != "trace" || got.Availability != observabilityrun.AvailabilityAvailable {
		t.Fatalf("stale replay changed projection: %+v", got)
	}
	foreign := newer
	foreign.SourceEpoch = "epoch-2"
	if _, err := service.ApplySourceSnapshot(t.Context(), "owner", foreign); !errors.Is(err, observabilityrun.ErrSourceConflict) {
		t.Fatalf("epoch error = %v", err)
	}
	if _, err := service.ApplySourceSnapshot(t.Context(), "other", newer); !errors.Is(err, observabilityrun.ErrSourceConflict) {
		t.Fatalf("owner error = %v", err)
	}
	if _, err := service.ApplySourceSnapshot(t.Context(), "owner", api.ObservabilitySnapshot{SchemaVersion: 1, WorkspaceID: "ws"}); !errors.Is(err, observabilityrun.ErrInvalidSource) {
		t.Fatalf("invalid error = %v", err)
	}
}

func TestSourceSnapshotStaleWholeRowUpsertCannotUndoSourceOrPurge(t *testing.T) {
	repository := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repository, time.Now)
	first := snapshotFixture()
	before, err := service.ApplySourceSnapshot(t.Context(), "owner", first)
	if err != nil {
		t.Fatal(err)
	}
	newer := first
	newer.Revision, newer.InputTokens = 2, 50
	if _, err = service.ApplySourceSnapshot(t.Context(), "owner", newer); err != nil {
		t.Fatal(err)
	}
	if err = service.Purge(t.Context(), "ws", first.RunID, "admin"); err != nil {
		t.Fatal(err)
	}
	before.Availability = observabilityrun.AvailabilityDegraded
	if _, err = repository.Upsert(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	got, _ := repository.Get(t.Context(), first.RunID)
	if got.SourceRevision != 2 || got.InputTokens != 50 || got.PurgedAt == nil || got.Availability != observabilityrun.AvailabilityPurged {
		t.Fatalf("stale whole-row write restored old state: %+v", got)
	}
}

func TestSourceSnapshotUnknownUsageRemainsUnknownAfterDetailRefresh(t *testing.T) {
	repository := observabilityruntest.NewMemoryRepository()
	now := time.Now().UTC()
	service := observabilityrun.NewService(repository, func() time.Time { return now })
	item := snapshotFixture()
	item.CreatedAt, item.StartedAt, item.UsageKnown = now.Add(-time.Minute), now.Add(-time.Minute), false
	run, err := service.ApplySourceSnapshot(t.Context(), "owner", item)
	if err != nil {
		t.Fatal(err)
	}
	run.AggregateVersion, run.Availability = observabilityrun.AggregateSchemaVersion, observabilityrun.AvailabilityAvailable
	if _, err = repository.Upsert(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	page, err := service.Workspace(t.Context(), observabilityrun.Query{WorkspaceID: "ws", From: now.Add(-time.Hour), To: now}, time.UTC, time.Hour)
	if err != nil || page.Summary.UnknownUsageRuns != 1 || page.Summary.KnownUsageRuns != 0 {
		t.Fatalf("unknown usage changed: summary=%+v err=%v", page.Summary, err)
	}
}

func TestSourceSnapshotDeletionDoesNotLoseTerminalOrResurrect(t *testing.T) {
	repository := observabilityruntest.NewMemoryRepository()
	now := time.Now().UTC()
	service := observabilityrun.NewService(repository, func() time.Time { return now })
	item := snapshotFixture()
	before, err := service.ApplySourceSnapshot(t.Context(), "owner", item)
	if err != nil {
		t.Fatal(err)
	}
	item.Revision, item.Status, item.SourceDeleted = 2, "succeeded", true
	ended := item.StartedAt.Add(time.Second)
	item.EndedAt = &ended
	got, err := service.ApplySourceSnapshot(t.Context(), "owner", item)
	if err != nil || got.DeletedAt == nil || !got.DeletedAt.Equal(now) || got.Status != "completed" {
		t.Fatalf("deleted=%+v err=%v", got, err)
	}
	if _, err = repository.Upsert(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	item.Revision, item.SourceDeleted = 3, false
	got, err = service.ApplySourceSnapshot(t.Context(), "owner", item)
	if err != nil || got.DeletedAt == nil || !got.DeletedAt.Equal(now) || got.Status != "completed" {
		t.Fatalf("resurrected=%+v err=%v", got, err)
	}
}

// 业务删除拿到旧副本后，晚到的详情刷新不能再被整行写回清空。
func TestSourceSnapshotStaleDeletionKeepsConfirmedTrace(t *testing.T) {
	repository := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repository, time.Now)
	original, err := service.ApplySourceSnapshot(t.Context(), "owner", snapshotFixture())
	if err != nil {
		t.Fatal(err)
	}
	confirmed := original
	confirmed.TraceID, confirmed.AggregateVersion, confirmed.Availability = "trace-confirmed", observabilityrun.AggregateSchemaVersion, observabilityrun.AvailabilityAvailable
	if _, err = repository.Upsert(t.Context(), confirmed); err != nil {
		t.Fatal(err)
	}
	deleted := time.Now().UTC()
	original.DeletedAt = &deleted
	got, err := repository.Upsert(t.Context(), original)
	if err != nil || got.TraceID != "trace-confirmed" || got.AggregateVersion != observabilityrun.AggregateSchemaVersion || got.Availability != observabilityrun.AvailabilityAvailable || got.DeletedAt == nil {
		t.Fatalf("confirmed detail lost: %+v err=%v", got, err)
	}
}
