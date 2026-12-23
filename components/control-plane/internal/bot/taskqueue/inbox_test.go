package taskqueue

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notification"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestInboxRevisionIsScopedAndTransactional(t *testing.T) {
	f := newQueueFixture(t)
	ctx := t.Context()
	q := Query{WorkspaceID: "ws", Page: 1, Size: 1, Status: "paused", Summary: true}
	old := taskSnapshot("deep", "paused", 1)
	old["questions"] = []map[string]any{
		{"id": "mine", "userId": "owner", "workspaceId": "ws", "state": "pending"},
		{"id": "other", "userId": "other", "workspaceId": "ws", "state": "pending"},
		{"id": "misfiled", "userId": "owner", "workspaceId": "ws", "state": "pending", "taskScope": map[string]string{"taskId": "another"}},
	}
	at := time.Now()
	f.task(t, "deep", "old", at, map[string]any{"listSnapshot": old})
	f.task(t, "private", "private", at.Add(time.Second), map[string]any{"request": map[string]any{"createdByUserId": "other", "modelSource": "subscription"}, "listSnapshot": taskSnapshot("private", "paused", 1)})
	legacy := f.list(t, q)
	assertIDs(t, legacy, 1, "deep")
	if legacy.SnapshotVersion != "" || len(legacy.Items[0].Task.Questions) != 1 || legacy.Items[0].Task.Questions[0].ID != "mine" {
		t.Fatalf("summary: %+v", legacy)
	}
	if err := notification.Migrate(ctx, f.store.Pool); err != nil {
		t.Fatal(err)
	}
	f.task(t, "head", "new", at.Add(2*time.Second), map[string]any{"listSnapshot": taskSnapshot("head", "paused", 1)})
	oldRevision, err := notification.TaskViewRevision(ctx, f.store.Pool, "owner", "ws")
	if err != nil || oldRevision == "" {
		t.Fatalf("old revision unavailable: %s %v", oldRevision, err)
	}
	q.KnownRevision = oldRevision
	first := f.list(t, q)
	assertIDs(t, first, 2, "head")
	if first.NotModified || first.SnapshotVersion == oldRevision {
		t.Fatal("old projection revision reused")
	}
	q.KnownRevision = first.SnapshotVersion
	if q.KnownRevision == "" || !f.list(t, q).NotModified {
		t.Fatal("no proof for stable view")
	}
	other, err := f.store.List(ctx, "other", q)
	if err != nil || other.NotModified || other.Total != 3 || other.SnapshotVersion == q.KnownRevision {
		t.Fatalf("owner: %+v %v", other, err)
	}
	q.Page = 2
	second := f.list(t, q)
	assertIDs(t, second, 2, "deep")
	if second.SnapshotVersion != first.SnapshotVersion || second.NotModified {
		t.Fatal("page two did not return the shared source revision and its items")
	}
	q.Page = 1
	tx, err := f.store.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM task_orchestration_records WHERE task_id='deep'`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if !f.list(t, q).NotModified {
		t.Fatal("rollback invalidated view")
	}
	f.exec(t, `DELETE FROM task_orchestration_records WHERE task_id='deep'`)
	changed := f.list(t, q)
	assertIDs(t, changed, 1, "head")
	if changed.SnapshotVersion == q.KnownRevision || changed.NotModified {
		t.Fatal("hidden deletion missed")
	}
	q.KnownRevision = changed.SnapshotVersion
	f.exec(t, `ALTER TABLE task_orchestration_records DISABLE TRIGGER console_state_changed`)
	if p := f.list(t, q); p.NotModified || p.SnapshotVersion != "" {
		t.Fatal("disabled trigger reused")
	}
	f.exec(t, `ALTER TABLE task_orchestration_records ENABLE TRIGGER console_state_changed`)
	if f.list(t, q).NotModified {
		t.Fatal("trigger reset reused")
	}
	f.exec(t, `UPDATE console_state_topics SET mode='legacy' WHERE topic='tasks.summary'`)
	if p := f.list(t, q); p.NotModified || p.SnapshotVersion != "" {
		t.Fatal("legacy mode reused")
	}
}

func TestPostgresInboxOnlyProjectsCurrentPausedQuestions(t *testing.T) {
	f := newQueueFixture(t)
	at := time.Now().UTC()
	pending := map[string]any{"id": "pending", "workspaceId": "ws", "userId": "owner", "message": "Choose release", "state": uq.StatePending}
	cases := []struct {
		id    string
		extra map[string]any
		edit  func(map[string]any)
	}{
		{id: "restoring", extra: map[string]any{"restore": map[string]string{"state": "preparing"}}},
		{id: "retired", extra: map[string]any{"request": map[string]string{"modelSource": "local_cli"}}},
		{id: "deleting"},
		{id: "sandbox-deleted"},
		{id: "terminated", extra: map[string]any{"terminalAt": at}},
		{id: "old-observation", edit: func(snapshot map[string]any) { delete(snapshot, "runtimeGeneration") }},
		{id: "wrong-observation", edit: func(snapshot map[string]any) { snapshot["taskId"] = "different-task" }},
	}
	for _, test := range cases {
		extra := map[string]any{}
		maps.Copy(extra, test.extra)
		snapshot := taskSnapshot(test.id, "paused", 1)
		snapshot["questions"] = []map[string]any{pending}
		if test.edit != nil {
			test.edit(snapshot)
		}
		extra["listSnapshot"] = snapshot
		f.task(t, test.id, test.id, at, extra)
	}
	f.exec(t, `UPDATE task_orchestration_records SET status='deleting', payload=payload||'{"deletionPending":true}'::jsonb WHERE task_id='deleting'`)
	f.exec(t, `UPDATE task_orchestration_records SET status='archived', payload=payload||'{"sandboxDeleted":true}'::jsonb WHERE task_id='sandbox-deleted'`)
	private := taskSnapshot("private", "paused", 1)
	private["questions"] = []map[string]any{pending}
	f.task(t, "private", "Private", at, map[string]any{"request": map[string]string{"modelSource": "subscription", "createdByUserId": "other"}, "personalDeadline": at.Add(time.Hour), "listSnapshot": private})
	personal := map[string]string{"modelSource": "subscription", "createdByUserId": "owner"}
	for _, id := range []string{"personal-future", "personal-expired"} {
		deadline := at.Add(time.Hour)
		if id == "personal-expired" {
			deadline = at.Add(-time.Hour)
		}
		snapshot := taskSnapshot(id, "paused", 1)
		snapshot["questions"] = []map[string]any{pending}
		f.task(t, id, id, at.Add(time.Second), map[string]any{"request": personal, "personalDeadline": deadline, "listSnapshot": snapshot})
	}
	f.task(t, "personal-running", "Personal running", at, map[string]any{
		"request": personal, "personalDeadline": at.Add(time.Hour), "listSnapshot": taskSnapshot("personal-running", "running", 1),
	})
	outdated := taskSnapshot("old-execution", "paused", 1)
	outdated["questions"] = []map[string]any{pending}
	f.task(t, "old-execution", "Old execution", at, map[string]any{"listSnapshot": outdated})
	f.exec(t, `UPDATE task_orchestration_records SET active_execution_generation=2, payload=payload||'{"activeExecutionGeneration":2}'::jsonb WHERE task_id='old-execution'`)

	page := f.list(t, Query{WorkspaceID: "ws", Page: 1, Size: 100, Status: "paused", Summary: true})
	if page.Total != len(cases)+2 || len(page.Items) != len(cases)+2 || page.Items[0].ID != "personal-future" || page.Items[1].ID != "personal-expired" {
		t.Fatalf("unexpected paused page: %+v", page)
	}
	for _, item := range page.Items {
		if item.Task.Status != "paused" || len(item.Task.Questions) != 0 {
			t.Fatalf("task %q exposed stale or unavailable questions: %+v", item.ID, item.Task.Questions)
		}
	}
}

func TestPostgresInboxReadsOneNarrowQuestionProjectionForPage(t *testing.T) {
	f := newQueueFixture(t)
	f.exec(t, `ALTER TABLE task_orchestration_records ALTER COLUMN payload SET STORAGE EXTERNAL`)
	at := time.Now().UTC().Truncate(time.Microsecond)
	const taskID = "scoped"
	snapshot := taskSnapshot(taskID, "paused", 1)
	snapshot["executionGeneration"] = 2
	markers := []string{"request-body-", "work-node-result-", "question-answer-", "other-user-message-", "old-generation-message-", "answered-message-", "conversation-metadata-", "other-workspace-message-", "other-task-message-"}
	snapshot["worknodes"] = []map[string]any{{"id": "node", "result": strings.Repeat(markers[1], 4096)}}
	current := map[string]any{
		"id": "current", "workspaceId": "ws", "userId": "owner", "state": uq.StatePending, "message": "Choose release",
		"createdAt": at, "schema": json.RawMessage(`{"type":"object","title":null,"properties":{"release":{"type":"string"}}}`),
		"revision": 2, "waitState": uq.WaitWaiting, "deliveryState": uq.DeliveryPending,
		"taskScope": map[string]any{"taskId": taskID, "executionGeneration": 2, "workNodeId": "node", "attempt": 3},
		"answers":   map[string]string{"answer": strings.Repeat(markers[2], 4096)}, "conversationId": strings.Repeat(markers[6], 4096),
	}
	snapshot["questions"] = []map[string]any{
		current,
		{"id": "legacy", "workspaceId": "ws", "userId": "owner", "state": uq.StatePending, "message": "Legacy question"},
		{"id": "other-user", "workspaceId": "ws", "userId": "other", "state": uq.StatePending, "message": strings.Repeat(markers[3], 4096)},
		{"id": "old-generation", "workspaceId": "ws", "userId": "owner", "state": uq.StatePending, "message": strings.Repeat(markers[4], 4096), "taskScope": map[string]any{"taskId": taskID, "executionGeneration": 1}},
		{"id": "answered", "workspaceId": "ws", "userId": "owner", "state": uq.StateAnswered, "message": strings.Repeat(markers[5], 4096)},
		{"id": "other-workspace", "workspaceId": "outside", "userId": "owner", "state": uq.StatePending, "message": strings.Repeat(markers[7], 4096)},
		{"id": "other-task", "workspaceId": "ws", "userId": "owner", "state": uq.StatePending, "message": strings.Repeat(markers[8], 4096), "taskScope": map[string]any{"taskId": "outside", "executionGeneration": 2}},
	}
	f.task(t, taskID, "Scoped", at, map[string]any{
		"request": map[string]any{"title": "Scoped", "requirementText": strings.Repeat(markers[0], 4096)}, "listSnapshot": snapshot,
	})
	f.exec(t, `UPDATE task_orchestration_records SET active_execution_generation=2, payload=payload||'{"activeExecutionGeneration":2}'::jsonb WHERE task_id=$1`, taskID)
	f.task(t, "newer", "Newer", at.Add(time.Second), map[string]any{"listSnapshot": taskSnapshot("newer", "paused", 1)})
	f.task(t, "older", "Older", at.Add(-time.Second), map[string]any{"listSnapshot": taskSnapshot("older", "paused", 1)})

	config := f.store.Pool.Config()
	tracer := &followupQueryTracer{}
	config.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	q := Query{WorkspaceID: "ws", Page: 2, Size: 1, Status: "paused", Summary: true}
	page, err := (Store{Pool: pool}).List(t.Context(), "owner", q)
	if err != nil {
		t.Fatal(err)
	}
	assertIDs(t, page, 3, taskID)
	assertInboxQuestionFields(t, page.Items[0].Task.Questions, at)
	assertInboxPageSQL(t, f, tracer.queries, taskID, markers)

	q.Summary = false
	plain := f.list(t, q)
	assertIDs(t, plain, 3, taskID)
	if questions := plain.Items[0].Task.Questions; len(questions) != 7 || !strings.Contains(string(questions[0].Answers), markers[2]) {
		t.Fatalf("ordinary task snapshot changed with summary projection: %d questions", len(questions))
	}
}

func assertInboxQuestionFields(t *testing.T, questions []uq.Question, at time.Time) {
	t.Helper()
	if len(questions) != 2 || questions[1].ID != "legacy" || questions[1].TaskScope != nil {
		t.Fatalf("unexpected questions: %+v", questions)
	}
	first := questions[0]
	wantScope := uq.TaskScope{TaskID: "scoped", WorkNodeID: "node", Attempt: 3, ExecutionGeneration: 2}
	if first.ID != "current" || first.UserID != "owner" || first.WorkspaceID != "ws" || first.Message != "Choose release" ||
		first.TaskScope == nil || *first.TaskScope != wantScope || first.State != uq.StatePending || !first.CreatedAt.Equal(at) ||
		first.WaitState != uq.WaitWaiting || first.DeliveryState != uq.DeliveryPending || first.Revision != 2 {
		t.Fatalf("incomplete summary question: %+v", first)
	}
	if err := uq.ValidateSchema(first.Schema); err != nil || !strings.Contains(string(first.Schema), `"title": null`) {
		t.Fatalf("summary changed the question schema: %s", first.Schema)
	}
	raw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "question-answer-") || strings.Contains(string(raw), "conversation-metadata-") || len(first.Answers) != 0 {
		t.Fatalf("summary contains unrelated question data: %s", raw)
	}
}

func assertInboxPageSQL(t *testing.T, f queueFixture, traced []pgx.TraceQueryStartData, id string, markers []string) {
	t.Helper()
	var projections []pgx.TraceQueryStartData
	for _, query := range traced {
		if strings.Contains(query.SQL, "AS followup_payload") {
			projections = append(projections, query)
		}
		if strings.Contains(query.SQL, "active_execution_generation,payload FROM task_orchestration_records") {
			t.Fatal("summary read full task records")
		}
	}
	if len(projections) != 1 {
		t.Fatalf("PG projection query count = %d, want 1", len(projections))
	}
	projection := projections[0]
	ids, ok := projection.Args[1].([]string)
	if !ok || !slices.Equal(ids, []string{id}) {
		t.Fatalf("projection fetched ids %v, want only %q", projection.Args[1], id)
	}
	assertOneProjectionRow(t, f.store.Pool, projection, markers)
}
