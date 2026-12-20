package sessionstream

import (
	"errors"
	"strings"
	"testing"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// TestReadAcceptsContextUsageFrame pins the frame kind that the Runner emits
// mid-stream and that the Conversation context projection reads back from the
// durable record. Rejecting it aborted otherwise healthy Turns.
func TestReadAcceptsContextUsageFrame(t *testing.T) {
	stream := strings.Join([]string{
		`{"sequence":1,"kind":"session","nativeSessionId":"native-1"}`,
		`{"sequence":2,"kind":"usage","contextUsage":{"usedTokens":8908,"capacityTokens":997500}}`,
		`{"sequence":3,"kind":"completed","text":"done","status":"end_turn","inputTokens":8883,"outputTokens":25}`,
	}, "\n")
	var events []agentbotv1.Event
	if err := Read(t.Context(), strings.NewReader(stream), func(event agentbotv1.Event) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[1].Kind != "usage" || events[1].ContextUsage == nil || events[1].ContextUsage.UsedTokens != 8908 || events[1].ContextUsage.CapacityTokens != 997500 {
		t.Fatalf("events=%#v", events)
	}
}

func TestValidEventChecksContextUsageFrames(t *testing.T) {
	for name, tc := range map[string]struct {
		event agentbotv1.Event
		want  bool
	}{
		"snapshot":            {event: agentbotv1.Event{Sequence: 1, Kind: "usage", ContextUsage: &agentbotv1.ContextUsage{UsedTokens: 10, CapacityTokens: 100}}, want: true},
		"unknown capacity":    {event: agentbotv1.Event{Sequence: 1, Kind: "usage", ContextUsage: &agentbotv1.ContextUsage{UsedTokens: 10}}, want: true},
		"missing usage":       {event: agentbotv1.Event{Sequence: 1, Kind: "usage"}},
		"negative used":       {event: agentbotv1.Event{Sequence: 1, Kind: "usage", ContextUsage: &agentbotv1.ContextUsage{UsedTokens: -1}}},
		"negative capacity":   {event: agentbotv1.Event{Sequence: 1, Kind: "usage", ContextUsage: &agentbotv1.ContextUsage{CapacityTokens: -1}}},
		"breakdown":           {event: agentbotv1.Event{Sequence: 1, Kind: "usage", ContextUsage: &agentbotv1.ContextUsage{UsedTokens: 10, Breakdown: []agentbotv1.ContextUsageSegment{{Category: "tools", Tokens: 4}, {Category: "user_messages", Tokens: 6}}}}, want: true},
		"claude breakdown":    {event: agentbotv1.Event{Sequence: 1, Kind: "usage", ContextUsage: &agentbotv1.ContextUsage{UsedTokens: 10, Breakdown: []agentbotv1.ContextUsageSegment{{Category: "agents", Tokens: 1}, {Category: "messages", Tokens: 9}}}}, want: true},
		"breakdown mismatch":  {event: agentbotv1.Event{Sequence: 1, Kind: "usage", ContextUsage: &agentbotv1.ContextUsage{UsedTokens: 10, Breakdown: []agentbotv1.ContextUsageSegment{{Category: "tools", Tokens: 4}}}}},
		"breakdown category":  {event: agentbotv1.Event{Sequence: 1, Kind: "usage", ContextUsage: &agentbotv1.ContextUsage{UsedTokens: 10, Breakdown: []agentbotv1.ContextUsageSegment{{Category: "unknown_category", Tokens: 10}}}}},
		"display text":        {event: agentbotv1.Event{Sequence: 1, Kind: "usage", Text: "hi", ContextUsage: &agentbotv1.ContextUsage{UsedTokens: 1}}},
		"carries error code":  {event: agentbotv1.Event{Sequence: 1, Kind: "usage", ErrorCode: "provider_error", ContextUsage: &agentbotv1.ContextUsage{UsedTokens: 1}}},
		"unknown kind":        {event: agentbotv1.Event{Sequence: 1, Kind: "context"}},
		"message still valid": {event: agentbotv1.Event{Sequence: 1, Kind: "message", Text: "hi"}, want: true},
	} {
		if got := ValidEvent(tc.event); got != tc.want {
			t.Errorf("%s: ValidEvent()=%v, want %v", name, got, tc.want)
		}
	}
}

// TestReadReportsRejectionReasonAndSequence keeps every rejection loggable:
// the caller needs to know how far the Turn got and why the stream stopped,
// and the message must stay free of frame content.
func TestReadReportsRejectionReasonAndSequence(t *testing.T) {
	for name, tc := range map[string]struct {
		stream       string
		wantSequence uint64
		wantReason   string
	}{
		"unterminated": {stream: `{"sequence":1,"kind":"message","text":"hi"}`, wantSequence: 1, wantReason: reasonUnterminated},
		"out of order": {stream: "{\"sequence\":1,\"kind\":\"message\",\"text\":\"hi\"}\n{\"sequence\":3,\"kind\":\"completed\"}", wantSequence: 1, wantReason: reasonOutOfOrder},
		"malformed":    {stream: "{\"sequence\":1,\"kind\":\"message\",\"text\":\"hi\"}\nnot json", wantSequence: 1, wantReason: reasonMalformed},
		"unsupported":  {stream: `{"sequence":1,"kind":"context","text":"secret-frame"}`, wantReason: reasonUnsupported},
		"after terminal": {stream: "{\"sequence\":1,\"kind\":\"completed\",\"text\":\"done\"}\n{\"sequence\":2,\"kind\":\"message\",\"text\":\"late\"}",
			wantSequence: 1, wantReason: reasonAfterTerminal},
	} {
		err := Read(t.Context(), strings.NewReader(tc.stream), func(agentbotv1.Event) error { return nil })
		if !errors.Is(err, ErrInvalidStream) {
			t.Fatalf("%s: err=%v", name, err)
		}
		var rejection *StreamError
		if !errors.As(err, &rejection) || rejection.Reason != tc.wantReason || rejection.Sequence != tc.wantSequence {
			t.Fatalf("%s: rejection=%#v", name, rejection)
		}
		if strings.Contains(err.Error(), "secret-frame") {
			t.Fatalf("%s: rejection message echoed the frame: %s", name, err)
		}
	}
}
