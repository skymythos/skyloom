package agentconversation

import (
	"encoding/json"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestMessageOrdinalPropagatesAcrossAcceptEventsAndReads(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)

	detail, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || len(detail.Messages) != 1 || detail.Messages[0].Ordinal != 2 {
		t.Fatalf("detail initial ordinal=%+v err=%v", detail.Messages, err)
	}
	var acceptedPayload struct {
		Message api.Message `json:"message"`
	}
	if err = json.Unmarshal(detail.Events[0].Data, &acceptedPayload); err != nil || acceptedPayload.Message.ID != detail.Messages[0].ID || acceptedPayload.Message.Ordinal != 2 {
		t.Fatalf("turn.accepted missing user message with ordinal: payload=%s err=%v", string(detail.Events[0].Data), err)
	}

	busy, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "second"), "second")
	if err != nil || busy.Message.Ordinal != 4 || busy.MainInput == nil {
		t.Fatalf("busy main input ordinal=%+v err=%v", busy.Message, err)
	}
	var receivedPayload struct {
		ID      string      `json:"id"`
		Message api.Message `json:"message"`
	}
	if err = json.Unmarshal(busy.Events[0].Data, &receivedPayload); err != nil || receivedPayload.ID != busy.MainInput.ID || receivedPayload.Message.ID != busy.Message.ID || receivedPayload.Message.Ordinal != 4 {
		t.Fatalf("main.input.received missing receipt or message ordinal: payload=%s err=%v", string(busy.Events[0].Data), err)
	}

	if err = s.AppendNativeBatch(t.Context(), c.WorkspaceID, c.ID, root.ID, []native.Event{
		{Sequence: 1, Kind: "message", Text: "第一段助手回复"},
		{Sequence: 2, Kind: "input", InputID: busy.Message.ID, InputState: api.MainInputAccepted},
		{Sequence: 3, Kind: "input", InputID: busy.Message.ID, InputState: api.MainInputDelivered},
		{Sequence: 4, Kind: "message", Text: "第二段助手回复"},
		{Sequence: 5, Kind: "completed"},
	}); err != nil {
		t.Fatalf("append native batch: %v", err)
	}

	page, err := s.DetailPage(t.Context(), c.WorkspaceID, c.ID, api.HistoryQuery{Limit: 50})
	if err != nil {
		t.Fatalf("detail page: %v", err)
	}
	if len(page.Messages) != 4 {
		t.Fatalf("unexpected message count=%d: %+v", len(page.Messages), page.Messages)
	}
	wantOrdinals := []int64{2, 3, 4, 5}
	for i, msg := range page.Messages {
		if msg.Ordinal != wantOrdinals[i] {
			t.Fatalf("message[%d] (%s) ordinal=%d want=%d", i, msg.ID, msg.Ordinal, wantOrdinals[i])
		}
	}

	// 旧库无 ordinal JSON 的消息再次写入相同正文时不虚增 ContentRevision。
	if _, err = s.db.ExecContext(t.Context(), `UPDATE messages SET document=json_remove(document,'$.ordinal') WHERE id=?`, page.Messages[1].ID); err != nil {
		t.Fatal(err)
	}
	beforeRev := page.Messages[1].ContentRevision
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	replay := page.Messages[1]
	replay.Ordinal = 0
	if err = writeMessageUpdate(t.Context(), tx, &root, replay, replay.Ordinal, root.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	after := storedContentMessage(t, s, page.Messages[1].ID)
	if after.ContentRevision != beforeRev {
		t.Fatalf("legacy message without ordinal bumped revision: before=%d after=%d", beforeRev, after.ContentRevision)
	}
}

func TestQueuedTurnDeliveryReanchorsOrdinalAfterBusyTurnActivity(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)

	queuedAccept := mainInputCandidate(c, "queued-turn")
	queuedTurn, fresh, err := s.Accept(t.Context(), queuedAccept, "queued-turn")
	if err != nil || !fresh || queuedTurn.Message.Ordinal != 4 || queuedTurn.Message.DeliveredAt != nil {
		t.Fatalf("queued accept=%+v fresh=%v err=%v", queuedTurn.Message, fresh, err)
	}

	busy, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "busy-input"), "busy-input")
	if err != nil || busy.Message.Ordinal != 6 {
		t.Fatalf("busy accept=%+v err=%v", busy.Message, err)
	}

	if err = s.AppendNativeBatch(t.Context(), c.WorkspaceID, c.ID, root.ID, []native.Event{
		{Sequence: 1, Kind: "message", Text: "第一轮回复"},
		{Sequence: 2, Kind: "input", InputID: busy.Message.ID, InputState: api.MainInputAccepted},
		{Sequence: 3, Kind: "input", InputID: busy.Message.ID, InputState: api.MainInputDelivered},
		{Sequence: 4, Kind: "message", Text: "追加回复"},
		{Sequence: 5, Kind: "completed"},
	}); err != nil {
		t.Fatalf("complete root: %v", err)
	}

	if err = s.Start(t.Context(), c.WorkspaceID, c.ID, queuedTurn.Turn.ID); err != nil {
		t.Fatalf("start queued turn: %v", err)
	}
	if err = s.AppendNativeBatch(t.Context(), c.WorkspaceID, c.ID, queuedTurn.Turn.ID, []native.Event{
		{Sequence: 1, Kind: "message", Text: "第二轮回复"},
		{Sequence: 2, Kind: "completed"},
	}); err != nil {
		t.Fatalf("complete queued turn: %v", err)
	}

	page, err := s.DetailPage(t.Context(), c.WorkspaceID, c.ID, api.HistoryQuery{Limit: 50})
	if err != nil {
		t.Fatalf("detail page: %v", err)
	}
	if len(page.Messages) != 6 {
		t.Fatalf("expected 6 messages, got %d: %+v", len(page.Messages), page.Messages)
	}
	var prev int64
	for _, msg := range page.Messages {
		if msg.Ordinal <= prev {
			t.Fatalf("non-monotonic ordinal order: prev=%d msg=%+v", prev, msg)
		}
		prev = msg.Ordinal
	}
	if page.Messages[4].ID != queuedTurn.Message.ID || page.Messages[4].Ordinal <= 7 || page.Messages[5].Ordinal != page.Messages[4].Ordinal+1 {
		t.Fatalf("queued turn message not re-anchored after busy activity: %+v", page.Messages[4:])
	}

	evPage, err := s.EventHistory(t.Context(), c.WorkspaceID, c.ID, api.EventHistoryQuery{
		ThroughCursor: page.History.SnapshotCursor,
		TurnIDs:       []string{queuedTurn.Turn.ID},
		Limit:         10,
	})
	if err != nil {
		t.Fatalf("event history: %v", err)
	}
	var foundRunning bool
	for _, ev := range evPage.Events {
		if ev.Type != "turn.running" {
			continue
		}
		var payload struct {
			MessageID string      `json:"messageId"`
			Revision  uint64      `json:"revision"`
			Message   api.Message `json:"message"`
		}
		if err = json.Unmarshal(ev.Data, &payload); err != nil {
			t.Fatalf("unmarshal turn.running: %v", err)
		}
		if payload.MessageID != queuedTurn.Message.ID || payload.Revision != 2 || payload.Message.Ordinal != page.Messages[4].Ordinal || payload.Message.DeliveredAt == nil {
			t.Fatalf("turn.running missing re-anchored message: %+v", payload)
		}
		foundRunning = true
	}
	if !foundRunning {
		t.Fatal("missing turn.running event for queued turn")
	}
}
