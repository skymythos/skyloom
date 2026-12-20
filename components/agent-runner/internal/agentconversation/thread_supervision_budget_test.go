package agentconversation

import (
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 进展变化不能绕过冷却与同代次预算；停止后的后台重试也不会重置预算。
func TestThreadSupervisionBudgetsProgressChanges(t *testing.T) {
	t.Parallel()
	s, th, turn, now := supervisionFixture(t)
	origin := now.Add(-threadAttentionAfter)
	checks := []struct {
		progress, observe time.Duration
		want              int
	}{
		{0, 15 * time.Minute, 1},
		{16 * time.Minute, 31 * time.Minute, 1},
		{0, 45 * time.Minute, 2},
		{46 * time.Minute, 61 * time.Minute, 2},
		{0, 75 * time.Minute, 3},
		{76 * time.Minute, 91 * time.Minute, 3},
		{0, 105 * time.Minute, 3},
	}
	for _, check := range checks {
		if check.progress != 0 {
			supervisionProgressAt(t, s, th, turn, origin.Add(check.progress))
		}
		if err := s.SuperviseProjectThreads(t.Context(), origin.Add(check.observe)); err != nil {
			t.Fatal(err)
		}
		if got := attentionCount(t, s); got != check.want {
			t.Fatalf("at %s: notices=%d want=%d", check.observe, got, check.want)
		}
	}
}

// 模拟已由受管问题回答提交的进展事件，时钟由测试控制，避免用 sleep 验证分钟级预算。
func supervisionProgressAt(t *testing.T, s *Store, th api.Thread, turn api.Turn, at time.Time) {
	t.Helper()
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	current, err := s.turn(t.Context(), tx, th.WorkspaceID, th.ID, turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	event := api.Event{TurnID: turn.ID, Sequence: current.NextEventSequence, Type: "question.updated", Data: encode(map[string]string{"state": "answered"}), OccurredAt: at}
	if _, err = appendEvent(t.Context(), tx, th.ID, event); err != nil {
		t.Fatal(err)
	}
	current.NextEventSequence++
	if _, err = tx.ExecContext(t.Context(), `UPDATE turns SET document=? WHERE id=?`, encode(current), current.ID); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
