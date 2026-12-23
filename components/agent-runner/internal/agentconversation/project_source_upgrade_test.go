package agentconversation

import (
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectSourceInitializationReplacesLegacyUsageTrigger(t *testing.T) {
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
	turn := api.Turn{ID: "usage-turn", WorkspaceID: "workspace", ConversationID: "thread", Status: "running", CreatedAt: time.Now().UTC()}
	if _, err = store.db.ExecContext(t.Context(), `INSERT INTO turns(id,conversation,document,status,ordinal) VALUES(?,?,?,?,1)`, turn.ID, turn.ConversationID, encode(turn), turn.Status); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(t.Context(), `DROP TRIGGER project_source_turn_event`); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(t.Context(), `CREATE TRIGGER project_source_turn_event AFTER INSERT ON events WHEN json_extract(NEW.document,'$.data.kind')='usage' BEGIN SELECT RAISE(ABORT,'legacy usage trigger still installed'); END`); err != nil {
		t.Fatal(err)
	}
	if err = store.initProjectSourceEvents(t.Context()); err != nil {
		t.Fatal(err)
	}
	for index, scope := range []string{"session", "model_call", "turn"} {
		tx, err = store.db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		event := api.Event{TurnID: turn.ID, Sequence: uint64(index + 1), Type: "agent.acp", Data: encode(map[string]string{"kind": "usage", "usageScope": scope}), OccurredAt: time.Now().UTC()}
		if _, err = appendEvent(t.Context(), tx, turn.ConversationID, event); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	if watermark, err := sourceWatermark(t.Context(), store.db, request.ProjectID); err != nil || watermark != 1 {
		t.Fatalf("usage advanced source watermark=%d err=%v", watermark, err)
	}
	tx, err = store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = appendEvent(t.Context(), tx, turn.ConversationID, api.Event{TurnID: turn.ID, Sequence: 4, Type: "turn.running", OccurredAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if watermark, err := sourceWatermark(t.Context(), store.db, request.ProjectID); err != nil || watermark != 2 {
		t.Fatalf("business event lost after trigger upgrade=%d err=%v", watermark, err)
	}
}
