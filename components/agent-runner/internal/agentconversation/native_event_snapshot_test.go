package agentconversation

import (
	"encoding/json"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestNativeWriterFreezesMutableEventBeforeReturning(t *testing.T) {
	t.Parallel()
	cost := 1.0
	data := json.RawMessage(`{"value":1}`)
	var received native.Event
	writer := newNativeEventWriter(t.Context(), func(events []native.Event) error {
		for _, event := range events {
			if event.Sequence == 1 {
				received = event
			}
		}
		return nil
	})
	if err := writer.emit(native.Event{Sequence: 1, Kind: "tool", Data: data, ReportedCostUSD: &cost}); err != nil {
		t.Fatal(err)
	}
	data[len(data)-2] = '2'
	cost = 2
	if err := writer.emit(native.Event{Sequence: 2, Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.close(); err != nil {
		t.Fatal(err)
	}
	if string(received.Data) != `{"value":1}` || received.ReportedCostUSD == nil || *received.ReportedCostUSD != 1 {
		t.Fatalf("caller changed queued event: %+v", received)
	}
}

func TestNativeWriterRejectsOversizedFrameWithoutPoisoning(t *testing.T) {
	t.Parallel()
	writer := newNativeEventWriter(t.Context(), func([]native.Event) error { return nil })
	if err := writer.emit(native.Event{Sequence: 1, Kind: "message", Text: strings.Repeat("x", 256<<10)}); err == nil {
		t.Fatal("oversized frame accepted")
	}
	if err := writer.emit(native.Event{Sequence: 1, Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.close(); err != nil {
		t.Fatal(err)
	}
}
