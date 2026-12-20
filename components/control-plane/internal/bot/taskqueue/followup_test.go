package taskqueue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFollowupQueryValid(t *testing.T) {
	maxID := strings.Repeat("问", 256)
	validItems := slices.Repeat([]FollowupRef{{TaskID: maxID, QuestionID: maxID}}, 50)
	tests := []struct {
		name string
		q    FollowupQuery
		want bool
	}{
		{"duplicates at maximum", FollowupQuery{maxID, validItems}, true},
		{"no question", FollowupQuery{"ws", []FollowupRef{{TaskID: "task"}}}, true},
		{"no workspace", FollowupQuery{"", validItems}, false},
		{"workspace whitespace", FollowupQuery{"ws\u3000", validItems}, false},
		{"overlong workspace", FollowupQuery{maxID + "问", validItems}, false},
		{"no references", FollowupQuery{"ws", nil}, false},
		{"too many references", FollowupQuery{"ws", append(slices.Clone(validItems), validItems[0])}, false},
		{"no task", FollowupQuery{"ws", []FollowupRef{{QuestionID: "question"}}}, false},
		{"invalid text", FollowupQuery{"ws", []FollowupRef{{TaskID: "a\x00b"}}}, false},
		{"task whitespace", FollowupQuery{"ws", []FollowupRef{{TaskID: " task"}}}, false},
		{"overlong task", FollowupQuery{"ws", []FollowupRef{{TaskID: maxID + "问"}}}, false},
		{"question whitespace", FollowupQuery{"ws", []FollowupRef{{TaskID: "task", QuestionID: " "}}}, false},
		{"overlong question", FollowupQuery{"ws", []FollowupRef{{TaskID: "task", QuestionID: maxID + "问"}}}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.q.Valid(); got != test.want {
				t.Fatalf("Valid() = %v, want %v", got, test.want)
			}
			if test.want {
				return
			}
			if _, err := (Store{}).ListFollowups(t.Context(), "owner", test.q); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invalid query error = %v", err)
			}
		})
	}
	if _, err := (Store{}).ListFollowups(t.Context(), " ", FollowupQuery{"ws", validItems}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid owner error = %v", err)
	}
}

