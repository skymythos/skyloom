package agentconversation

import (
	"errors"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestDetailPageLocatesTurnSourceWithinConversation(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "turn-location")
	seedHistoryMessages(t, s, q, 120)
	page, err := s.DetailPage(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, api.HistoryQuery{TurnID: q.Turn.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.History.PageMessageIDs) != 1 || page.History.PageMessageIDs[0] != q.Message.ID || !page.History.HasNewerMessages || page.History.HasOlderMessages {
		t.Fatalf("turn source window=%+v", page.History)
	}
	other := startContentTurn(t, s, "foreign-turn-location")
	for _, turn := range []string{"missing", other.Turn.ID} {
		if _, err = s.DetailPage(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, api.HistoryQuery{TurnID: turn}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("foreign/missing turn resolved: %s %v", turn, err)
		}
	}
	if _, err = s.DetailPage(t.Context(), "foreign", q.Conversation.ID, api.HistoryQuery{TurnID: q.Turn.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign workspace turn resolved: %v", err)
	}
}

func TestDetailPageLocatesRetryTurnAndKeepsRetryChain(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	source := failedSource(t, s, "retry-location", fixture("retry-location"))
	firstRetry, fresh, err := s.Accept(t.Context(), retryFixture(source, "retry-location-1"), "retry-location-1")
	if err != nil || !fresh {
		t.Fatalf("first retry fresh=%v err=%v", fresh, err)
	}
	if err = s.FailInterrupted(t.Context(), source.Conversation.WorkspaceID, source.Conversation.ID, firstRetry.Turn.ID); err != nil {
		t.Fatal(err)
	}
	later := fixture("retry-location-later")
	later.CreateConversation = false
	later.Conversation = source.Conversation
	later.Message.ConversationID, later.Turn.ConversationID = source.Conversation.ID, source.Conversation.ID
	laterTurn := failedSource(t, s, "retry-location-later", later)

	page, err := s.DetailPage(t.Context(), source.Conversation.WorkspaceID, source.Conversation.ID, api.HistoryQuery{TurnID: firstRetry.Turn.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Turns) != 2 || page.Turns[0].ID != source.Turn.ID || page.Turns[1].ID != firstRetry.Turn.ID {
		t.Fatalf("located retry page turns=%+v, want [%s %s] without %s", page.Turns, source.Turn.ID, firstRetry.Turn.ID, laterTurn.Turn.ID)
	}
	if len(page.Messages) != 1 || page.Messages[0].ID != source.Message.ID || !page.History.HasNewerMessages {
		t.Fatalf("located retry page messages=%+v history=%+v", page.Messages, page.History)
	}
}
