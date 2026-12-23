package agentconversation

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestCanceledTurnExecutionCycleEndsAtNativeStop(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted, _, err := store.Accept(t.Context(), fixture("cycle-cancel"), "cycle-cancel")
	if err != nil {
		t.Fatal(err)
	}
	turn := accepted.Turn
	if err = store.Start(t.Context(), turn.WorkspaceID, turn.ConversationID, turn.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.Cancel(t.Context(), turn.WorkspaceID, turn.ConversationID, turn.ID, turn.Revision+1); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err = store.db.QueryRowContext(t.Context(), `SELECT document FROM events WHERE turn=? AND json_extract(document,'$.type')='turn.running'`, turn.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var running api.Event
	if err = json.Unmarshal(raw, &running); err != nil {
		t.Fatal(err)
	}
	canceledAt := running.OccurredAt.Add(time.Second)
	stoppedAt := running.OccurredAt.Add(3 * time.Second)
	observed := running.OccurredAt.Add(5 * time.Second)
	turn.Status, turn.CompletedAt = "canceled", &canceledAt
	tx, err := store.db.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	open := api.ProjectCycleMetrics{}
	if err = accumulateTurnCycle(t.Context(), tx, turn, analyticsWindow{}, observed, &open); err != nil {
		t.Fatal(err)
	}
	if open.Executing.Milliseconds != 0 || len(open.Executing.OpenSince) != 1 {
		t.Fatalf("cancel ACK closed live execution: %+v", open.Executing)
	}
	turn.ExecutionStopped, turn.StoppedAt = true, &stoppedAt
	closed := api.ProjectCycleMetrics{}
	if err = accumulateTurnCycle(t.Context(), tx, turn, analyticsWindow{}, observed, &closed); err != nil {
		t.Fatal(err)
	}
	if closed.Executing.Milliseconds != 3000 || len(closed.Executing.OpenSince) != 0 {
		t.Fatalf("execution cycle did not end at native stop: %+v", closed.Executing)
	}
}
