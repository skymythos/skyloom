package agentsservice

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresIndependentCASIdempotencyAndCancelRace(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	schema := fmt.Sprintf("cowork_test_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err = pool.Exec(t.Context(), "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE")
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	scoped, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer scoped.Close()
	store := PostgresStore{Pool: scoped}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal("migration not repeatable", err)
	}
	def := definition()
	def.Revision = 1
	if _, err = store.SaveDefinition(t.Context(), def, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SaveDefinition(t.Context(), def, 0); err != ErrConflict {
		t.Fatal("CAS failed", err)
	}
	frozen, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Publish(t.Context(), frozen); err != nil {
		t.Fatal(err)
	}
	def.Revision = 2
	def.Name = "updated"
	if _, err = store.SaveDefinition(t.Context(), def, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Publish(t.Context(), frozen); err != ErrConflict {
		t.Fatal("stale publish accepted", err)
	}
	prior, err := store.GetRevision(t.Context(), "w", def.ID, 1)
	if err != nil || prior.Definition.Name == def.Name {
		t.Fatal("immutable revision changed", err)
	}
	ids := make(chan string, 8)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			run, err := store.CreateRun(t.Context(), automation.Run{ID: fmt.Sprintf("run-%d", i), WorkspaceID: "w", CreatedBy: "member", RunAs: "member", Status: "queued", Inputs: map[string]any{"value": "a"}}, "event", "digest")
			if err != nil {
				t.Error(err)
				return
			}
			ids <- run.ID
		})
	}
	wg.Wait()
	close(ids)
	id := ""
	for next := range ids {
		if id != "" && id != next {
			t.Fatal("concurrent duplicate runs", id, next)
		}
		id = next
	}
	run, err := store.GetRun(t.Context(), "w", id)
	if err != nil {
		t.Fatal(err)
	}
	run.Status = "canceling"
	if err = store.RequestCancellation(t.Context(), "w", id, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	stale := run
	stale.Status = "running"
	if err = store.UpdateRun(t.Context(), stale, "running", 1); err != nil {
		t.Fatal(err)
	}
	observed, err := store.GetRun(t.Context(), "w", id)
	if err != nil || observed.Status != "canceling" {
		t.Fatal("stale running observation erased cancellation", observed, err)
	}
	run.Status = "canceled"
	if err = store.UpdateRun(t.Context(), run, "canceling", 1); err != nil {
		t.Fatal(err)
	}
	stale.Status = "running"
	if err = store.UpdateRun(t.Context(), stale, "running", 1); err != nil {
		t.Fatal(err)
	}
	observed, err = store.GetRun(t.Context(), "w", id)
	if err != nil || observed.Status != "canceled" {
		t.Fatal("terminal state regressed", observed, err)
	}
	if _, err = store.GetRun(t.Context(), "other", id); err != ErrNotFound {
		t.Fatal("workspace isolation failed", err)
	}
}

