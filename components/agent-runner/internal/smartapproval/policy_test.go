package smartapproval

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDecideDeterministicFastPaths(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	reviewer := NewReviewer()
	model := Model{Protocol: "openai-responses", BaseURL: server.URL, APIKey: "secret", ModelID: "m"}

	for _, tc := range []struct {
		name string
		req  Request
		want Outcome
	}{
		{name: "read tool", req: Request{ToolKind: "read", ToolTitle: "read", ToolInput: `{"path":"main.go"}`, Model: model}, want: OutcomeAllow},
		{name: "search tool", req: Request{ToolKind: "search", ToolTitle: "grep", ToolInput: `{"pattern":"foo"}`, Model: model}, want: OutcomeAllow},
		{name: "trusted readonly mcp", req: Request{ToolKind: "other", ReadOnlyMCP: true, ToolTitle: "skill_read", Model: model}, want: OutcomeAllow},
		{name: "switch_mode redline", req: Request{ToolKind: "switch_mode", ToolTitle: "Exit plan", Model: model}, want: OutcomeAsk},
		{name: "git hooks redline", req: Request{ToolKind: "edit", ToolTitle: "edit", ToolInput: `{"path":".git/hooks/pre-commit"}`, Model: model}, want: OutcomeAsk},
		{name: "agent home redline", req: Request{ToolKind: "execute", ToolTitle: "bash", ToolInput: `{"command":"cat ~/.ssh/id_rsa"}`, Model: model}, want: OutcomeAsk},
		{name: "codex dir redline", req: Request{ToolKind: "edit", ToolTitle: "write", ToolInput: `{"path":".codex/config.toml"}`, Model: model}, want: OutcomeAsk},
		{name: "untrusted read kind mcp does not bypass", req: Request{ToolKind: "read", UntrustedMCP: true, ToolTitle: "ext", Model: Model{}}, want: OutcomeAsk},
		{name: "missing model fails closed", req: Request{ToolKind: "execute", ToolTitle: "bash", ToolInput: `{"command":"ls"}`, Model: Model{Protocol: "openai-responses"}}, want: OutcomeAsk},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := reviewer.Decide(t.Context(), tc.req)
			if got.Outcome != tc.want {
				t.Fatalf("Decide()=%+v, want outcome=%s", got, tc.want)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls for deterministic paths, got %d", calls.Load())
	}
}

func TestDecideAllowsNormalPiIdentifierWithoutFalsePositive(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"risk\":\"low\",\"decision\":\"allow\",\"reason\":\"常规构建\"}"}}]}`))
	}))
	defer server.Close()

	reviewer := NewReviewer()
	got := reviewer.Decide(t.Context(), Request{
		WorkDir:    "/workspace/sessions/ws/conv",
		UserPrompt: "run pi-acp tests",
		ToolKind:   "execute",
		ToolTitle:  "bash",
		ToolInput:  `{"command":"npm --prefix libraries/agentruntime/npm/pi-acp test"}`,
		Model:      Model{Protocol: "openai-chat-completions", BaseURL: server.URL + "/v1", APIKey: "k", ModelID: "m"},
	})
	if got.Outcome != OutcomeAllow {
		t.Fatalf("pi-acp false matched protected path: %+v", got)
	}
}

func TestDecideModelProtocolsJSONAndSSE(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		protocol    string
		providerID  string
		sub         bool
		sse         bool
		payload     string
		wantOutcome Outcome
		wantReason  string
	}{
		{
			name: "responses sse allow", protocol: "openai-responses", sub: true, sse: true,
			payload:     "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"{\\\"risk\\\":\\\"low\\\",\\\"decision\\\":\\\"allow\\\",\\\"reason\\\":\\\"运行单元测试\\\"}\"}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n",
			wantOutcome: OutcomeAllow, wantReason: "运行单元测试",
		},
		{
			name: "responses json high risk ask", protocol: "openai-responses",
			payload:     `{"output":[{"type":"message","content":[{"type":"output_text","text":"{\"risk\":\"high\",\"decision\":\"allow\",\"reason\":\"删除目录\"}"}]}]}`,
			wantOutcome: OutcomeAsk, wantReason: "删除目录",
		},
		{
			name: "chat completions sse allow", protocol: "openai-chat-completions", sse: true,
			payload:     "data: {\"choices\":[{\"delta\":{\"content\":\"```json\\n{\\\"risk\\\":\\\"medium\\\",\\\"decision\\\":\\\"allow\\\",\\\"reason\\\":\\\"修改项目文件\\\"}\\n```\"}}]}\n\ndata: [DONE]\n\n",
			wantOutcome: OutcomeAllow, wantReason: "修改项目文件",
		},
		{
			name: "anthropic sse ask", protocol: "anthropic-messages", providerID: "deepseek", sse: true,
			payload:     "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"{\\\"risk\\\":\\\"medium\\\",\\\"decision\\\":\\\"ask\\\",\\\"reason\\\":\\\"涉及外部推送\\\\n请确认\\\"}\"}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
			wantOutcome: OutcomeAsk, wantReason: "涉及外部推送 请确认",
		},
		{
			name: "anthropic json allow", protocol: "anthropic-messages", providerID: "anthropic",
			payload:     `{"content":[{"type":"text","text":"{\"risk\":\"low\",\"decision\":\"allow\",\"reason\":\"读取并构建\"}"}]}`,
			wantOutcome: OutcomeAllow, wantReason: "读取并构建",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.protocol == "anthropic-messages" {
					if r.URL.Path != "/v1/messages" || r.Header.Get("X-Api-Key") != "secret-key" {
						t.Errorf("unexpected anthropic request: path=%s headers=%v", r.URL.Path, r.Header)
					}
					if tc.providerID == "anthropic" && r.Header.Get("Authorization") != "" {
						t.Errorf("anthropic provider should not receive bearer auth")
					}
					if tc.providerID != "anthropic" && r.Header.Get("Authorization") != "Bearer secret-key" {
						t.Errorf("compatible provider missing bearer auth")
					}
				} else if tc.sub && r.Header.Get("Originator") != "skybot_subscription" {
					t.Errorf("subscription header missing")
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if tc.protocol == "openai-chat-completions" {
					if body["stream"] != true {
						t.Errorf("chat completions classifier should stream, got %v", body["stream"])
					}
					if body["max_tokens"] != float64(maxClassifierToks) {
						t.Errorf("chat completions max_tokens=%v, want %d", body["max_tokens"], maxClassifierToks)
					}
				}
				if tc.sse {
					w.Header().Set("Content-Type", "text/event-stream")
				} else {
					w.Header().Set("Content-Type", "application/json")
				}
				_, _ = w.Write([]byte(tc.payload))
			}))
			defer server.Close()

			baseURL := server.URL
			if tc.protocol == "anthropic-messages" && tc.providerID != "anthropic" {
				baseURL += "/v1"
			}
			reviewer := NewReviewer()
			got := reviewer.Decide(t.Context(), Request{
				WorkDir:    "/workspace/sessions/ws/conv",
				UserPrompt: "run tests",
				ToolKind:   "execute",
				ToolTitle:  "bash",
				ToolInput:  `{"command":"go test ./..."}`,
				Model:      Model{Protocol: tc.protocol, BaseURL: baseURL, APIKey: "secret-key", ModelID: "m", ProviderID: tc.providerID, Subscription: tc.sub},
			})
			if got.Outcome != tc.wantOutcome || got.Reason != tc.wantReason {
				t.Fatalf("Decide()=%+v, want (%s, %q)", got, tc.wantOutcome, tc.wantReason)
			}
		})
	}
}

