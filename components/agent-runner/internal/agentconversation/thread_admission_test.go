package agentconversation

import (
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
)

// 封闭稳定请求键后迟到提交不能通过；已受理键仍可幂等查询原执行。
func TestThreadAdmissionClosureFencesLateAccept(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "admission")), 1)
	q := api.Request{Operation: "project.thread.admission.close", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "late", Value: encode(map[string]any{"workItemId": th.WorkItemID, "operationRevision": 1})}
	if _, err := s.ThreadOperation(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Accept(t.Context(), managedThreadAcceptance(t, s, th, "late"), "late"); !errors.Is(err, ErrConflict) {
		t.Fatalf("late accepted=%v", err)
	}
	input := managedThreadAcceptance(t, s, th, "existing")
	accepted, _, err := s.Accept(t.Context(), input, "existing")
	if err != nil {
		t.Fatal(err)
	}
	q.IdempotencyKey = "existing"
	if _, err = s.ThreadOperation(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	replay, created, err := s.Accept(t.Context(), input, "existing")
	if err != nil || created || replay.Turn.ID != accepted.Turn.ID {
		t.Fatalf("replay=%+v %v", replay, err)
	}
}
