package agentconversation

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestNativeFormalMessageSupportsEightCompleteUIResultsBeyondRawFrameLimit(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "content-budget")
	var children []any
	for index := range 24 {
		children = append(children, map[string]any{"component": "Summary", "key": fmt.Sprintf("summary-%d", index), "props": map[string]any{"title": "结果", "text": strings.Repeat("x", 2000)}})
	}
	candidate := json.RawMessage(encode(map[string]any{"schemaVersion": "fusion.ui/1", "catalogVersion": "fusion.console/1", "spec": map[string]any{"root": map[string]any{"component": "Stack", "key": "root", "children": children}}}))
	var frames []native.Event
	for index := range 8 {
		frames = append(frames, native.Event{Sequence: uint64(index + 1), Kind: "tool", ToolID: fmt.Sprintf("show-%d", index), Status: "completed", Data: encode(map[string]any{"uiArtifact": candidate})})
	}
	frames = append(frames, native.Event{Sequence: 9, Kind: "completed"})
	if err := s.AppendNativeBatch(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, frames); err != nil {
		t.Fatal(err)
	}
	message := storedContentMessage(t, s, q.Turn.ID+"-reply")
	if len(message.Content) != 8 || message.Text != "" {
		t.Fatalf("full UI body was truncated: %+v", message)
	}
	detail, err := s.Detail(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range detail.Events {
		if event.Type == "message.updated" && len(event.Data) > 256<<10 {
			return
		}
	}
	t.Fatal("formal message event did not retain all UI results beyond the raw-frame budget")
}

func TestNativeMessageContentSparseToolUpdatePreservesUIAndExplicitOutputClearsIt(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "content-invalidation")
	appendFrame := func(frame native.Event) {
		t.Helper()
		if err := s.AppendNative(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, frame); err != nil {
			t.Fatal(err)
		}
	}
	appendFrame(contentTool(1, "show", "原始UI"))
	initial := storedContentMessage(t, s, q.Turn.ID+"-reply")
	appendFrame(native.Event{Sequence: 2, Kind: "tool", ToolID: "show", Status: "completed"})
	sparse := storedContentMessage(t, s, initial.ID)
	if len(sparse.Content) != 1 || sparse.ContentRevision != initial.ContentRevision {
		t.Fatalf("sparse snapshot changed the formal UI: %+v", sparse)
	}
	appendFrame(native.Event{Sequence: 3, Kind: "tool", ToolID: "show", Status: "completed", Data: encode(map[string]any{"content": "工具已返回普通结果"})})
	cleared := storedContentMessage(t, s, initial.ID)
	if cleared.Content == nil || len(cleared.Content) != 0 || cleared.ContentRevision != initial.ContentRevision+1 {
		t.Fatalf("explicit replacement retained stale UI: %+v", cleared)
	}
}
