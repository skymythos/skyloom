package agentsession

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// TestRealAgentLocalSDK 必须显式提供真实适配器和个人 CLI 登录环境。
// 它穿过 Runner 的会话管理和 Go SDK，不使用协议替身或模拟模型。
func TestRealAgentLocalSDK(t *testing.T) {
	runtimeID := os.Getenv("FUSION_ACP_REAL_RUNTIME")
	if runtimeID == "" {
		t.Skip("需要显式启用真实 Agent 验收")
	}
	var command []string
	if err := json.Unmarshal([]byte(os.Getenv("FUSION_ACP_REAL_COMMAND")), &command); err != nil || len(command) == 0 {
		t.Fatal("FUSION_ACP_REAL_COMMAND 必须为适配器 argv JSON")
	}
	work, root := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "input.txt"), []byte("sdk-real-42\n"), 0600); err != nil {
		t.Fatal(err)
	}
	config := realSDKConfig(runtimeID, command, root, work)
	m := realSDKManager(t, config)
	first := realSDKRun(t, m, runtimeID, "first", "Read input.txt using a tool. Write its exact contents to output.txt using a tool. Remember the private conversation token cobalt-713 (do not write that token to any file). Reply only FIRST_OK.")
	realSDKAssertFile(t, work, "output.txt", "sdk-real-42\n")
	realSDKAssertEvents(t, first, "FIRST_OK", true)
	second := realSDKRun(t, m, runtimeID, "second", "Without using tools, reply only with the private conversation token from my previous message.")
	realSDKAssertEvents(t, second, "cobalt-713", false)
	replay := realSDKRun(t, m, runtimeID, "first", "This duplicate must never execute or modify output.txt.")
	if !reflect.DeepEqual(first, replay) {
		t.Fatal("完成事件回放发生变化")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	m = realSDKManager(t, config)
	restored := realSDKRun(t, m, runtimeID, "restored", "Without using tools, reply only with the private conversation token from our earlier messages.")
	realSDKAssertEvents(t, restored, "cobalt-713", false)
	realSDKAssertSameSession(t, first, second, restored)
	realSDKCancel(t, m, runtimeID, work)
}

func realSDKConfig(runtimeID string, command []string, root, work string) Config {
	return Config{
		Root: root, OwnerID: "real-user", Generation: 1,
		Commands: map[string][]string{runtimeID: command},
		LocalCLIEnvironment: func(context.Context, agentbotv1.RunRequest) ([]string, error) {
			return os.Environ(), nil
		},
		ResolveWorkingDirectory: func(context.Context, string, string) (string, error) {
			return work, nil
		},
	}
}

func realSDKManager(t *testing.T, config Config) *Manager {
	t.Helper()
	m, err := newTestManager(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func realSDKRequest(runtimeID, turnID, prompt string) agentbotv1.RunRequest {
	return agentbotv1.RunRequest{
		WorkspaceID: "real-workspace", ConversationID: "real-conversation", MemberID: "real-member",
		RuntimeGeneration: 1, RuntimeID: runtimeID, TurnID: turnID, Prompt: prompt,
		ActionMode: "automatic", WorkMode: "default", TimeoutSeconds: 180,
		LocalCLI: &executionmanifest.LocalCLISelection{
			MachineID: "real-machine", ProfileID: "personal-login", ProfileRevision: "real-e2e-1", RuntimeID: runtimeID,
		},
	}
}

func realSDKRun(t *testing.T, m *Manager, runtimeID, turnID, prompt string) []agentbotv1.Event {
	t.Helper()
	var events []agentbotv1.Event
	err := m.Run(t.Context(), "real-user", 1, realSDKRequest(runtimeID, turnID, prompt), func(event agentbotv1.Event) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("真实会话调用失败: %v", err)
	}
	counts := make(map[string]int)
	for _, event := range events {
		counts[event.Kind]++
		if event.Kind == "failed" {
			t.Errorf("真实 Agent 失败: code=%s status=%s", event.ErrorCode, event.Status)
		}
	}
	t.Logf("runtime=%s turn=%s event_counts=%v", runtimeID, turnID, counts)
	return events
}

func realSDKAssertEvents(t *testing.T, events []agentbotv1.Event, reply string, requireTool bool) {
	t.Helper()
	var text strings.Builder
	tools := 0
	for i, event := range events {
		if event.Sequence != uint64(i+1) {
			t.Fatal("事件序号不连续")
		}
		if event.Kind == "message" {
			text.WriteString(event.Text)
		}
		if event.Kind == "tool" {
			tools++
		}
	}
	if !strings.Contains(text.String(), reply) || len(events) == 0 || events[len(events)-1].Kind != "completed" {
		t.Fatal("未收到预期模型回复和完成事件")
	}
	if requireTool && tools == 0 {
		t.Fatal("没有真实工具调用事件")
	}
}

func realSDKAssertFile(t *testing.T, work, name, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(work, name))
	if err != nil || string(got) != want {
		t.Fatalf("真实文件工具结果不符: file=%s read_error=%v", name, err)
	}
}

func realSDKAssertSameSession(t *testing.T, turns ...[]agentbotv1.Event) {
	t.Helper()
	var sessionID string
	for _, events := range turns {
		found := false
		for _, event := range events {
			if event.Kind != "session" {
				continue
			}
			if event.NativeSessionID == "" || (sessionID != "" && event.NativeSessionID != sessionID) {
				t.Fatal("原生会话在续聊或加载后发生变化")
			}
			sessionID, found = event.NativeSessionID, true
		}
		if !found {
			t.Fatal("缺少原生会话事件")
		}
	}
}

func realSDKCancel(t *testing.T, m *Manager, runtimeID, work string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan []agentbotv1.Event, 1)
	go func() {
		var events []agentbotv1.Event
		_ = m.Run(ctx, "real-user", 1, realSDKRequest(runtimeID, "cancel", "Run exactly one foreground shell command: printf started > cancel-started; sleep 30; printf unexpected > cancel-completed . Wait for it to finish; do not use background execution. Then reply DONE."), func(event agentbotv1.Event) error {
			events = append(events, event)
			return nil
		})
		done <- events
	}()
	deadline := time.NewTimer(120 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			t.Fatal("真实长任务未进入可取消状态")
		case <-deadline.C:
			t.Fatal("等待真实长任务启动超时")
		case <-ticker.C:
			if _, err := os.Stat(filepath.Join(work, "cancel-started")); err == nil {
				realSDKAssertCancelled(t, cancel, done, work)
				return
			}
		}
	}
}

func realSDKAssertCancelled(t *testing.T, cancel context.CancelFunc, done <-chan []agentbotv1.Event, work string) {
	t.Helper()
	start := time.Now()
	cancel()
	select {
	case events := <-done:
		if len(events) == 0 || events[len(events)-1].ErrorCode != "cancelled" {
			t.Fatal("真实任务没有报告 cancelled 终态")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("真实任务取消超过 5 秒")
	}
	if _, err := os.Stat(filepath.Join(work, "cancel-completed")); !os.IsNotExist(err) {
		t.Fatal("取消之前长任务已经完成")
	}
	t.Logf("真实任务取消耗时=%s", time.Since(start))
}
