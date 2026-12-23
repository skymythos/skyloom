package state

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
)

func TestStorePersistsSnapshotOutboxAndInboxAcrossRestart(t *testing.T) {
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := dagrun.Snapshot{TaskID: "task-1", WorkspaceID: "workspace-1", Status: dagrun.TaskRunning, RuntimeGeneration: 1, ExecutionGeneration: 1}
	events, err := store.RecordSnapshot(context.Background(), snapshot, []byte(`{"taskId":"task-1"}`), 1, true, []dagrun.Event{{
		TaskID:        "task-1",
		Type:          "session.assistant_message",
		SchemaVersion: 1,
		SessionID:     "session-1",
		Message:       "durable ACP history",
		Data:          json.RawMessage(`{"kind":"message","role":"assistant"}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Seq != 1 {
		t.Fatalf("unexpected stored events: %#v", events)
	}
	entry, err := store.BeginInbox(context.Background(), "apply:workspace-1:task-1", "key-1", "fingerprint-1")
	if err != nil || entry.Result != InboxStarted {
		t.Fatalf("reserve inbox: result=%v err=%v", entry.Result, err)
	}
	response, _ := json.Marshal(map[string]string{"status": "ok"})
	if err := store.CompleteInbox(context.Background(), "apply:workspace-1:task-1", "key-1", "fingerprint-1", response); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.Path() != filepath.Join(root, databaseFilename) {
		t.Fatalf("unexpected database path %q", reopened.Path())
	}
	executions, err := reopened.LoadExecutions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(executions) != 1 || executions[0].Snapshot.TaskID != "task-1" || len(executions[0].Events) != 1 || executions[0].Events[0].Seq != 1 || !executions[0].Running {
		t.Fatalf("unexpected restored execution: %#v", executions)
	}
	restoredEvent := executions[0].Events[0]
	if restoredEvent.SchemaVersion != 1 || restoredEvent.Type != "session.assistant_message" || restoredEvent.SessionID != "session-1" || restoredEvent.Message != "durable ACP history" || string(restoredEvent.Data) != `{"kind":"message","role":"assistant"}` {
		t.Fatalf("unexpected restored ACP event: %#v", restoredEvent)
	}
	entry, err = reopened.BeginInbox(context.Background(), "apply:workspace-1:task-1", "key-1", "fingerprint-1")
	if err != nil || entry.Result != InboxCompleted || string(entry.ResponseJSON) != string(response) {
		t.Fatalf("restore inbox: entry=%#v err=%v", entry, err)
	}
	entry, err = reopened.BeginInbox(context.Background(), "apply:workspace-1:task-1", "key-1", "different")
	if err != nil || entry.Result != InboxConflict {
		t.Fatalf("conflicting inbox: entry=%#v err=%v", entry, err)
	}
}

func TestStoreAllocatesMonotonicSequences(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	snapshot := dagrun.Snapshot{TaskID: "task-1", WorkspaceID: "workspace-1", Status: dagrun.TaskRunning}
	if _, err := store.RecordSnapshot(context.Background(), snapshot, nil, 1, true, nil); err != nil {
		t.Fatal(err)
	}
	first, err := store.AppendEvent(context.Background(), dagrun.Event{TaskID: "task-1", Type: "session.started", At: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.AppendEvent(context.Background(), dagrun.Event{TaskID: "task-1", Type: "session.completed"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("unexpected sequences %d, %d", first.Seq, second.Seq)
	}
}
