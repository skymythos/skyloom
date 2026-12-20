package agentsservice

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// recentRuns 读取 Workspace 最新的一页运行。
func recentRuns(ctx context.Context, store Store, workspace string) ([]automation.Run, error) {
	page, err := store.ListRuns(ctx, RunQuery{WorkspaceID: workspace, Limit: MaxRunPage})
	runs := make([]automation.Run, len(page.Runs))
	for i, item := range page.Runs {
		runs[i] = item.Run
	}
	return runs, err
}

func TestRunCursorRoundTripAndRejectsGarbage(t *testing.T) {
	cursor := RunCursor{CreatedAt: "2026-10-09T01:02:03.000000004Z", ID: "run-1"}
	parsed, err := ParseRunCursor(EncodeRunCursor(cursor))
	if err != nil || parsed == nil || *parsed != cursor {
		t.Fatal(parsed, err)
	}
	if parsed, err = ParseRunCursor(""); parsed != nil || err != nil {
		t.Fatal("empty cursor", parsed, err)
	}
	for _, value := range []string{"%%%", "bm90LWpzb24", EncodeRunCursor(RunCursor{ID: "run-1"})} {
		if _, err = ParseRunCursor(value); !errors.Is(err, ErrInvalid) {
			t.Fatal(value, err)
		}
	}
}

func TestQueryRunsNormalizesTheQueryAndChecksAccess(t *testing.T) {
	store := &runListStore{runs: []RunListItem{{Run: automation.Run{ID: "run-1", WorkspaceID: "w"}}}}
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store}
	viewer := principal(iam.WorkspaceViewer)
	for _, tc := range []struct {
		query RunQuery
		limit int
	}{
		{RunQuery{WorkspaceID: "w"}, MaxRunPage},
		{RunQuery{WorkspaceID: "w", Limit: MaxRunPage}, MaxRunPage},
		{RunQuery{WorkspaceID: "w", Limit: 5, DefinitionID: " d ", Statuses: []string{"waiting", "failed"}}, 5},
	} {
		page, err := service.QueryRuns(t.Context(), viewer, tc.query)
		if err != nil || len(page.Runs) != 1 || store.query.Limit != tc.limit {
			t.Fatal(tc.query, page, err, store.query)
		}
	}
	if store.query.DefinitionID != "d" {
		t.Fatal("definition filter not trimmed", store.query.DefinitionID)
	}
	for _, query := range []RunQuery{
		{WorkspaceID: "w", Limit: -1},
		{WorkspaceID: "w", Limit: MaxRunPage + 1},
		{WorkspaceID: "w", Statuses: []string{"done"}},
		{WorkspaceID: "w", DefinitionID: strings.Repeat("d", 101)},
	} {
		if _, err := service.QueryRuns(t.Context(), viewer, query); !errors.Is(err, ErrInvalid) {
			t.Fatal(query, err)
		}
	}
	if _, err := service.QueryRuns(t.Context(), viewer, RunQuery{WorkspaceID: "other"}); !errors.Is(err, ErrForbidden) {
		t.Fatal("foreign Workspace", err)
	}
	if _, err := (&Service{Agents: fixtureHubAgents{}}).QueryRuns(t.Context(), viewer, RunQuery{WorkspaceID: "w"}); !errors.Is(err, ErrUnavailable) {
		t.Fatal("missing store", err)
	}
}

func TestRunPageCutsAtTheLimitAndPointsAtTheLastRun(t *testing.T) {
	at := time.Date(2026, 10, 9, 1, 2, 3, 400, time.UTC)
	runs := []RunListItem{{Run: automation.Run{ID: "c", CreatedAt: at}}, {Run: automation.Run{ID: "b", CreatedAt: at}}, {Run: automation.Run{ID: "a", CreatedAt: at.Add(-time.Second)}}}
	if page := runPage(runs, 3); page.NextCursor != "" || len(page.Runs) != 3 {
		t.Fatal(page)
	}
	page := runPage(runs, 2)
	cursor, err := ParseRunCursor(page.NextCursor)
	if err != nil || len(page.Runs) != 2 || cursor.ID != "b" || cursor.CreatedAt != "2026-10-09T01:02:03.0000004Z" {
		t.Fatal(page, cursor, err)
	}
}