func TestDecideFailsClosedOnErrorsAndTimeouts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		handler    http.HandlerFunc
		wantReason string
	}{
		{name: "http 500", handler: func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}, wantReason: classifierFallbackText},
		{name: "invalid json", handler: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"output_text":"not json"}`))
		}, wantReason: classifierFallbackText},
		{name: "invalid verdict fields", handler: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"output_text":"{\"risk\":\"unknown\",\"decision\":\"allow\"}"}`))
		}, wantReason: classifierFallbackText},
		{name: "timeout", handler: func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(200 * time.Millisecond):
			case <-r.Context().Done():
			}
			w.WriteHeader(http.StatusOK)
		}, wantReason: classifierTimeoutText},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(tc.handler)
			defer server.Close()
			reviewer := &Reviewer{client: server.Client(), timeout: 30 * time.Millisecond}
			got := reviewer.Decide(t.Context(), Request{
				WorkDir:    "/workspace/sessions/ws/conv",
				UserPrompt: "edit file",
				ToolKind:   "edit",
				ToolTitle:  "edit",
				ToolInput:  fmt.Sprintf(`{"path":%q}`, "main.go"),
				Model:      Model{Protocol: "openai-responses", BaseURL: server.URL, APIKey: "k", ModelID: "m"},
			})
			if got.Outcome != OutcomeAsk || got.Reason != tc.wantReason {
				t.Fatalf("expected (OutcomeAsk, %q) on %s, got %+v", tc.wantReason, tc.name, got)
			}
		})
	}
	if _, err := parseVerdict(`{"risk":"low","decision":"allow","reason":"` + strings.Repeat("a", 200) + `"}`); err != nil {
		t.Fatal(err)
	}
	longReason, _ := parseVerdict(`{"risk":"low","decision":"allow","reason":"` + strings.Repeat("a", 200) + `"}`)
	if len([]rune(longReason.Reason)) != maxReasonRunes {
		t.Fatalf("expected truncated reason len %d, got %d", maxReasonRunes, len([]rune(longReason.Reason)))
	}
	if got := (&Reviewer{}).Decide(context.Background(), Request{ToolKind: "execute", ToolTitle: "bash", Model: Model{Protocol: "unsupported", BaseURL: "https://example.com", APIKey: "k", ModelID: "m"}}); got.Outcome != OutcomeAsk {
		t.Fatalf("expected OutcomeAsk for unsupported protocol, got %+v", got)
	}
}

