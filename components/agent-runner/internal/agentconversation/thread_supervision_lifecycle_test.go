package agentconversation

import (
	"context"
	"errors"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// 真实授权解决后允许监督；普通 token 不会替代授权解决事件。
func TestThreadSupervisionResumesAfterPermission(t *testing.T) {
	t.Parallel()
	s, th, turn, now := supervisionFixture(t)
	permission := &native.Permission{ID: "pending", Title: "需要批准"}
	for i, kind := range []string{"permission", "text_delta", "permission_resolved"} {
		if err := s.AppendNative(t.Context(), th.WorkspaceID, th.ID, turn.ID, native.Event{Sequence: uint64(i + 1), Kind: kind, Permission: permission}); err != nil {
			t.Fatal(err)
		}
		if err := s.SuperviseProjectThreads(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		want := 0
		if kind == "permission_resolved" {
			want = 1
		}
		if got := attentionCount(t, s); got != want {
			t.Fatalf("%s attention=%d want=%d", kind, got, want)
		}
	}
}

// 后台扫描拥有 Server 生命周期；关闭时必须退出，不等待下一个 30 秒 tick。
func TestThreadSupervisionStopsWithServer(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server, err := NewServer(ctx, s, 7, &memberContextExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		server.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("supervision prevented server shutdown")
	}
}

// 损坏的历史预算不能被当作从未监督，防止绕开持久冷却预算。
func TestThreadSupervisionRejectsCorruptBudgetTimestamp(t *testing.T) {
	t.Parallel()
	s, th, _, now := supervisionFixture(t)
	bad := map[string]any{"sessionId": th.ID, "executionGeneration": th.ExecutionGeneration, "status": "attention_required", "createdAt": "invalid"}
	if _, err := s.db.Exec(`INSERT INTO collaboration_receipts(id,conversation,document) VALUES('bad-budget',?,?)`, th.ParentConversationID, encode(bad)); err != nil {
		t.Fatal(err)
	}
	if err := s.SuperviseProjectThreads(t.Context(), now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("corrupt budget silently accepted=%v", err)
	}
	if got := attentionCount(t, s); got != 1 {
		t.Fatalf("corrupt budget produced additional attention=%d", got)
	}
}
