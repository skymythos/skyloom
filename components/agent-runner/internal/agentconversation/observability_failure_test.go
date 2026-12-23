package agentconversation

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type outboxWatermark struct{ revision, acked, polled int64 }

func readOutboxWatermark(t *testing.T, store *Store, turn string) outboxWatermark {
	t.Helper()
	var value outboxWatermark
	if err := store.db.QueryRowContext(t.Context(), `SELECT revision,acked_revision,polled_at FROM observability_outbox WHERE turn=?`, turn).
		Scan(&value.revision, &value.acked, &value.polled); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestObservabilityCanceledContextLeavesOutboxUnchanged(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "cancel-context")
	before := readOutboxWatermark(t, store, accepted.Turn.ID)
	epoch := store.sourceEpoch
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := store.PendingObservability(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled pending: %v", err)
	}
	ack := api.ObservabilityAck{SourceEpoch: epoch, Revision: uint64(before.revision)}
	if err := store.AckObservability(ctx, "workspace", accepted.Conversation.ID, accepted.Turn.ID, ack); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ack: %v", err)
	}
	if err := store.initObservability(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled init: %v", err)
	}
	if _, err := store.ObservabilityBinding(ctx, "workspace", accepted.Conversation.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled binding: %v", err)
	}
	if after := readOutboxWatermark(t, store, accepted.Turn.ID); after != before || store.sourceEpoch != epoch {
		t.Fatalf("canceled operation changed persisted state: before=%+v after=%+v", before, after)
	}
}

func TestObservabilityClosedStoreReturnsErrors(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "closed-store")
	ack := api.ObservabilityAck{SourceEpoch: store.sourceEpoch, Revision: 1}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PendingObservability(t.Context()); err == nil {
		t.Fatal("pending on closed database succeeded")
	}
	if err := store.AckObservability(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, ack); err == nil {
		t.Fatal("ack on closed database succeeded")
	}
	if _, err := store.ObservabilityBinding(t.Context(), "workspace", accepted.Conversation.ID); err == nil {
		t.Fatal("binding on closed database succeeded")
	}
	if err := store.initObservability(t.Context()); err == nil {
		t.Fatal("init on closed database succeeded")
	}
}

