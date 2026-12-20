package observability

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

func TestFactMigrationsGreptimeScopesProofScanWithoutDroppingBoundaryFacts(t *testing.T) {
	s := migrationGreptimeStore(t)
	at := time.Now().UTC()
	sources := migrationScopeSources(at)
	for _, source := range sources {
		if err := s.Write(t.Context(), source.ID.WorkspaceID, source.ID.ExecutionID, source.Facts); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ConfirmFactMigrations(t.Context(), sources); err != nil {
		t.Fatal(err)
	}
	seedMigrationScanNoise(t, s, at)
	if _, err := s.sql(t.Context(), "ADMIN flush_table("+sqlLiteral(s.backend.database+".fusion_execution_facts_v1")+")"); err != nil {
		t.Fatal(err)
	}
	values, err := s.CheckFactMigrations(t.Context(), sources)
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range sources {
		if !values[source.ID] {
			t.Fatalf("combined workspace proof dropped a source: %+v", values)
		}
	}
	current := map[FactMigrationID]bool{sources[0].ID: true, sources[1].ID: true}
	facts := canonicalMigrationFacts(sources, current)
	assertMigrationScanBounded(t, s, facts)
	// 相邻纳秒和另一工作区的同名事实不能代替缺失的边界事实。
	missing := sources[0].Facts[1]
	if _, err := s.sql(t.Context(), "DELETE FROM fusion_execution_facts_v1 WHERE workspace_id="+sqlLiteral(missing.WorkspaceID)+" AND execution_id="+sqlLiteral(missing.ExecutionID)+" AND event_id="+sqlLiteral(missing.ID)+" AND occurred_at="+sqlLiteral(missing.At.Format(time.RFC3339Nano))); err != nil {
		t.Fatal(err)
	}
	assertMigrationCurrent(t, s, sources[0], false)
	assertMigrationCurrent(t, s, sources[1], true)
}

func migrationScopeSources(at time.Time) []FactMigration {
	sources := []FactMigration{
		{ID: FactMigrationID{"workspace'quoted", "run'quoted"}, CreatedAt: at, Fingerprint: "v1"},
		{ID: FactMigrationID{"workspace-second", "run'quoted"}, CreatedAt: at, Fingerprint: "v1"},
	}
	for index := range sources {
		for _, offset := range []time.Duration{2, -2, 7} {
			source := &sources[index]
			source.Facts = append(source.Facts, observation.Fact{ID: "call'quoted", WorkspaceID: source.ID.WorkspaceID, ExecutionID: source.ID.ExecutionID, Kind: "usage", At: at.Add(offset * time.Nanosecond), InputTokens: int64(index + 1), CostKnown: true, UsageKnown: true})
		}
	}
	return sources
}

func seedMigrationScanNoise(t *testing.T, s *GreptimeFacts, at time.Time) {
	t.Helper()
	for batch := range 20 {
		facts := make([]observation.Fact, 0, 1000)
		for index := range 1000 {
			facts = append(facts, observation.Fact{ID: fmt.Sprint(batch*1000 + index), WorkspaceID: "unrelated-workspace", ExecutionID: "unrelated-run", Kind: "usage", At: at})
		}
		if err := s.Write(t.Context(), "unrelated-workspace", "unrelated-run", facts); err != nil {
			t.Fatal(err)
		}
	}
	for _, offset := range []time.Duration{-3, 8} {
		fact := observation.Fact{ID: "call'quoted", WorkspaceID: "workspace'quoted", ExecutionID: "run'quoted", Kind: "usage", At: at.Add(offset * time.Nanosecond)}
		if err := s.Write(t.Context(), fact.WorkspaceID, fact.ExecutionID, []observation.Fact{fact}); err != nil {
			t.Fatal(err)
		}
	}
}

func assertMigrationScanBounded(t *testing.T, s *GreptimeFacts, facts []observation.Fact) {
	t.Helper()
	rows, err := s.sql(t.Context(), "EXPLAIN ANALYZE "+migrationFactProofSQL(facts))
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`SeqScan:.*?output_rows:\s*([0-9]+)`)
	scans := 0
	for _, row := range rows {
		for _, match := range pattern.FindAllStringSubmatch(row["plan"], -1) {
			scans++
			count, err := strconv.Atoi(match[1])
			if err != nil || count > len(facts) {
				t.Fatalf("proof scanned unrelated facts: rows=%s expected<=%d: %v", match[1], len(facts), err)
			}
			t.Logf("storage scan actual output_rows=%d, proof facts=%d", count, len(facts))
		}
	}
	if scans == 0 {
		t.Fatalf("no storage scan metrics: %v", rows)
	}
	assertMigrationScanPredicates(t, s, facts)
}

func assertMigrationScanPredicates(t *testing.T, s *GreptimeFacts, facts []observation.Fact) {
	t.Helper()
	plan, err := s.sql(t.Context(), "EXPLAIN VERBOSE "+migrationFactProofSQL(facts))
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range plan {
		for line := range strings.SplitSeq(row["plan"], "\n") {
			if !strings.Contains(line, "TableScan: fusion_execution_facts_v1, partial_filters=[") {
				continue
			}
			for _, predicate := range []string{"workspace_id", "execution_id", "occurred_at"} {
				if !strings.Contains(line, predicate) {
					t.Fatalf("missing scan predicate %s: %s", predicate, line)
				}
			}
			t.Logf("actual pushed storage filters: %s", strings.TrimSpace(line))
			return
		}
	}
	t.Fatalf("no pushed target table filters: %v", plan)
}
