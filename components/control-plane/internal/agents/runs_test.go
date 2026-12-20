package agentsservice

import (
	"context"
	"errors"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	telemetry "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

type runListStore struct {
	memoryStore
	runs  []RunListItem
	query RunQuery
}

func (s *runListStore) ListRuns(_ context.Context, query RunQuery) (RunPage, error) {
	s.query = query
	return RunPage{Runs: s.runs}, nil
}

func TestRunReadsRequireWorkspaceAccess(t *testing.T) {
	store := &runListStore{runs: []RunListItem{{Run: automation.Run{ID: "run-1", WorkspaceID: "w"}}}}
	store.run = automation.Run{ID: "run-1", WorkspaceID: "w", Status: "running"}
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store}
	viewer := principal(iam.WorkspaceViewer)
	runs, err := service.ListRuns(t.Context(), viewer, "w")
	if err != nil || len(runs) != 1 {
		t.Fatal(runs, err)
	}
	run, err := service.GetRun(t.Context(), viewer, "w", "run-1")
	if err != nil || run.Status != "running" {
		t.Fatal(run, err)
	}
	if _, err = service.ListRuns(t.Context(), viewer, "other"); !errors.Is(err, ErrForbidden) {
		t.Fatal("list in foreign Workspace accepted", err)
	}
	if _, err = service.GetRun(t.Context(), viewer, "other", "run-1"); !errors.Is(err, ErrForbidden) {
		t.Fatal("read in foreign Workspace accepted", err)
	}
	if _, err = service.GetRun(t.Context(), viewer, "w", " "); !errors.Is(err, ErrInvalid) {
		t.Fatal("empty Run ID accepted", err)
	}
}

func TestGetRunHidesRunOfAnotherWorkspace(t *testing.T) {
	store := &runListStore{}
	store.run = automation.Run{ID: "run-1", WorkspaceID: "elsewhere"}
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store}
	if _, err := service.GetRun(t.Context(), principal(iam.WorkspaceViewer), "w", "run-1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("foreign Run returned", err)
	}
	if _, err := (&Service{Agents: fixtureHubAgents{}}).ListRuns(t.Context(), principal(iam.WorkspaceViewer), "w"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("missing store not reported", err)
	}
	if _, err := (&Service{Agents: fixtureHubAgents{}}).GetRun(t.Context(), principal(iam.WorkspaceViewer), "w", "run-1"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("missing store not reported", err)
	}
}

type emptyFacts struct{}

func (emptyFacts) Write(context.Context, string, string, []observability.Fact) error { return nil }
func (emptyFacts) Read(context.Context, string, []string) (map[string]telemetry.FactSummary, error) {
	return map[string]telemetry.FactSummary{}, nil
}
func (emptyFacts) ReadNodes(context.Context, string, string) (map[string]telemetry.FactSummary, error) {
	return map[string]telemetry.FactSummary{}, nil
}

func TestEmptyFactsDoNotWipePersistedRunTelemetry(t *testing.T) {
	start := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	store := &runListStore{runs: []RunListItem{{Run: automation.Run{
		ID: "run-1", WorkspaceID: "w", Status: "succeeded",
		Usage: &automation.Usage{InputTokens: 42, OutputTokens: 8},
		Nodes: []automation.NodeResult{{ID: "s1", StartedAt: start, FinishedAt: start.Add(1500 * time.Millisecond)}},
	}}}}
	store.run = automation.Run{
		ID: "run-1", WorkspaceID: "w", Status: "succeeded", ActiveMillis: 1500,
		Usage: &automation.Usage{InputTokens: 42, OutputTokens: 8},
		Nodes: []automation.NodeResult{{ID: "s1", StartedAt: start, FinishedAt: start.Add(1500 * time.Millisecond), Usage: &automation.Usage{InputTokens: 42, OutputTokens: 8}}},
	}
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Facts: emptyFacts{}}
	got, err := service.GetRun(t.Context(), principal(iam.WorkspaceViewer), "w", "run-1")
	if err != nil || got.ActiveMillis != 1500 || got.Usage == nil || got.Usage.InputTokens != 42 || got.Nodes[0].Usage == nil || got.Nodes[0].Usage.OutputTokens != 8 {
		t.Fatalf("GetRun lost persisted telemetry: %+v, %v", got, err)
	}
	listed, err := service.ListRuns(t.Context(), principal(iam.WorkspaceViewer), "w")
	if err != nil || len(listed) != 1 || listed[0].ActiveMillis != 1500 || listed[0].Usage == nil || listed[0].Usage.InputTokens != 42 {
		t.Fatalf("ListRuns lost persisted telemetry: %+v, %v", listed, err)
	}
}
