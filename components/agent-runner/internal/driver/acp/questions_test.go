package acpdriver

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	acp "github.com/coder/acp-go-sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type questionAuthTransport struct{ token string }

func (t questionAuthTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", t.token)
	return http.DefaultTransport.RoundTrip(r)
}
func callWorkflowMCP(ctx context.Context, server acp.McpServer) (*mcp.CallToolResult, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "workflow-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.Http.Url, HTTPClient: &http.Client{Transport: questionAuthTransport{server.Http.Headers[0].Value}}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return session.CallTool(ctx, &mcp.CallToolParams{Name: "skymythos_ask_user__v1", Arguments: map[string]any{"message": "排序？", "schema": map[string]any{"type": "object", "properties": map[string]any{"sort": map[string]any{"type": "string"}}, "required": []string{"sort"}}}})
}

func TestWorkflowQuestionMCPIsAuthenticatedAndReturnsOriginalAnswer(t *testing.T) {
	calls := make(chan string, 1)
	bridge, err := startWorkflowQuestions(t.Context(), func(ctx context.Context, id, message string, schema json.RawMessage) (uq.Question, error) {
		calls <- id
		if message != "排序？" || uq.ValidateSchema(schema) != nil {
			t.Errorf("invalid input %s %s", message, schema)
		}
		return uq.Question{ID: "question-1", State: uq.StateAnswered, Answers: json.RawMessage(`{"sort":"updated"}`)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	server := bridge.Server
	response, err := http.Get(server.Http.Url)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status %d", response.StatusCode)
	}
	out, err := callWorkflowMCP(t.Context(), server)
	if err != nil || out.IsError {
		t.Fatalf("MCP result %+v %v", out, err)
	}
	raw, _ := json.Marshal(out)
	if !strings.Contains(string(raw), "updated") {
		t.Fatalf("answer not returned %s", raw)
	}
	if id := <-calls; id == "" {
		t.Fatal("missing stable call identity")
	}
}

// 真实子进程通过 ACP session/new 收到 MCP 能力，再从原工具调用取回答案。
func TestACPDriverInjectsWorkflowQuestionToolIntoSession(t *testing.T) {
	for _, runtimeID := range []string{"codex", "claude", "pi", "legacy-without-http"} {
		t.Run(runtimeID, func(t *testing.T) {
			unavailable := runtimeID == "legacy-without-http"
			if unavailable {
				runtimeID = "codex"
			}
			root := t.TempDir()
			work := filepath.Join(root, "work")
			output := filepath.Join(root, "attempt", "outputs")
			os.MkdirAll(work, 0700)
			os.MkdirAll(output, 0700)
			resolved := model.Resolved{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Model: "profile", ProviderID: "openai", ModelID: "gpt-test", BaseURL: "https://gateway.invalid/v1", Secret: "secret"}
			if runtimeID == "claude" {
				resolved.ProviderID = "anthropic"
				resolved.Protocol = "anthropic"
			}
			environment := []string{"GO_WANT_ACP_HELPER=1", "GO_ACP_ASK_QUESTION=1"}
			if unavailable {
				environment = []string{"GO_WANT_ACP_HELPER=1", "GO_ACP_NO_HTTP=1"}
			}
			var warned atomic.Bool
			driver, err := New(Config{Adapters: map[string]Adapter{runtimeID: {RuntimeID: runtimeID, Version: "test", Command: []string{os.Args[0], "-test.run=TestACPHelperProcess", "--"}}}, Model: resolved, Environment: environment, Emit: func(event dagrun.Event) {
				if event.Type == "session.capability.unavailable" {
					warned.Store(true)
				}
			}})
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			request := dagrun.StageRequest{TaskID: "task", Attempt: 1, Stage: dagrun.Stage{ID: "search", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: runtimeID, AdapterVersion: "test", ProtocolVersion: 1}}, Model: dagrun.ModelSelection{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Profile: "profile", ProviderID: resolved.ProviderID, Protocol: resolved.Protocol, ModelID: "gpt-test"}, WorkDir: work, RuntimeDir: root, AttemptDir: filepath.Dir(output), OutputDir: output, AskQuestion: func(_ context.Context, id, message string, schema json.RawMessage) (uq.Question, error) {
				calls++
				return uq.Question{ID: "question", State: uq.StateAnswered, Answers: json.RawMessage(`{"sort":"updated"}`)}, nil
			}}
			if err = driver.Execute(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			want := 1
			if unavailable {
				want = 0
				if !warned.Load() {
					t.Fatal("capability loss was silent")
				}
			}
			if calls != want {
				t.Fatalf("tool invocation count %d", calls)
			}
		})
	}
}

func TestWorkflowQuestionInterruptCancelsOnlyCurrentCalls(t *testing.T) {
	started := make(chan struct{}, 2)
	bridge, err := startWorkflowQuestions(t.Context(), func(ctx context.Context, _ string, _ string, _ json.RawMessage) (uq.Question, error) {
		started <- struct{}{}
		<-ctx.Done()
		return uq.Question{}, ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	for range 2 {
		done := make(chan struct{})
		go func() { defer close(done); _, _ = callWorkflowMCP(t.Context(), bridge.Server) }()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("tool did not enter wait")
		}
		bridge.Interrupt()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("stop did not release current wait")
		}
	}
}
