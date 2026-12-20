package agentconversation

import (
	"context"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type deadlineExecutor struct {
	started    chan context.Context
	emitBefore string
	emitAfter  bool
}

func (e *deadlineExecutor) Run(ctx context.Context, _ native.RunRequest, emit func(native.Event) error) error {
	if e.emitBefore != "" {
		if err := emit(native.Event{Sequence: 1, Kind: e.emitBefore, Text: "已有终态"}); err != nil {
			return err
		}
	}
	e.started <- ctx
	<-ctx.Done()
	if e.emitAfter {
		// 模拟执行器已尽力发出终态但忽略过期存储错误；收尾仍须补齐失败。
		_ = emit(native.Event{Sequence: 2, Kind: "failed", Text: "context deadline exceeded"})
		return nil
	}
	return ctx.Err()
}
func (*deadlineExecutor) Permission(context.Context, native.PermissionResponse) error { return nil }

func TestExecutionDeadlineClassification(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, before, status, code string
		after                      bool
	}{
		{name: "deadline", status: "failed", code: "agent_execution_timeout"},
		{name: "expired_terminal_event", after: true, status: "failed", code: "agent_execution_timeout"},
		{name: "completed_preserved", before: "completed", status: "succeeded"},
		{name: "failed_preserved", before: "failed", status: "failed", code: "runtime_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, server, _, request := restartFixture(t)
			executor := &deadlineExecutor{started: make(chan context.Context, 1), emitBefore: tc.before, emitAfter: tc.after}
			server.executor = executor
			request.Native.TimeoutSeconds = 1
			startDeadlineTurn(t, store, server, request)
			active := <-executor.started
			select {
			case <-active.Done():
			case <-time.After(3 * time.Second):
				t.Fatal("execution deadline did not expire")
			}
			server.Close()
			assertDeadlineTurn(t, store, request.TurnID, tc.status, tc.code)
		})
	}
}

func TestExecutionDeadlinePreservesCancellationAndShutdown(t *testing.T) {
	t.Parallel()
	for _, cancelTurn := range []bool{true, false} {
		name := "shutdown"
		if cancelTurn {
			name = "explicit_cancel"
		}
		t.Run(name, func(t *testing.T) {
			store, server, _, request := restartFixture(t)
			executor := &deadlineExecutor{started: make(chan context.Context, 1)}
			server.executor = executor
			request.Native.TimeoutSeconds = 1
			startDeadlineTurn(t, store, server, request)
			<-executor.started
			wantStatus, wantCode := "failed", "agent_server_interrupted"
			if cancelTurn {
				detail, err := store.Detail(t.Context(), "workspace", "restart")
				if err != nil {
					t.Fatal(err)
				}
				if _, _, err = store.Cancel(t.Context(), "workspace", "restart", request.TurnID, detail.Turns[0].Revision); err != nil {
					t.Fatal(err)
				}
				// 等期限结束，验证超时收尾也不能覆盖显式取消。
				time.Sleep(1100 * time.Millisecond)
				wantStatus, wantCode = "canceled", ""
			}
			server.Close()
			assertDeadlineTurn(t, store, request.TurnID, wantStatus, wantCode)
		})
	}
}

func startDeadlineTurn(t *testing.T, store *Store, server *Server, request api.Request) {
	t.Helper()
	if _, err := server.startPending(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	detail, err := store.Detail(t.Context(), "workspace", "restart")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ControlQueue(t.Context(), "workspace", "restart", api.QueueControl{Action: "resume", ExpectedQueueRevision: detail.Queue.Revision}); err != nil {
		t.Fatal(err)
	}
}

func assertDeadlineTurn(t *testing.T, store *Store, id, status, code string) {
	t.Helper()
	detail, err := store.Detail(t.Context(), "workspace", "restart")
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range detail.Turns {
		if turn.ID == id {
			if turn.Status != status || turn.FailureCode != code {
				t.Fatalf("turn status=%q failureCode=%q message=%q; want %q %q", turn.Status, turn.FailureCode, turn.FailureMessage, status, code)
			}
			if code == "agent_execution_timeout" && turn.FailureMessage == "" {
				t.Fatal("timeout lacks continuation message")
			}
			return
		}
	}
	t.Fatal("missing turn")
}
