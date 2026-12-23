package agentsession

import (
	"encoding/json"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

func completedParts(t *testing.T, event native.Event) []contentv1.Part {
	t.Helper()
	var data struct {
		Content []contentv1.Part `json:"content"`
	}
	if err := json.Unmarshal(event.Data, &data); err != nil {
		t.Fatal(err)
	}
	return data.Content
}

func TestNativeCompletedContentPreservesOrderedSanitizedBody(t *testing.T) {
	t.Parallel()
	var events []native.Event
	active := &activeTurn{captureCompletedContent: true, secrets: []string{"private-token"}, emit: func(event native.Event) error { events = append(events, event); return nil }}
	tool := native.Event{Kind: "tool", ToolID: "show", Status: "completed", Data: json.RawMessage(`{"uiArtifact":{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"summary","props":{"title":"结果","text":"private-token"}}}}}`)}
	for _, event := range []native.Event{{Kind: "message", Text: "说明"}, tool, tool, {Kind: "message", Text: "结论"}, {Kind: "completed", Data: json.RawMessage(`{"receipt":"retained"}`)}} {
		if err := active.emitEvent(event); err != nil {
			t.Fatal(err)
		}
	}
	terminal := events[len(events)-1]
	parts := completedParts(t, terminal)
	if len(parts) != 3 || parts[0].Type != "text" || parts[1].Type != "ui" || parts[2].Type != "text" || parts[1].Revision != 1 || chatcontent.Text(parts) != terminal.Text {
		t.Fatalf("completed body differs from streamed content: %+v", terminal)
	}
	if strings.Contains(string(terminal.Data), "private-token") || !strings.Contains(string(terminal.Data), "[REDACTED]") || !strings.Contains(string(terminal.Data), "retained") {
		t.Fatalf("completed content lost redaction or existing metadata: %s", terminal.Data)
	}
}

func TestNativeCompletedContentSupportsUIOnlyAndInvalidation(t *testing.T) {
	t.Parallel()
	for _, invalidate := range []bool{false, true} {
		var events []native.Event
		active := &activeTurn{captureCompletedContent: true, emit: func(event native.Event) error { events = append(events, event); return nil }}
		tool := native.Event{Kind: "tool", ToolID: "show", Status: "completed", Data: json.RawMessage(`{"uiArtifact":{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Metric","key":"metric","props":{"label":"数量","value":1}}}}}`)}
		if err := active.emitEvent(tool); err != nil {
			t.Fatal(err)
		}
		if invalidate {
			if err := active.emitEvent(native.Event{Kind: "tool", ToolID: "show", Status: "failed"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := active.emitEvent(native.Event{Kind: "completed"}); err != nil {
			t.Fatal(err)
		}
		terminal := events[len(events)-1]
		parts := completedParts(t, terminal)
		if terminal.Text != "" || invalidate && len(parts) != 0 || !invalidate && (len(parts) != 1 || parts[0].Type != "ui") {
			t.Fatalf("UI-only completion/invalidation: %+v", terminal)
		}
	}
}

func TestNativeMainStreamDoesNotDuplicateFormalContentInCompletedFrame(t *testing.T) {
	t.Parallel()
	var events []native.Event
	active := &activeTurn{emit: func(event native.Event) error { events = append(events, event); return nil }}
	for _, event := range []native.Event{{Kind: "message", Text: "完整正文"}, {Kind: "completed"}} {
		if err := active.emitEvent(event); err != nil {
			t.Fatal(err)
		}
	}
	terminal := events[len(events)-1]
	if terminal.Text != "完整正文" || len(terminal.Data) != 0 {
		t.Fatalf("main stream duplicated the producer-owned body: %+v", terminal)
	}
}