func TestPostgresListFollowups(t *testing.T) {
	f := newQueueFixture(t)
	at := time.Now()
	observed := taskSnapshot("ask", "paused", 1)
	observed["questions"] = []map[string]any{
		{"id": "mine", "workspaceId": "ws", "userId": "owner", "state": "answered", "message": "Choose release", "answers": map[string]string{"release": "private answer"}, "answeredByUserId": "answer-author", "taskScope": map[string]any{"taskId": "ask", "executionGeneration": 1}},
		{"id": "legacy", "workspaceId": "ws", "userId": "owner", "state": "timed_out", "message": "Legacy question"},
		{"id": "other-user", "workspaceId": "ws", "userId": "other", "state": "pending", "message": "private user"},
		{"id": "other-workspace", "workspaceId": "outside", "userId": "owner", "state": "pending", "message": "private workspace"},
		{"id": "other-task", "workspaceId": "ws", "userId": "owner", "state": "pending", "message": "private task", "taskScope": map[string]any{"taskId": "outside", "executionGeneration": 1}},
		{"id": "stale-question", "workspaceId": "ws", "userId": "owner", "state": "pending", "taskScope": map[string]any{"taskId": "ask", "executionGeneration": 2}},
		{"id": "unknown-state", "workspaceId": "ws", "userId": "owner", "state": "newer-state"},
	}
	f.task(t, "ask", "private full snapshot", at, map[string]any{"listSnapshot": observed})

	current := taskSnapshot("archived", "completed", 1)
	current["questions"] = []map[string]any{{"id": "done", "workspaceId": "ws", "userId": "owner", "state": "declined", "message": "Archived question"}}
	f.task(t, "archived", "Archived", at, map[string]any{"listSnapshot": taskSnapshot("archived", "paused", 1), "finalSnapshot": current})
	f.exec(t, `UPDATE task_orchestration_records SET status='archived',payload=payload||'{"sandboxDeleted":true}'::jsonb WHERE task_id='archived'`)

	f.task(t, "stale-runtime", "Stale", at, map[string]any{"runtimeGeneration": 2, "listSnapshot": taskSnapshot("stale-runtime", "completed", 1)})
	staleExecution := taskSnapshot("stale-execution", "completed", 1)
	staleExecution["executionGeneration"] = 2
	f.task(t, "stale-execution", "Stale", at, map[string]any{"finalSnapshot": staleExecution})
	f.task(t, "old-snapshot", "Old", at, map[string]any{"finalSnapshot": taskSnapshot("old-snapshot", "completed", 0)})
	f.task(t, "wrong-task", "Wrong task", at, map[string]any{"listSnapshot": taskSnapshot("other-task", "completed", 1)})
	wrongWorkspace := taskSnapshot("wrong-workspace", "completed", 1)
	wrongWorkspace["workspaceId"] = "outside"
	f.task(t, "wrong-workspace", "Wrong workspace", at, map[string]any{"listSnapshot": wrongWorkspace})
	f.task(t, "unobserved", "Unobserved", at, nil)
	f.task(t, "creating", "Creating", at, map[string]any{"creation": map[string]string{"status": "retrying"}})
	f.task(t, "restore", "Restore", at, map[string]any{"finalSnapshot": taskSnapshot("restore", "completed", 1), "restore": map[string]string{"state": "preparing"}})
	f.task(t, "lost", "Lost", at, map[string]any{"lost": true, "listSnapshot": taskSnapshot("lost", "paused", 1)})
	f.task(t, "retired", "Retired", at, map[string]any{"localFrozen": true, "finalSnapshot": taskSnapshot("retired", "completed", 1)})
	f.task(t, "deleting", "Deleting", at, map[string]any{"finalSnapshot": taskSnapshot("deleting", "completed", 1)})
	f.exec(t, `UPDATE task_orchestration_records SET status='deleting',payload=payload||'{"deletionPending":true}'::jsonb WHERE task_id='deleting'`)

	personal := map[string]string{"createdByUserId": "owner", "modelSource": "subscription"}
	f.task(t, "personal-active", "Personal active", at, map[string]any{"request": personal, "personalDeadline": at.Add(time.Hour), "listSnapshot": taskSnapshot("personal-active", "running", 1)})
	f.task(t, "personal-expired", "Personal expired", at, map[string]any{"request": personal, "personalDeadline": at.Add(-time.Hour), "listSnapshot": taskSnapshot("personal-expired", "running", 1)})
	f.task(t, "personal-finished", "Personal finished", at, map[string]any{"request": personal, "personalDeadline": at.Add(-time.Hour), "finalSnapshot": taskSnapshot("personal-finished", "completed", 1)})
	f.task(t, "personal-other", "Private", at, map[string]any{"request": map[string]string{"createdByUserId": "someone-else", "modelSource": "subscription"}, "finalSnapshot": taskSnapshot("personal-other", "completed", 1)})
	f.exec(t, `INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES('outside','outside',false,now(),now(),'00000000-0000-4000-8000-000000000001')`)
	f.task(t, "outside", "Outside", at, nil)
	f.exec(t, `UPDATE task_orchestration_records SET workspace_id='outside',payload=payload||'{"workspaceId":"outside"}'::jsonb WHERE task_id='outside'`)

	known := FollowupStatus{TaskID: "ask", QuestionID: "mine", State: "known", Status: "paused", QuestionState: "answered", QuestionSummary: "Choose release"}
	want := []FollowupStatus{
		known,
		{TaskID: "missing", State: "missing"},
		{TaskID: "ask", State: "known", Status: "paused"},
		{TaskID: "ask", QuestionID: "legacy", State: "known", Status: "paused", QuestionState: "timed_out", QuestionSummary: "Legacy question"},
		{TaskID: "ask", QuestionID: "other-user", State: "unavailable"},
		{TaskID: "ask", QuestionID: "other-workspace", State: "unavailable"},
		{TaskID: "ask", QuestionID: "other-task", State: "unavailable"},
		{TaskID: "ask", QuestionID: "stale-question", State: "unavailable"},
		{TaskID: "ask", QuestionID: "uncovered", State: "unavailable"},
		{TaskID: "ask", QuestionID: "unknown-state", State: "unavailable"},
		{TaskID: "archived", QuestionID: "done", State: "known", Status: "completed", QuestionState: "declined", QuestionSummary: "Archived question"},
		{TaskID: "stale-runtime", State: "unavailable"},
		{TaskID: "stale-execution", State: "unavailable"},
		{TaskID: "old-snapshot", State: "unavailable"},
		{TaskID: "wrong-task", State: "unavailable"},
		{TaskID: "wrong-workspace", State: "unavailable"},
		{TaskID: "unobserved", State: "unavailable"},
		{TaskID: "creating", State: "known", Status: "creating"},
		{TaskID: "restore", State: "unavailable"},
		{TaskID: "lost", State: "unavailable"},
		{TaskID: "retired", State: "unavailable"},
		{TaskID: "deleting", State: "unavailable"},
		{TaskID: "personal-active", State: "known", Status: "running"},
		{TaskID: "personal-expired", State: "known", Status: "failed"},
		{TaskID: "personal-expired", QuestionID: "uncovered", State: "unavailable"},
		{TaskID: "personal-finished", State: "known", Status: "completed"},
		{TaskID: "personal-other", State: "missing"},
		{TaskID: "outside", State: "missing"},
		known,
	}
	q := FollowupQuery{WorkspaceID: "ws"}
	for _, status := range want {
		q.Items = append(q.Items, FollowupRef{TaskID: status.TaskID, QuestionID: status.QuestionID})
	}
	got, _ := readFollowupsWithOneQuery(t, f.store, q)
	if !slices.Equal(got, want) {
		t.Fatalf("followups = %+v\nwant %+v", got, want)
	}
	wire, err := json.Marshal(got[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(wire) != `{"taskId":"ask","questionId":"mine","state":"known","status":"paused","questionState":"answered","questionSummary":"Choose release"}` {
		t.Fatalf("question projection = %s", wire)
	}
	wire, err = json.Marshal(got[1])
	if err != nil {
		t.Fatal(err)
	}
	if string(wire) != `{"taskId":"missing","state":"missing"}` {
		t.Fatalf("missing projection = %s", wire)
	}
}

func TestPostgresListFollowupsFiftyTasksWithQuestions(t *testing.T) {
	f := newQueueFixture(t)
	at := time.Now()
	q := FollowupQuery{WorkspaceID: "ws"}
	want := make([]FollowupStatus, 0, 50)
	for i := 50; i > 0; i-- {
		taskID, questionID := fmt.Sprintf("task-%02d", i), fmt.Sprintf("question-%02d", i)
		snapshot := taskSnapshot(taskID, "paused", 1)
		snapshot["questions"] = []map[string]any{{
			"id": questionID, "workspaceId": "ws", "userId": "owner", "state": "pending", "message": questionID,
			"taskScope": map[string]any{"taskId": taskID, "executionGeneration": 1},
		}}
		f.task(t, taskID, taskID, at, map[string]any{"listSnapshot": snapshot})
		q.Items = append(q.Items, FollowupRef{TaskID: taskID, QuestionID: questionID})
		want = append(want, FollowupStatus{TaskID: taskID, QuestionID: questionID, State: "known", Status: "paused", QuestionState: "pending", QuestionSummary: questionID})
	}
	if got, _ := readFollowupsWithOneQuery(t, f.store, q); !slices.Equal(got, want) {
		t.Fatalf("followups = %+v\nwant %+v", got, want)
	}
}

func TestPostgresListFollowupsPreservesRetirementEvidence(t *testing.T) {
	f := newQueueFixture(t)
	tests := []struct {
		id    string
		extra map[string]any
		state string
	}{
		{"historical-cloud", map[string]any{"nativeToolchain": nil, "model": map[string]any{"localCli": nil}}, "known"},
		{"native-toolchain", map[string]any{"nativeToolchain": map[string]any{"secret": "internal"}}, "unavailable"},
		{"local-model", map[string]any{"model": map[string]any{"source": "local_cli"}}, "unavailable"},
		{"local-model-selection", map[string]any{"model": map[string]any{"localCli": map[string]any{}}}, "unavailable"},
		{"local-request-model", map[string]any{"request": map[string]any{"modelSource": "local_cli"}}, "unavailable"},
		{"local-request-selection", map[string]any{"request": map[string]any{"localCli": map[string]any{}}}, "unavailable"},
		{"machine-kind", map[string]any{"request": map[string]any{"executionTarget": map[string]any{"kind": "local_machine"}}}, "unavailable"},
		{"machine-id", map[string]any{"request": map[string]any{"executionTarget": map[string]any{"machineId": "private-id"}}}, "unavailable"},
		{"execution-target-kind", map[string]any{"request": map[string]any{"executionCapabilities": map[string]any{"targetKind": "machine"}}}, "unavailable"},
		{"frozen-profile", map[string]any{"request": map[string]any{"frozenFlow": map[string]any{"executionCapabilities": map[string]any{"profile": map[string]any{"modelSource": "local_cli"}}}}}, "unavailable"},
	}
	at := time.Now()
	q := FollowupQuery{WorkspaceID: "ws"}
	want := make([]FollowupStatus, 0, len(tests))
	for _, test := range tests {
		test.extra["listSnapshot"] = taskSnapshot(test.id, "running", 1)
		f.task(t, test.id, test.id, at, test.extra)
		q.Items = append(q.Items, FollowupRef{TaskID: test.id})
		status := FollowupStatus{TaskID: test.id, State: test.state}
		if status.State == "known" {
			status.Status = "running"
		}
		want = append(want, status)
	}
	if got, _ := readFollowupsWithOneQuery(t, f.store, q); !slices.Equal(got, want) {
		t.Fatalf("followups = %+v\nwant %+v", got, want)
	}
}

func TestPostgresListFollowupsSelectsOnlyScopedSummary(t *testing.T) {
	f := newQueueFixture(t)
	f.exec(t, `ALTER TABLE task_orchestration_records ALTER COLUMN payload SET STORAGE EXTERNAL`)
	const taskID = "scoped"
	snapshot := taskSnapshot(taskID, "paused", 1)
	markers := []string{"request-body-", "work-node-result-", "question-answer-", "other-user-message-", "unrequested-message-"}
	snapshot["worknodes"] = []map[string]any{{"id": "node", "result": strings.Repeat(markers[1], 4096)}}
	snapshot["questions"] = []map[string]any{
		{"id": "requested", "workspaceId": "ws", "userId": "owner", "state": "answered", "message": "Small safe summary", "answers": map[string]string{"answer": strings.Repeat(markers[2], 4096)}},
		{"id": "foreign", "workspaceId": "ws", "userId": "other", "state": "answered", "message": strings.Repeat(markers[3], 4096)},
		{"id": "unrequested", "workspaceId": "ws", "userId": "owner", "state": "pending", "message": strings.Repeat(markers[4], 4096)},
	}
	f.task(t, taskID, "Scoped", time.Now(), map[string]any{
		"request": map[string]any{"requirementText": strings.Repeat(markers[0], 4096)}, "listSnapshot": snapshot,
	})
	q := FollowupQuery{WorkspaceID: "ws", Items: []FollowupRef{{TaskID: taskID, QuestionID: "requested"}, {TaskID: taskID, QuestionID: "foreign"}}}
	got, traced := readFollowupsWithOneQuery(t, f.store, q)
	want := []FollowupStatus{
		{TaskID: taskID, QuestionID: "requested", State: "known", Status: "paused", QuestionState: "answered", QuestionSummary: "Small safe summary"},
		{TaskID: taskID, QuestionID: "foreign", State: "unavailable"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("followups = %+v\nwant %+v", got, want)
	}
	assertOneProjectionRow(t, f.store.Pool, traced, markers)
	taskOnly := FollowupQuery{WorkspaceID: "ws", Items: []FollowupRef{{TaskID: taskID}}}
	withoutQuestion, traced := readFollowupsWithOneQuery(t, f.store, taskOnly)
	if !slices.Equal(withoutQuestion, []FollowupStatus{{TaskID: taskID, State: "known", Status: "paused"}}) {
		t.Fatalf("task-only followup = %+v", withoutQuestion)
	}
	assertOneProjectionRow(t, f.store.Pool, traced, append(markers, "Small safe summary"))

	f.exec(t, `UPDATE task_orchestration_records SET payload=payload||'{"workspaceId":"mismatched"}'::jsonb WHERE task_id=$1`, taskID)
	if results, err := f.store.ListFollowups(t.Context(), "owner", q); err == nil || results != nil {
		t.Fatalf("task column/payload mismatch returned %+v, %v", results, err)
	}
}

func assertOneProjectionRow(t *testing.T, pool *pgxpool.Pool, traced pgx.TraceQueryStartData, markers []string) {
	t.Helper()
	rows, err := pool.Query(t.Context(), traced.SQL, traced.Args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatalf("missing SQL row: %v", rows.Err())
	}
	assertFollowupSQLValues(t, rows.RawValues(), markers)
	if rows.Next() || rows.Err() != nil {
		t.Fatalf("expected one SQL row: %v", rows.Err())
	}
}

func assertFollowupSQLValues(t *testing.T, values [][]byte, markers []string) {
	t.Helper()
	var bytesRead int
	for _, value := range values {
		bytesRead += len(value)
		for _, marker := range markers {
			if bytes.Contains(value, []byte(marker)) {
				t.Errorf("private marker %q crossed the SQL result boundary", marker)
			}
		}
	}
	if bytesRead > 4096 {
		t.Errorf("SQL returned %d bytes for one task summary", bytesRead)
	}
}

func readFollowupsWithOneQuery(t *testing.T, store Store, q FollowupQuery) ([]FollowupStatus, pgx.TraceQueryStartData) {
	t.Helper()
	config := store.Pool.Config()
	config.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	tracer := &followupQueryTracer{}
	config.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	got, err := (Store{Pool: pool}).ListFollowups(t.Context(), "owner", q)
	if err != nil {
		t.Fatal(err)
	}
	if len(tracer.queries) != 1 {
		t.Fatalf("PG query count = %d, want 1", len(tracer.queries))
	}
	return got, tracer.queries[0]
}

type followupQueryTracer struct{ queries []pgx.TraceQueryStartData }

func (t *followupQueryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	t.queries = append(t.queries, data)
	return ctx
}

func (*followupQueryTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}