func TestRunListSQLAddsOnlyRequestedConditions(t *testing.T) {
	sql, args := runListSQL(RunQuery{WorkspaceID: "w", Limit: 10})
	if strings.Contains(sql, "ANY") || strings.Contains(sql, "definitionId'=$") || len(args) != 2 || args[1] != 11 {
		t.Fatal(sql, args)
	}
	sql, args = runListSQL(RunQuery{WorkspaceID: "w", DefinitionID: "d", Statuses: []string{"failed"}, Limit: 10, Before: &RunCursor{CreatedAt: "c", ID: "i"}})
	for _, part := range []string{"r.body->>'definitionId'=$2", "r.status=ANY($3)", "(r.body->>'createdAt',r.id)<($4,$5)", "LIMIT $6"} {
		if !strings.Contains(sql, part) {
			t.Fatal(part, sql)
		}
	}
	if !reflect.DeepEqual(args, []any{"w", "d", []string{"failed"}, "c", "i", 11}) {
		t.Fatal(args)
	}
}

// overviewLifecycle 返回预设的流程状态和摘要。
type overviewLifecycle struct {
	fakeFlows
	record    FlowRecord
	overviews []FlowOverview
	err       error
}

func (f *overviewLifecycle) GetFlow(context.Context, string, string) (FlowRecord, error) {
	return f.record, f.err
}
func (f *overviewLifecycle) ListFlowOverviews(context.Context, string) ([]FlowOverview, error) {
	return f.overviews, f.err
}

// fakeFlows 满足 LifecycleStore 中本测试不使用的方法。
type fakeFlows struct{ LifecycleStore }

func TestSaveFlowReturnsPausedAndPublishedRevision(t *testing.T) {
	published := uint64(3)
	member := principal(iam.WorkspaceMember)
	for _, tc := range []struct {
		name      string
		lifecycle LifecycleStore
		paused    bool
		published *uint64
	}{
		{"current state", &overviewLifecycle{record: FlowRecord{Definition: automation.Definition{Revision: 1}, Paused: true, PublishedRevision: &published}}, true, &published},
		{"newer save", &overviewLifecycle{record: FlowRecord{Definition: automation.Definition{Revision: 2}, Paused: true, PublishedRevision: &published}}, true, &published},
		{"newer save, active and unpublished", &overviewLifecycle{record: FlowRecord{Definition: automation.Definition{Revision: 2}}}, false, nil},
		{"no lifecycle store", nil, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: &memoryStore{}, Lifecycle: tc.lifecycle}
			record, err := service.SaveFlow(t.Context(), member, definition(), 0)
			if err != nil || record.Revision != 1 || record.Paused != tc.paused || record.PublishedRevision != tc.published {
				t.Fatal(record, err)
			}
		})
	}
	failing := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: &memoryStore{}, Lifecycle: &overviewLifecycle{err: ErrNotFound}}
	if _, err := failing.SaveFlow(t.Context(), member, definition(), 0); !errors.Is(err, ErrNotFound) {
		t.Fatal("read failure hidden", err)
	}
	if _, err := failing.SaveFlow(t.Context(), principal(iam.WorkspaceViewer), definition(), 0); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer saved", err)
	}
}

func TestListFlowOverviewsUsesTheLifecycleStore(t *testing.T) {
	store := &overviewLifecycle{overviews: []FlowOverview{{ID: "d"}}}
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Lifecycle: store}
	values, err := service.ListFlowOverviews(t.Context(), principal(iam.WorkspaceViewer), "w")
	if err != nil || len(values) != 1 || values[0].ID != "d" {
		t.Fatal(values, err)
	}
	if _, err = service.ListFlowOverviews(t.Context(), principal(iam.WorkspaceViewer), "other"); !errors.Is(err, ErrForbidden) {
		t.Fatal("foreign Workspace", err)
	}
	if _, err = (&Service{Agents: fixtureHubAgents{}}).ListFlowOverviews(t.Context(), principal(iam.WorkspaceViewer), "w"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("missing store", err)
	}
}
