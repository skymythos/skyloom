package observability

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

func migrationGreptimeStore(t *testing.T) *GreptimeFacts {
	t.Helper()
	endpoint := os.Getenv("FUSION_TEST_FACTS_GREPTIME_ENDPOINT")
	if endpoint == "" {
		t.Skip("set FUSION_TEST_FACTS_GREPTIME_ENDPOINT for real migration proof verification")
	}
	bootstrap, err := NewGreptimeFacts(BackendConfig{Endpoint: endpoint})
	if err != nil {
		t.Fatal(err)
	}
	database := fmt.Sprintf("fact_migration_%d", time.Now().UnixNano())
	if _, err = bootstrap.sql(t.Context(), "CREATE DATABASE "+database); err != nil {
		t.Fatal(err)
	}
	s, err := NewGreptimeFacts(BackendConfig{Endpoint: endpoint, Database: database})
	if err != nil {
		t.Fatal(err)
	}
	ddl, err := os.ReadFile("../../deploy/helm/fusion-harness/files/observability/greptimedb-facts.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.sql(t.Context(), string(ddl)); err != nil {
		t.Fatal(err)
	}
	if err = s.EnsureFlowFacts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = s.EnsureFactMigrations(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := bootstrap.sql(ctx, "DROP DATABASE "+database); err != nil {
			t.Errorf("cleanup migration database: %v", err)
		}
	})
	return s
}

func assertMigrationCurrent(t *testing.T, s *GreptimeFacts, source FactMigration, want bool) {
	t.Helper()
	values, err := s.CheckFactMigrations(t.Context(), []FactMigration{source})
	if err != nil || values[source.ID] != want {
		t.Fatalf("migration current=%v want=%t err=%v", values, want, err)
	}
}

func TestFactMigrationsGreptimeProofCoversFullRowsNanosAndTargetLoss(t *testing.T) {
	s := migrationGreptimeStore(t)
	at := time.Now().UTC()
	source := FactMigration{ID: FactMigrationID{"migration-workspace", "run'quoted"}, Fingerprint: "automation-facts/1:source", CreatedAt: at, DefinitionID: "flow", RequireFlow: true}
	source.Facts = []observation.Fact{
		{ID: "call'one", WorkspaceID: source.ID.WorkspaceID, ExecutionID: source.ID.ExecutionID, Kind: "usage", At: at.Add(time.Nanosecond), InputTokens: 12, CostMicros: 7, CostKnown: true, UsageKnown: true},
		TimingFact(source.ID.WorkspaceID, source.ID.ExecutionID, "1", at.Add(2*time.Nanosecond), 500, true, 1, 1),
	}
	assertMigrationCurrent(t, s, source, false)
	if err := s.WriteFlowExecution(t.Context(), source.ID.WorkspaceID, source.ID.ExecutionID, source.DefinitionID, at); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), source.ID.WorkspaceID, source.ID.ExecutionID, source.Facts); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmFactMigrations(t.Context(), []FactMigration{source}); err != nil {
		t.Fatal(err)
	}
	assertMigrationCurrent(t, s, source, true)
	assertChangedMigrationSources(t, s, source)
	assertMigrationPartialRowAndLoss(t, s, source)
	assertMigrationFlowAndMarkerLoss(t, s, source)
}

func assertChangedMigrationSources(t *testing.T, s *GreptimeFacts, source FactMigration) {
	t.Helper()
	changed := source
	changed.Facts = append([]observation.Fact(nil), source.Facts...)
	changed.Facts[0].InputTokens++
	assertMigrationCurrent(t, s, changed, false)
	changed = source
	changed.Fingerprint += "-new-source"
	assertMigrationCurrent(t, s, changed, false)
}

func assertMigrationPartialRowAndLoss(t *testing.T, s *GreptimeFacts, source FactMigration) {
	t.Helper()
	first := source.Facts[0]
	// last_row中的NULL不能被旧marker误判为已存在的完整canonical事实。
	query := "INSERT INTO fusion_execution_facts_v1 (occurred_at,workspace_id,execution_id,event_id,kind) VALUES (" + sqlLiteral(first.At.Format(time.RFC3339Nano)) + "," + sqlLiteral(first.WorkspaceID) + "," + sqlLiteral(first.ExecutionID) + "," + sqlLiteral(first.ID) + ",'usage')"
	if _, err := s.sql(t.Context(), query); err != nil {
		t.Fatal(err)
	}
	assertMigrationCurrent(t, s, source, false)
	if err := s.Write(t.Context(), source.ID.WorkspaceID, source.ID.ExecutionID, source.Facts); err != nil {
		t.Fatal(err)
	}
	assertMigrationCurrent(t, s, source, true)
	if _, err := s.sql(t.Context(), "DELETE FROM fusion_execution_facts_v1 WHERE workspace_id="+sqlLiteral(first.WorkspaceID)+" AND execution_id="+sqlLiteral(first.ExecutionID)+" AND event_id="+sqlLiteral(first.ID)+" AND occurred_at="+sqlLiteral(first.At.Format(time.RFC3339Nano))); err != nil {
		t.Fatal(err)
	}
	assertMigrationCurrent(t, s, source, false)
	if err := s.Write(t.Context(), source.ID.WorkspaceID, source.ID.ExecutionID, source.Facts); err != nil {
		t.Fatal(err)
	}
}

func assertMigrationFlowAndMarkerLoss(t *testing.T, s *GreptimeFacts, source FactMigration) {
	t.Helper()
	if _, err := s.sql(t.Context(), "DELETE FROM fusion_flow_executions_v1 WHERE workspace_id="+sqlLiteral(source.ID.WorkspaceID)+" AND execution_id="+sqlLiteral(source.ID.ExecutionID)+" AND created_at="+sqlLiteral(source.CreatedAt.Format(time.RFC3339Nano))); err != nil {
		t.Fatal(err)
	}
	assertMigrationCurrent(t, s, source, false)
	source.RequireFlow = false
	assertMigrationCurrent(t, s, source, true)
	if _, err := s.sql(t.Context(), "DROP TABLE fusion_fact_migrations_v1"); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureFactMigrations(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertMigrationCurrent(t, s, source, false)
}

func TestFactMigrationsGreptimeProofSpansBatchesAndDuplicateRows(t *testing.T) {
	s := migrationGreptimeStore(t)
	at := time.Now().UTC()
	source := FactMigration{ID: FactMigrationID{"batch-workspace", "batch-run"}, CreatedAt: at, Fingerprint: "v1"}
	for index := range 501 {
		source.Facts = append(source.Facts, observation.Fact{ID: fmt.Sprint(index), WorkspaceID: source.ID.WorkspaceID, ExecutionID: source.ID.ExecutionID, At: at.Add(time.Duration(index) * time.Nanosecond), Kind: "usage", InputTokens: int64(index)})
	}
	last := source.Facts[0]
	last.InputTokens = 999
	source.Facts = append(source.Facts, last)
	if err := s.Write(t.Context(), source.ID.WorkspaceID, source.ID.ExecutionID, source.Facts); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmFactMigrations(t.Context(), []FactMigration{source}); err != nil {
		t.Fatal(err)
	}
	assertMigrationCurrent(t, s, source, true)
	source.Facts[500].InputTokens++
	assertMigrationCurrent(t, s, source, false)
}