func TestObservabilityRejectsEmptyPersistedSourceEpoch(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	store, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	accepted := observedTurn(t, store, "damaged-epoch")
	if _, err := store.db.ExecContext(t.Context(), `UPDATE metadata SET value='' WHERE key='observability_source_epoch'`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(root, "owner"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty durable epoch accepted: %v", err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "conversations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE metadata SET value='restored-epoch' WHERE key='observability_source_epoch'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if value := observation(t, store, accepted.Turn.ID); value.SourceEpoch != "restored-epoch" {
		t.Fatalf("restored source lost pending turn: %+v", value)
	}
}

func TestObservabilityCorruptDocumentsDoNotAdvancePoll(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"turn", "conversation", "model"} {
		t.Run(target, func(t *testing.T) {
			store := openTest(t)
			accepted := observedTurn(t, store, "corrupt-"+target)
			before := readOutboxWatermark(t, store, accepted.Turn.ID)
			var original []byte
			var query, change, restore string
			id := accepted.Turn.ID
			if target == "conversation" {
				id = accepted.Conversation.ID
				query, change, restore = `SELECT document FROM conversations WHERE id=?`, `UPDATE conversations SET document='"broken"' WHERE id=?`, `UPDATE conversations SET document=? WHERE id=?`
			} else {
				query, change, restore = `SELECT document FROM turns WHERE id=?`, `UPDATE turns SET document='"broken"' WHERE id=?`, `UPDATE turns SET document=? WHERE id=?`
				if target == "model" {
					change = `UPDATE turns SET document=json_set(document,'$.model','broken') WHERE id=?`
				}
			}
			if err := store.db.QueryRowContext(t.Context(), query, id).Scan(&original); err != nil {
				t.Fatal(err)
			}
			if _, err := store.db.ExecContext(t.Context(), change, id); err != nil {
				t.Fatal(err)
			}
			if _, err := store.PendingObservability(t.Context()); err == nil {
				t.Fatal("corrupt metadata produced an acknowledged projection")
			}
			if after := readOutboxWatermark(t, store, accepted.Turn.ID); after != before {
				t.Fatalf("failed projection advanced outbox: before=%+v after=%+v", before, after)
			}
			if _, err := store.db.ExecContext(t.Context(), restore, original, id); err != nil {
				t.Fatal(err)
			}
			if value := observation(t, store, accepted.Turn.ID); value.TurnID != accepted.Turn.ID {
				t.Fatalf("repaired projection missing: %+v", value)
			}
		})
	}
}

func TestObservabilityMalformedUsageDoesNotAdvancePoll(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "malformed-usage")
	if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	appendObserved(t, store, accepted, native.Event{Sequence: 1, Kind: "usage", UsageScope: "turn", InputTokens: 2})
	var original []byte
	if err := store.db.QueryRowContext(t.Context(), `SELECT document FROM events WHERE turn=? AND json_extract(document,'$.data.kind')='usage'`, accepted.Turn.ID).Scan(&original); err != nil {
		t.Fatal(err)
	}
	before := readOutboxWatermark(t, store, accepted.Turn.ID)
	if _, err := store.db.ExecContext(t.Context(), `UPDATE events SET document=json_set(document,'$.data.inputTokens','broken') WHERE turn=? AND json_extract(document,'$.data.kind')='usage'`, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PendingObservability(t.Context()); err == nil {
		t.Fatal("malformed usage projected")
	}
	if after := readOutboxWatermark(t, store, accepted.Turn.ID); after != before {
		t.Fatalf("usage failure advanced outbox: before=%+v after=%+v", before, after)
	}
	if _, err := store.db.ExecContext(t.Context(), `UPDATE events SET document=? WHERE turn=? AND json_extract(document,'$.data.inputTokens')='broken'`, original, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if value := observation(t, store, accepted.Turn.ID); !value.UsageKnown || value.InputTokens != 2 {
		t.Fatalf("repaired usage lost: %+v", value)
	}
}

func TestObservabilityNonObjectNativeDataCannotBeSkipped(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "missing-usage-object")
	if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	appendObserved(t, store, accepted, native.Event{Sequence: 1, Kind: "usage", UsageScope: "turn", InputTokens: 9})
	var original []byte
	if err := store.db.QueryRowContext(t.Context(), `SELECT document FROM events WHERE turn=? AND json_extract(document,'$.data.kind')='usage'`, accepted.Turn.ID).Scan(&original); err != nil {
		t.Fatal(err)
	}
	before := readOutboxWatermark(t, store, accepted.Turn.ID)
	if _, err := store.db.ExecContext(t.Context(), `UPDATE events SET document=json_set(document,'$.data','broken') WHERE turn=? AND json_extract(document,'$.data.kind')='usage'`, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PendingObservability(t.Context()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid native schema skipped: %v", err)
	}
	if after := readOutboxWatermark(t, store, accepted.Turn.ID); after != before {
		t.Fatalf("invalid native schema advanced outbox: before=%+v after=%+v", before, after)
	}
	if _, err := store.db.ExecContext(t.Context(), `UPDATE events SET document=? WHERE turn=? AND json_extract(document,'$.data')='broken'`, original, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if value := observation(t, store, accepted.Turn.ID); !value.UsageKnown || value.InputTokens != 9 {
		t.Fatalf("repaired native metadata lost: %+v", value)
	}
}

func TestObservabilityPollWriteFailureRollsBack(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "poll-abort")
	before := readOutboxWatermark(t, store, accepted.Turn.ID)
	_, err := store.db.ExecContext(t.Context(), `CREATE TRIGGER reject_observability_poll BEFORE UPDATE OF polled_at ON observability_outbox BEGIN SELECT RAISE(ABORT,'poll fault'); END`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PendingObservability(t.Context()); err == nil {
		t.Fatal("aborted poll committed")
	}
	if after := readOutboxWatermark(t, store, accepted.Turn.ID); after != before {
		t.Fatalf("poll failure changed watermarks: before=%+v after=%+v", before, after)
	}
	if _, err := store.db.ExecContext(t.Context(), `DROP TRIGGER reject_observability_poll`); err != nil {
		t.Fatal(err)
	}
	if value := observation(t, store, accepted.Turn.ID); value.Revision != uint64(before.revision) {
		t.Fatalf("repaired poll skipped version: %+v", value)
	}
}

func TestObservabilityAckWriteFailureLeavesVersionPending(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "ack-abort")
	value := observation(t, store, accepted.Turn.ID)
	before := readOutboxWatermark(t, store, accepted.Turn.ID)
	_, err := store.db.ExecContext(t.Context(), `CREATE TRIGGER reject_observability_ack BEFORE UPDATE OF acked_revision ON observability_outbox BEGIN SELECT RAISE(ABORT,'ack fault'); END`)
	if err != nil {
		t.Fatal(err)
	}
	ack := api.ObservabilityAck{SourceEpoch: value.SourceEpoch, Revision: value.Revision}
	if err := store.AckObservability(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, ack); err == nil {
		t.Fatal("aborted ack committed")
	}
	if after := readOutboxWatermark(t, store, accepted.Turn.ID); after != before {
		t.Fatalf("ack failure changed watermarks: before=%+v after=%+v", before, after)
	}
	if _, err := store.db.ExecContext(t.Context(), `DROP TRIGGER reject_observability_ack`); err != nil {
		t.Fatal(err)
	}
	if err := store.AckObservability(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, ack); err != nil {
		t.Fatal(err)
	}
	if after := readOutboxWatermark(t, store, accepted.Turn.ID); after.acked != int64(value.Revision) {
		t.Fatalf("repaired ack failed: %+v", after)
	}
}

func TestObservabilityEpochInsertFailureRollsBackInitialization(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "epoch-abort")
	before := readOutboxWatermark(t, store, accepted.Turn.ID)
	if _, err := store.db.ExecContext(t.Context(), `CREATE TRIGGER reject_observability_epoch BEFORE INSERT ON metadata WHEN NEW.key='observability_source_epoch' BEGIN SELECT RAISE(ABORT,'epoch fault'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(t.Context(), `DELETE FROM metadata WHERE key='observability_source_epoch'`); err != nil {
		t.Fatal(err)
	}
	if err := store.initObservability(t.Context()); err == nil {
		t.Fatal("failed epoch insertion committed")
	}
	var count int
	if err := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM metadata WHERE key='observability_source_epoch'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed epoch persisted: count=%d err=%v", count, err)
	}
	if after := readOutboxWatermark(t, store, accepted.Turn.ID); after != before {
		t.Fatalf("init failure changed outbox: before=%+v after=%+v", before, after)
	}
	if _, err := store.db.ExecContext(t.Context(), `DROP TRIGGER reject_observability_epoch`); err != nil {
		t.Fatal(err)
	}
	if err := store.initObservability(t.Context()); err != nil {
		t.Fatal(err)
	}
	if value := observation(t, store, accepted.Turn.ID); value.SourceEpoch == "" || value.Revision != uint64(before.revision) {
		t.Fatalf("repaired init lost reference: %+v", value)
	}
}
