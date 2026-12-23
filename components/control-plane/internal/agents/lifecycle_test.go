package agentsservice

import (
	"context"
	"errors"
	"sync"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// lifecycleFixture 返回已发布 first 和 second 两个编排的事件队列，Service 可以读写生命周期。
func lifecycleFixture(t *testing.T) *EventQueue {
	t.Helper()
	q := eventQueueFixture(t)
	q.Service.Lifecycle = q.Store
	return q
}

func acceptExternal(t *testing.T, q *EventQueue, id string) {
	t.Helper()
	if _, err := q.Accept(t.Context(), automation.Event{ID: id, WorkspaceID: "w", Source: "external", Type: "request", Data: map[string]any{"value": id}}); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
}

func externalRoutes(t *testing.T, q *EventQueue, id string) []automation.EventRoute {
	t.Helper()
	receipt, err := q.Receipt(t.Context(), "w", "external", id)
	if err != nil {
		t.Fatal(err)
	}
	return receipt.Routes
}

func finishRun(t *testing.T, q *EventQueue, run automation.Run) {
	t.Helper()
	run.Status = "succeeded"
	if err := q.Store.UpdateRun(t.Context(), run, "queued", 1); err != nil {
		t.Fatal(err)
	}
}

func setPaused(t *testing.T, q *EventQueue, paused bool) {
	t.Helper()
	flow, err := q.Service.SetPaused(t.Context(), principal(iam.WorkspaceMember), "w", "first", paused)
	if err != nil || flow.Paused != paused || flow.ID != "first" {
		t.Fatalf("SetPaused(%v) = %#v, %v", paused, flow, err)
	}
}

func TestPostgresPauseStopsTriggersButKeepsManualRuns(t *testing.T) {
	q := lifecycleFixture(t)
	subscribe(t, q, "a", "external", "request", "first")
	acceptExternal(t, q, "queued")
	setPaused(t, q, true)
	if _, err := q.ConsumeOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	if routes := externalRoutes(t, q, "queued"); routes[0].Status != "canceled" || routes[0].Failure != "definition_paused" {
		t.Fatalf("queued route = %#v", routes)
	}
	acceptExternal(t, q, "while-paused")
	if routes := externalRoutes(t, q, "while-paused"); len(routes) != 0 {
		t.Fatalf("paused definition was routed: %#v", routes)
	}
	run, err := q.Invoke(t.Context(), principal(iam.WorkspaceMember), "w", "first", 1, map[string]any{"value": "manual"}, "manual")
	if err != nil || run.ID == "" {
		t.Fatalf("manual run while paused = %#v, %v", run, err)
	}
	finishRun(t, q, run)
	setPaused(t, q, false)
	acceptExternal(t, q, "resumed")
	if _, err = q.ConsumeOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	if routes := externalRoutes(t, q, "resumed"); len(routes) != 1 || routes[0].Status != "admitted" {
		t.Fatalf("resumed route = %#v", routes)
	}
}

func TestPostgresPauseRequiresAPublishedDefinition(t *testing.T) {
	q := lifecycleFixture(t)
	draft := definition()
	draft.ID, draft.Revision = "draft", 1
	if _, err := q.Store.SaveDefinition(t.Context(), draft, 0); err != nil {
		t.Fatal(err)
	}
	member := principal(iam.WorkspaceMember)
	if _, err := q.Service.SetPaused(t.Context(), member, "w", "draft", true); !errors.Is(err, ErrInvalid) {
		t.Fatal("unpublished definition paused", err)
	}
	if _, err := q.Service.SetPaused(t.Context(), member, "w", "missing", true); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing definition paused", err)
	}
	if _, err := q.Service.SetPaused(t.Context(), member, "w", "draft", false); err != nil {
		t.Fatal("resume of a draft refused", err)
	}
}

func TestPostgresConcurrentSaveKeepsPaused(t *testing.T) {
	q := lifecycleFixture(t)
	setPaused(t, q, true)
	current, err := q.Store.GetDefinition(t.Context(), "w", "first")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			def := current
			def.Name = "renamed"
			def.Revision = current.Revision + 1
			_, _ = q.Store.SaveDefinition(context.Background(), def, current.Revision)
		})
	}
	wg.Go(func() { _ = q.Store.SetPaused(context.Background(), "w", "first", true) })
	wg.Wait()
	flow, err := q.Service.GetFlow(t.Context(), principal(iam.WorkspaceMember), "w", "first")
	if err != nil || !flow.Paused || flow.Name != "renamed" {
		t.Fatalf("flow after concurrent save = %#v, %v", flow, err)
	}
}

