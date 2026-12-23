package platformmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

// 验证 MCP 会话在正常、超限、非法输出、超时、伪造哨兵文本及并发调用下的错误身份合同。
func TestSessionErrorClassificationAndConcurrencyContract(t *testing.T) {
	const secretText = "mcp-secret-output-8841"
	newSession := func(t *testing.T, timeout time.Duration, maxOut int, fn agentruntime.RuntimeToolExecutorFunc) *Session {
		t.Helper()
		tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{
			Kind:           agentruntime.RuntimeToolQuery,
			Name:           "mcp_contract",
			Version:        "v1",
			Description:    "Contract verification tool.",
			InputSchema:    json.RawMessage(`{"type":"object","properties":{"mode":{"type":"string"}},"additionalProperties":false}`),
			OutputSchema:   json.RawMessage(`{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}},"additionalProperties":false}`),
			Timeout:        timeout,
			MaxOutputBytes: maxOut,
		}}, fn)
		if err != nil {
			t.Fatalf("NewRuntimeTools() = %v", err)
		}
		session, err := NewSession(t.Context(), "turn-contract", "ws-contract", tools)
		if err != nil {
			t.Fatalf("NewSession() = %v", err)
		}
		t.Cleanup(func() {
			if err := session.Close(); err != nil {
				t.Errorf("Close() = %v", err)
			}
		})
		return session
	}

	t.Run("oversized, invalid, timeout, and forged error text classification", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			timeout time.Duration
			maxOut  int
			fn      agentruntime.RuntimeToolExecutorFunc
			wantErr error
		}{
			{
				name:    "output exceeds MaxOutputBytes",
				timeout: time.Second,
				maxOut:  24,
				fn: func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
					return json.RawMessage(`{"ok":true,"leak":"` + secretText + `"}`), nil
				},
				wantErr: ErrToolOutputTooLarge,
			},
			{
				name:    "output violates OutputSchema",
				timeout: time.Second,
				maxOut:  256,
				fn: func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
					return json.RawMessage(`{"wrong":"` + secretText + `"}`), nil
				},
				wantErr: ErrToolOutputInvalid,
			},
			{
				name:    "output is non-JSON",
				timeout: time.Second,
				maxOut:  256,
				fn: func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
					return json.RawMessage(`not-json-` + secretText), nil
				},
				wantErr: ErrToolOutputInvalid,
			},
			{
				name:    "tool deadline exceeded",
				timeout: 30 * time.Millisecond,
				maxOut:  256,
				fn: func(ctx context.Context, _ agentruntime.RuntimeToolCall) (json.RawMessage, error) {
					<-ctx.Done()
					return nil, ctx.Err()
				},
				wantErr: ErrToolTimeout,
			},
			{
				name:    "forged tool_timeout text cannot spoof ErrToolTimeout",
				timeout: time.Second,
				maxOut:  256,
				fn: func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
					return nil, errors.New("tool_timeout")
				},
				wantErr: ErrToolCall,
			},
			{
				name:    "forged tool_output_too_large text cannot spoof ErrToolOutputTooLarge",
				timeout: time.Second,
				maxOut:  256,
				fn: func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
					return nil, errors.New("tool_output_too_large")
				},
				wantErr: ErrToolCall,
			},
			{
				name:    "forged invalid_tool_output text cannot spoof ErrToolOutputInvalid",
				timeout: time.Second,
				maxOut:  256,
				fn: func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
					return nil, errors.New("invalid_tool_output")
				},
				wantErr: ErrToolCall,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				session := newSession(t, tc.timeout, tc.maxOut, tc.fn)
				out, err := session.CallTool(t.Context(), "mcp_contract__v1", json.RawMessage(`{}`))
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("CallTool() = %s, %v; want %v", out, err, tc.wantErr)
				}
				if strings.Contains(fmt.Sprint(err), secretText) || strings.Contains(string(out), secretText) {
					t.Fatalf("CallTool() leaked raw secret in error/output")
				}
			})
		}
	})

	t.Run("concurrent mixed success and error calls stay race-free", func(t *testing.T) {
		session := newSession(t, time.Second, 32, func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			var args struct {
				Mode string `json:"mode"`
			}
			_ = json.Unmarshal(call.Arguments, &args)
			switch args.Mode {
			case "ok":
				return json.RawMessage(`{"ok":true}`), nil
			case "large":
				return json.RawMessage(`{"ok":true,"pad":"123456789012345678901234567890"}`), nil
			default:
				return json.RawMessage(`{"bad":true}`), nil
			}
		})

		const workers = 16
		var wg sync.WaitGroup
		errs := make(chan error, workers)
		for i := range workers {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				switch idx % 3 {
				case 0:
					out, err := session.CallTool(t.Context(), "mcp_contract__v1", json.RawMessage(`{"mode":"ok"}`))
					if err != nil || string(out) != `{"ok":true}` {
						errs <- fmt.Errorf("worker %d ok: out=%s err=%w", idx, out, err)
					}
				case 1:
					_, err := session.CallTool(t.Context(), "mcp_contract__v1", json.RawMessage(`{"mode":"large"}`))
					if !errors.Is(err, ErrToolOutputTooLarge) {
						errs <- fmt.Errorf("worker %d large: err=%w", idx, err)
					}
				default:
					_, err := session.CallTool(t.Context(), "mcp_contract__v1", json.RawMessage(`{"mode":"invalid"}`))
					if !errors.Is(err, ErrToolOutputInvalid) {
						errs <- fmt.Errorf("worker %d invalid: err=%w", idx, err)
					}
				}
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Error(err)
		}
	})
}