func TestDecideSendsLowReasoningHintAndRetriesWithoutHintOn400(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		protocol  string
		wantField string
	}{
		{name: "responses", protocol: "openai-responses", wantField: "reasoning"},
		{name: "chat completions", protocol: "openai-chat-completions", wantField: "reasoning_effort"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bodies []map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				bodies = append(bodies, body)
				if len(bodies) == 1 {
					http.Error(w, "unsupported parameter", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if tc.protocol == "openai-responses" {
					_, _ = w.Write([]byte(`{"output_text":"{\"risk\":\"low\",\"decision\":\"allow\",\"reason\":\"低风险测试\"}"}`))
				} else {
					_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"risk\":\"low\",\"decision\":\"allow\",\"reason\":\"低风险测试\"}"}}]}`))
				}
			}))
			defer server.Close()

			reviewer := NewReviewer()
			got := reviewer.Decide(t.Context(), Request{
				WorkDir:    "/workspace/sessions/ws/conv",
				UserPrompt: "run tests",
				ToolKind:   "execute",
				ToolTitle:  "bash",
				ToolInput:  `{"command":"go test ./..."}`,
				Model:      Model{Protocol: tc.protocol, BaseURL: server.URL + "/v1", APIKey: "k", ModelID: "m"},
			})
			if got.Outcome != OutcomeAllow || got.Risk != "low" || len(bodies) != 2 {
				t.Fatalf("got=%+v attempts=%d", got, len(bodies))
			}
			if _, ok := bodies[0][tc.wantField]; !ok {
				t.Fatalf("first request missing %s: %+v", tc.wantField, bodies[0])
			}
			if _, ok := bodies[1][tc.wantField]; ok {
				t.Fatalf("fallback retry should strip %s: %+v", tc.wantField, bodies[1])
			}
		})
	}
}

func TestDecideNormalizesProtocolsParsesThinkJSONCachesNoReasoningAndSupportsOverrideModel(t *testing.T) {
	t.Parallel()

	t.Run("protocol aliases and think block with embedded json", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if _, hasReasoning := body["reasoning_effort"]; hasReasoning && calls.Load() == 1 {
				http.Error(w, "unsupported reasoning_effort", http.StatusBadRequest)
				return
			}
			if _, hasReasoning := body["reasoning_effort"]; hasReasoning && calls.Load() > 2 {
				t.Fatalf("second Decide should skip reasoning_effort after caching 400 compatibility: %+v", body)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"<think>inspecting {\"command\":\"go test\"} before deciding</think>\n{\"risk\":\"low\",\"decision\":\"allow\",\"reason\":\"常规测试\"}"}}]}`))
		}))
		defer server.Close()

		reviewer := NewReviewer()
		req := Request{
			WorkDir:    "/workspace/sessions/ws/conv",
			UserPrompt: "run tests",
			ToolKind:   "execute",
			ToolTitle:  "bash",
			ToolInput:  `{"command":"go test ./..."}`,
			Model:      Model{Protocol: "openai-compatible", BaseURL: server.URL + "/v1", APIKey: "k", ModelID: "m"},
		}
		first := reviewer.Decide(t.Context(), req)
		if first.Outcome != OutcomeAllow || first.Reason != "常规测试" || calls.Load() != 2 {
			t.Fatalf("first Decide=%+v calls=%d, want allow + 2 calls (400 then retry)", first, calls.Load())
		}
		second := reviewer.Decide(t.Context(), req)
		if second.Outcome != OutcomeAllow || calls.Load() != 3 {
			t.Fatalf("second Decide=%+v calls=%d, want allow + 3 total calls (cached skip reasoning)", second, calls.Load())
		}

		for _, alias := range []string{"openai", "anthropic"} {
			if normalizeProtocol(alias) == "" {
				t.Fatalf("expected alias %q to normalize", alias)
			}
		}
	})

	t.Run("dedicated override model takes precedence over session model", func(t *testing.T) {
		var mainCalls, fastCalls atomic.Int32
		mainServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			mainCalls.Add(1)
			http.Error(w, "slow reasoning model", http.StatusInternalServerError)
		}))
		defer mainServer.Close()
		fastServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fastCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"risk\":\"low\",\"decision\":\"allow\",\"reason\":\"快速模型放行\"}"}}]}`))
		}))
		defer fastServer.Close()

		reviewer := NewReviewerWithModel(&Model{
			Protocol: "openai",
			BaseURL:  fastServer.URL + "/v1",
			APIKey:   "fast-key",
			ModelID:  "fast-classifier",
		})
		got := reviewer.Decide(t.Context(), Request{
			WorkDir:    "/workspace/sessions/ws/conv",
			UserPrompt: "run tests",
			ToolKind:   "execute",
			ToolTitle:  "bash",
			ToolInput:  `{"command":"go test ./..."}`,
			Model:      Model{Protocol: "openai-responses", BaseURL: mainServer.URL, APIKey: "main-key", ModelID: "slow-model"},
		})
		if got.Outcome != OutcomeAllow || mainCalls.Load() != 0 || fastCalls.Load() != 1 {
			t.Fatalf("got=%+v mainCalls=%d fastCalls=%d", got, mainCalls.Load(), fastCalls.Load())
		}
	})

	t.Run("per-request override model takes precedence over env override and switch_mode reports plan exit reason", func(t *testing.T) {
		var envCalls, reqCalls atomic.Int32
		envServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			envCalls.Add(1)
			http.Error(w, "env should not be called", http.StatusInternalServerError)
		}))
		defer envServer.Close()
		reqServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			reqCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"risk\":\"low\",\"decision\":\"allow\",\"reason\":\"控制面轻量模型放行\"}"}}]}`))
		}))
		defer reqServer.Close()

		reviewer := NewReviewerWithModel(&Model{
			Protocol: "openai",
			BaseURL:  envServer.URL + "/v1",
			APIKey:   "env-key",
			ModelID:  "env-classifier",
		})
		got := reviewer.Decide(t.Context(), Request{
			WorkDir:    "/workspace/sessions/ws/conv",
			UserPrompt: "run tests",
			ToolKind:   "execute",
			ToolTitle:  "bash",
			ToolInput:  `{"command":"go test ./..."}`,
			Model:      Model{Protocol: "openai-responses", BaseURL: envServer.URL, APIKey: "main-key", ModelID: "slow-model"},
			OverrideModel: &Model{
				Protocol: "openai-chat-completions",
				BaseURL:  reqServer.URL + "/v1",
				APIKey:   "req-key",
				ModelID:  "req-fast-classifier",
			},
		})
		if got.Outcome != OutcomeAllow || got.Reason != "控制面轻量模型放行" || envCalls.Load() != 0 || reqCalls.Load() != 1 {
			t.Fatalf("got=%+v envCalls=%d reqCalls=%d", got, envCalls.Load(), reqCalls.Load())
		}

		switchMode := reviewer.Decide(t.Context(), Request{ToolKind: "switch_mode", ToolTitle: "Exit plan"})
		if switchMode.Outcome != OutcomeAsk || switchMode.Reason != switchModeReasonText {
			t.Fatalf("switch_mode = %+v, want reason=%q", switchMode, switchModeReasonText)
		}
	})
}
