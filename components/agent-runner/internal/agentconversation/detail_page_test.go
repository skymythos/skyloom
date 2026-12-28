package agentconversation

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

func seedHistoryMessages(t *testing.T, s *Store, q api.Accept, count int) {
	t.Helper()
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.Exec(`UPDATE messages SET ordinal=0 WHERE id=?`, q.Message.ID); err != nil {
		t.Fatal(err)
	}
	for i := range count {
		m := api.Message{ID: fmt.Sprintf("history-%03d", i), ConversationID: q.Conversation.ID, Role: "user", Text: fmt.Sprint(i), CreatedAt: q.Message.CreatedAt}
		if _, err = tx.Exec(`INSERT INTO messages(id,conversation,ordinal,document) VALUES(?,?,?,?)`, m.ID, m.ConversationID, i/2+1, encode(m)); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestDetailPageHasStableCursorAndKeepsOldActiveSource(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "paged")
	seedHistoryMessages(t, s, q, 120)
	query, seen := api.HistoryQuery{Limit: 10}, map[string]bool{}
	for pageIndex := 0; ; pageIndex++ {
		page, err := s.DetailPage(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, query)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Messages) > 11 || len(page.Turns) != 1 || page.Turns[0].Status != "running" || page.Messages[0].ID != q.Message.ID {
			t.Fatalf("unbounded page or missing active source: %+v", page)
		}
		if page.History == nil || page.History.Version != 1 || page.History.EventsComplete || len(page.Events) != 0 || page.History.SourceEpoch == "" || page.History.SourceEpoch != s.sourceEpoch {
			t.Fatalf("page claimed complete event history or missing sourceEpoch: %+v", page.History)
		}
		if pageIndex == 0 && (page.History.HasNewerMessages || len(page.History.PageMessageIDs) != 10) {
			t.Fatalf("latest history metadata=%+v", page.History)
		}
		for _, message := range page.Messages {
			if !strings.HasPrefix(message.ID, "history-") {
				continue
			}
			if seen[message.ID] {
				t.Fatalf("history item repeated across cursors: %s", message.ID)
			}
			seen[message.ID] = true
		}
		if !page.History.HasOlderMessages {
			if page.History.NextBefore != nil {
				t.Fatal("terminal page retained cursor")
			}
			break
		}
		if pageIndex > 20 || page.History.NextBefore == nil || page.History.NextBefore.ID == q.Message.ID {
			t.Fatal("cursor did not advance through history independently of active source")
		}
		query.Before = page.History.NextBefore
	}
	if len(seen) != 120 {
		t.Fatalf("paged %d of 120 messages", len(seen))
	}
	full, err := s.Detail(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID)
	if err != nil || len(full.Messages) != 121 || full.History != nil {
		t.Fatalf("legacy get changed: %+v %v", full, err)
	}
}

