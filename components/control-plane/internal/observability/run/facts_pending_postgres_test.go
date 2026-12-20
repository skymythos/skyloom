package observabilityrun_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	telemetry "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresPendingFactsRecoverToGreptime(t *testing.T) {
	endpoint := os.Getenv("FUSION_TEST_FACTS_GREPTIME_ENDPOINT")
	if endpoint == "" {
		t.Skip("requires isolated GreptimeDB")
	}
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	repository, _ := observabilityrun.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	service := observabilityrun.NewService(repository, time.Now)
	service.Facts = &factStub{failure: errors.New("injected sink outage")}
	workspace := "pending-" + time.Now().UTC().Format("20060102150405.000000000")
	run, err := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: workspace, TaskID: "task"})
	if err != nil {
		t.Fatal(err)
	}
	fact := observation.Fact{ID: "call", Kind: "usage", WorkspaceID: workspace, ExecutionID: "task", At: run.StartedAt, InputTokens: 13, CostMicros: 7, UsageKnown: true, CostKnown: true}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err = service.RecordFacts(canceled, workspace, "task", []observation.Fact{fact}); err != nil {
		t.Fatal(err)
	}
	pending, _ := repository.PendingFacts(t.Context())
	if len(pending) != 1 || len(pending[0].PendingFacts) != 1 {
		t.Fatalf("journal not durable: %+v", pending)
	}
	pool.Close()
	pool, err = pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository, _ = observabilityrun.NewPostgresRepository(pool)
	recovered := observabilityrun.NewService(repository, time.Now)
	recovered.Facts, err = telemetry.NewGreptimeFacts(telemetry.BackendConfig{Endpoint: endpoint})
	if err != nil {
		t.Fatal(err)
	}
	if err = recovered.FlushPendingFacts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = recovered.RecordFacts(t.Context(), workspace, "task", []observation.Fact{fact}); err != nil {
		t.Fatal(err)
	}
	values, err := recovered.Facts.Read(t.Context(), workspace, []string{"task"})
	if err != nil || values["task"].Calls != 1 || values["task"].InputTokens != 13 {
		t.Fatalf("recovery duplicated or lost call: %+v %v", values, err)
	}
	pending, err = repository.PendingFacts(t.Context())
	if err != nil || len(pending) != 0 {
		t.Fatalf("confirmed facts retained: %+v %v", pending, err)
	}
	// ACK 较旧批次不能清除并发到达的新调用。
	next := fact
	next.ID = "next"
	if err = repository.AppendFacts(t.Context(), run.RunID, []observation.Fact{fact, next}); err != nil {
		t.Fatal(err)
	}
	if err = repository.AcknowledgeFacts(t.Context(), run.RunID, []observation.Fact{fact}); err != nil {
		t.Fatal(err)
	}
	stored, _ := repository.Get(t.Context(), run.RunID)
	if len(stored.PendingFacts) != 1 || stored.PendingFacts[0].ID != "next" {
		t.Fatalf("concurrent append lost: %+v", stored.PendingFacts)
	}
}

func TestPostgresLegacyStatisticsMigrateBeforeRemoval(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo, _ := observabilityrun.NewPostgresRepository(pool)
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	service := observabilityrun.NewService(repo, time.Now)
	run, err := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "w", TaskID: "legacy"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE observability_runs SET payload=payload||'{"inputTokens":12,"costKnown":true,"estimatedCostUsd":0.2,"usageKnown":true,"toolCalls":3,"turns":2}'::jsonb WHERE run_id=$1`, run.RunID); err != nil {
		t.Fatal(err)
	}
	sink := &factStub{failure: errors.New("outage")}
	if err = repo.MigrateFacts(t.Context(), sink); err == nil {
		t.Fatal("failed migration accepted")
	}
	old, _ := repo.Get(t.Context(), run.RunID)
	if _, err = repo.Upsert(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	old, _ = repo.Get(t.Context(), run.RunID)
	if old.InputTokens != 12 {
		t.Fatal("source deleted before confirmation")
	}
	sink.failure = nil
	if err = repo.MigrateFacts(t.Context(), sink); err != nil {
		t.Fatal(err)
	}
	migrated, _ := repo.Get(t.Context(), run.RunID)
	if migrated.InputTokens != 0 || migrated.ToolCalls != 0 {
		t.Fatalf("statistics still duplicated in index: %+v", migrated)
	}
	count := len(sink.writes)
	if count < 3 {
		t.Fatalf("legacy evidence lost: %+v", sink.writes)
	}
	if err = repo.MigrateFacts(t.Context(), sink); err != nil || len(sink.writes) != count {
		t.Fatalf("migration replay changed source: %v", err)
	}
}
