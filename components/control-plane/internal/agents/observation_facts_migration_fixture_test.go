package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	telemetry "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

type migrationSinkProbe struct {
	*telemetry.GreptimeFacts
	endpoint, database       string
	writes, checks, confirms int
	failWriteAt              int
	failCheck, failConfirm   bool
	failConfirmAfterWrite    bool
}

func (s *migrationSinkProbe) Write(ctx context.Context, w, id string, facts []observation.Fact) error {
	s.writes++
	if s.failWriteAt == s.writes {
		return errors.New("injected fact write failure")
	}
	return s.GreptimeFacts.Write(ctx, w, id, facts)
}

func (s *migrationSinkProbe) CheckFactMigrations(ctx context.Context, sources []telemetry.FactMigration) (map[telemetry.FactMigrationID]bool, error) {
	s.checks++
	if s.failCheck {
		return nil, errors.New("injected checkpoint check failure")
	}
	return s.GreptimeFacts.CheckFactMigrations(ctx, sources)
}

func (s *migrationSinkProbe) ConfirmFactMigrations(ctx context.Context, sources []telemetry.FactMigration) error {
	if len(sources) == 0 {
		return nil
	}
	s.confirms++
	if s.failConfirm {
		return errors.New("injected checkpoint confirm failure")
	}
	if err := s.GreptimeFacts.ConfirmFactMigrations(ctx, sources); err != nil {
		return err
	}
	if s.failConfirmAfterWrite {
		return errors.New("injected lost checkpoint confirmation response")
	}
	return nil
}

func migrationProbe(t *testing.T) *migrationSinkProbe {
	t.Helper()
	endpoint := os.Getenv("FUSION_TEST_FACTS_GREPTIME_ENDPOINT")
	if endpoint == "" {
		t.Skip("set FUSION_TEST_FACTS_GREPTIME_ENDPOINT for real migration sink verification")
	}
	s := &migrationSinkProbe{endpoint: endpoint, database: "public"}
	database := fmt.Sprintf("automation_migration_%d", time.Now().UnixNano())
	migrationSQL(t, s, "CREATE DATABASE "+database)
	s.database = database
	ddl, err := os.ReadFile("../../../../deploy/helm/fusion-harness/files/observability/greptimedb-facts.sql")
	if err != nil {
		t.Fatal(err)
	}
	migrationSQL(t, s, string(ddl))
	s.GreptimeFacts, err = telemetry.NewGreptimeFacts(telemetry.BackendConfig{Endpoint: endpoint, Database: database})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cleanup := &migrationSinkProbe{endpoint: endpoint, database: "public"}
		if err := migrationSQLResult(ctx, cleanup, "DROP DATABASE "+database); err != nil {
			t.Errorf("cleanup migration database: %v", err)
		}
	})
	return s
}

func migrationSQL(t *testing.T, s *migrationSinkProbe, query string) {
	t.Helper()
	if err := migrationSQLResult(t.Context(), s, query); err != nil {
		t.Fatal(err)
	}
}

func migrationSQLResult(ctx context.Context, s *migrationSinkProbe, query string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint+"/v1/sql?db="+s.database, strings.NewReader(url.Values{"sql": {query}}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	var result struct {
		Code  int    `json:"code"`
		Error string `json:"error"`
	}
	if err = json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("decode test Greptime SQL response: %w", err)
	}
	if response.StatusCode != http.StatusOK || result.Error != "" || result.Code != 0 {
		return fmt.Errorf("test Greptime SQL failed: %s", raw)
	}
	return nil
}

func migrationRun(workspace, id string) automation.Run {
	now := time.Now().UTC()
	return automation.Run{ID: id, WorkspaceID: workspace, CreatedBy: "member", DefinitionID: "flow", Status: "succeeded", CreatedAt: now, UpdatedAt: now, ActiveMillis: 500,
		Nodes: []automation.NodeResult{{ID: "node", Status: "succeeded", Usage: &automation.Usage{InputTokens: 12, CostMicros: 7, CostKnown: true}}}}
}

func saveMigrationRun(t *testing.T, store PostgresStore, run automation.Run) {
	t.Helper()
	raw, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Pool.Exec(t.Context(), `INSERT INTO cowork_dag_runs(workspace_id,id,created_by,idempotency_key,request_digest,status,body) VALUES($1,$2,'member',$2,'digest',$3,$4) ON CONFLICT(workspace_id,id) DO UPDATE SET body=excluded.body`, run.WorkspaceID, run.ID, run.Status, raw); err != nil {
		t.Fatal(err)
	}
}

func assertMigrationCounts(t *testing.T, store PostgresStore, sink *migrationSinkProbe, writes, checks, confirms int) {
	t.Helper()
	if err := store.MigrateFacts(t.Context(), sink); err != nil {
		t.Fatal(err)
	}
	if sink.writes != writes || sink.checks != checks || sink.confirms != confirms {
		t.Fatalf("writes/checks/confirms=%d/%d/%d want=%d/%d/%d", sink.writes, sink.checks, sink.confirms, writes, checks, confirms)
	}
}
