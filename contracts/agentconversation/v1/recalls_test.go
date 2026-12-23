package agentconversationv1

import (
	"encoding/base64"
	"testing"
	"time"
)

func TestRecallCursorRoundTripAndRejectsMalformed(t *testing.T) {
	want := RecallTurnCursor{CreatedAt: time.Date(2026, 10, 18, 1, 2, 3, 123456789, time.FixedZone("east", 8*3600)), TurnID: "turn"}
	got, err := ParseRecallTurnCursor(FormatRecallTurnCursor(want))
	if err != nil || !got.CreatedAt.Equal(want.CreatedAt) || got.TurnID != want.TurnID {
		t.Fatalf("cursor=%+v %v", got, err)
	}
	for _, raw := range []string{"?", base64.RawURLEncoding.EncodeToString([]byte(`{}`)), base64.RawURLEncoding.EncodeToString([]byte(`{"createdAt":"2026-10-18T00:00:00Z","turnId":"turn"} {}`)), base64.RawURLEncoding.EncodeToString([]byte(`{"createdAt":"2026-10-18T00:00:00Z","turnId":"bad/id"}`)), string(make([]byte, 1025))} {
		if _, err = ParseRecallTurnCursor(raw); err == nil {
			t.Fatalf("accepted malformed cursor %q", raw)
		}
	}
	if got, err = ParseRecallTurnCursor(""); err != nil || !got.CreatedAt.IsZero() || FormatRecallTurnCursor(got) != "" {
		t.Fatalf("empty cursor=%+v %v", got, err)
	}
}

func TestRecallInstructionSourcesCopiesOnlySafeFields(t *testing.T) {
	input := []InstructionSource{{Kind: "employee_identity", ID: "employee", Content: "identity", Files: []InstructionFile{{Path: "secret", Content: []byte("private")}}}, {Kind: "group_context_binding", ID: "binding", Version: "2", Name: "private", Content: "private", Digest: "private", Enabled: true}, {Kind: "model", Content: "private"}}
	got := RecallInstructionSources(input)
	if len(got) != 2 || len(got[0].Files) != 0 || got[1].Content != "" || got[1].Name != "" || got[1].Digest != "" || got[1].Version != "2" || !got[1].Enabled {
		t.Fatalf("sources=%+v", got)
	}
	got[0].Content = "changed"
	if input[0].Content != "identity" {
		t.Fatal("input mutated")
	}
}
