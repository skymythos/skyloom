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
func (f *overviewLifecycle) DeleteFlow(context.Context, string, string) error {
	return f.err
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

func TestSaveFlowCreatedByAndDeleteScopeEnforcement(t *testing.T) {
	owner := iam.Principal{SubjectID: "owner-1", Status: iam.UserActive, WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceMember}}}
	other := iam.Principal{SubjectID: "other-1", Status: iam.UserActive, WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceMember}}}
	viewer := iam.Principal{SubjectID: "viewer-1", Status: iam.UserActive, WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceViewer}}}
	store := &memoryStore{}
	svc := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store}

	// 1. Initial save sets CreatedBy; update by another user preserves original CreatedBy.
	created, err := svc.SaveFlow(t.Context(), owner, definition(), 0)
	if err != nil || created.CreatedBy != owner.SubjectID {
		t.Fatalf("expected CreatedBy=%s on create, got=%+v err=%v", owner.SubjectID, created.CreatedBy, err)
	}
	updatedDef := created.Definition
	updatedDef.Name = "Renamed by other"
	updated, err := svc.SaveFlow(t.Context(), other, updatedDef, created.Revision)
	if err != nil || updated.CreatedBy != owner.SubjectID || updated.UpdatedBy != other.SubjectID {
		t.Fatalf("expected CreatedBy preserved=%s UpdatedBy=%s, got created=%s updated=%s err=%v", owner.SubjectID, other.SubjectID, updated.CreatedBy, updated.UpdatedBy, err)
	}

	// 2. DeleteScopeOwn allows owner, denies non-owner, and denies legacy empty CreatedBy.
	ownCtx := iam.WithDeleteScope(t.Context(), "w", iam.DeleteScopeOwn)
	svc.Lifecycle = &overviewLifecycle{record: FlowRecord{Definition: automation.Definition{ID: "d", CreatedBy: owner.SubjectID}}}
	if err := svc.DeleteFlow(ownCtx, owner, "w", "d"); err != nil {
		t.Fatalf("owner should delete own flow: %v", err)
	}
	if err := svc.DeleteFlow(ownCtx, other, "w", "d"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-owner should be denied delete_own: %v", err)
	}
	// Narrow role with only delete_own (viewer role without write) can delete own flow.
	if err := svc.DeleteFlow(ownCtx, iam.Principal{SubjectID: owner.SubjectID, Status: iam.UserActive, WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceViewer}}}, "w", "d"); err != nil {
		t.Fatalf("narrow viewer with delete_own should delete own flow: %v", err)
	}
	// Legacy flow with empty CreatedBy denied under delete_own, allowed under delete_any.
	svc.Lifecycle = &overviewLifecycle{record: FlowRecord{Definition: automation.Definition{ID: "legacy"}}}
	if err := svc.DeleteFlow(ownCtx, owner, "w", "legacy"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("legacy flow without CreatedBy should be denied under delete_own: %v", err)
	}
	anyCtx := iam.WithDeleteScope(t.Context(), "w", iam.DeleteScopeAny)
	if err := svc.DeleteFlow(anyCtx, viewer, "w", "legacy"); err != nil {
		t.Fatalf("delete_any should allow deleting legacy flow: %v", err)
	}

	// 3. currentRevision (SaveCurrentFlow path) sets CreatedBy on create and preserves it on update.
	svc.Resolve = func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		return nil, nil
	}
	rev1, err := svc.currentRevision(t.Context(), owner, definition(), 0, "")
	if err != nil || rev1.Definition.CreatedBy != owner.SubjectID {
		t.Fatalf("currentRevision create expected CreatedBy=%s, got=%s err=%v", owner.SubjectID, rev1.Definition.CreatedBy, err)
	}
	store.definition = rev1.Definition
	rev2, err := svc.currentRevision(t.Context(), other, rev1.Definition, rev1.Definition.Revision, "")
	if err != nil || rev2.Definition.CreatedBy != owner.SubjectID || rev2.Definition.UpdatedBy != other.SubjectID {
		t.Fatalf("currentRevision update expected CreatedBy=%s UpdatedBy=%s, got=%s/%s err=%v", owner.SubjectID, other.SubjectID, rev2.Definition.CreatedBy, rev2.Definition.UpdatedBy, err)
	}
}
