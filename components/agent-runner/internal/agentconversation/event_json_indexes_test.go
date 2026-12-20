package agentconversation

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestEventJSONIndexesReopenLegacyCorruptionAndPreserveReadErrors(t *testing.T) {
	t.Parallel()
	for _, rebuild := range []bool{false, true} {
		t.Run(map[bool]string{false: "existing-projection", true: "journal-rebuild"}[rebuild], func(t *testing.T) {
			s, th, turn, now := supervisionFixture(t)
			for _, name := range []string{"event_observation_valid", "event_native_sequence_valid", "event_invalid_json"} {
				if _, err := s.db.Exec(`DROP INDEX ` + name); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.db.Exec(`UPDATE events SET document=? WHERE turn=? AND json_extract(document,'$.type')='turn.running'`, []byte("{"), turn.ID); err != nil {
				t.Fatal(err)
			}
			root, owner := s.root, s.owner
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if rebuild {
				removeSQLiteProjection(t, root)
			}
			reopened, err := Open(root, owner)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reopened.Close() })
			if err = reopened.SuperviseProjectThreads(t.Context(), now); err == nil || attentionCount(t, reopened) != 0 {
				t.Fatalf("bad progress was skipped: %v", err)
			}
			if _, err = reopened.DetailPage(t.Context(), th.WorkspaceID, th.ID, api.HistoryQuery{}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("history observations skipped malformed event: %v", err)
			}
			if err = reopened.AppendNative(t.Context(), th.WorkspaceID, th.ID, turn.ID, native.Event{Sequence: 1, Kind: "message", Text: "must not commit"}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("native projection skipped malformed event: %v", err)
			}
		})
	}
}

func TestEventJSONIndexesUseNativeTailAndObservationRanges(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "event-index-plans")
	for _, probe := range []struct {
		name, query, index string
		args               []any
	}{
		{"native-tail", lastNativeSequenceSQL, "event_native_sequence_valid", []any{q.Turn.ID}},
		{"observations", historyUsageEventsSQL, "event_observation_valid", []any{q.Conversation.ID}},
		{"context-usage", historyContextUsageSQL, "event_observation_valid", []any{q.Conversation.ID}},
		{"corrupt-scope", `SELECT EXISTS(SELECT 1 FROM events WHERE conversation=? AND turn=? AND NOT json_valid(document))`, "event_invalid_json", []any{q.Conversation.ID, q.Turn.ID}},
	} {
		t.Run(probe.name, func(t *testing.T) {
			plan := eventIndexPlan(t, s.db, probe.query, probe.args)
			if !strings.Contains(plan, "USING INDEX "+probe.index) || strings.Contains(plan, "SCAN events") {
				t.Fatalf("hot query lost its scoped index: %s", plan)
			}
			if probe.name == "native-tail" && strings.Contains(plan, "TEMP B-TREE") {
				t.Fatalf("native tail sorted all history: %s", plan)
			}
			t.Log(plan)
		})
	}
}

func eventIndexPlan(t *testing.T, db *sql.DB, query string, args []any) string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plans []string
	for rows.Next() {
		var id, parent, aux int
		var plan string
		if err = rows.Scan(&id, &parent, &aux, &plan); err != nil {
			t.Fatal(err)
		}
		plans = append(plans, plan)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(plans, "\n")
}
