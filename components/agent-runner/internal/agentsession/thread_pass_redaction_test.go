package agentsession

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// 独立完整状态在显示脱敏前已确定；凭据前缀不能把完成误判为失败。
func TestThreadStatusSurvivesRedactedTrailingCredentialPrefix(t *testing.T) {
	manager := newThreadPassManager(t, []string{passOutput("Deliverable recorded.", "complete")}, []string{"end_turn"}, "")
	input := threadPassRequest()
	input.Model.APIKey = "example-fixture-secret"
	body := serveRunBody(t, manager.Handler(), input)
	if strings.Contains(body, input.Model.APIKey) {
		t.Fatal("synthetic credential escaped redaction")
	}
	events := decodeSidecarEvents(t, []byte(body))
	for _, event := range events {
		if event.Kind == "completed" || event.Kind == "failed" {
			if event.Kind != "completed" {
				t.Fatalf("valid original Task status was corrupted by display redaction: kind=%s code=%s", event.Kind, event.ErrorCode)
			}
			if event.Text != passOutput("Deliverable recorded.", "complet[REDACTED]") {
				t.Fatal("completion bypassed conservative display redaction")
			}
			if replay := serveRunBody(t, manager.Handler(), input); replay != body {
				t.Fatal("replay changed the redacted events")
			}
			return
		}
	}
	t.Fatal("missing terminal event")
}

func TestThreadControlUsesOriginalStatusAcrossPasses(t *testing.T) {
	for _, test := range []struct {
		name, secret, kind, code string
		outputs                  []string
		passes                   int
	}{
		{"different prefix", "x-fixture-secret", "completed", "", []string{passOutput("done", "complete")}, 1},
		{"trailing newline", "example-fixture-secret", "completed", "", []string{passOutput("done", "complete\n")}, 1},
		{"continue then complete", "example-fixture-secret", "completed", "", []string{passOutput("verify", "continue"), passOutput("done", "complete")}, 2},
		{"entire control redacted", "continue", "completed", "", []string{passOutput("verify", "continue"), passOutput("done", "complete")}, 2},
		{"entire completion redacted", "complete", "completed", "", []string{passOutput("done", "complete")}, 1},
		{"blocked", "d-fixture-secret", "failed", "thread_blocked", []string{passOutput("needs input", "blocked")}, 1},
		{"invalid original", "example-fixture-secret", "failed", "thread_status_invalid", []string{passOutput("done", "complet[REDACTED]")}, 1},
		{"invalid spelling", "d-fixture-secret", "failed", "thread_status_invalid", []string{passOutput("done", "completed")}, 1},
		{"reset after continue", "example-fixture-secret", "failed", "thread_status_invalid", []string{passOutput("verify", "continue"), "## Summary\nNo final control"}, 2},
		{"duplicate control", "example-fixture-secret", "failed", "thread_status_invalid", []string{passOutput("done", "blocked\n## Task status\ncomplete")}, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager := newThreadPassManager(t, test.outputs, []string{"end_turn"}, "")
			input := threadPassRequest()
			input.Model.APIKey = test.secret
			events := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), input)))
			passes, terminals := 0, 0
			for _, event := range events {
				if event.Kind == "native_pass" {
					passes++
				}
				if event.Kind == "completed" || event.Kind == "failed" {
					terminals++
					if event.Kind != test.kind || event.ErrorCode != test.code {
						t.Fatalf("terminal kind=%s code=%s; want %s %s", event.Kind, event.ErrorCode, test.kind, test.code)
					}
				}
			}
			if passes != test.passes || terminals != 1 {
				t.Fatalf("passes=%d terminals=%d; want %d and 1", passes, terminals, test.passes)
			}
		})
	}
}

func TestThreadControlSurvivesChunkAndEventBoundaries(t *testing.T) {
	t.Parallel()
	const secret = "example-fixture-secret"
	input := passOutput("凭据 "+secret, "complete")
	for split := 0; split <= len(input); split++ {
		var displayed strings.Builder
		at := &activeTurn{threadControlText: new(strings.Builder), secrets: []string{secret}, emit: func(event native.Event) error {
			data, err := json.Marshal(event)
			if err != nil {
				return err
			}
			var decoded native.Event
			if err := json.Unmarshal(data, &decoded); err != nil {
				return err
			}
			if decoded.Kind == "message" {
				displayed.WriteString(decoded.Text)
			}
			return nil
		}}
		for _, event := range []native.Event{
			{Kind: "message", Text: input[:split]}, {Kind: "usage"},
			{Kind: "message", Text: input[split:]}, {Kind: "native_pass"},
		} {
			if err := at.emitEvent(event); err != nil {
				t.Fatal(err)
			}
		}
		if status, waiting := threadPassSnapshot(at, false); status != "complete" || waiting {
			t.Fatalf("split=%d status=%q waiting=%t", split, status, waiting)
		}
		if strings.Contains(displayed.String(), secret) || displayed.String() != at.message.String() {
			t.Fatalf("split=%d leaked a credential or changed the display snapshot", split)
		}
	}
}

func TestThreadControlStopsCollectingAfterDeliveryFailure(t *testing.T) {
	t.Parallel()
	failure := errors.New("event delivery failed")
	at := &activeTurn{threadControlText: new(strings.Builder), emit: func(native.Event) error { return failure }}
	if err := at.emitEvent(native.Event{Kind: "message", Text: "before"}); !errors.Is(err, failure) {
		t.Fatal("expected original delivery failure")
	}
	if err := at.emitEvent(native.Event{Kind: "message", Text: "## Task status\ncomplete"}); !errors.Is(err, failure) {
		t.Fatal("delivery failure did not remain terminal")
	}
	if at.threadControlText.String() != "before" {
		t.Fatal("collected control text after delivery had already failed")
	}
}

func TestThreadControlDoesNotFallBackToDisplayText(t *testing.T) {
	t.Parallel()
	at := &activeTurn{}
	at.message.WriteString(passOutput("display only", "complete"))
	if status, _ := threadPassSnapshot(at, false); status != "" {
		t.Fatal("display text became the authority without original control text")
	}
}
