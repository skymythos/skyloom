package remote

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
)

// 验证 remote.Client.executeTool 对所有工具调用/输出错误路径的协议错误码映射与敏感信息脱敏合同。
func TestExecuteToolErrorClassificationContract(t *testing.T) {
	const secretLeak = "secret-raw-payload-token-9942"
	newTool := func(t *testing.T, timeout time.Duration, maxOut int, fn agentruntime.RuntimeToolExecutorFunc) agentruntime.RuntimeTool {
		t.Helper()
		tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{
			Kind:           agentruntime.RuntimeToolQuery,
			Name:           "remote_contract",
			Version:        "v1",
			Description:    "Contract test tool.",
			InputSchema:    json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}},"additionalProperties":false}`),
			OutputSchema:   json.RawMessage(`{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}},"additionalProperties":false}`),
			Timeout:        timeout,
			MaxOutputBytes: maxOut,
		}}, fn)
		if err != nil {
			t.Fatalf("NewRuntimeTools() = %v", err)
		}
		return tools[0]
	}

	req := agentruntime.RuntimeRequest{TurnID: "turn-1", WorkspaceID: "ws-1"}
	client := &Client{}

	t.Run("valid output passes through unchanged", func(t *testing.T) {
		tool := newTool(t, time.Second, 64, func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":true}`), nil
		})
		res := client.executeTool(t.Context(), req, map[string]agentruntime.RuntimeTool{tool.Definition().ProviderName(): tool}, &agentbotv1.ToolCall{
			CallId: "c1", Name: tool.Definition().ProviderName(), ArgumentsJson: []byte(`{"q":"hi"}`),
		})
		if res.ErrorCode != "" || string(res.OutputJson) != `{"ok":true}` {
			t.Fatalf("executeTool() = code=%q out=%s; want success", res.ErrorCode, res.OutputJson)
		}
	})

	t.Run("unknown tool, empty callId, invalid JSON args map to tool_unavailable", func(t *testing.T) {
		tool := newTool(t, time.Second, 64, func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":true}`), nil
		})
		index := map[string]agentruntime.RuntimeTool{tool.Definition().ProviderName(): tool}
		for _, tc := range []*agentbotv1.ToolCall{
			{CallId: "c1", Name: "missing__v1", ArgumentsJson: []byte(`{}`)},
			{CallId: "   ", Name: tool.Definition().ProviderName(), ArgumentsJson: []byte(`{}`)},
			{CallId: "c1", Name: tool.Definition().ProviderName(), ArgumentsJson: []byte(`{bad`)},
		} {
			res := client.executeTool(t.Context(), req, index, tc)
			if res.ErrorCode != "tool_unavailable" || len(res.OutputJson) != 0 {
				t.Fatalf("executeTool(%v) = code=%q out=%s; want tool_unavailable", tc, res.ErrorCode, res.OutputJson)
			}
		}
	})

	t.Run("schema violation or cross-workspace injection maps to invalid_arguments", func(t *testing.T) {
		tool := newTool(t, time.Second, 64, func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":true}`), nil
		})
		index := map[string]agentruntime.RuntimeTool{tool.Definition().ProviderName(): tool}
		for _, rawArgs := range []string{`{"extra":1}`, `{"workspaceId":"ws-evil"}`} {
			res := client.executeTool(t.Context(), req, index, &agentbotv1.ToolCall{
				CallId: "c1", Name: tool.Definition().ProviderName(), ArgumentsJson: []byte(rawArgs),
			})
			if res.ErrorCode != "invalid_arguments" || len(res.OutputJson) != 0 {
				t.Fatalf("executeTool(%s) = code=%q; want invalid_arguments", rawArgs, res.ErrorCode)
			}
		}
	})

	t.Run("oversized, malformed, or schema-invalid outputs map to invalid_output without leaking payload", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			out  json.RawMessage
		}{
			{name: "oversized", out: json.RawMessage(`{"ok":true,"pad":"` + secretLeak + strings.Repeat("x", 64) + `"}`)},
			{name: "non-json", out: json.RawMessage(`not-json-` + secretLeak)},
			{name: "schema mismatch", out: json.RawMessage(`{"ok":"` + secretLeak + `"}`)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tool := newTool(t, time.Second, 32, func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
					return tc.out, nil
				})
				res := client.executeTool(t.Context(), req, map[string]agentruntime.RuntimeTool{tool.Definition().ProviderName(): tool}, &agentbotv1.ToolCall{
					CallId: "c1", Name: tool.Definition().ProviderName(), ArgumentsJson: []byte(`{}`),
				})
				if res.ErrorCode != "invalid_output" {
					t.Fatalf("executeTool(%s) = code=%q; want invalid_output", tc.name, res.ErrorCode)
				}
				if len(res.OutputJson) != 0 || strings.Contains(res.String(), secretLeak) {
					t.Fatalf("executeTool(%s) leaked raw output: %s", tc.name, res.String())
				}
			})
		}
	})

	t.Run("executor error, rejection, and timeout map to tool_failed without leaking secret", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			fn   agentruntime.RuntimeToolExecutorFunc
		}{
			{
				name: "ordinary error",
				fn: func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
					return nil, errors.New(secretLeak)
				},
			},
			{
				name: "platform rejected",
				fn: func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
					return nil, agentruntime.ErrPlatformOperationRejected
				},
			},
			{
				name: "timeout",
				fn: func(ctx context.Context, _ agentruntime.RuntimeToolCall) (json.RawMessage, error) {
					<-ctx.Done()
					return nil, ctx.Err()
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tool := newTool(t, 25*time.Millisecond, 64, tc.fn)
				res := client.executeTool(t.Context(), req, map[string]agentruntime.RuntimeTool{tool.Definition().ProviderName(): tool}, &agentbotv1.ToolCall{
					CallId: "c1", Name: tool.Definition().ProviderName(), ArgumentsJson: []byte(`{}`),
				})
				if res.ErrorCode != "tool_failed" {
					t.Fatalf("executeTool(%s) = code=%q; want tool_failed", tc.name, res.ErrorCode)
				}
				if len(res.OutputJson) != 0 || strings.Contains(res.String(), secretLeak) {
					t.Fatalf("executeTool(%s) leaked raw error: %s", tc.name, res.String())
				}
			})
		}
	})
}
