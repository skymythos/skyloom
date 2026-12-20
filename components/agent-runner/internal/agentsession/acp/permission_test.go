package acpbot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

func TestBuildPermissionRequestExtractsCommandReasonAndRedactsSecrets(t *testing.T) {
	t.Parallel()
	turn := &port.Turn{
		ID:      "turn-1",
		Secrets: []string{"sk-secret-token"},
	}
	client := NewClient("deepseek", &harness.Configuration{}, port.Observer{
		Current: func() *port.Turn { return turn },
	}, func() string { return "sess-1" })

	t.Run("missing title and snapshot falls back to readable action instead of Permission required", func(t *testing.T) {
		got := client.buildPermissionRequest(acp.RequestPermissionRequest{
			ToolCall: acp.ToolCallUpdate{
				ToolCallId: "call-empty",
				RawInput:   map[string]any{"command": "git status --short", "cwd": "/workspace"},
			},
			Meta: map[string]any{
				"fusion/permission": map[string]any{"reason": "检查工作区状态"},
			},
		})
		if got.Title == "Permission required" || !strings.Contains(got.Title, "执行命令") || !strings.Contains(got.Title, "git status --short") {
			t.Fatalf("unexpected fallback title: %q", got.Title)
		}
		if got.Kind != "execute" || got.ToolCallID != "call-empty" {
			t.Fatalf("unexpected kind/toolCallId: %+v", got)
		}
		if got.Reason != "检查工作区状态" {
			t.Fatalf("unexpected reason: %q", got.Reason)
		}
		if !strings.Contains(got.Input, "git status --short") {
			t.Fatalf("expected rawInput preserved in Input, got %q", got.Input)
		}
	})

	t.Run("missing title and input uses action plus reason", func(t *testing.T) {
		got := client.buildPermissionRequest(acp.RequestPermissionRequest{
			ToolCall: acp.ToolCallUpdate{
				ToolCallId: "call-no-input",
				Kind:       new(acp.ToolKindEdit),
			},
			Meta: map[string]any{
				"fusion/permission": map[string]any{"reason": "需要写入配置文件"},
			},
		})
		if got.Title != "修改文件（需要写入配置文件）" {
			t.Fatalf("got title %q, want 修改文件（需要写入配置文件）", got.Title)
		}
	})

	t.Run("generic bash title includes command summary and keeps stable ToolName", func(t *testing.T) {
		got := client.buildPermissionRequest(acp.RequestPermissionRequest{
			ToolCall: acp.ToolCallUpdate{
				ToolCallId: "call-bash",
				Title:      new("bash"),
				Kind:       new(acp.ToolKindExecute),
				RawInput:   map[string]any{"command": "curl -H 'Authorization: Bearer sk-secret-token' https://example.com"},
			},
			Meta: map[string]any{
				"jetbrains": map[string]any{
					"air": map[string]any{
						"permission": map[string]any{
							"title":       "Run command?",
							"description": "Reason: 使用令牌 sk-secret-token 访问接口",
						},
					},
				},
			},
		})
		if got.ToolName != "bash" {
			t.Fatalf("expected stable ToolName bash, got %q", got.ToolName)
		}
		if !strings.HasPrefix(got.Title, "bash: ") || strings.Contains(got.Title, "sk-secret-token") {
			t.Fatalf("unexpected redacted title: %q", got.Title)
		}
		if strings.Contains(got.Input, "sk-secret-token") || !strings.Contains(got.Input, "[REDACTED]") {
			t.Fatalf("expected redacted input, got %q", got.Input)
		}
		if got.Reason != "使用令牌 [REDACTED] 访问接口" {
			t.Fatalf("unexpected redacted reason: %q", got.Reason)
		}
		wantRawSHA := native.CanonicalPermissionInputSHA256(`{"command":"curl -H 'Authorization: Bearer sk-secret-token' https://example.com"}`)
		if got.InputSHA256 != wantRawSHA {
			t.Fatalf("InputSHA256=%s, want %s (digest must reflect raw unredacted input)", got.InputSHA256, wantRawSHA)
		}
	})

	t.Run("codex meta fallback and extractSnapshotInput without double encoding", func(t *testing.T) {
		codexClient := NewClient("codex", &harness.Configuration{}, port.Observer{
			Current: func() *port.Turn { return turn },
		}, func() string { return "sess-2" })
		got := codexClient.buildPermissionRequest(acp.RequestPermissionRequest{
			ToolCall: acp.ToolCallUpdate{
				ToolCallId: "call-codex",
				Title:      new("Run command"),
				Kind:       new(acp.ToolKindExecute),
			},
			Meta: map[string]any{
				"codex": map[string]any{"command": "go test ./...", "cwd": "/workspace"},
			},
		})
		if got.Title != "Run command: go test ./..." {
			t.Fatalf("got title %q", got.Title)
		}
		unwrapped := extractSnapshotInput(json.RawMessage(`{"input":"{\"command\":\"pwd\"}","diffs":[],"locations":[]}`))
		if string(unwrapped) != `{"command":"pwd"}` {
			t.Fatalf("extractSnapshotInput double-wrapped JSON input: %s", unwrapped)
		}
	})

	t.Run("snapshot fallback works for sparse permission requests", func(t *testing.T) {
		state := client.turn(turn)
		state.mu.Lock()
		state.tools["call-snap"] = toolSnapshot{
			Title: "bash",
			Data:  json.RawMessage(`{"input":"{\"command\":\"ls -la\"}","diffs":[],"locations":[]}`),
		}
		state.mu.Unlock()
		var observed port.Permission
		c := NewClient("deepseek", &harness.Configuration{}, port.Observer{
			Current: func() *port.Turn { return turn },
			Permission: func(_ context.Context, p port.Permission) (*string, error) {
				observed = p
				id := "allow-once"
				return &id, nil
			},
		}, func() string { return "sess-1" })
		c.state = state
		c.turnID = turn.ID
		_, err := c.RequestPermission(t.Context(), acp.RequestPermissionRequest{
			ToolCall: acp.ToolCallUpdate{ToolCallId: "call-snap"},
			Options:  []acp.PermissionOption{{OptionId: "allow-once", Name: "Allow once", Kind: acp.PermissionOptionKindAllowOnce}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if observed.Title != "bash: ls -la" || observed.Input != `{"command":"ls -la"}` {
			t.Fatalf("unexpected observed permission from snapshot: %+v", observed)
		}
	})

	t.Run("cross-runtime metadata, fallback reason, and generic titles for qwen/claude/codex/pi", func(t *testing.T) {
		qwenClient := NewClient("qwen", &harness.Configuration{}, port.Observer{
			Current: func() *port.Turn { return turn },
		}, func() string { return "sess-qwen" })
		qwenGot := qwenClient.buildPermissionRequest(acp.RequestPermissionRequest{
			ToolCall: acp.ToolCallUpdate{
				ToolCallId: "call-qwen",
				Title:      new("pytest -q [in /workspace/sub] (运行回归)"),
				Kind:       new(acp.ToolKindExecute),
				RawInput:   map[string]any{"command": "pytest -q", "directory": "/workspace/sub", "description": "运行回归"},
				Meta:       map[string]any{"toolName": "run_shell_command"},
			},
		})
		if qwenGot.ToolName != "run_shell_command" || qwenGot.Reason != "运行回归" {
			t.Fatalf("unexpected qwen permission: %+v", qwenGot)
		}

		claudeClient := NewClient("claude", &harness.Configuration{}, port.Observer{
			Current: func() *port.Turn { return turn },
		}, func() string { return "sess-claude" })
		claudeGot := claudeClient.buildPermissionRequest(acp.RequestPermissionRequest{
			ToolCall: acp.ToolCallUpdate{
				ToolCallId: "call-claude",
				Title:      new("make build"),
				Kind:       new(acp.ToolKindExecute),
				RawInput:   map[string]any{"command": "make build", "command_description": "构建产物"},
			},
		})
		if claudeGot.Reason != "构建产物" {
			t.Fatalf("expected command_description as Reason, got %q", claudeGot.Reason)
		}

		codexClient := NewClient("codex", &harness.Configuration{}, port.Observer{
			Current: func() *port.Turn { return turn },
		}, func() string { return "sess-codex" })
		codexGot := codexClient.buildPermissionRequest(acp.RequestPermissionRequest{
			ToolCall: acp.ToolCallUpdate{
				ToolCallId: "call-codex-edit",
				Title:      new("Editing files"),
				Kind:       new(acp.ToolKindEdit),
				Locations:  []acp.ToolCallLocation{{Path: "src/app.ts"}},
			},
		})
		if codexGot.Title != "Editing files: src/app.ts" {
			t.Fatalf("expected Codex Editing files title with path, got %q", codexGot.Title)
		}

		piClient := NewClient("pi", &harness.Configuration{}, port.Observer{
			Current: func() *port.Turn { return turn },
		}, func() string { return "sess-pi" })
		piGot := piClient.buildPermissionRequest(acp.RequestPermissionRequest{
			ToolCall: acp.ToolCallUpdate{
				ToolCallId: "call-pi-grep",
				Title:      new("grep"),
				Kind:       new(acp.ToolKindSearch),
				RawInput:   map[string]any{"pattern": "TODO", "path": "src/"},
			},
		})
		if piGot.Title != "grep: src/" {
			t.Fatalf("expected Pi grep title with path, got %q", piGot.Title)
		}
	})
}
