package agentconversation

import (
	"fmt"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestScopedWakeExcludesReadsTokensAndUnrelatedConversations(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "active-wake")
	var channels []<-chan struct{}
	for i := range 50 {
		id := fmt.Sprintf("idle-%d", i)
		if i == 0 {
			id = q.Conversation.ID
		}
		ch, release := s.stateChanges.subscribeScope(wakeScope{"events", id})
		t.Cleanup(release)
		channels = append(channels, ch)
	}
	state, release := s.stateChanges.subscribeScope(wakeScope{"state", q.Conversation.WorkspaceID})
	defer release()
	global := s.stateChanges.subscribe()
	if _, err := s.List(t.Context(), q.Conversation.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Binding(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	assertNoStateWake(t, global)
	if err := s.AppendNativeBatch(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, []native.Event{{Sequence: 1, Kind: "message", Text: "正文"}}); err != nil {
		t.Fatal(err)
	}
	closed := 0
	for _, ch := range channels {
		select {
		case <-ch:
			closed++
		default:
		}
	}
	if closed != 1 {
		t.Fatalf("one active conversation woke %d of 50 watchers", closed)
	}
	assertNoStateWake(t, state)
	t.Logf("正文提交：50个会话监听中唤醒%d个，目录监听唤醒0个", closed)
}

func TestScopedWakePreservesCommitReturningRollbackAndWorkspaceIsolation(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "scoped-commit")
	local, release := s.stateChanges.subscribeScope(wakeScope{"state", q.Conversation.WorkspaceID})
	defer release()
	other, releaseOther := s.stateChanges.subscribeScope(wakeScope{"state", "other-workspace"})
	defer releaseOther()
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`UPDATE conversations SET document=json_set(document,'$.title','rollback') WHERE id=?`, q.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	assertNoStateWake(t, local)
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	assertNoStateWake(t, local)
	rows, err := s.db.Query(`UPDATE conversations SET document=json_set(document,'$.title','committed') WHERE id=? RETURNING id`, q.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	assertNoStateWake(t, local)
	if err = rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-local:
	default:
		t.Fatal("committed RETURNING did not wake workspace")
	}
	assertNoStateWake(t, other)
}

func TestScopedWakeReleasesEntriesAndStoreCloseWakesAllScopes(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	_, release := s.stateChanges.subscribeScope(wakeScope{"events", "closed"})
	release()
	release()
	if len(s.stateChanges.scopes) != 0 {
		t.Fatal("released scope retained")
	}
	ch, release := s.stateChanges.subscribeScope(wakeScope{"events", "closed"})
	defer release()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	default:
		t.Fatal("store close did not wake scoped watch")
	}
}
