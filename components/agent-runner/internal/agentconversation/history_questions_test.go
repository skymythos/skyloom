package agentconversation

import (
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

func TestDetailPageKeepsPendingOldQuestionParentAndRestoresLegacyTimeout(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	question := createQuestionFixture(t, s, "question-history", nil)
	q := fixture(question.ConversationID)
	seedHistoryMessages(t, s, q, 120)
	if _, err := s.db.Exec(`UPDATE turns SET status='succeeded',document=json_set(document,'$.status','succeeded') WHERE id=?`, question.ParentTurnID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE user_questions SET state='timed_out',wait_state='returned',document=json_set(document,'$.state','timed_out','$.waitState','returned') WHERE id=?`, question.ID); err != nil {
		t.Fatal(err)
	}
	page, err := s.DetailPage(t.Context(), question.WorkspaceID, question.ConversationID, api.HistoryQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Questions) != 1 || page.Questions[0].State != uq.StatePending || page.Questions[0].WaitState != uq.WaitInterrupted {
		t.Fatalf("legacy pending question lost: %+v", page.Questions)
	}
	if len(page.Turns) != 1 || page.Turns[0].ID != question.ParentTurnID || page.Turns[0].Status != "succeeded" {
		t.Fatalf("old question lost parent turn: %+v", page.Turns)
	}
	if page.Messages[0].ID != q.Message.ID || page.History.NextBefore.ID == q.Message.ID {
		t.Fatal("question source missing or polluted history cursor")
	}
	before := s.stateChanges.subscribe()
	if _, err = s.DetailPage(t.Context(), question.WorkspaceID, question.ConversationID, api.HistoryQuery{Limit: 10}); err != nil {
		t.Fatal(err)
	}
	assertNoStateWake(t, before)
}
