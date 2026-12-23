package agentsession

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

func TestSessionUpdateKeepsTextBeforeTool(t *testing.T) {
	for _, secret := range []string{"", "fake-key-123", strings.Repeat("K", 128)} {
		t.Run(fmt.Sprintf("secret-bytes-%d", len(secret)), func(t *testing.T) {
			var events []agentbotv1.Event
			at := &activeTurn{secrets: []string{secret}, emit: func(e agentbotv1.Event) error { events = append(events, e); return nil }}
			if secret == "" {
				at.secrets = nil
			}
			c := &client{runtime: &runtime{current: at}}
			send := func(u acp.SessionUpdate) {
				t.Helper()
				if err := c.SessionUpdate(context.Background(), acp.SessionNotification{Update: u}); err != nil {
					t.Fatal(err)
				}
			}
			before := "我来开发 Rust service mesh sidecar。\n\n**先检查项目**🙂"
			after := "\n\n再整理团队。"
			for _, part := range []string{before[:9], before[9:]} {
				send(acp.SessionUpdate{AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{Content: acp.TextBlock(part)}})
			}
			send(acp.SessionUpdate{ToolCall: &acp.SessionUpdateToolCall{ToolCallId: "tool-1", Title: "读取成员"}})
			send(acp.SessionUpdate{AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{Content: acp.TextBlock(after)}})
			send(acp.SessionUpdate{ToolCall: &acp.SessionUpdateToolCall{ToolCallId: "tool-2", Title: "搜索成员"}})
			var blocks []string
			for _, e := range events {
				if e.Kind == "message" {
					if len(blocks) == 0 {
						blocks = append(blocks, "")
					}
					blocks[len(blocks)-1] += e.Text
				} else if e.Kind == "tool" {
					blocks = append(blocks, "<"+e.ToolID+">", "")
				}
			}
			want := []string{before, "<tool-1>", after, "<tool-2>", ""}
			if strings.Join(blocks, "|") != strings.Join(want, "|") {
				t.Fatalf("事件顺序错误: %#v; want %#v", blocks, want)
			}
			if got := at.message.String(); got != before+after {
				t.Fatalf("最终正文丢失或重复: %q", got)
			}
		})
	}
}

func TestStreamRedactorEncodedSecretsAndByteChunks(t *testing.T) {
	t.Parallel()
	for _, secret := range []string{"super-secret", "密钥🙂\\\"token", "a\nb\tc"} {
		for _, pattern := range streamSecretPatterns([]string{secret}) {
			for width := 1; width <= len(pattern)+1; width++ {
				at := &activeTurn{secrets: []string{secret}}
				input := "正文🙂 " + pattern + " 完成。"
				var got strings.Builder
				for offset := 0; offset < len(input); offset += width {
					end := min(offset+width, len(input))
					part := at.redactMessageChunk(input[offset:end], false)
					if !utf8.ValidString(part) {
						t.Fatalf("无效 UTF-8: %q", part)
					}
					got.WriteString(part)
				}
				got.WriteString(at.redactMessageChunk("", true))
				if got.String() != "正文🙂 [REDACTED] 完成。" {
					t.Fatalf("width=%d got=%q", width, got.String())
				}
			}
		}
	}
}

func TestStreamBoundariesRedactUnresolvedPrefixesWithoutWaiting(t *testing.T) {
	for _, kind := range []string{"tool", "permission", "permission_resolved", "thought", "usage", "plan", "configuration", "completed", "failed"} {
		t.Run(kind, func(t *testing.T) {
			for _, secret := range []string{"super-secret", "密钥🙂\\\"token"} {
				for _, pattern := range streamSecretPatterns([]string{secret}) {
					for split := 1; split < len(pattern); split++ {
						if !utf8.ValidString(pattern[:split]) {
							continue
						}
						var events []agentbotv1.Event
						at := &activeTurn{secrets: []string{secret}, emit: func(e agentbotv1.Event) error { events = append(events, e); return nil }}
						if err := at.emitEvent(agentbotv1.Event{Kind: "message", Text: "正文 " + pattern[:split]}); err != nil {
							t.Fatal(err)
						}
						if err := at.emitEvent(agentbotv1.Event{Kind: kind}); err != nil {
							t.Fatal(err)
						}
						if len(events) != 3 || events[0].Text != "正文 " || events[1].Text != "[REDACTED]" || events[2].Kind != kind {
							t.Fatalf("边界未及时刷新: %+v", events)
						}
						if kind == "completed" && events[2].Text != "正文 [REDACTED]" {
							t.Fatalf("完成快照缺少尾部: %+v", events)
						}
						if err := at.emitEvent(agentbotv1.Event{Kind: "message", Text: pattern[split:] + "。"}); err != nil {
							t.Fatal(err)
						}
						if err := at.emitEvent(agentbotv1.Event{Kind: "completed"}); err != nil {
							t.Fatal(err)
						}
						if strings.Contains(at.message.String(), pattern) {
							t.Fatal("跨事件凭据泄漏")
						}
					}
				}
			}
		})
	}
}

