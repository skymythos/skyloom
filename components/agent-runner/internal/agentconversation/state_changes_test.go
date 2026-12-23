package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func stateSnapshot(t *testing.T, store *Store) api.StateChangeSnapshot {
	t.Helper()
	snapshot, err := store.StateChanges(t.Context(), "workspace")
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func stateVersion(snapshot api.StateChangeSnapshot, topic string) uint64 {
	for _, version := range snapshot.Versions {
		if version.Topic == topic {
			return version.Version
		}
	}
	return 0
}

func TestStateChangesPersistEpochAndRollbackWithBusiness(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	store, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	before := stateSnapshot(t, store)
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	conversation := fixture("rolled-back").Conversation
	if _, err := tx.Exec(`INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, conversation.ID, conversation.WorkspaceID, encode(conversation)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if after := stateSnapshot(t, store); !reflect.DeepEqual(before, after) {
		t.Fatalf("rollback changed watermark: before=%+v after=%+v", before, after)
	}
	if _, _, err := store.Accept(t.Context(), fixture("committed"), "key"); err != nil {
		t.Fatal(err)
	}
	committed := stateSnapshot(t, store)
	if stateVersion(committed, "chat.conversations") == 0 {
		t.Fatal("committed business missing watermark")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if after := stateSnapshot(t, reopened); !reflect.DeepEqual(committed, after) {
		t.Fatalf("reopen changed source: before=%+v after=%+v", committed, after)
	}
	if _, err := reopened.StateChanges(t.Context(), ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid workspace: %v", err)
	}
}

// token 只改 updatedAt/执行正文；不能变成逐帧目录通知。开始、终态仍必须递增。
func TestStateChangesExcludeTokensAndIdempotentReplay(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	input := fixture("tokens")
	accepted, _, err := store.Accept(t.Context(), input, "key")
	if err != nil {
		t.Fatal(err)
	}
	before := stateSnapshot(t, store)
	if _, _, err = store.Accept(t.Context(), input, "key"); err != nil {
		t.Fatal(err)
	}
	if after := stateSnapshot(t, store); !reflect.DeepEqual(before, after) {
		t.Fatal("idempotent acceptance changed watermarks")
	}
	if err = store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	running := stateSnapshot(t, store)
	if stateVersion(running, "chat.conversations") <= stateVersion(before, "chat.conversations") {
		t.Fatal("running projection did not change watermark")
	}
	if err = store.AppendNative(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, native.Event{Sequence: 1, Kind: "message", Text: "token"}); err != nil {
		t.Fatal(err)
	}
	if after := stateSnapshot(t, store); !reflect.DeepEqual(running, after) {
		t.Fatalf("token changed directory watermarks: %+v -> %+v", running, after)
	}
	if err = store.AppendNative(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, native.Event{Sequence: 2, Kind: "completed", Text: "done"}); err != nil {
		t.Fatal(err)
	}
	if after := stateSnapshot(t, store); stateVersion(after, "chat.conversations") <= stateVersion(running, "chat.conversations") {
		t.Fatal("terminal projection did not change watermark")
	}
}

func TestStateWatchCommitReturningAndWorkspaceIsolation(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	if _, _, err := store.Accept(t.Context(), fixture("watch"), "key"); err != nil {
		t.Fatal(err)
	}
	before := stateSnapshot(t, store)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	type result struct {
		value api.StateChangeSnapshot
		err   error
	}
	finished := make(chan result, 1)
	go func() {
		value, err := store.WatchStateChanges(ctx, "workspace", before)
		finished <- result{value, err}
	}()
	var document []byte
	if err := store.db.QueryRowContext(ctx, `UPDATE conversations SET document=json_set(document,'$.title','changed') WHERE id='watch' RETURNING document`).Scan(&document); err != nil {
		t.Fatal(err)
	}
	got := <-finished
	if got.err != nil || stateVersion(got.value, "chat.conversations") <= stateVersion(before, "chat.conversations") {
		t.Fatalf("returning wake: value=%+v err=%v", got.value, got.err)
	}
	other, err := store.StateChanges(ctx, "other-workspace")
	if err != nil || stateVersion(other, "chat.conversations") != 0 {
		t.Fatalf("cross workspace leak: %+v %v", other, err)
	}
	if _, err = store.WatchStateChanges(ctx, "workspace", api.StateChangeSnapshot{WorkspaceID: "workspace", SourceEpoch: "old-store"}); err != nil {
		t.Fatal(err)
	}
}

func TestStateChangesCaptureProjectsThreadsRolesAndDelete(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	sourceEventProject(t, store)
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = insertSourceThread(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES('member','parent','member',1,'{}')`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	before := stateSnapshot(t, store)
	for _, topic := range localStateTopics {
		if stateVersion(before, topic) == 0 {
			t.Fatalf("topic %s not captured: %+v", topic, before)
		}
	}
	if _, err = store.db.Exec(`DELETE FROM collaboration WHERE id='member'`); err != nil {
		t.Fatal(err)
	}
	after := stateSnapshot(t, store)
	if stateVersion(after, "chat.roles") <= stateVersion(before, "chat.roles") {
		t.Fatal("deleted role did not persist watermark")
	}
}

func TestStateWatchConcurrentWritesAndCancellation(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	before := stateSnapshot(t, store)
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if _, err := store.WatchStateChanges(ctx, "workspace", before); err != nil {
				t.Error(err)
			}
		})
	}
	if _, _, err := store.Accept(t.Context(), fixture("concurrent"), "key"); err != nil {
		t.Fatal(err)
	}
	group.Wait()
	ctx, cancel := context.WithCancel(t.Context())
	after := stateSnapshot(t, store)
	cancel()
	if _, err := store.WatchStateChanges(ctx, "workspace", after); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled watch: %v", err)
	}
}

func TestStateServerFencesGenerationAndRebaselinesWithoutWrite(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	server, err := NewServer(t.Context(), store, 7, &blockingExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	before := stateSnapshot(t, store)
	before.RuntimeGeneration = 6
	request := api.Request{Operation: api.OperationStateWatch, WorkspaceID: "workspace", Value: encode(before)}
	reply, err := server.Call(ctx, &request)
	var snapshot api.StateChangeSnapshot
	if err != nil || reply.Error != "" || json.Unmarshal(reply.Data, &snapshot) != nil || snapshot.RuntimeGeneration != 7 {
		t.Fatalf("baseline after takeover: %+v %v", reply, err)
	}
	old := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "6"))
	if _, err := server.Call(old, &request); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("old generation accepted: %v", err)
	}
}
