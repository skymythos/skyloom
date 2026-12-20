package eino_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/remote"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
)

// TestPlanExecutionAcrossRealRuntimes keeps the Control Plane plan boundary in
// the loop while exercising each provider codec and the optional Agent Bot RPC
// hop. The fixture intentionally returns ordinary assistant text after an
// in-progress plan: that text must start a new execution window, not complete
// the Turn.
func TestPlanExecutionAcrossRealRuntimes(t *testing.T) {
	protocols := []modelconfig.ModelProtocol{
		modelconfig.ModelProtocolOpenAIResponses,
		modelconfig.ModelProtocolAnthropicMessages,
		modelconfig.ModelProtocolOpenAIChatCompletions,
	}
	for _, protocol := range protocols {
		for _, useRemote := range []bool{false, true} {
			name := string(protocol) + "/local"
			if useRemote {
				name = string(protocol) + "/remote"
			}
			t.Run(name, func(t *testing.T) {
				fixture := newPlanProviderFixture(t, protocol)
				defer fixture.Close()

				localRuntime, err := eino.New()
				if err != nil {
					t.Fatal(err)
				}
				var runtime agentruntime.Runtime = localRuntime
				if useRemote {
					client, cleanup := startPlanRemoteRuntime(t, localRuntime)
					defer cleanup()
					runtime = client
				}
				executePlanTurn(t, runtime, protocol, fixture.URL)
				fixture.assert(t)
			})
		}
	}
}

type planProviderFixture struct {
	t        *testing.T
	protocol modelconfig.ModelProtocol
	mu       sync.Mutex
	bodies   []string
	calls    atomic.Int32
	*httptest.Server
}

func newPlanProviderFixture(t *testing.T, protocol modelconfig.ModelProtocol) *planProviderFixture {
	fixture := &planProviderFixture{t: t, protocol: protocol}
	fixture.Server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		fixture.mu.Lock()
		fixture.bodies = append(fixture.bodies, string(body))
		fixture.mu.Unlock()
		call := int(fixture.calls.Add(1))
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, fixture.response(call))
	}))
	return fixture
}

func (fixture *planProviderFixture) response(call int) string {
	entriesInProgress := `{"entries":[{"content":"核对状态","status":"in_progress","priority":"high"}]}`
	entriesCompleted := `{"entries":[{"content":"核对状态","status":"completed","priority":"high"}]}`
	finish := `{"status":"completed","summary":"验收完成","evidence":"独立验收查询确认目标状态为 verified","receiptIds":[2]}`
	toolName, args := "", ""
	switch call {
	case 1:
		toolName, args = agentruntime.NativePlanTool, entriesInProgress
	case 2:
		return fixture.text("仍在处理中")
	case 3:
		toolName, args = "get_status__v1", `{}`
	case 4:
		toolName, args = agentruntime.NativePlanTool, entriesCompleted
	case 5:
		toolName, args = "verify_status__v1", `{}`
	case 6:
		toolName, args = agentruntime.NativePlanFinishTool, finish
	default:
		fixture.t.Fatalf("provider received unexpected request %d", call)
	}
	return fixture.tool(call, toolName, args)
}

