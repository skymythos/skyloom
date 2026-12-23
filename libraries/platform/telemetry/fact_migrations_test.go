package observability

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

func TestFactMigrationsRejectInvalidSourcesBeforeSQL(t *testing.T) {
	source := FactMigration{ID: FactMigrationID{"workspace", "run"}, CreatedAt: time.Now(), Fingerprint: "v1"}
	for _, mutate := range []func(*FactMigration){
		func(s *FactMigration) { s.CreatedAt = time.Time{} },
		func(s *FactMigration) { s.Fingerprint = "" },
		func(s *FactMigration) { s.ID.WorkspaceID = "\n" },
		func(s *FactMigration) { s.ID.ExecutionID = "" },
		func(s *FactMigration) { s.RequireFlow = true },
		func(s *FactMigration) { s.Facts = []observation.Fact{{Kind: "unknown"}} },
	} {
		invalid := source
		mutate(&invalid)
		if err := validateFactMigrations([]FactMigration{invalid}); err == nil {
			t.Fatalf("accepted invalid migration: %+v", invalid)
		}
	}
	if err := validateFactMigrations([]FactMigration{source, source}); err == nil {
		t.Fatal("duplicate source accepted")
	}
	if err := validateFactMigrations(make([]FactMigration, 101)); err == nil {
		t.Fatal("unbounded batch accepted")
	}
}

func TestFactMigrationsRejectInvalidProofIndices(t *testing.T) {
	for _, candidate := range []any{"bad", -1, 1} {
		t.Run(fmt.Sprint(candidate), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				columns := []map[string]string{{"name": "candidate"}}
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "output": []any{map[string]any{"records": map[string]any{"schema": map[string]any{"column_schemas": columns}, "rows": [][]any{{candidate}}}}}})
			}))
			defer server.Close()
			s, err := NewGreptimeFacts(BackendConfig{Endpoint: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			source := FactMigration{ID: FactMigrationID{"w", "e"}, Facts: []observation.Fact{{ID: "event", WorkspaceID: "w", ExecutionID: "e", At: time.Now()}}}
			if err = s.verifyMigrationFacts(t.Context(), []FactMigration{source}, map[FactMigrationID]bool{source.ID: true}); err == nil {
				t.Fatal("invalid proof response accepted")
			}
		})
	}
}

func TestFactMigrationsEmptyBatchNeedsNoBackend(t *testing.T) {
	s := &GreptimeFacts{}
	current, err := s.CheckFactMigrations(t.Context(), nil)
	if err != nil || len(current) != 0 {
		t.Fatalf("empty check=%+v %v", current, err)
	}
	if err = s.ConfirmFactMigrations(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
}
