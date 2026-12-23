package agentconversation

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

func sourceEventProject(t *testing.T, store *Store) api.Request {
	t.Helper()
	now := time.Now().UTC()
	project := api.Project{ID: "project", UserID: "owner", WorkspaceID: "workspace", MainConversationID: "parent", Revision: 1, CreatedAt: now, UpdatedAt: now}
	parent := api.Conversation{ID: "parent", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", CreatedAt: now, UpdatedAt: now}
	threadConversation := api.Conversation{ID: "thread", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", ProjectID: project.ID, ThreadID: "thread", ParentConversationID: parent.ID, CreatedAt: now, UpdatedAt: now}
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO projects(id,workspace,document) VALUES(?,?,?)`, []any{project.ID, project.WorkspaceID, encode(project)}},
		{`INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, []any{parent.ID, parent.WorkspaceID, encode(parent)}},
		{`INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, []any{threadConversation.ID, threadConversation.WorkspaceID, encode(threadConversation)}},
	} {
		if _, err := store.db.ExecContext(t.Context(), statement.query, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	return api.Request{WorkspaceID: "workspace", ProjectID: "project", ConversationID: "parent"}
}

func TestEmptyProjectSourceResponsesEncodeRequiredArrays(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	request := sourceEventProject(t, store)
	snapshot, _, err := store.projectThreadSnapshotWithQueued(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	events, err := store.projectSourceEvents(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	for name, check := range map[string]struct {
		value  any
		arrays []string
	}{
		"snapshot":  {snapshot, []string{`"threads":[]`, `"openSince":[]`}},
		"analytics": {snapshot.Analytics, []string{`"threads":[]`, `"openSince":[]`}},
		"events":    {events, []string{`"events":[]`}},
	} {
		raw, err := json.Marshal(check.value)
		if err != nil {
			t.Fatal(err)
		}
		for _, required := range check.arrays {
			if !bytes.Contains(raw, []byte(required)) {
				t.Fatalf("%s missing %s in %s", name, required, raw)
			}
		}
		if name != "events" && bytes.Count(raw, []byte(`"openSince":[]`)) != 4 {
			t.Fatalf("%s must encode all four cycle arrays: %s", name, raw)
		}
	}
}

func TestProjectSourceRPCScopesSnapshotEventsAndAnalytics(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	request := sourceEventProject(t, store)
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = insertSourceThread(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(t.Context(), store, 7, &memberContextExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	for _, operation := range []string{"project.thread.snapshot", "project.thread.events", "project.thread.analytics"} {
		request.Operation = operation
		response, err := server.Call(ctx, &request)
		if err != nil || response == nil || response.Error != "" {
			t.Fatalf("%s response=%+v err=%v", operation, response, err)
		}
	}
	request.ConversationID = "thread"
	request.Operation = "project.thread.snapshot"
	response, err := server.Call(ctx, &request)
	if err == nil && response != nil && response.Error == "" {
		t.Fatalf("stale parent accepted: %+v", response)
	}
	if _, _, err := store.projectThreadSnapshotWithQueued(t.Context(), request); !errors.Is(err, ErrNotFound) {
		t.Fatalf("snapshot wrong parent=%v", err)
	}
	if _, err := store.projectThreadAnalytics(t.Context(), request); !errors.Is(err, ErrNotFound) {
		t.Fatalf("analytics wrong parent=%v", err)
	}
	request.ConversationID = "parent"
	request.Value = []byte(`{"from":"invalid"}`)
	if _, _, err := store.projectThreadSnapshotWithQueued(t.Context(), request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("snapshot invalid period=%v", err)
	}
}

type queuedCapacityExecutor struct {
	memberContextExecutor
	queuedTurnIDs []string
}

func (e *queuedCapacityExecutor) ProjectCapacity(_ context.Context, _ string, _ []string, queuedTurnIDs []string) api.ProjectCapacity {
	e.queuedTurnIDs = append([]string(nil), queuedTurnIDs...)
	return api.ProjectCapacity{Known: true, ProjectQueued: len(queuedTurnIDs)}
}

func TestProjectSnapshotCapacityPassesQueuedTurnIdentitiesToPool(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	request := sourceEventProject(t, store)
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := insertSourceThread(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	executor := &queuedCapacityExecutor{}
	server, err := NewServer(t.Context(), store, 7, executor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	turn := api.Turn{ID: "waiting-turn", ConversationID: "thread", WorkspaceID: "workspace", UserID: "owner", Status: "queued", CreatedAt: time.Now().UTC()}
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO turns(id,conversation,document,status,ordinal) VALUES(?,?,?,?,?)`, turn.ID, turn.ConversationID, encode(turn), turn.Status, 1); err != nil {
		t.Fatal(err)
	}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	request.Operation = "project.thread.snapshot"
	response, err := server.Call(ctx, &request)
	var snapshot api.ProjectThreadSnapshot
	if err != nil || response == nil || response.Error != "" || json.Unmarshal(response.Data, &snapshot) != nil {
		t.Fatalf("snapshot response=%+v err=%v", response, err)
	}
	if len(executor.queuedTurnIDs) != 1 || executor.queuedTurnIDs[0] != turn.ID || snapshot.Capacity.ProjectQueued != 1 {
		t.Fatalf("queued=%v capacity=%+v", executor.queuedTurnIDs, snapshot.Capacity)
	}
}

func insertSourceThread(ctx context.Context, tx *sql.Tx) error {
	now := time.Now().UTC()
	thread := api.Thread{ID: "thread", WorkspaceID: "workspace", ProjectID: "project", ParentConversationID: "parent", State: api.ThreadActive, Revision: 1, CreatedAt: now, UpdatedAt: now,
		Context: api.ProjectContext{Project: api.Project{ID: "project", UserID: "owner", WorkspaceID: "workspace"}}}
	_, err := tx.ExecContext(ctx, `INSERT INTO project_threads(id,workspace,project,parent,state,revision,document) VALUES(?,?,?,?,?,?,?)`, thread.ID, thread.WorkspaceID, thread.ProjectID, thread.ParentConversationID, thread.State, thread.Revision, encode(thread))
	return err
}

func TestProjectSourceEventTransactionScopeAndRetention(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	request := sourceEventProject(t, store)
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = insertSourceThread(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if watermark, err := sourceWatermark(t.Context(), store.db, request.ProjectID); err != nil || watermark != 0 {
		t.Fatalf("rolled back source watermark=%d err=%v", watermark, err)
	}
	tx, err = store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = insertSourceThread(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	snapshot, _, err := store.projectThreadSnapshotWithQueued(t.Context(), request)
	if err != nil || snapshot.Watermark != 1 || len(snapshot.Threads) != 1 || snapshot.Threads[0].ID != "thread" {
		t.Fatalf("snapshot=%+v err=%v", snapshot, err)
	}
	if raw := encode(snapshot.Threads[0]); !bytes.Contains(raw, []byte(`"repositories":[]`)) || !bytes.Contains(raw, []byte(`"memories":[]`)) {
		t.Fatalf("thread required arrays: %s", raw)
	}
	list, err := store.projectSourceEvents(t.Context(), request)
	if err != nil || len(list.Events) != 1 || list.Events[0].Type != "thread.created" || list.NextCursor != 1 {
		t.Fatalf("source events=%+v err=%v", list, err)
	}
	if list.Events[0].WorkspaceID != "workspace" || list.Events[0].ProjectID != "project" || list.Events[0].ParentConversationID != "parent" {
		t.Fatalf("source scope=%+v", list.Events[0])
	}
	otherParent := request
	otherParent.ConversationID = "thread"
	if _, err = store.projectSourceEvents(t.Context(), otherParent); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong parent err=%v", err)
	}
	turn := api.Turn{ID: "turn", ConversationID: "thread", WorkspaceID: "workspace", UserID: "owner", Status: "running", CreatedAt: time.Now().UTC()}
	if _, err = store.db.ExecContext(t.Context(), `INSERT INTO turns(id,conversation,document,status,ordinal) VALUES(?,?,?,?,?)`, turn.ID, turn.ConversationID, encode(turn), turn.Status, 1); err != nil {
		t.Fatal(err)
	}
	tx, err = store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	secret := "private-answer-should-not-leak"
	event := api.Event{TurnID: turn.ID, Sequence: 1, Type: "question.updated", Data: encode(map[string]any{"id": "question", "state": "pending", "answers": secret}), OccurredAt: time.Now().UTC()}
	if _, err = appendEvent(t.Context(), tx, turn.ConversationID, event); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	list, err = store.projectSourceEvents(t.Context(), request)
	if err != nil || list.Watermark != 2 || strings.Contains(string(encode(list)), secret) {
		t.Fatalf("redacted events=%+v err=%v", list, err)
	}
	if _, err = store.db.ExecContext(t.Context(), `UPDATE project_source_events SET document=json_set(document,'$.schemaVersion',2) WHERE project='project' AND sequence=2`); err != nil {
		t.Fatal(err)
	}
	request.AfterCursor = 1
	if unknown, err := store.projectSourceEvents(t.Context(), request); err != nil || !unknown.ResetRequired || len(unknown.Events) != 0 {
		t.Fatalf("unknown event schema=%+v err=%v", unknown, err)
	}
	if _, err = store.db.ExecContext(t.Context(), `UPDATE project_source_events SET document=json_set(document,'$.schemaVersion',1) WHERE project='project' AND sequence=2`); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(t.Context(), `DELETE FROM project_source_events WHERE project='project' AND sequence=2`); err != nil {
		t.Fatal(err)
	}
	request.AfterCursor = 1
	if gap, err := store.projectSourceEvents(t.Context(), request); err != nil || !gap.ResetRequired {
		t.Fatalf("missing event gap=%+v err=%v", gap, err)
	}
	request.AfterCursor = 0
	// 只在业务事件写入时推进游标。原生 token 与问题租约不产生项目变化。
	tx, err = store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for index, scope := range []string{"session", "model_call", "turn"} {
		if _, err = appendEvent(t.Context(), tx, turn.ConversationID, api.Event{TurnID: turn.ID, Sequence: uint64(index + 2), Type: "agent.acp", Data: encode(map[string]any{"kind": "usage", "usageScope": scope}), OccurredAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if watermark, err := sourceWatermark(t.Context(), store.db, request.ProjectID); err != nil || watermark != 2 {
		t.Fatalf("token watermark=%d err=%v", watermark, err)
	}
	for index := 0; index <= projectSourceRetention; index++ {
		tx, err = store.db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		event := api.Event{TurnID: turn.ID, Sequence: uint64(index + 5), Type: "turn.running", OccurredAt: time.Now().UTC()}
		if _, err = appendEvent(t.Context(), tx, turn.ConversationID, event); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	list, err = store.projectSourceEvents(t.Context(), request)
	if err != nil || !list.ResetRequired || len(list.Events) != 0 {
		t.Fatalf("expired cursor=%+v err=%v", list, err)
	}
	request.AfterCursor = list.Watermark + 1
	list, err = store.projectSourceEvents(t.Context(), request)
	if err != nil || !list.ResetRequired {
		t.Fatalf("future cursor=%+v err=%v", list, err)
	}
}