func (fixture *planProviderFixture) text(text string) string {
	switch fixture.protocol {
	case modelconfig.ModelProtocolOpenAIResponses:
		return `{"id":"resp_text","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"` + text + `"}]}],"usage":{"input_tokens":3,"output_tokens":1,"total_tokens":4}}`
	case modelconfig.ModelProtocolAnthropicMessages:
		return `{"id":"msg_text","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"` + text + `"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":1}}`
	default:
		return `{"id":"chat_text","object":"chat.completion","model":"gpt-test","choices":[{"index":0,"message":{"role":"assistant","content":"` + text + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`
	}
}

func (fixture *planProviderFixture) tool(call int, name, arguments string) string {
	switch fixture.protocol {
	case modelconfig.ModelProtocolOpenAIResponses:
		return `{"id":"resp_` + string(rune('0'+call)) + `","object":"response","output":[{"id":"fc_` + string(rune('0'+call)) + `","type":"function_call","status":"completed","call_id":"call_` + string(rune('0'+call)) + `","name":"` + name + `","arguments":` + quoteJSON(arguments) + `}],"usage":{"input_tokens":3,"output_tokens":1,"total_tokens":4}}`
	case modelconfig.ModelProtocolAnthropicMessages:
		return `{"id":"msg_` + string(rune('0'+call)) + `","type":"message","role":"assistant","model":"claude-test","content":[{"type":"tool_use","id":"call_` + string(rune('0'+call)) + `","name":"` + name + `","input":` + arguments + `}],"stop_reason":"tool_use","usage":{"input_tokens":3,"output_tokens":1}}`
	default:
		return `{"id":"chat_` + string(rune('0'+call)) + `","object":"chat.completion","model":"gpt-test","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"call_` + string(rune('0'+call)) + `","type":"function","function":{"name":"` + name + `","arguments":` + quoteJSON(arguments) + `}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`
	}
}

func quoteJSON(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func (fixture *planProviderFixture) assert(t *testing.T) {
	t.Helper()
	if calls := fixture.calls.Load(); calls != 6 {
		t.Fatalf("provider calls = %d, want 6", calls)
	}
	fixture.mu.Lock()
	bodies := append([]string(nil), fixture.bodies...)
	fixture.mu.Unlock()
	if len(bodies) != 6 || strings.Contains(bodies[1], `"reviewing":true`) {
		t.Fatalf("in-progress text must not enter review or finish: bodies=%q", bodies)
	}
	if !strings.Contains(bodies[3], "ready") {
		t.Fatalf("business tool output was not supplied to the same runtime window: %s", bodies[3])
	}
	if !strings.Contains(bodies[4], "reviewing") || !strings.Contains(bodies[4], "get_status__v1") {
		t.Fatalf("independent acceptance window lacks plan receipt state: %s", bodies[4])
	}
	if !strings.Contains(bodies[5], "verified") {
		t.Fatalf("acceptance must cite a fresh verification receipt: %s", bodies[5])
	}
}

func executePlanTurn(t *testing.T, runtime agentruntime.Runtime, protocol modelconfig.ModelProtocol, baseURL string) {
	t.Helper()
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	const snapshotSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-plan", UserID: "user-plan", Text: "完成并验收", IdempotencyKey: "plan-execution-" + string(protocol),
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA, ConversationType: workspaceagent.ConversationTypeAgentSession,
		Model: planModelLock(protocol, baseURL),
	})
	if err != nil {
		t.Fatal(err)
	}
	var executions atomic.Int32
	statusExecutor := workspaceagent.QueryToolExecutorFunc(func(_ context.Context, call workspaceagent.QueryToolCall) (json.RawMessage, error) {
		if call.WorkspaceID != "workspace-plan" || call.Name != "get_status" || call.Version != "v1" {
			t.Fatalf("unexpected business tool call: %#v", call)
		}
		executions.Add(1)
		return json.RawMessage(`{"status":"ready"}`), nil
	})
	verifyExecutor := workspaceagent.QueryToolExecutorFunc(func(_ context.Context, call workspaceagent.QueryToolCall) (json.RawMessage, error) {
		if call.WorkspaceID != "workspace-plan" || call.Name != "verify_status" || call.Version != "v1" {
			t.Fatalf("unexpected verification tool call: %#v", call)
		}
		executions.Add(1)
		return json.RawMessage(`{"verified":true}`), nil
	})
	registry, err := workspaceagent.NewQueryToolRegistry(workspaceagent.QueryToolRegistration{
		Definition: workspaceagent.QueryToolDefinition{Name: "get_status", Version: "v1", Description: "读取任务状态", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["status"],"properties":{"status":{"type":"string"}}}`), Timeout: time.Second, MaxOutputBytes: 1024},
		Executor:   statusExecutor,
	}, workspaceagent.QueryToolRegistration{
		Definition: workspaceagent.QueryToolDefinition{Name: "verify_status", Version: "v1", Description: "独立验收查询", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["verified"],"properties":{"verified":{"type":"boolean"}}}`), Timeout: time.Second, MaxOutputBytes: 1024},
		Executor:   verifyExecutor,
	})
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: "get_status", Version: "v1"}, workspaceagent.QueryToolRef{Name: "verify_status", Version: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		NativeInteractions: true, Repository: repository, Runtime: runtime,
		Principals: planPrincipalResolver{}, PersonalMemory: planSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA}}, Models: planModelResolver{model: modelconfig.FrozenModel{Capabilities: modelv1.Capabilities{MaxOutputTokens: 65536}, Protocol: protocol, BaseURL: baseURL, APIKey: "test-api-key", Model: "test-model"}},
		QueryTools: registry, ToolAuthorizer: authorizer, WorkerID: "plan-integration-worker",
		PlanExecution: workspaceagent.PlanExecutionPolicy{MaxWindows: 6, Timeout: time.Minute}, RuntimeBudget: agentruntime.RuntimeBudget{Timeout: 10 * time.Second, MaxModelCalls: 2, MaxToolCalls: 4},
	})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("ProcessOne processed=%v err=%v", processed, err)
	}
	detail, err := service.GetConversation(t.Context(), "user-plan", "workspace-plan", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if executions.Load() != 2 || len(detail.Turns) != 1 || detail.Turns[0].Status != workspaceagent.TurnSucceeded || len(detail.Messages) != 2 || detail.Messages[1].Text != "验收完成" {
		t.Fatalf("plan loop result: executions=%d turns=%#v messages=%#v", executions.Load(), detail.Turns, detail.Messages)
	}
}

