package agentconversationv1

import (
	"encoding/json"
	"testing"
)

func TestHistoryFilterPreservesExplicitEmptyAndMissingTurnsAcrossRPC(t *testing.T) {
	for _, ids := range [][]string{nil, {}, {"turn"}} {
		raw, err := json.Marshal(EventHistoryQuery{TurnIDs: ids})
		if err != nil {
			t.Fatal(err)
		}
		var decoded EventHistoryQuery
		if err = json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		if (decoded.TurnIDs == nil) != (ids == nil) || len(decoded.TurnIDs) != len(ids) {
			t.Fatalf("filter changed across RPC: %s", raw)
		}
	}
}

func TestHistoryTurnLocationSurvivesRPC(t *testing.T) {
	raw, err := json.Marshal(HistoryQuery{TurnID: "turn-legacy-link"})
	if err != nil {
		t.Fatal(err)
	}
	var decoded HistoryQuery
	if err = json.Unmarshal(raw, &decoded); err != nil || decoded.TurnID != "turn-legacy-link" {
		t.Fatalf("turn location changed across RPC: %s %v", raw, err)
	}
}