func TestStreamEmissionFailureDoesNotOvertakeText(t *testing.T) {
	t.Parallel()
	failure := errors.New("event store unavailable")
	calls := 0
	at := &activeTurn{secrets: []string{"secret"}, emit: func(e agentbotv1.Event) error { calls++; return failure }}
	if err := at.emitEvent(agentbotv1.Event{Kind: "message", Text: "sec"}); err != nil {
		t.Fatal(err)
	}
	if err := at.emitEvent(agentbotv1.Event{Kind: "tool"}); !errors.Is(err, failure) {
		t.Fatalf("err=%v", err)
	}
	if err := at.emitEvent(agentbotv1.Event{Kind: "completed"}); !errors.Is(err, failure) {
		t.Fatalf("err=%v", err)
	}
	if calls != 1 || at.message.String() != "" {
		t.Fatalf("失败后不应继续输出: calls=%d text=%q", calls, at.message.String())
	}
}

func TestPermissionFlushesTextBeforeWaitingForDecision(t *testing.T) {
	t.Parallel()
	events := make(chan agentbotv1.Event, 8)
	at := &activeTurn{id: "turn", secrets: []string{"secret"}, permissions: map[string]*permissionWait{}, emit: func(e agentbotv1.Event) error { events <- e; return nil }}
	c := &client{runtime: &runtime{current: at}}
	if err := at.emitEvent(agentbotv1.Event{Kind: "message", Text: "先确认 sec"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := c.RequestPermission(ctx, acp.RequestPermissionRequest{Options: []acp.PermissionOption{{OptionId: "once", Name: "允许", Kind: acp.PermissionOptionKindAllowOnce}}})
		done <- err
	}()
	for _, kind := range []string{"message", "message", "permission"} {
		select {
		case e := <-events:
			if e.Kind != kind {
				t.Fatalf("事件顺序错误: %+v", e)
			}
			if e.Kind == "permission" {
				at.mu.Lock()
				pw := at.permissions[e.Permission.ID]
				at.mu.Unlock()
				pw.result <- "once"
			}
		case <-ctx.Done():
			t.Fatal("权限事件被正文缓冲阻塞")
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestNativeStreamOrderThroughHTTPAndReplay(t *testing.T) {
	marker := "print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'reply-'+str(count)}}}}),flush=True)"
	replacement := `print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'Rust service mesh sidecar。'}}}}),flush=True)
    print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'tool_call','toolCallId':'read-1','title':'读取成员','status':'completed'}}}),flush=True)
    print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':'native-1','update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'完成 sec'}}}}),flush=True)`
	if strings.Count(fixture, marker) != 1 {
		t.Fatal("ACP fixture 消息锚点发生变化")
	}
	for _, mode := range []string{"main", "sidecar", "main-failed", "sidecar-failed"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			script := filepath.Join(root, "fixture.py")
			source := strings.Replace(fixture, marker, replacement, 1)
			if err := os.WriteFile(script, []byte(source), 0700); err != nil {
				t.Fatal(err)
			}
			cfg := Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}}
			manager, err := newTestManager(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer manager.Close()
			prompt := "run"
			if strings.HasSuffix(mode, "-failed") {
				prompt = "typed-secret-failure"
				t.Setenv("EXPECT_SESSION_FAILURE", "1")
			}
			var events []agentbotv1.Event
			if strings.HasPrefix(mode, "sidecar") {
				events = serveSidecar(t, manager.Handler(), sidecarInput("request-order", prompt))
			} else {
				raw := runRequest(t, manager.Handler(), "turn-order", prompt)
				events = decodeSidecarEvents(t, []byte(raw))
				manager.Close()
				restored, err := newTestManager(cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer restored.Close()
				replay := runRequest(t, restored.Handler(), "turn-order", prompt)
				if raw != replay {
					t.Fatal("持久化回放改变事件顺序或内容")
				}
			}
			var before, after strings.Builder
			seenTool := false
			for i, e := range events {
				if e.Sequence != uint64(i+1) {
					t.Fatal("事件序号不连续")
				}
				if e.Kind == "tool" {
					seenTool = true
				}
				if e.Kind == "message" {
					if seenTool {
						after.WriteString(e.Text)
					} else {
						before.WriteString(e.Text)
					}
				}
			}
			if before.String() != "Rust service mesh sidecar。" || after.String() != "完成 [REDACTED]" {
				t.Fatalf("正文顺序/脱敏错误: before=%q after=%q", before.String(), after.String())
			}
			final := events[len(events)-1]
			if strings.HasSuffix(mode, "-failed") {
				if final.Kind != "failed" {
					t.Fatalf("终态=%+v", final)
				}
			} else if final.Kind != "completed" || final.Text != before.String()+after.String() {
				t.Fatalf("完成快照与流不一致: %+v", final)
			}
		})
	}
}

func TestPermissionEmissionFailureCleansPendingDecision(t *testing.T) {
	t.Parallel()
	failure := errors.New("event store unavailable")
	at := &activeTurn{permissions: map[string]*permissionWait{}, emit: func(agentbotv1.Event) error { return failure }}
	c := &client{runtime: &runtime{current: at}}
	_, err := c.RequestPermission(context.Background(), acp.RequestPermissionRequest{Options: []acp.PermissionOption{{OptionId: "once", Name: "允许", Kind: acp.PermissionOptionKindAllowOnce}}})
	if !errors.Is(err, failure) || len(at.permissions) != 0 {
		t.Fatalf("err=%v pending=%d", err, len(at.permissions))
	}
}

func TestStreamFailureStillAllowsReservedFailureEvent(t *testing.T) {
	t.Parallel()
	failure := errors.New("event limit")
	var kinds []string
	at := &activeTurn{emit: func(e agentbotv1.Event) error {
		kinds = append(kinds, e.Kind)
		if e.Kind == "failed" {
			return nil
		}
		return failure
	}}
	_ = at.emitEvent(agentbotv1.Event{Kind: "message", Text: "正文"})
	if err := at.emitEvent(agentbotv1.Event{Kind: "failed"}); err != nil {
		t.Fatal(err)
	}
	if err := at.emitEvent(agentbotv1.Event{Kind: "tool"}); !errors.Is(err, failure) {
		t.Fatal("失败状态不应恢复")
	}
	if strings.Join(kinds, ",") != "message,failed" {
		t.Fatalf("events=%v", kinds)
	}
}

func TestActiveTurnDeterministicStreamSimulation(t *testing.T) {
	t.Parallel()
	secrets := []string{"sk-dst-secret-token-99", "bearer-dst-key-42"}
	for _, seed := range []uint64{1, 7, 42, 20261208} {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, seed^0x517cc1b727220a95))
			failAt := rng.IntN(16) + 8
			emitCount := 0
			var emitted []agentbotv1.Event
			sentinel := errors.New("injected stream failure")
			at := &activeTurn{
				secrets: secrets,
				emit: func(e agentbotv1.Event) error {
					emitCount++
					if emitCount == failAt && e.Kind != "failed" {
						return sentinel
					}
					emitted = append(emitted, e)
					return nil
				},
			}

			hitFailure := false
			for step := range 24 {
				var ev agentbotv1.Event
				switch rng.IntN(4) {
				case 0, 1:
					secret := secrets[rng.IntN(len(secrets))]
					split := rng.IntN(len(secret)-1) + 1
					ev = agentbotv1.Event{Kind: "message", Text: "head " + secret[:split]}
					if err := at.emitEvent(ev); err != nil {
						hitFailure = true
						break
					}
					ev = agentbotv1.Event{Kind: "message", Text: secret[split:] + " tail "}
				case 2:
					ev = agentbotv1.Event{Kind: "tool", ToolID: fmt.Sprintf("t-%d", step), Status: "completed"}
				case 3:
					ev = agentbotv1.Event{Kind: "tool", ToolID: fmt.Sprintf("t-%d", step), Status: "started"}
				}
				err := at.emitEvent(ev)
				if hitFailure {
					if !errors.Is(err, sentinel) {
						t.Fatalf("post-failure non-failed event returned %v, want %v", err, sentinel)
					}
					continue
				}
				if err != nil {
					if !errors.Is(err, sentinel) {
						t.Fatalf("unexpected emit error: %v", err)
					}
					hitFailure = true
				}
			}

			if !hitFailure {
				if err := at.emitEvent(agentbotv1.Event{Kind: "completed"}); err != nil && !errors.Is(err, sentinel) {
					t.Fatalf("completed emit err: %v", err)
				}
			} else if err := at.emitEvent(agentbotv1.Event{Kind: "failed"}); err != nil {
				t.Fatalf("reserved failed terminal event blocked: %v", err)
			}

			for _, ev := range emitted {
				for _, sec := range secrets {
					if strings.Contains(ev.Text, sec) {
						t.Fatalf("secret %q leaked in emitted event %+v", sec, ev)
					}
				}
			}
			for _, sec := range secrets {
				if strings.Contains(at.message.String(), sec) {
					t.Fatalf("secret %q leaked in accumulated message", sec)
				}
			}
		})
	}

	t.Run("concurrent-race", func(t *testing.T) {
		var mu sync.Mutex
		var emitted []agentbotv1.Event
		at := &activeTurn{
			secrets: secrets,
			emit: func(e agentbotv1.Event) error {
				mu.Lock()
				emitted = append(emitted, e)
				mu.Unlock()
				return nil
			},
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for worker := range 4 {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				<-start
				for step := range 15 {
					sec := secrets[(id+step)%len(secrets)]
					_ = at.emitEvent(agentbotv1.Event{Kind: "message", Text: fmt.Sprintf("w%d:%s ", id, sec)})
					_ = at.emitEvent(agentbotv1.Event{Kind: "tool", ToolID: fmt.Sprintf("w%d-%d", id, step), Status: "completed"})
				}
			}(worker)
		}
		close(start)
		wg.Wait()
		if err := at.emitEvent(agentbotv1.Event{Kind: "completed"}); err != nil {
			t.Fatalf("final completed err: %v", err)
		}
		for _, ev := range emitted {
			for _, sec := range secrets {
				if strings.Contains(ev.Text, sec) {
					t.Fatalf("concurrent secret %q leaked in %+v", sec, ev)
				}
			}
		}
	})
}
