package agentsservice

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// createReadModelRun 写入一个 Run。offset 决定创建时间，名称为空表示旧 Run 没有冻结名称。
func createReadModelRun(t *testing.T, store PostgresStore, run automation.Run, offset time.Duration) automation.Run {
	t.Helper()
	run.WorkspaceID, run.CreatedBy = "w", "member"
	run.CreatedAt = readModelEpoch.Add(offset)
	run.UpdatedAt = run.CreatedAt
	run.Inputs = map[string]any{"value": "secret"}
	run.UserMessage = "private IM command body"
	run.Nodes = []automation.NodeResult{{ID: "agent", Status: "succeeded"}}
	if run.Status == "" {
		run.Status = "succeeded"
	}
	created, err := store.CreateRun(t.Context(), run, run.ID, "digest-"+run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func TestPostgresFlowOverviewsReadDraftPublishAndLastRun(t *testing.T) {
	store := coworkTestStore(t)
	saveFlowRevisions(t, store, "a-published", "Published", 2)
	saveFlowRevisions(t, store, "b-draft", "Draft", 0)
	saveFlowRevisions(t, store, "c-deleted", "Deleted", 1)
	saveFlowRevisions(t, store, "d-idle", "Idle", 1)
	if err := store.SetPaused(t.Context(), "w", "a-published", true); err != nil {
		t.Fatal(err)
	}
	for _, update := range []string{
		`UPDATE cowork_dag_definitions SET deleted_at=now() WHERE id='c-deleted'`,
		`UPDATE cowork_dag_definitions SET body=body||'{"trigger":{"kind":"schedule","cron":"0 9 * * 1","timezone":"Asia/Shanghai"}}' WHERE id='a-published'`,
		`UPDATE cowork_dag_definitions SET body=body-'updatedAt'-'trigger' WHERE id='b-draft'`,
		`UPDATE cowork_dag_definitions SET body=body||'{"updatedAt":"0001-01-01T00:00:00Z","trigger":{"kind":"webhook"}}' WHERE id='d-idle'`,
	} {
		if _, err := store.Pool.Exec(t.Context(), update); err != nil {
			t.Fatal(err)
		}
	}
	createReadModelRun(t, store, automation.Run{ID: "a-old", DefinitionID: "a-published", Revision: 1, Status: "failed"}, time.Minute)
	createReadModelRun(t, store, automation.Run{ID: "a-new", DefinitionID: "a-published", Revision: 2, Status: "running"}, 2*time.Minute)
	createReadModelRun(t, store, automation.Run{ID: "a-success", DefinitionID: "a-published", Status: "succeeded"}, 0)
	createReadModelRun(t, store, automation.Run{ID: "a-canceled", DefinitionID: "a-published", Status: "canceled"}, 0)
	createReadModelRun(t, store, automation.Run{ID: "a-trial", DefinitionID: "a-published", Trial: true}, 3*time.Minute)
	createReadModelRun(t, store, automation.Run{ID: "b-trial", DefinitionID: "b-draft", Trial: true}, 4*time.Minute)
	createReadModelRun(t, store, automation.Run{ID: "other-workspace", DefinitionID: "d-idle"}, 5*time.Minute)
	if _, err := store.Pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET workspace_id='other' WHERE id='other-workspace'`); err != nil {
		t.Fatal(err)
	}
	overviews, err := store.ListFlowOverviews(t.Context(), "w")
	if err != nil || len(overviews) != 3 {
		t.Fatal(overviews, err)
	}
	published, draft, idle := overviews[0], overviews[1], overviews[2]
	if published.Statistics.TotalRuns != 4 || published.Statistics.CompletedRuns != 3 || published.Statistics.SucceededRuns != 1 || draft.Statistics.TotalRuns != 0 || idle.Statistics.TotalRuns != 0 {
		t.Fatalf("formal run statistics: %+v %+v %+v", published.Statistics, draft.Statistics, idle.Statistics)
	}
	if published.ID != "a-published" || published.Name != "Published" || !published.Paused || published.DraftRevision != 2 || published.UpdatedAt == nil || !published.UpdatedAt.Equal(readModelEpoch.Add(123456789*time.Nanosecond)) {
		t.Fatal(published)
	}
	if published.PublishedRevision == nil || *published.PublishedRevision != 2 || published.PublishedAt == nil || !published.PublishedAt.Equal(readModelEpoch.Add(2*time.Minute)) {
		t.Fatal("latest revision", published.PublishedRevision, published.PublishedAt)
	}
	if published.LastRun == nil || published.LastRun.ID != "a-new" || published.LastRun.Status != "running" || !published.LastRun.CreatedAt.Equal(readModelEpoch.Add(2*time.Minute)) {
		t.Fatal("trial Run counted or older Run chosen", published.LastRun)
	}
	if want := (automation.Trigger{Kind: "schedule", Cron: "0 9 * * 1", Timezone: "Asia/Shanghai"}); published.Trigger == nil || !reflect.DeepEqual(*published.Trigger, want) {
		t.Fatal("draft trigger", published.Trigger)
	}
	if draft.ID != "b-draft" || draft.PublishedRevision != nil || draft.PublishedAt != nil || draft.LastRun != nil {
		t.Fatal("draft", draft)
	}
	if idle.ID != "d-idle" || idle.LastRun != nil || idle.UpdatedAt != nil || idle.Trigger == nil || idle.Trigger.Kind != "webhook" {
		t.Fatal("Run of another Workspace counted", idle)
	}
	raw, _ := json.Marshal(draft)
	if !strings.Contains(string(raw), `"publishedRevision":null`) || !strings.Contains(string(raw), `"lastRun":null`) || !strings.Contains(string(raw), `"trigger":null`) ||
		strings.Contains(string(raw), "updatedAt") || strings.Contains(string(raw), "prompt") {
		t.Fatal(string(raw))
	}
}

func TestPostgresFlowRecordsCarryPublishedRevision(t *testing.T) {
	store := coworkTestStore(t)
	saveFlowRevisions(t, store, "draft", "Draft", 0)
	def := saveFlowRevisions(t, store, "published", "Published", 2)
	draft, err := store.GetFlow(t.Context(), "w", "draft")
	if err != nil || draft.PublishedRevision != nil {
		t.Fatal(draft, err)
	}
	flows, err := store.ListFlows(t.Context(), "w")
	if err != nil || len(flows) != 2 || flows[1].PublishedRevision == nil || *flows[1].PublishedRevision != 2 {
		t.Fatal(flows, err)
	}
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Lifecycle: store}
	member := principal(iam.WorkspaceMember)
	if _, err = service.SetPaused(t.Context(), member, "w", "published", true); err != nil {
		t.Fatal(err)
	}
	saved, err := service.SaveFlow(t.Context(), member, def, 2)
	if err != nil || saved.Revision != 3 || !saved.Paused || saved.PublishedRevision == nil || *saved.PublishedRevision != 2 {
		t.Fatal(saved, err)
	}
	resumed, err := service.SetPaused(t.Context(), member, "w", "published", false)
	if err != nil || resumed.Paused || resumed.PublishedRevision == nil || *resumed.PublishedRevision != 2 {
		t.Fatal(resumed, err)
	}
}

func TestPostgresRunListFiltersPagesAndNamesFlows(t *testing.T) {
	store := coworkTestStore(t)
	saveFlowRevisions(t, store, "alpha", "Alpha now", 1)
	saveFlowRevisions(t, store, "beta", "Beta", 1)
	createReadModelRun(t, store, automation.Run{ID: "r1", DefinitionID: "alpha", DefinitionName: "Alpha then", Status: "succeeded"}, time.Minute)
	createReadModelRun(t, store, automation.Run{ID: "r2", DefinitionID: "beta", Status: "failed"}, 2*time.Minute)
	createReadModelRun(t, store, automation.Run{ID: "r3a", DefinitionID: "alpha", Status: "waiting"}, 3*time.Minute)
	createReadModelRun(t, store, automation.Run{ID: "r3b", DefinitionID: "alpha", Status: "failed"}, 3*time.Minute)
	createReadModelRun(t, store, automation.Run{ID: "r4", DefinitionID: "gone", Status: "canceled"}, 4*time.Minute)

	all := pagedRunIDs(t, store, RunQuery{WorkspaceID: "w", Limit: 2})
	if !reflect.DeepEqual(all, []string{"r4", "r3b", "r3a", "r2", "r1"}) {
		t.Fatal("pages", all)
	}
	if got := pagedRunIDs(t, store, RunQuery{WorkspaceID: "w", DefinitionID: "alpha", Limit: 1}); !reflect.DeepEqual(got, []string{"r3b", "r3a", "r1"}) {
		t.Fatal("definition filter", got)
	}
	if got := pagedRunIDs(t, store, RunQuery{WorkspaceID: "w", Statuses: []string{"failed", "canceled"}, Limit: 200}); !reflect.DeepEqual(got, []string{"r4", "r3b", "r2"}) {
		t.Fatal("status filter", got)
	}
	if got := pagedRunIDs(t, store, RunQuery{WorkspaceID: "other", Limit: 200}); len(got) != 0 {
		t.Fatal("foreign Workspace", got)
	}
	page, err := store.ListRuns(t.Context(), RunQuery{WorkspaceID: "w", Limit: 200})
	if err != nil || page.NextCursor != "" {
		t.Fatal(page, err)
	}
	names := map[string]string{}
	for _, run := range page.Runs {
		names[run.ID] = run.DefinitionName
		if len(run.Nodes) != 0 || len(run.Inputs) != 0 || run.UserMessage != "" || run.ExecutionGeneration != 1 {
			t.Fatal("list item carries details", run)
		}
	}
	if !reflect.DeepEqual(names, map[string]string{"r1": "Alpha then", "r2": "Beta", "r3a": "Alpha now", "r3b": "Alpha now", "r4": ""}) {
		t.Fatal("names", names)
	}
}

// pagedRunIDs 按游标读完全部页，返回 Run ID。
func pagedRunIDs(t *testing.T, store PostgresStore, query RunQuery) []string {
	t.Helper()
	ids := []string{}
	for range 10 {
		page, err := store.ListRuns(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		for _, run := range page.Runs {
			ids = append(ids, run.ID)
		}
		if page.NextCursor == "" {
			return ids
		}
		if query.Before, err = ParseRunCursor(page.NextCursor); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("pagination did not end", ids)
	return nil
}

func TestPostgresWaitListNamesTheStepOfTheFrozenRevision(t *testing.T) {
	store := coworkTestStore(t)
	def := gatedDefinition()
	def.Graph.WorkNodes[1].Name = "Published review"
	if _, err := store.SaveDefinition(t.Context(), def, 0); err != nil {
		t.Fatal(err)
	}
	frozen, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Publish(t.Context(), frozen); err != nil {
		t.Fatal(err)
	}
	trialDef := def
	trialDef.Graph.WorkNodes = append([]automation.Node(nil), def.Graph.WorkNodes...)
	trialDef.Graph.WorkNodes[1].Name = "Draft review"
	trial, err := automation.Freeze(trialDef, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SaveTrialRevision(t.Context(), trial); err != nil {
		t.Fatal(err)
	}
	runs := []automation.Run{
		{ID: "published-run", DefinitionID: def.ID, Revision: 1, Digest: frozen.Digest},
		{ID: "trial-run", DefinitionID: def.ID, Revision: 1, Digest: trial.Digest, Trial: true},
		{ID: "lost-run", DefinitionID: def.ID, Revision: 9, Digest: "missing"},
	}
	for i, run := range runs {
		run.Status = automation.StatusWaiting
		createReadModelRun(t, store, run, time.Duration(i)*time.Minute)
		if _, err = store.Pool.Exec(t.Context(), `INSERT INTO cowork_waits(workspace_id,run_id,node_id,approvers) VALUES('w',$1,'B','["approver"]')`, run.ID); err != nil {
			t.Fatal(err)
		}
	}
	waits, err := store.ListWaits(t.Context(), "w", "approver", false)
	if err != nil || len(waits) != 3 {
		t.Fatal(waits, err)
	}
	names := map[string]string{}
	for _, wait := range waits {
		names[wait.RunID] = wait.StepName
	}
	if !reflect.DeepEqual(names, map[string]string{"published-run": "Published review", "trial-run": "Draft review", "lost-run": ""}) {
		t.Fatal(names)
	}
}