type planPrincipalResolver struct{}

func (planPrincipalResolver) ResolveActivePrincipal(context.Context, string) (identity.Principal, error) {
	return identity.Principal{SubjectID: "user-plan", WorkspaceIDs: []string{"workspace-plan"}}, nil
}

type planSnapshotReader struct{ snapshot personalmemory.Snapshot }

func (reader planSnapshotReader) GetSnapshot(context.Context, identity.Principal, string) (personalmemory.Snapshot, error) {
	return reader.snapshot, nil
}

type planModelResolver struct{ model modelconfig.FrozenModel }

func (resolver planModelResolver) Lock(context.Context) (workspaceagent.ModelLock, error) {
	return workspaceagent.ModelLock{}, nil
}
func (resolver planModelResolver) Resolve(context.Context, workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	return resolver.model, nil
}

func planModelLock(protocol modelconfig.ModelProtocol, baseURL string) workspaceagent.ModelLock {
	return workspaceagent.ModelLock{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, LogicalModel: "test", ProviderID: "test", ModelID: "test-model", MaxOutputTokens: 65536, Protocol: protocol, BaseURL: baseURL}
}

func startPlanRemoteRuntime(t *testing.T, runtime agentruntime.Runtime) (*remote.Client, func()) {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	options, err := remote.ServerOptions("plan-integration-agent-bot-token-32-bytes")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(options...)
	implementation, err := remote.NewServer(runtime, 1)
	if err != nil {
		t.Fatal(err)
	}
	agentbotv1.RegisterAgentBotServiceServer(server, implementation)
	go func() { _ = server.Serve(listener) }()
	client, err := remote.NewClient(remote.ClientConfig{Endpoint: "http://bufnet", Token: "plan-integration-agent-bot-token-32-bytes", AllowInsecure: true, DialOptions: []grpc.DialOption{grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() })}})
	if err != nil {
		server.Stop()
		_ = listener.Close()
		t.Fatal(err)
	}
	return client, func() { _ = client.Close(); server.Stop(); _ = listener.Close() }
}
