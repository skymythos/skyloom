package agentsservice

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

type dashboardStore struct {
	Store
	duration time.Duration
}

func (s *dashboardStore) Dashboard(_ context.Context, _ string, since, now time.Time) (automation.Dashboard, error) {
	s.duration = now.Sub(since)
	return automation.Dashboard{}, nil
}
func TestDashboardScopeAndPeriod(t *testing.T) {
	store := &dashboardStore{}
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store}
	viewer := iam.Principal{SubjectID: "viewer", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceViewer}}}
	for period, duration := range map[string]time.Duration{"24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour} {
		if _, err := service.Dashboard(t.Context(), viewer, "w", period); err != nil || store.duration != duration {
			t.Fatal(period, err, store.duration)
		}
	}
	if _, err := service.Dashboard(t.Context(), viewer, "other", "7d"); err != ErrForbidden {
		t.Fatal(err)
	}
	if _, err := service.Dashboard(t.Context(), iam.Principal{}, "w", "7d"); err != ErrForbidden {
		t.Fatal(err)
	}
	if _, err := service.Dashboard(t.Context(), viewer, "w", "365d"); err != ErrInvalid {
		t.Fatal(err)
	}
}
func TestPostgresDashboardFullAggregation(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	schema := pgx.Identifier{fmt.Sprintf("cowork_dashboard_%d", time.Now().UnixNano())}.Sanitize()
	if _, err = pool.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	scoped, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer scoped.Close()
	store := PostgresStore{Pool: scoped}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	def := definition()
	def.Revision = 1
	if _, err = store.SaveDefinition(t.Context(), def, 0); err != nil {
		t.Fatal(err)
	}
	rev, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Publish(t.Context(), rev); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 9, 12, 0, 0, 0, time.UTC)
	since := now.Add(-7 * 24 * time.Hour)
	insert := func(id, workspace, status string, created time.Time, duration time.Duration) {
		t.Helper()
		run := automation.Run{ID: id, WorkspaceID: workspace, DefinitionID: def.ID, Status: status, CreatedBy: "u", CreatedAt: created, UpdatedAt: created.Add(duration), UserMessage: "DO_NOT_RETURN", Inputs: map[string]any{"private": "DO_NOT_RETURN"}, Nodes: []automation.NodeResult{{ID: "private", Output: map[string]any{"private": "DO_NOT_RETURN"}}}}
		run.Observations = []observation.Fact{{ID: "DO_NOT_RETURN", Kind: "usage"}}
		run.Usage, run.ActiveMillis = &automation.Usage{InputTokens: 42}, 1200
		if _, err := store.CreateRun(t.Context(), run, id, id); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 210 {
		insert(fmt.Sprint("success-", i), "w", "succeeded", since.Add(time.Hour), time.Minute)
	}
	insert("failure", "w", "failed", since.Add(2*time.Hour), 3*time.Minute)
	insert("canceled", "w", "canceled", since.Add(3*time.Hour), 10*time.Hour)
	insert("running", "w", "running", since, 0)
	insert("old-queued", "w", "queued", since.Add(-time.Microsecond), 0)
	insert("future", "w", "succeeded", now, time.Minute)
	insert("foreign", "other", "failed", since, 0)
	result, err := store.Dashboard(t.Context(), "w", since, now)
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 213 || result.Succeeded != 210 || result.Failed != 1 || result.Canceled != 1 || result.Running != 1 || result.ActiveRuns != 2 || result.Definitions != 1 || result.PublishedDefinitions != 1 {
		t.Fatalf("wrong counts: %+v", result)
	}
	want := float64((210*60+180)*1000) / 211
	if result.AverageDurationMS == nil || math.Abs(*result.AverageDurationMS-want) > 0.01 {
		t.Fatal(result.AverageDurationMS, want)
	}
	if len(result.Trend) != 7 || result.Trend[0].Total != 213 || len(result.RecentRuns) != 6 || len(result.RecentFailures) != 1 || result.RecentFailures[0].ID != "failure" {
		t.Fatal("wrong trend or summaries", result)
	}
	raw, _ := json.Marshal(result)
	if strings.Contains(string(raw), "DO_NOT_RETURN") {
		t.Fatal("dashboard leaked input, node content or source journal")
	}
	for _, runs := range [][]automation.Run{result.RecentRuns, result.RecentFailures} {
		for _, run := range runs {
			if run.Usage != nil || run.ActiveMillis != 0 {
				t.Fatal("lifecycle dashboard returned operational usage counters")
			}
		}
	}
	empty, err := store.Dashboard(t.Context(), "empty", now.Add(-24*time.Hour), now)
	if err != nil || empty.Total != 0 || empty.AverageDurationMS != nil || len(empty.Trend) != 24 || empty.RecentRuns == nil || empty.RecentFailures == nil {
		t.Fatal("invalid empty overview", empty, err)
	}
}
