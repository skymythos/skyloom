package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func appendWatchEvents(t *testing.T, store *Store, conversation string, start, count int, data []byte) {
	t.Helper()
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for offset := range count {
		event := api.Event{TurnID: conversation + "-turn", Sequence: uint64(start + offset), Type: "agent.acp", Data: data, OccurredAt: time.Now().UTC()}
		if _, err := appendEvent(t.Context(), tx, conversation, event); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// 大于256条时按原cursor追页；断线重读允许重复，但不能丢失或截断任何持久事件。
func TestEventsWatchPagesReplaysAndWaitsForCommittedEvents(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	if _, _, err := store.Accept(t.Context(), fixture("pages"), "key"); err != nil {
		t.Fatal(err)
	}
	appendWatchEvents(t, store, "pages", 2, 300, []byte(`{"kind":"message","text":"x"}`))
	first, err := store.WatchEvents(t.Context(), "workspace", "pages", 0, 256)
	if err != nil || len(first) != 256 {
		t.Fatalf("first page: %d %v", len(first), err)
	}
	replay, err := store.WatchEvents(t.Context(), "workspace", "pages", 0, 256)
	if err != nil || len(replay) != len(first) || replay[255].Cursor != first[255].Cursor {
		t.Fatalf("replay cursor changed: %d %v", len(replay), err)
	}
	second, err := store.WatchEvents(t.Context(), "workspace", "pages", first[255].Cursor, 256)
	if err != nil || len(second) != 45 || second[0].Cursor != first[255].Cursor+1 {
		t.Fatalf("next page has gap: %d %v", len(second), err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	finished := make(chan []api.Event, 1)
	go func() {
		events, err := store.WatchEvents(ctx, "workspace", "pages", second[44].Cursor, 256)
		if err != nil {
			t.Error(err)
		}
		finished <- events
	}()
	appendWatchEvents(t, store, "pages", 302, 1, []byte(`{"kind":"completed"}`))
	if final := <-finished; len(final) != 1 || final[0].Sequence != 302 {
		t.Fatalf("commit around watch initialization lost: %+v", final)
	}
}

func TestEventsWatchBoundsLargePagesWithoutTruncatingFrames(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	if _, _, err := store.Accept(t.Context(), fixture("large"), "key"); err != nil {
		t.Fatal(err)
	}
	data := encode(map[string]string{"kind": "message", "text": strings.Repeat("界", 50<<10)})
	appendWatchEvents(t, store, "large", 2, 64, data)
	cursor, count := uint64(1), 0
	for count < 64 {
		page, err := store.WatchEvents(t.Context(), "workspace", "large", cursor, 256)
		if err != nil || len(page) == 0 {
			t.Fatalf("large page: %d %v", len(page), err)
		}
		wire, err := json.Marshal(page)
		if err != nil || len(wire) >= api.MaxMessageBytes {
			t.Fatalf("page exceeded wire budget: %d %v", len(wire), err)
		}
		for _, event := range page {
			if event.Cursor != cursor+1 || string(event.Data) != string(data) {
				t.Fatal("large event truncated or cursor skipped")
			}
			cursor = event.Cursor
			count++
		}
	}
}

func TestEventsWatchIdleCancellationDeletionAndGeneration(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	if _, _, err := store.Accept(t.Context(), fixture("idle"), "key"); err != nil {
		t.Fatal(err)
	}
	events, err := store.watchEvents(t.Context(), "workspace", "idle", 1, 256, time.Millisecond)
	if err != nil || len(events) != 0 {
		t.Fatalf("idle must return empty page: %+v %v", events, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = store.WatchEvents(ctx, "workspace", "idle", 1, 256); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled watch: %v", err)
	}
	if _, err = store.WatchEvents(t.Context(), "workspace", "idle", 0, 1001); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid limit: %v", err)
	}
	server, err := NewServer(t.Context(), store, 7, &blockingExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	request := api.Request{Operation: api.OperationEventsWatch, WorkspaceID: "workspace", ConversationID: "idle", Limit: 256}
	current := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	if reply, err := server.Call(current, &request); err != nil || reply.Error != "" || !json.Valid(reply.Data) {
		t.Fatalf("event watch protocol: %+v %v", reply, err)
	}
	old := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "6"))
	if _, err = server.Call(old, &request); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("old event sender accepted: %v", err)
	}
	if _, err = store.db.Exec(`UPDATE conversations SET deleted=1 WHERE id='idle'`); err != nil {
		t.Fatal(err)
	}
	if _, err = store.WatchEvents(t.Context(), "workspace", "idle", 1, 256); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted conversation still watched: %v", err)
	}
}
