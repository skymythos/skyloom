package agentsession

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestSingleUseApprovedToolGrantConsumeAndTamperRejection(t *testing.T) {
	t.Parallel()
	hashA := agentbotv1.CanonicalPermissionInputSHA256(`{"command":"npm test","cwd":"/workspace"}`)
	hashCanonical := agentbotv1.CanonicalPermissionInputSHA256(`{ "cwd" : "/workspace" , "command" : "npm test" }`)
	if hashA != hashCanonical {
		t.Fatalf("canonical hash mismatch: %s vs %s", hashA, hashCanonical)
	}

	grants := []agentbotv1.ApprovedToolGrant{{
		RequestID:          "req-1",
		ConversationID:     "conv-1",
		ContinuationTurnID: "turn-2",
		ToolName:           "bash",
		InputSHA256:        hashA,
		OptionID:           "allow-once",
	}}
	options := []agentbotv1.PermissionOption{
		{ID: "allow-once", Name: "允许一次", Kind: "allow_once"},
		{ID: "reject-once", Name: "拒绝", Kind: "reject_once"},
	}

	at := &activeTurn{
		id:             "turn-2",
		conversationID: "conv-1",
		actionMode:     "confirm_each",
		permissions:    map[string]*permissionWait{},
		approvedGrants: newApprovedGrantStates(grants),
		emit:           func(agentbotv1.Event) error { return nil },
	}
	rt := &runtime{runtimeID: "pi", current: at}

	// 1. 精确匹配 toolName + canonical inputSha256 + conversation/turn：首次调用自动放行且消耗授权。
	selected, err := rt.requestPermission(t.Context(), port.Permission{
		Title:    "bash",
		ToolName: "bash",
		Kind:     "execute",
		Input:    `{ "cwd": "/workspace", "command": "npm test" }`,
		Options:  options,
	})
	if err != nil || selected == nil || *selected != "allow-once" {
		t.Fatalf("first matching permission got (%v, %v), want allow-once", selected, err)
	}

	// 2. 相同参数再次调用同一工具：授权已被原子消耗，必须重新进入 awaitPermission 阻塞并响应取消。
	cancelCtx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	selected2, err2 := rt.requestPermission(cancelCtx, port.Permission{
		Title:    "bash",
		ToolName: "bash",
		Kind:     "execute",
		Input:    `{"command":"npm test","cwd":"/workspace"}`,
		Options:  options,
	})
	if err2 != nil || selected2 != nil {
		t.Fatalf("replayed tool call should re-prompt and cancel cleanly, got (%v, %v)", selected2, err2)
	}

	// 3. 参数哈希或工具名被篡改时不得匹配。
	at2 := &activeTurn{
		id:             "turn-2",
		conversationID: "conv-1",
		actionMode:     "confirm_each",
		permissions:    map[string]*permissionWait{},
		approvedGrants: newApprovedGrantStates(grants),
		emit:           func(agentbotv1.Event) error { return nil },
	}
	rt2 := &runtime{runtimeID: "codex", current: at2}
	tamperCtx, tamperCancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer tamperCancel()
	tampered, errTampered := rt2.requestPermission(tamperCtx, port.Permission{
		Title:    "bash",
		ToolName: "bash",
		Kind:     "execute",
		Input:    `{"command":"rm -rf /","cwd":"/workspace"}`,
		Options:  options,
	})
	if errTampered != nil || tampered != nil {
		t.Fatalf("tampered input should bypass grant and re-prompt, got (%v, %v)", tampered, errTampered)
	}
}

func TestIdleHibernationDetachmentWhileWaitingForPermission(t *testing.T) {
	t.Parallel()
	procRoot := t.TempDir()
	tracker := runtimeactivity.New()
	tracker.SetProcRoot(procRoot)

	manager := &Manager{
		cfg:  Config{OwnerID: "owner-1", Generation: 7, Activity: tracker},
		live: map[string]*runtime{},
	}
	tracker.AddSource(func() (bool, error) { return manager.Active(), nil })

	// 模拟已登记受管 ACP 子进程树。
	cmd := exec.Command("/bin/sh", "-c", "sleep 30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	rt := &runtime{workspaceID: "ws-1", conversationID: "conv-1", exited: make(chan struct{}), busy: true}
	if err := manager.startNativeCommand(rt, cmd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.stopFailedNative(t.Context(), rt) })
	writeFakeProcEntry(t, procRoot, cmd.Process.Pid, os.Getpid(), "pi-acp")

	lease := newRunActivityLease(tracker)
	defer lease.Close()

	emitted := make(chan string, 1)
	at := &activeTurn{
		id:             "turn-1",
		conversationID: "conv-1",
		actionMode:     "confirm_each",
		permissions:    map[string]*permissionWait{},
		activityLease:  lease,
		emit: func(event agentbotv1.Event) error {
			if event.Kind == "permission" && event.Permission != nil {
				select {
				case emitted <- event.Permission.ID:
				default:
				}
			}
			return nil
		},
	}
	rt.current = at
	manager.mu.Lock()
	delete(manager.startingRuntimes, rt)
	manager.live[key("ws-1", "conv-1", "")] = rt
	manager.mu.Unlock()

	// 进入 awaitPermission 前，Tracker 与 Manager.Active 均为活跃。
	if snap, err := tracker.DetailedSnapshot(); err != nil || !snap.Active || snap.UserProcessCount != 0 {
		t.Fatalf("expected active runtime before permission wait, got %+v %v", snap, err)
	}

	done := make(chan *string, 1)
	go func() {
		opt, _ := rt.requestPermission(t.Context(), port.Permission{
			Title: "edit",
			Kind:  "edit",
			Input: `{"path":"README.md"}`,
			Options: []agentbotv1.PermissionOption{
				{ID: "allow-once", Name: "允许一次", Kind: "allow_once"},
			},
		})
		done <- opt
	}()

	reqID := <-emitted
	// 等待用户授权期间：Manager.Active 为 false，Tracker.Active 释放，可触发空闲休眠。
	testSessionPollUntil(t, 2*time.Second, 10*time.Millisecond, func() bool {
		snap, err := tracker.DetailedSnapshot()
		if err != nil {
			t.Fatal(err)
		}
		return !snap.Active && snap.UserProcessCount == 0
	}, func() {})
	snap, err := tracker.DetailedSnapshot()
	if err != nil || snap.Active || snap.UserProcessCount != 0 {
		t.Fatalf("permission wait failed to detach idle activity: %+v %v", snap, err)
	}

	// 用户批准权限后恢复活跃。
	if err := manager.Permission(t.Context(), "owner-1", 7, agentbotv1.PermissionResponse{
		RuntimeGeneration: 7,
		WorkspaceID:       "ws-1",
		ConversationID:    "conv-1",
		TurnID:            "turn-1",
		RequestID:         reqID,
		OptionID:          "allow-once",
	}); err != nil {
		t.Fatal(err)
	}
	opt := <-done
	if opt == nil || *opt != "allow-once" {
		t.Fatalf("unexpected selected option: %v", opt)
	}
	if snap, err = tracker.DetailedSnapshot(); err != nil || !snap.Active {
		t.Fatalf("expected activity resumed after permission resolved, got %+v %v", snap, err)
	}
}
