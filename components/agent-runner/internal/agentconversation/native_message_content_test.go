package agentconversation

import (
	"encoding/json"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

func contentCandidate(label string) json.RawMessage {
	return json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"summary","props":{"title":"结果","text":"` + label + `"}}}}`)
}

func contentTool(sequence uint64, id, label string) native.Event {
	return native.Event{Sequence: sequence, Kind: "tool", ToolID: id, Status: "completed", Data: encode(map[string]any{"uiArtifact": contentCandidate(label)})}
}

func startContentTurn(t *testing.T, s *Store, id string) api.Accept {
	t.Helper()
	q := fixture(id)
	if _, _, err := s.Accept(t.Context(), q, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	return q
}

func storedContentMessage(t *testing.T, s *Store, id string) api.Message {
	t.Helper()
	var raw []byte
	if err := s.db.QueryRowContext(t.Context(), `SELECT document FROM messages WHERE id=?`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var message api.Message
	if err := json.Unmarshal(raw, &message); err != nil {
		t.Fatal(err)
	}
	return message
}

func assertContentKinds(t *testing.T, message api.Message, kinds ...string) {
	t.Helper()
	var actual []string
	for _, part := range message.Content {
		actual = append(actual, part.Type)
	}
	if strings.Join(actual, ",") != strings.Join(kinds, ",") {
		t.Fatalf("message body kinds=%v want=%v: %+v", actual, kinds, message)
	}
}

func TestNativeMessageContentPersistsLiveAndReplaysOneOrderedBody(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "content-live")
	batch := []native.Event{{Sequence: 1, Kind: "message", Text: "说明"}, contentTool(2, "show", "指标")}
	appendBatch := func(frames ...native.Event) {
		t.Helper()
		if err := s.AppendNativeBatch(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, frames); err != nil {
			t.Fatal(err)
		}
	}
	appendBatch(batch...)
	live := storedContentMessage(t, s, q.Turn.ID+"-reply")
	assertContentKinds(t, live, "text", "ui")
	if live.ContentRevision != 1 || live.Text != "说明" {
		t.Fatalf("live message=%+v", live)
	}
	appendBatch(batch...)
	if replay := storedContentMessage(t, s, live.ID); replay.ContentRevision != live.ContentRevision {
		t.Fatalf("duplicate native frames changed message: %+v", replay)
	}
	appendBatch(native.Event{Sequence: 3, Kind: "message", Text: "结论"}, contentTool(4, "show", "指标"))
	appendBatch(native.Event{Sequence: 5, Kind: "completed", Text: "说明结论"})
	final := storedContentMessage(t, s, live.ID)
	assertContentKinds(t, final, "text", "ui", "text")
	if final.ContentRevision != 2 || final.Content[1].Revision != 1 || final.Text != "说明结论" {
		t.Fatalf("final body=%+v", final)
	}
	detail, err := s.Detail(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID)
	if err != nil || len(detail.Messages) != 2 {
		t.Fatalf("history=%+v err=%v", detail, err)
	}
	var snapshot api.Message
	for _, event := range detail.Events {
		if event.Type != "message.updated" {
			continue
		}
		var update struct {
			Message api.Message `json:"message"`
		}
		if err = json.Unmarshal(event.Data, &update); err != nil {
			t.Fatal(err)
		}
		snapshot = update.Message
	}
	if digest(snapshot) != digest(final) || digest(detail.Messages[1]) != digest(final) {
		t.Fatalf("SSE and history differ: snapshot=%+v stored=%+v", snapshot, final)
	}
}

func TestNativeMessageContentUIOnlyKeepsStableMessageAndInvalidResultsStayInTools(t *testing.T) {
	t.Parallel()
	for name, valid := range map[string]bool{"valid": true, "invalid": false} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			q := startContentTurn(t, s, "content-only")
			frame := contentTool(1, "show", "仅UI")
			if !valid {
				frame.Data = json.RawMessage(`{"uiArtifact":{"schemaVersion":"other/1"}}`)
			}
			if err := s.AppendNativeBatch(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, []native.Event{frame, {Sequence: 2, Kind: "completed"}}); err != nil {
				t.Fatal(err)
			}
			message := storedContentMessage(t, s, q.Turn.ID+"-reply")
			if valid {
				assertContentKinds(t, message, "ui")
				if message.Text != "" {
					t.Fatalf("UI-only reply invented a text placeholder: %+v", message)
				}
			} else {
				assertContentKinds(t, message, "text")
			}
		})
	}
}

func TestNativeMessageContentSeparatesInternalUIAndDeliveredInput(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)
	if _, err := s.db.Exec(`UPDATE messages SET document=json_set(document,'$.role','system','$.action','project_thread_coordination') WHERE id=?`, root.MessageID); err != nil {
		t.Fatal(err)
	}
	a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "public-ui"), "public-ui")
	if err != nil {
		t.Fatal(err)
	}
	frames := []native.Event{contentTool(1, "private", "内部"), {Sequence: 2, Kind: "input", InputID: a.MainInput.ID, InputState: api.MainInputDelivered}, contentTool(3, "private", "迟到内部更新"), contentTool(4, "public", "公开"), {Sequence: 5, Kind: "input", InputID: a.MainInput.ID, InputState: api.MainInputDelivered}, {Sequence: 6, Kind: "completed"}}
	if err = s.AppendNativeBatch(t.Context(), c.WorkspaceID, c.ID, root.ID, frames); err != nil {
		t.Fatal(err)
	}
	private := storedContentMessage(t, s, root.ID+"-reply")
	public := storedContentMessage(t, s, nativeSegmentID(root.ID, a.MainInput.ID))
	assertContentKinds(t, private, "ui")
	assertContentKinds(t, public, "ui")
	if private.Action != projectThreadCoordinationAction || private.Content[0].ToolCallID != "private" || public.Action != "main_input_reply" || public.Content[0].ToolCallID != "public" || public.InputID != a.MainInput.ID {
		t.Fatalf("wrong body ownership private=%+v public=%+v", private, public)
	}
}

func TestNativeMessageContentUpgradeReusesLegacySegmentIDs(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)
	a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "upgrade-a"), "upgrade-a")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "upgrade-b"), "upgrade-b")
	if err != nil {
		t.Fatal(err)
	}
	frames := []native.Event{contentTool(1, "root-ui", "原段"), {Sequence: 2, Kind: "input", InputID: a.MainInput.ID, InputState: api.MainInputDelivered}, contentTool(3, "a-ui", "A段"), {Sequence: 4, Kind: "input", InputID: b.MainInput.ID, InputState: api.MainInputDelivered}}
	if err = s.AppendNativeBatch(t.Context(), c.WorkspaceID, c.ID, root.ID, frames); err != nil {
		t.Fatal(err)
	}
	legacyRoot, legacyA := "main-segment-"+digest([]string{root.ID, a.MainInput.ID}), "main-segment-"+digest([]string{root.ID, b.MainInput.ID})
	for oldID, legacyID := range map[string]string{root.ID + "-reply": legacyRoot, nativeSegmentID(root.ID, a.MainInput.ID): legacyA} {
		if _, err = s.db.Exec(`UPDATE messages SET id=?,document=json_remove(json_set(document,'$.id',?),'$.content','$.contentRevision') WHERE id=?`, legacyID, legacyID, oldID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.db.Exec(`DELETE FROM events WHERE json_extract(document,'$.type')='message.updated'`); err != nil {
		t.Fatal(err)
	}
	before, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || before.Messages[1].ID != legacyRoot || before.Messages[3].ID != legacyA {
		t.Fatalf("legacy IDs changed: %+v %v", before, err)
	}
	assertContentKinds(t, before.Messages[1], "ui")
	assertContentKinds(t, before.Messages[3], "ui")
	if err = s.AppendNativeBatch(t.Context(), c.WorkspaceID, c.ID, root.ID, []native.Event{contentTool(5, "b-ui", "B段"), {Sequence: 6, Kind: "completed"}}); err != nil {
		t.Fatal(err)
	}
	after, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || len(after.Messages) != 6 || after.Messages[1].ID != legacyRoot || after.Messages[3].ID != legacyA || after.Messages[5].ID != nativeSegmentID(root.ID, b.MainInput.ID) {
		t.Fatalf("upgrade duplicated or overwrote a segment: %+v %v", after, err)
	}
}

func TestNativeMessageContentLegacyLiveProjectionDoesNotWriteUntilNextFrame(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "legacy-live")
	if err := s.AppendNative(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, contentTool(1, "show", "旧运行")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM messages WHERE id=?`, q.Turn.ID+"-reply"); err != nil {
		t.Fatal(err)
	}
	detail, err := s.Detail(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID)
	if err != nil || len(detail.Messages) != 2 || detail.Messages[1].ContentRevision != 0 {
		t.Fatalf("legacy live body=%+v %v", detail, err)
	}
	assertContentKinds(t, detail.Messages[1], "ui")
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM messages WHERE id=?`, q.Turn.ID+"-reply").Scan(&count); err != nil || count != 0 {
		t.Fatalf("read wrote a legacy projection: count=%d %v", count, err)
	}
	if err = s.AppendNative(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, native.Event{Sequence: 2, Kind: "message", Text: "新结论"}); err != nil {
		t.Fatal(err)
	}
	current := storedContentMessage(t, s, q.Turn.ID+"-reply")
	assertContentKinds(t, current, "ui", "text")
	if current.ContentRevision != 1 {
		t.Fatalf("first real write did not supersede the legacy snapshot: %+v", current)
	}
}

func TestNativeMessageContentFinalPassReplacesIncompleteSummary(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "last-pass")
	frames := []native.Event{{Sequence: 1, Kind: "message", Text: "未完成"}, contentTool(2, "old-ui", "旧"), {Sequence: 3, Kind: "native_pass"}, {Sequence: 4, Kind: "message", Text: "最终"}, contentTool(5, "new-ui", "新"), {Sequence: 6, Kind: "native_pass"}, {Sequence: 7, Kind: "completed", Text: "最终"}}
	if err := s.AppendNativeBatch(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, frames); err != nil {
		t.Fatal(err)
	}
	message := storedContentMessage(t, s, q.Turn.ID+"-reply")
	assertContentKinds(t, message, "text", "ui")
	if message.Text != "最终" || message.Content[1].ToolCallID != "new-ui" {
		t.Fatalf("incomplete pass became the delivery: %+v", message)
	}
}

func TestLegacyMessageContentRetainsCatalogAndRejectsUnknownInputAttribution(t *testing.T) {
	t.Parallel()
	frame := contentTool(1, "timeline", "目录")
	frame.Data = json.RawMessage(`{"uiArtifact":{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Timeline","key":"timeline","props":{"items":[]}}}}}`)
	message := api.Message{Role: "assistant", Text: "结论", NativeSequence: 1}
	parts := legacyMessageParts(message, []native.Event{frame})
	if len(parts) != 2 || parts[0].Type != contentv1.UIPart {
		t.Fatalf("existing catalog result disappeared: %+v", parts)
	}
	message.InputID = "unproven"
	if parts = legacyMessageParts(message, []native.Event{frame}); len(parts) != 1 || parts[0].Type != contentv1.TextPart {
		t.Fatalf("UI acquired an unproven input owner: %+v", parts)
	}
}

func TestNativeMessageContentRemovalPublishesExplicitEmptyBody(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "clear-ui")
	if err := s.AppendNative(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, contentTool(1, "show", "临时")); err != nil {
		t.Fatal(err)
	}
	before := storedContentMessage(t, s, q.Turn.ID+"-reply")
	if err := s.AppendNative(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, native.Event{Sequence: 2, Kind: "tool", ToolID: "show", Status: "failed"}); err != nil {
		t.Fatal(err)
	}
	after := storedContentMessage(t, s, before.ID)
	if after.Content == nil || len(after.Content) != 0 || after.ContentRevision != before.ContentRevision+1 {
		t.Fatalf("removed UI did not clear the formal message: %+v", after)
	}
	detail, err := s.Detail(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID)
	if err != nil || detail.Messages[1].Content == nil || len(detail.Messages[1].Content) != 0 {
		t.Fatalf("history reconstructed cleared UI: %+v %v", detail, err)
	}
}