func TestDetailPageLocatesMessageAndAcceptsOneLargeCompleteMessage(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "located-page")
	seedHistoryMessages(t, s, q, 120)
	page, err := s.DetailPage(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, api.HistoryQuery{Limit: 10, MessageID: "history-055"})
	if err != nil || page.Messages[len(page.Messages)-1].ID != "history-055" || page.History.NextBefore.ID != "history-046" || !page.History.HasNewerMessages || len(page.History.PageMessageIDs) != 10 {
		t.Fatalf("located page: %+v %v", page, err)
	}
	large := api.Message{ID: "large-message", ConversationID: q.Conversation.ID, Role: "assistant", Text: strings.Repeat("x", historyPageBytes+1)}
	if _, err = s.db.Exec(`INSERT INTO messages(id,conversation,ordinal,document) VALUES(?,?,999,?)`, large.ID, large.ConversationID, encode(large)); err != nil {
		t.Fatal(err)
	}
	page, err = s.DetailPage(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, api.HistoryQuery{})
	if err != nil || len(page.Messages) != 2 || page.Messages[1].Text != large.Text || !page.History.HasOlderMessages || page.History.NextBefore.ID != large.ID {
		t.Fatalf("large message truncated or lost next cursor: len=%d %v", len(page.Messages), err)
	}
	if _, err = s.DetailPage(t.Context(), "foreign", q.Conversation.ID, api.HistoryQuery{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign scope: %v", err)
	}
	if _, err = s.DetailPage(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, api.HistoryQuery{MessageID: "missing"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing message: %v", err)
	}
}

func TestEventHistoryUsesFixedSnapshotAndFilteredContinuation(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "event-page")
	page, err := s.DetailPage(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, api.HistoryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	query := api.EventHistoryQuery{ThroughCursor: page.History.SnapshotCursor, Limit: 1, TurnIDs: []string{q.Turn.ID}}
	first, err := s.EventHistory(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, query)
	if err != nil || !first.HasMore || first.NextCursor == nil || len(first.Events) != 1 {
		t.Fatalf("first event page=%+v %v", first, err)
	}
	if err = s.AppendNative(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, native.Event{Sequence: 1, Kind: "message", Text: "快照之后"}); err != nil {
		t.Fatal(err)
	}
	query.AfterCursor = *first.NextCursor
	last, err := s.EventHistory(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, query)
	if err != nil || last.HasMore || last.NextCursor != nil || len(last.Events) != 1 || last.Events[0].Cursor > query.ThroughCursor {
		t.Fatalf("snapshot chased live output: %+v %v", last, err)
	}
	query.AfterCursor, query.TurnIDs = 0, []string{"unmatched-turn"}
	empty, err := s.EventHistory(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, query)
	if err != nil || empty.HasMore || empty.NextCursor != nil || len(empty.Events) != 0 {
		t.Fatalf("unmatched filter loops: %+v %v", empty, err)
	}
	query.TurnIDs = []string{}
	if _, err = s.EventHistory(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, query); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	query.TurnIDs, query.ThroughCursor = nil, ^uint64(0)
	if _, err = s.EventHistory(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, query); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestConversationStateOperationOmitsEventsAndSkillFileBlobsWhilePreservingDerivedState(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("state-op")
	q.Turn.Instructions = &api.InstructionSnapshot{
		Sources: []api.InstructionSource{{
			Kind:    "system_skill",
			ID:      "skill-heavy",
			Name:    "Heavy Skill",
			Version: "v1",
			Content: "summary",
			Enabled: true,
			Files:   []api.InstructionFile{{Path: "SKILL.md", Content: []byte(strings.Repeat("S", 4096))}},
		}},
	}
	if _, _, err := s.Accept(t.Context(), q, "state-op"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	for seq := uint64(1); seq <= 5; seq++ {
		if err := s.AppendNative(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, native.Event{Sequence: seq, Kind: "message", Text: "chunk"}); err != nil {
			t.Fatal(err)
		}
	}
	server, err := NewServer(t.Context(), s, 7, localRunner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	callCtx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	reply, err := server.Call(callCtx, &api.Request{Operation: api.OperationConversationState, WorkspaceID: q.Conversation.WorkspaceID, ConversationID: q.Conversation.ID})
	if err != nil || reply.Error != "" {
		t.Fatalf("conversation.state failed: %+v %v", reply, err)
	}
	var stateDetail api.Detail
	if err = json.Unmarshal(reply.Data, &stateDetail); err != nil {
		t.Fatal(err)
	}
	if len(stateDetail.Events) != 0 {
		t.Fatalf("conversation.state unexpectedly returned %d events", len(stateDetail.Events))
	}
	if len(stateDetail.Turns) != 1 || stateDetail.Turns[0].Instructions == nil || len(stateDetail.Turns[0].Instructions.Sources) != 1 {
		t.Fatalf("conversation.state lost turn instructions metadata: %+v", stateDetail.Turns)
	}
	if len(stateDetail.Turns[0].Instructions.Sources[0].Files) != 0 {
		t.Fatalf("conversation.state leaked embedded instruction file blobs: %d", len(stateDetail.Turns[0].Instructions.Sources[0].Files))
	}
	fullDetail, err := s.Detail(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(fullDetail.Events) < 6 {
		t.Fatalf("full Detail lost events: %d", len(fullDetail.Events))
	}
	if len(fullDetail.Turns[0].Instructions.Sources[0].Files) != 1 {
		t.Fatalf("full Detail lost persisted instruction file blobs: %+v", fullDetail.Turns[0].Instructions)
	}
	if stateDetail.Conversation.ExecutionState != fullDetail.Conversation.ExecutionState || stateDetail.Conversation.RunningTurnCount != fullDetail.Conversation.RunningTurnCount || len(stateDetail.Messages) != len(fullDetail.Messages) {
		t.Fatalf("derived conversation state mismatch: state=%+v full=%+v", stateDetail.Conversation, fullDetail.Conversation)
	}
	prepared, err := server.prepareClaimedRequest(t.Context(), native.RunRequest{WorkspaceID: q.Conversation.WorkspaceID, ConversationID: q.Conversation.ID, TurnID: q.Turn.ID, ActionMode: "automatic"})
	if err != nil || prepared.Prompt != q.Turn.Text {
		t.Fatalf("prepareClaimedRequest failed: %+v %v", prepared, err)
	}
}
