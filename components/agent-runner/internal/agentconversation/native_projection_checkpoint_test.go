package agentconversation

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func checkpointSequence(t *testing.T, s *Store, turn string) uint64 {
	t.Helper()
	var raw []byte
	if err := s.db.QueryRow(`SELECT document FROM native_projections WHERE turn=?`, turn).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var saved nativeProjectionCheckpoint
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	return saved.Sequence
}

func TestNativeProjectionCheckpointRollbackRestartAndPassBoundary(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	q := startContentTurn(t, s, "projection-resume")
	appendFrames := func(frames ...native.Event) error {
		return s.AppendNativeBatch(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, frames)
	}
	if err := appendFrames(native.Event{Sequence: 1, Kind: "message", Text: "旧一轮"}, contentTool(2, "first", "第一次"), native.Event{Sequence: 3, Kind: "native_pass"}); err != nil {
		t.Fatal(err)
	}
	if err := appendFrames(native.Event{Sequence: 4, Kind: "message", Text: "应回滚"}, native.Event{Sequence: 6, Kind: "message", Text: "序号间隙"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("gap=%v", err)
	}
	if got := checkpointSequence(t, s, q.Turn.ID); got != 3 {
		t.Fatalf("rollback advanced checkpoint to %d", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	removeSQLiteProjection(t, root)
	s = openJournalStore(t, root)
	if err := appendFrames(native.Event{Sequence: 4, Kind: "message", Text: "新一轮"}, contentTool(5, "second", "第二次")); err != nil {
		t.Fatal(err)
	}
	if err := appendFrames(contentTool(6, "second", "更新"), native.Event{Sequence: 7, Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	message := storedContentMessage(t, s, q.Turn.ID+"-reply")
	if message.Text != "新一轮" || len(message.Content) != 2 || message.Content[1].ToolCallID != "second" || message.Content[1].Revision != 2 {
		t.Fatalf("restored projection=%+v", message)
	}
	if got := checkpointSequence(t, s, q.Turn.ID); got != 7 {
		t.Fatal(got)
	}
}

func TestNativeProjectionCheckpointPreservesInputAndToolOwnerAcrossBatches(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, turn := mainInputFixture(t, s)
	a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "checkpoint-input"), "checkpoint-input")
	if err != nil {
		t.Fatal(err)
	}
	appendFrames := func(frames ...native.Event) {
		t.Helper()
		if err := s.AppendNativeBatch(t.Context(), c.WorkspaceID, c.ID, turn.ID, frames); err != nil {
			t.Fatal(err)
		}
	}
	appendFrames(contentTool(1, "private", "内部"))
	appendFrames(native.Event{Sequence: 2, Kind: "input", InputID: a.MainInput.ID, InputState: api.MainInputDelivered})
	appendFrames(contentTool(3, "private", "迟到"), contentTool(4, "public", "公开"))
	appendFrames(native.Event{Sequence: 5, Kind: "input", InputID: a.MainInput.ID, InputState: api.MainInputDelivered}, native.Event{Sequence: 6, Kind: "message", Text: "公开文字"})
	message := storedContentMessage(t, s, nativeSegmentID(turn.ID, a.MainInput.ID))
	if len(message.Content) != 2 || message.Content[0].ToolCallID != "public" || message.Text != "公开文字" {
		t.Fatalf("ownership changed: %+v", message)
	}
	before := message
	appendFrames(native.Event{Sequence: 5, Kind: "input", InputID: a.MainInput.ID, InputState: api.MainInputDelivered}, native.Event{Sequence: 6, Kind: "message", Text: "公开文字"})
	if !reflect.DeepEqual(before, storedContentMessage(t, s, message.ID)) {
		t.Fatal("duplicate frames changed projection")
	}
}

func TestNativeProjectionCatchesUpStaleCheckpointAfterOlderWriter(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "stale-checkpoint")
	if err := s.AppendNative(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, native.Event{Sequence: 1, Kind: "message", Text: "旧输出"}); err != nil {
		t.Fatal(err)
	}
	var checkpoint []byte
	if err := s.db.QueryRow(`SELECT document FROM native_projections WHERE turn=?`, q.Turn.ID).Scan(&checkpoint); err != nil {
		t.Fatal(err)
	}
	frames := []native.Event{{Sequence: 2, Kind: "native_pass"}, {Sequence: 3, Kind: "message", Text: "新输出"}}
	if err := s.AppendNativeBatch(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, frames); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE native_projections SET document=? WHERE turn=?`, checkpoint, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendNative(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, native.Event{Sequence: 4, Kind: "message", Text: "继续"}); err != nil {
		t.Fatal(err)
	}
	if message := storedContentMessage(t, s, q.Turn.ID+"-reply"); message.Text != "新输出继续" {
		t.Fatalf("stale checkpoint missed suffix: %+v", message)
	}
	if got := checkpointSequence(t, s, q.Turn.ID); got != 4 {
		t.Fatal(got)
	}
}
