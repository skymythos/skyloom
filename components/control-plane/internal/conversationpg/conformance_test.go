package conversationpg_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/jackc/pgx/v5/pgxpool"
)

func runStoreConformanceSuite(t *testing.T, makeStore func(t *testing.T) conversationpg.Store) {
	t.Helper()

	t.Run("ConversationCRUDAndSoftDelete", func(t *testing.T) {
		store := makeStore(t)
		now := time.Now().UTC().Truncate(time.Millisecond)
		for _, conv := range []conversationpg.Conversation{
			{UserID: "u-conf", WorkspaceID: "ws-conf", ID: "c-live", Document: json.RawMessage(`{"title":"live"}`), UpdatedAt: now},
			{UserID: "u-conf", WorkspaceID: "ws-conf", ID: "c-del", Document: json.RawMessage(`{"title":"deleted"}`), Deleted: true, UpdatedAt: now},
		} {
			if err := store.UpsertConversation(t.Context(), conv); err != nil {
				t.Fatalf("UpsertConversation(%s): %v", conv.ID, err)
			}
		}

		got, err := store.GetConversation(t.Context(), "u-conf", "c-live")
		if err != nil || got.ID != "c-live" {
			t.Fatalf("GetConversation = (%+v, %v)", got, err)
		}
		if _, err := store.GetConversation(t.Context(), "u-other", "c-live"); !errors.Is(err, conversationpg.ErrNotFound) {
			t.Fatalf("cross-user GetConversation err=%v, want ErrNotFound", err)
		}
		listed, err := store.ListConversations(t.Context(), "u-conf", "ws-conf")
		if err != nil || len(listed) != 1 || listed[0].ID != "c-live" {
			t.Fatalf("ListConversations = (%+v, %v), want only c-live", listed, err)
		}
	})

	t.Run("ConcurrentAdmitTurnMutualExclusion", func(t *testing.T) {
		store := makeStore(t)
		if err := store.UpsertConversation(t.Context(), conversationpg.Conversation{
			UserID: "u-conf", WorkspaceID: "ws-conf", ID: "c-mutex", Document: json.RawMessage(`{}`),
		}); err != nil {
			t.Fatalf("UpsertConversation: %v", err)
		}

		var wins atomic.Int32
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				err := store.AdmitTurn(t.Context(), conversationpg.Turn{
					UserID: "u-conf", WorkspaceID: "ws-conf", ConversationID: "c-mutex",
					ID: fmt.Sprintf("turn-%d", idx), Status: "running", Document: json.RawMessage(`{}`),
				})
				if err == nil {
					wins.Add(1)
				} else if !errors.Is(err, conversationpg.ErrTurnActive) {
					t.Errorf("unexpected error: %v", err)
				}
			}(i)
		}
		wg.Wait()
		if wins.Load() != 1 {
			t.Fatalf("expected exactly 1 winning turn admission, got %d", wins.Load())
		}
	})

	t.Run("SequentialEventsAndLargePayloadOffload", func(t *testing.T) {
		store := makeStore(t)
		if err := store.UpsertConversation(t.Context(), conversationpg.Conversation{
			UserID: "u-conf", WorkspaceID: "ws-conf", ID: "c-ev", Document: json.RawMessage(`{}`),
		}); err != nil {
			t.Fatalf("UpsertConversation: %v", err)
		}

		for i := range 5 {
			ev, err := store.AppendEventSequenced(t.Context(), conversationpg.Event{
				UserID: "u-conf", ID: fmt.Sprintf("ev-%d", i), ConversationID: "c-ev",
				Kind: "delta", Payload: json.RawMessage(`{"chunk":"ok"}`),
			})
			if err != nil || ev.Seq != int64(i+1) {
				t.Fatalf("AppendEventSequenced[%d] = (seq=%d, err=%v)", i, ev.Seq, err)
			}
		}

		big := strings.Repeat("Z", conversationpg.InlinePayloadLimitBytes+4096)
		bigJSON, _ := json.Marshal(map[string]string{"text": big})
		if err := store.UpsertMessage(t.Context(), conversationpg.Message{
			UserID: "u-conf", ID: "m-large", ConversationID: "c-ev", Ordinal: 1, Document: bigJSON,
		}); err != nil {
			t.Fatalf("UpsertMessage large: %v", err)
		}
		msgs, err := store.ListMessages(t.Context(), "u-conf", "c-ev")
		if err != nil || len(msgs) != 1 || msgs[0].BlobKey == "" || !strings.Contains(string(msgs[0].Document), big) {
			t.Fatalf("large message hydration mismatch: len=%d err=%v", len(msgs), err)
		}
	})

	t.Run("ListConversationStatusesProjection", func(t *testing.T) {
		store := makeStore(t)
		_ = store.UpsertConversation(t.Context(), conversationpg.Conversation{
			UserID: "u-conf", WorkspaceID: "ws-stat", ID: "c-stat", Document: json.RawMessage(`{}`),
		})
		_ = store.UpsertTurn(t.Context(), conversationpg.Turn{
			UserID: "u-conf", WorkspaceID: "ws-stat", ConversationID: "c-stat",
			ID: "t-wait", Status: "waiting_permission", Document: json.RawMessage(`{}`),
		})
		_ = store.UpsertAuxiliary(t.Context(), conversationpg.AuxiliaryRecord{
			UserID: "u-conf", WorkspaceID: "ws-stat", TableKind: "proposal",
			ParentID: "c-stat", RecordID: "p-1", Document: json.RawMessage(`{"status":"pending"}`),
		})

		summaries, err := store.ListConversationStatuses(t.Context(), "u-conf", "ws-stat")
		if err != nil {
			t.Fatalf("ListConversationStatuses: %v", err)
		}
		got := summaries["c-stat"]
		if got.WaitingApprovalCount != 1 || got.PendingProposalCount != 1 || got.ActiveTurnCount != 1 {
			t.Fatalf("unexpected status summary: %+v", got)
		}
	})
}

func TestConversationPGMemoryConformance(t *testing.T) {
	t.Parallel()
	runStoreConformanceSuite(t, func(t *testing.T) conversationpg.Store {
		return conversationpg.NewMemoryStore(transcriptstore.NewMemoryBlobSink())
	})
}

func TestConversationPGPostgresConformance(t *testing.T) {
	dsn := pgtest.Isolated(t)
	runStoreConformanceSuite(t, func(t *testing.T) conversationpg.Store {
		pool, err := pgxpool.New(t.Context(), dsn)
		if err != nil {
			t.Fatalf("pgxpool.New: %v", err)
		}
		t.Cleanup(pool.Close)
		store := conversationpg.NewPostgresStore(pool, transcriptstore.NewMemoryBlobSink())
		if err := store.Migrate(t.Context()); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		return store
	})
}
