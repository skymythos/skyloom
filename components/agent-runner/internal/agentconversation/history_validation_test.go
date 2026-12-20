package agentconversation

import (
	"errors"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestHistoryQueriesRejectAmbiguousBoundsAndInvalidFilters(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	for _, query := range []api.HistoryQuery{
		{Limit: -1}, {Limit: 201}, {Before: &api.MessageCursor{ID: "message"}, MessageID: "message"},
		{Before: &api.MessageCursor{ID: "message", Ordinal: -1}}, {Before: &api.MessageCursor{}}, {MessageID: strings.Repeat("x", 300)},
		{TurnID: strings.Repeat("x", 300)}, {TurnID: "turn", MessageID: "message"}, {TurnID: "turn", Before: &api.MessageCursor{ID: "message"}},
	} {
		if _, err := s.DetailPage(t.Context(), "workspace", "conversation", query); !errors.Is(err, ErrInvalid) {
			t.Fatalf("history query accepted %+v: %v", query, err)
		}
	}
	for _, query := range []api.EventHistoryQuery{
		{Limit: -1}, {Limit: 257}, {AfterCursor: 2, ThroughCursor: 1}, {TurnIDs: []string{}},
		{TurnIDs: []string{""}}, {TurnIDs: []string{"same", "same"}}, {TurnIDs: make([]string, 201)},
	} {
		if _, err := s.EventHistory(t.Context(), "workspace", "conversation", query); !errors.Is(err, ErrInvalid) {
			t.Fatalf("event query accepted %+v: %v", query, err)
		}
	}
}

func TestNativeProjectionRejectsCorruptCheckpointWithoutPartialAppend(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "invalid-checkpoint")
	first := native.Event{Sequence: 1, Kind: "message", Text: "已提交"}
	if err := s.AppendNative(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, first); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := s.db.QueryRow(`SELECT document FROM native_projections WHERE turn=?`, q.Turn.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"$.version", "$.sequence", "$.content.version"} {
		if _, err := s.db.Exec(`UPDATE native_projections SET document=json_set(?,?,999) WHERE turn=?`, raw, path, q.Turn.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.AppendNative(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, native.Event{Sequence: 2, Kind: "message", Text: "不可见"}); err == nil {
			t.Fatalf("corrupt checkpoint %s accepted", path)
		}
		message := storedContentMessage(t, s, q.Turn.ID+"-reply")
		if message.Text != "已提交" {
			t.Fatalf("failed checkpoint advanced body: %s", message.Text)
		}
	}
}