// coworkTestStore gives one isolated schema per test. It skips without an
// isolated database, like the CAS test above.
func coworkTestStore(t *testing.T) PostgresStore {
	t.Helper()
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	schema := fmt.Sprintf("cowork_test_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err = pool.Exec(t.Context(), "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE") })
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	scoped, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(scoped.Close)
	store := PostgresStore{Pool: scoped}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return store
}

// The frozen Environment snapshot must survive the Run body round trip and it
// must also be readable from the cowork.run.created event, which is written in
// the same transaction as the Run row and only once.
func TestPostgresRunCreatedEventCarriesFrozenEnvironment(t *testing.T) {
	store := coworkTestStore(t)
	snapshot := &automation.RunEnvironment{EnvironmentID: "env-a", Revision: 7, Capabilities: []automation.EnvironmentCapability{{Kind: "skill", Name: "notes", Ref: "notes@1.0.0", Digest: "aa", WorkspaceID: "w"}}}
	run := automation.Run{ID: "cowork-created", WorkspaceID: "w", DefinitionID: "d", Revision: 1, Digest: "digest", CreatedBy: "member", RunAs: "member", Status: "queued", Inputs: map[string]any{"value": "a"}, Environment: snapshot, Environments: map[string]automation.RunEnvironment{"env-a": *snapshot, "env-b": {EnvironmentID: "env-b", Revision: 2, Capabilities: []automation.EnvironmentCapability{}}}}
	if _, err := store.CreateRun(t.Context(), run, "key", "digest"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRun(t.Context(), run, "key", "digest"); err != nil {
		t.Fatal("repeated creation must stay idempotent", err)
	}
	stored, err := store.GetRun(t.Context(), "w", run.ID)
	if err != nil || stored.Environment == nil || stored.Environment.EnvironmentID != "env-a" || stored.Environment.Revision != 7 {
		t.Fatal(stored, err)
	}
	if len(stored.Environment.Capabilities) != 1 || stored.Environment.Capabilities[0].Digest != "aa" {
		t.Fatal(stored.Environment)
	}
	var body []byte
	if err = store.Pool.QueryRow(t.Context(), `SELECT body FROM cowork_events WHERE workspace_id='w' AND source='cowork' AND id=$1`, run.ID+":created").Scan(&body); err != nil {
		t.Fatal(err)
	}
	var event automation.Event
	if err = json.Unmarshal(body, &event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "cowork.run.created" || event.Subject != "d" || event.Data["agentCoworkId"] != nil {
		t.Fatal(event)
	}
	environment, ok := event.Data["environment"].(map[string]any)
	if !ok || environment["environmentId"] != "env-a" {
		t.Fatal(event.Data)
	}
	environments, ok := event.Data["environments"].(map[string]any)
	if !ok || len(environments) != 2 || environments["env-b"].(map[string]any)["environmentId"] != "env-b" {
		t.Fatal(event.Data)
	}
	if len(stored.Environments) != 2 || stored.Environments["env-b"].Revision != 2 {
		t.Fatal(stored.Environments)
	}
}

func TestPostgresCancellationPreservesNodesAndTerminalEvidence(t *testing.T) {
	store := coworkTestStore(t)
	for _, terminal := range []string{"succeeded", "failed", "canceled"} {
		t.Run(terminal, func(t *testing.T) {
			run := automation.Run{ID: terminal, WorkspaceID: "w", CreatedBy: "member", RunAs: "member", Status: "running", Digest: "frozen", Nodes: []automation.NodeResult{{ID: "latest", Status: "succeeded", Output: map[string]any{"value": "retained"}}}}
			if _, err := store.CreateRun(t.Context(), run, terminal, "request"); err != nil {
				t.Fatal(err)
			}
			at := time.Now().UTC()
			if err := store.RequestCancellation(t.Context(), "w", run.ID, at); err != nil {
				t.Fatal(err)
			}
			pending, err := store.GetRun(t.Context(), "w", run.ID)
			if err != nil || pending.Status != "canceling" || len(pending.Nodes) != 1 || pending.Nodes[0].Output["value"] != "retained" {
				t.Fatal(pending, err)
			}
			if err = store.RequestCancellation(t.Context(), "w", run.ID, at.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			// Results from an older reconciliation phase cannot bypass cancellation.
			// A terminal response to the cancellation itself may settle the outcome.
			for _, staleStatus := range []string{"running", "succeeded", "failed"} {
				stale := run
				stale.Status, stale.Nodes = staleStatus, nil
				if err = store.UpdateRun(t.Context(), stale, "running", 1); err != nil {
					t.Fatal(err)
				}
			}
			pending, err = store.GetRun(t.Context(), "w", run.ID)
			if err != nil || pending.Status != "canceling" || !pending.UpdatedAt.Equal(at) || len(pending.Nodes) != 1 {
				t.Fatal(pending, err)
			}
			run.Status = terminal
			run.UpdatedAt = at.Add(2 * time.Second)
			if err = store.UpdateRun(t.Context(), run, "canceling", 1); err != nil {
				t.Fatal(err)
			}
			if err = store.UpdateRun(t.Context(), run, "canceling", 1); err != nil {
				t.Fatal(err)
			}
			if err = store.RequestCancellation(t.Context(), "w", run.ID, at.Add(3*time.Second)); err != nil {
				t.Fatal(err)
			}
			got, err := store.GetRun(t.Context(), "w", run.ID)
			if err != nil || got.Status != terminal || len(got.Nodes) != 1 {
				t.Fatal(got, err)
			}
			var count int
			if err = store.Pool.QueryRow(t.Context(), `SELECT count(*) FROM cowork_events WHERE workspace_id='w' AND body->>'type'=$1 AND body->'data'->>'runId'=$2`, "cowork.run."+terminal, run.ID).Scan(&count); err != nil || count != 1 {
				t.Fatal("terminal event must be emitted once", count, err)
			}
		})
	}
	if err := store.RequestCancellation(t.Context(), "other", "succeeded", time.Now()); err != ErrNotFound {
		t.Fatal("cross-workspace cancellation", err)
	}
}