func TestPostgresDeleteRefusesActiveRunsOnly(t *testing.T) {
	q := lifecycleFixture(t)
	member := principal(iam.WorkspaceMember)
	run, err := q.Invoke(t.Context(), member, "w", "first", 1, map[string]any{"value": "x"}, "active")
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"queued", "waiting"} {
		if _, err = q.Store.Pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET status=$2 WHERE id=$1`, run.ID, status); err != nil {
			t.Fatal(err)
		}
		conflict, ok := errors.AsType[*FlowConflictError](q.Service.DeleteFlow(t.Context(), member, "w", "first"))
		if !ok || conflict.Code != CodeFlowActive || !errors.Is(conflict, ErrConflict) || conflict.Error() == "" {
			t.Fatalf("%s run did not block delete: %#v", status, conflict)
		}
	}
	if _, err = q.Store.Pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET status='succeeded' WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	// 已退役的助手表中的引用不再阻止删除。
	_, err = q.Store.Pool.Exec(t.Context(), `CREATE TABLE bot_identities(id text PRIMARY KEY,workspace_id text NOT NULL,name text NOT NULL,flows jsonb NOT NULL DEFAULT '[]');
 INSERT INTO bot_identities VALUES('acw-1','w','Helper','["first"]')`)
	if err != nil {
		t.Fatal(err)
	}
	if err = q.Service.DeleteFlow(t.Context(), member, "w", "first"); err != nil {
		t.Fatal("a flow without unfinished Runs was not deleted", err)
	}
}

func TestPostgresDeleteLeavesATombstoneAndKeepsHistory(t *testing.T) {
	q := lifecycleFixture(t)
	member := principal(iam.WorkspaceMember)
	sub := subscribe(t, q, "a", "external", "request", "first")
	run, err := q.Invoke(t.Context(), member, "w", "first", 1, map[string]any{"value": "x"}, "history")
	if err != nil {
		t.Fatal(err)
	}
	finishRun(t, q, run)
	acceptExternal(t, q, "pending")
	before, err := q.Store.GetDefinition(t.Context(), "w", "first")
	if err != nil {
		t.Fatal(err)
	}
	if err = q.Service.DeleteFlow(t.Context(), member, "w", "first"); err != nil {
		t.Fatal(err)
	}
	if err = q.Service.DeleteFlow(t.Context(), member, "w", "first"); err != nil {
		t.Fatal("repeated delete was not idempotent", err)
	}
	if routes := externalRoutes(t, q, "pending"); routes[0].Status != "canceled" || routes[0].Failure != "definition_deleted" {
		t.Fatalf("pending route = %#v", routes)
	}
	subs, err := q.Subscriptions(t.Context(), "w")
	if err != nil || len(subs) != 1 || subs[0].Enabled || subs[0].Generation != sub.Generation+1 {
		t.Fatalf("subscription after delete = %#v, %v", subs, err)
	}
	assertDeleted(t, q, before)
	if _, err = q.Store.GetRun(t.Context(), "w", run.ID); err != nil {
		t.Fatal("historic run is not readable", err)
	}
	if _, err = q.Store.GetRevision(t.Context(), "w", "first", 1); err != nil {
		t.Fatal("published revision was removed", err)
	}
	if _, err = q.Invoke(t.Context(), member, "w", "first", 1, map[string]any{"value": "x"}, "after-delete"); !errors.Is(err, ErrInvalid) {
		t.Fatal("manual run of a deleted flow was admitted", err)
	}
}

// assertDeleted 确认已删除的定义不能读取、列出、保存、发布或暂停。
func assertDeleted(t *testing.T, q *EventQueue, before automation.Definition) {
	t.Helper()
	member := principal(iam.WorkspaceMember)
	if _, err := q.Service.GetFlow(t.Context(), member, "w", "first"); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted flow is readable", err)
	}
	flows, err := q.Service.ListFlows(t.Context(), member, "w")
	if err != nil || len(flows) != 1 || flows[0].ID != "second" {
		t.Fatalf("flows after delete = %#v, %v", flows, err)
	}
	next := before
	next.Revision = before.Revision + 1
	if _, err = q.Store.SaveDefinition(t.Context(), next, before.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("deleted id was saved", err)
	}
	next.Revision = 1
	if _, err = q.Store.SaveDefinition(t.Context(), next, 0); !errors.Is(err, ErrConflict) {
		t.Fatal("deleted id was recreated", err)
	}
	if _, err = q.Service.Publish(t.Context(), member, "w", "first", before.Revision); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted flow was published", err)
	}
	if _, err = q.Service.SetPaused(t.Context(), member, "w", "first", true); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted flow was paused", err)
	}
	if err = q.Service.DeleteFlow(t.Context(), member, "w", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing flow was deleted", err)
	}
}

func TestLifecycleRequiresAccessAndAStore(t *testing.T) {
	viewer, member := principal(iam.WorkspaceViewer), principal(iam.WorkspaceMember)
	service := &Service{Agents: fixtureHubAgents{}}
	if _, err := service.ListFlows(t.Context(), member, "w"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("list without a store", err)
	}
	if _, err := service.GetFlow(t.Context(), iam.Principal{}, "w", "first"); !errors.Is(err, ErrForbidden) {
		t.Fatal("anonymous read", err)
	}
	if _, err := service.SetPaused(t.Context(), viewer, "w", "first", true); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer paused a flow", err)
	}
	if err := service.DeleteFlow(t.Context(), viewer, "w", "first"); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer deleted a flow", err)
	}
}
