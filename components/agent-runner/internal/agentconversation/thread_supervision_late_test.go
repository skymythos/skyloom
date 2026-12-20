package agentconversation

import (
	"errors"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 控制面确认旧信号已失效后，迟到的旧请求不能再穿过 Runner 事务接纳。
// 真实完成和待输入回执仍能创建新的协调 Turn，证明屏障没有封死后续工作。
func TestThreadSupervisionRejectsLateObsoleteBatchAdmission(t *testing.T) {
	t.Parallel()
	for _, mutation := range []string{"completed", "question"} {
		t.Run(mutation, func(t *testing.T) {
			s, thread, turn, now := supervisionFixture(t)
			if err := s.SuperviseProjectThreads(t.Context(), now); err != nil {
				t.Fatal(err)
			}
			before, err := s.PendingCollaboration(t.Context())
			if err != nil || len(before) != 1 {
				t.Fatalf("initial attention=%+v error=%v", before, err)
			}
			parent, err := s.conversation(t.Context(), s.db, thread.WorkspaceID, thread.ParentConversationID)
			if err != nil {
				t.Fatal(err)
			}
			old := inboxAcceptance(before[0])
			old.Conversation = parent
			mutateSupervisionFixture(t, s, thread, turn, mutation)
			after, err := s.PendingCollaboration(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			assertObsoleteBatchRejected(t, s, old)
			if mutation == "question" {
				if len(after) != 0 {
					t.Fatal("changed progress should suppress the diagnostic signal")
				}
				if err = s.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, turn.ID, native.Event{Sequence: 2, Kind: "completed", Text: "完成"}); err != nil {
					t.Fatal(err)
				}
				after, err = s.PendingCollaboration(t.Context())
			}
			if err != nil || len(after) != 1 || after[0].ID == before[0].ID {
				t.Fatalf("new authoritative result=%+v error=%v", after, err)
			}
			current := inboxAcceptance(after[0])
			current.Conversation = parent
			accepted, fresh, err := s.Accept(t.Context(), current, "current-result")
			if err != nil || !fresh || accepted.Turn.ID != current.Turn.ID {
				t.Fatalf("new result blocked: fresh=%v error=%v", fresh, err)
			}
			finishInboxTurn(t, s, current)
			assertObsoleteBatchRejected(t, s, old)
		})
	}
}

func assertObsoleteBatchRejected(t *testing.T, store *Store, request api.Accept) {
	t.Helper()
	_, fresh, err := store.Accept(t.Context(), request, "late-attention")
	if fresh || (!errors.Is(err, ErrConflict) && !errors.Is(err, ErrNotFound)) {
		t.Fatalf("obsolete request admitted: fresh=%v error=%v", fresh, err)
	}
	var count int
	if err := store.db.QueryRow(`SELECT count(*) FROM turns WHERE id=?`, request.Turn.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("obsolete signal created %d coordinator Turns", count)
	}
}
