package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/grpcpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
)

const testToken = "agent-bot-test-token-32-bytes-long"
const testTrustedContext = `{"userId":"user-1","workspaceId":"workspace-1","workspaceRole":"workspace_member"}`

func TestToolDefinitionKindAndScopeRoundTripsAcrossRemoteProtocol(t *testing.T) {
	definition := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Scope: agentruntime.RuntimeToolScopeIdentity, Name: "apply_flow", Version: "v1", Description: "apply", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}
	encoded := encodeToolDefinition(definition)
	if encoded.GetKind() != agentbotv1.ToolKind_TOOL_KIND_COMMAND || encoded.GetScope() != "identity" {
		t.Fatalf("encoded kind/scope = %s/%q", encoded.GetKind(), encoded.GetScope())
	}
	if decoded := decodeToolDefinition(encoded); decoded.Kind != agentruntime.RuntimeToolCommand || decoded.Scope != agentruntime.RuntimeToolScopeIdentity {
		t.Fatalf("decoded kind/scope = %s/%q", decoded.Kind, decoded.Scope)
	}
	if legacy := encodeToolDefinition(agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery}); legacy.GetScope() != "" || decodeToolDefinition(legacy).Scope != "" {
		t.Fatalf("legacy empty scope was not preserved: %#v", legacy)
	}
	if encoded := encodeToolDefinition(agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery, MaxOutputBytes: -1}); encoded != nil {
		t.Fatalf("negative output limit was encoded: %#v", encoded)
	}
}

func TestRemoteIdentityToolRoundTripsThroughGRPCAndMCPWithoutWorkspace(t *testing.T) {
	client, cleanup := startTestServerWithRuntime(t, testToken, testToken, identityToolRuntime{})
	defer cleanup()
	called := false
	request := agentruntime.RuntimeRequest{
		TurnID: "turn-identity", UserMessage: "list my environments", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1, MaxToolCalls: 1},
		ToolDefinitions: []agentruntime.RuntimeToolDefinition{{
			Kind: agentruntime.RuntimeToolQuery, Scope: agentruntime.RuntimeToolScopeIdentity,
			Name: "my_environments", Version: "v1", Description: "List the current user's development environments.",
			InputSchema:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","required":["count"],"properties":{"count":{"type":"integer"}},"additionalProperties":false}`),
			Timeout:      time.Second, MaxOutputBytes: 1024,
		}},
		ToolExecutor: agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			called = true
			if call.TurnID != "turn-identity" || call.WorkspaceID != "" || string(call.Arguments) != `{}` {
				t.Errorf("identity tool call crossed MCP with injected scope: %#v", call)
			}
			return json.RawMessage(`{"count":2}`), nil
		}),
	}
	result, err := client.Run(t.Context(), request)
	if err != nil || result.Text != `{"count":2}` || !called {
		t.Fatalf("Run() result=%#v err=%v executor-called=%t", result, err, called)
	}
}

type identityToolRuntime struct{}

func (identityToolRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	if request.WorkspaceID != "" || len(request.ToolDefinitions) != 1 || request.ToolDefinitions[0].Scope != agentruntime.RuntimeToolScopeIdentity {
		return agentruntime.RuntimeResult{}, errors.New("identity tool scope was not transported")
	}
	tools, err := agentruntime.ResolveRuntimeTools(request)
	if err != nil || len(tools) != 1 {
		return agentruntime.RuntimeResult{}, errors.New("identity tool could not be resolved")
	}
	tool := tools[0].Definition()
	output, err := tools[0].Execute(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: tool.ProviderName(), Arguments: json.RawMessage(`{}`)})
	if err != nil {
		return agentruntime.RuntimeResult{}, err
	}
	return agentruntime.RuntimeResult{Text: string(output)}, nil
}

type callbackRuntime struct{ expectedProtocol modelconfig.ModelProtocol }

func (callbackRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	if request.MaxOutputTokens != 131072 {
		return agentruntime.RuntimeResult{}, errors.New("model output capacity was not transported")
	}
	if request.TrustedContext != testTrustedContext {
		return agentruntime.RuntimeResult{}, errors.New("trusted request context was not transported")
	}
	if request.StructuredOutput == nil || request.StructuredOutput.Name != "task_list" || !request.StructuredOutput.Strict || string(request.StructuredOutput.Schema) != `{"type":"object"}` {
		return agentruntime.RuntimeResult{}, errors.New("structured output contract was not transported")
	}
	if len(request.History) != 2 || request.History[0].Role != "user" || request.History[0].Text != "earlier" || request.History[1].Role != "assistant" || request.History[1].Text != "answer" {
		return agentruntime.RuntimeResult{}, errors.New("conversation history was not transported")
	}
	tools, err := agentruntime.ResolveRuntimeTools(request)
	if err != nil || len(tools) != 1 {
		return agentruntime.RuntimeResult{}, errors.New("runtime tool projection failed")
	}
	output, err := tools[0].Execute(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: tools[0].Definition().ProviderName(), Arguments: json.RawMessage(`{"resource":"tasks"}`)})
	if err != nil {
		return agentruntime.RuntimeResult{}, err
	}
	return agentruntime.RuntimeResult{Text: string(output), Usage: agentruntime.Usage{InputTokens: 3, OutputTokens: 2, TotalTokens: 5, ModelCalls: 1, ToolCalls: 1}, LastInputTokens: 3}, nil
}

type protocolRuntime struct{ expected modelconfig.ModelProtocol }

type plannerPolicyCaptureRuntime struct{}

func (plannerPolicyCaptureRuntime) Run(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	policy := request.PlannerToolPolicy
	if policy == nil || len(policy.ToolNames) != 1 || policy.ToolNames[0] != "workspace_tasks__v1" || policy.FinalizeToolName != "workspace_tasks__v1" {
		return agentruntime.RuntimeResult{}, errors.New("planner tool policy was not transported")
	}
	return agentruntime.RuntimeResult{Text: "policy received"}, nil
}

func TestRemoteRuntimeTransportsPlannerToolPolicy(t *testing.T) {
	client, cleanup := startTestServerWithRuntime(t, testToken, testToken, plannerPolicyCaptureRuntime{})
	defer cleanup()
	request := testRequest(agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{"count":0}`), nil
	}))
	request.PlannerToolPolicy = &agentruntime.PlannerToolPolicy{ToolNames: []string{"workspace_tasks__v1"}, FinalizeToolName: "workspace_tasks__v1"}
	result, err := client.Run(t.Context(), request)
	if err != nil || result.Text != "policy received" {
		t.Fatalf("Run() result=%#v err=%v", result, err)
	}
}

func TestRemotePlannerToolDiagnosticAndCommitUseEinoRuntime(t *testing.T) {
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolOpenAIResponses, modelconfig.ModelProtocolOpenAIChatCompletions, modelconfig.ModelProtocolAnthropicMessages} {
		t.Run(string(protocol), func(t *testing.T) {
			modelCalls := 0
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				modelCalls++
				if modelCalls == 2 {
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					encoded, _ := json.Marshal(body)
					if !strings.Contains(string(encoded), "tool_arguments.schema_mismatch") {
						t.Errorf("diagnostic missing from remote provider input: %s", encoded)
					}
				}
				name, arguments := "flow_candidate_add__v1", `{}`
				if modelCalls == 2 {
					arguments = `{"title":"build"}`
				} else if modelCalls == 3 {
					name = "flow_candidate_finalize__v1"
				}
				w.Header().Set("Content-Type", "application/json")
				switch protocol {
				case modelconfig.ModelProtocolOpenAIChatCompletions:
					_, _ = fmt.Fprintf(w, `{"id":"chat-%d","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"call-%d","type":"function","function":{"name":%q,"arguments":%q}}]},"finish_reason":"tool_calls"}]}`, modelCalls, modelCalls, name, arguments)
				case modelconfig.ModelProtocolAnthropicMessages:
					_, _ = fmt.Fprintf(w, `{"id":"msg-%d","type":"message","role":"assistant","model":"claude-test","content":[{"type":"tool_use","id":"call-%d","name":%q,"input":%s}],"stop_reason":"tool_use","usage":{"input_tokens":3,"output_tokens":1}}`, modelCalls, modelCalls, name, arguments)
				default:
					_, _ = fmt.Fprintf(w, `{"id":"resp-%d","object":"response","output":[{"id":"fc-%d","type":"function_call","status":"completed","call_id":"call-%d","name":%q,"arguments":%q}]}`, modelCalls, modelCalls, modelCalls, name, arguments)
				}
			}))
			defer provider.Close()
			einoRuntime, err := eino.New()
			if err != nil {
				t.Fatal(err)
			}
			client, cleanup := startTestServerWithRuntime(t, testToken, testToken, einoRuntime)
			defer cleanup()
			var executed []string
			request := agentruntime.RuntimeRequest{
				Protocol: protocol, BaseURL: provider.URL, APIKey: "secret", Model: "model", MaxOutputTokens: 4096, TurnID: "turn", WorkspaceID: "workspace", UserMessage: "plan",
				ToolDefinitions: []agentruntime.RuntimeToolDefinition{
					{Kind: agentruntime.RuntimeToolCommand, Name: "flow_candidate_add", Version: "v1", Description: "add", InputSchema: json.RawMessage(`{"type":"object","required":["title"],"properties":{"title":{"type":"string"}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","required":["status"],"properties":{"status":{"type":"string"}}}`), Timeout: time.Second, MaxOutputBytes: 1024},
					{Kind: agentruntime.RuntimeToolCommand, Name: "flow_candidate_finalize", Version: "v1", Description: "finish", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","required":["status","operationId","candidateRevision","receiptRef"],"properties":{"status":{"type":"string"},"operationId":{"type":"string"},"candidateRevision":{"type":"integer"},"receiptRef":{"type":"string"}}}`), Timeout: time.Second, MaxOutputBytes: 1024},
				},
				ToolExecutor: agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
					executed = append(executed, call.Name)
					if call.Name == "flow_candidate_finalize__v1" {
						return json.RawMessage(`{"status":"committed","operationId":"op-3","candidateRevision":2,"receiptRef":"receipt-1"}`), nil
					}
					return json.RawMessage(`{"status":"applied"}`), nil
				}),
				PlannerToolPolicy: &agentruntime.PlannerToolPolicy{ToolNames: []string{"flow_candidate_add__v1", "flow_candidate_finalize__v1"}, FinalizeToolName: "flow_candidate_finalize__v1"},
				Budget:            agentruntime.RuntimeBudget{Timeout: 5 * time.Second, MaxModelCalls: 4, MaxToolCalls: 3},
			}
			result, err := client.Run(t.Context(), request)
			if err != nil || modelCalls != 3 || len(executed) != 2 || executed[0] != "flow_candidate_add__v1" || executed[1] != "flow_candidate_finalize__v1" || !strings.Contains(result.Text, `"receiptRef":"receipt-1"`) {
				t.Fatalf("result=%#v err=%v modelCalls=%d executed=%v", result, err, modelCalls, executed)
			}
		})
	}
}

func (r protocolRuntime) Run(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	if request.Protocol != r.expected {
		return agentruntime.RuntimeResult{}, errors.New("protocol was not transported")
	}
	return agentruntime.RuntimeResult{Text: string(request.Protocol), Usage: agentruntime.Usage{InputTokens: 1, OutputTokens: 2, TotalTokens: 3, ModelCalls: 1}, LastInputTokens: 1}, nil
}

type failedUsageRuntime struct{}

func (failedUsageRuntime) Run(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return agentruntime.RuntimeResult{Usage: agentruntime.Usage{InputTokens: 17, OutputTokens: 5, TotalTokens: 22, ModelCalls: 2, ToolCalls: 1}, LastInputTokens: 7}, errors.New("fixture failure")
}

type observedRuntime struct{}

func (observedRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	usage := agentruntime.Usage{InputTokens: 11, OutputTokens: 5, TotalTokens: 16, ModelCalls: 1, ReasoningTokens: 2, CacheReadTokens: 3}
	call := agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallModel, Phase: agentruntime.RuntimeCallCompleted, CallID: "model-1", Protocol: request.Protocol, ProviderID: request.ProviderID, ModelID: request.Model, StartedAt: time.Now().Add(-time.Millisecond), EndedAt: time.Now(), Usage: usage}
	if request.CaptureObservationContent {
		call.Content = &agentruntime.RuntimeCallContent{Output: []agentruntime.RuntimeContentItem{{Role: "response", Source: "assistant_history", ContentType: "text", Body: "visible output"}}}
	}
	request.Observer.ObserveRuntimeCall(ctx, call)
	return agentruntime.RuntimeResult{Usage: usage}, nil
}

func TestRemoteRuntimeStreamsPerCallUsageWithoutUsingTerminalAggregateAsCall(t *testing.T) {
	client, cleanup := startTestServerWithRuntime(t, testToken, testToken, observedRuntime{})
	defer cleanup()
	request := testRequest(nil)
	request.ToolDefinitions = nil
	request.ProviderID = "openai"
	request.CaptureObservationContent = true
	var calls []agentruntime.RuntimeCallObservation
	request.Observer = agentruntime.RuntimeObserverFunc(func(_ context.Context, call agentruntime.RuntimeCallObservation) { calls = append(calls, call) })
	result, err := client.Run(t.Context(), request)
	if err != nil || result.Usage.ReasoningTokens != 2 || result.Usage.CacheReadTokens != 3 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if len(calls) != 1 || calls[0].CallID != "model-1" || calls[0].Usage.InputTokens != 11 || calls[0].ProviderID != "openai" || calls[0].Content == nil || len(calls[0].Content.Output) != 1 || calls[0].Content.Output[0].Body != "visible output" {
		t.Fatalf("calls=%+v", calls)
	}
}

func TestRemoteRuntimePreservesUsageOnFailure(t *testing.T) {
	client, cleanup := startTestServerWithRuntime(t, testToken, testToken, failedUsageRuntime{})
	defer cleanup()
	request := testRequest(nil)
	request.ToolDefinitions = nil
	result, err := client.Run(t.Context(), request)
	if !errors.Is(err, ErrInvocation) {
		t.Fatalf("Run() error = %v, want %v", err, ErrInvocation)
	}
	want := agentruntime.Usage{InputTokens: 17, OutputTokens: 5, TotalTokens: 22, ModelCalls: 2, ToolCalls: 1}
	if result.Usage != want || result.LastInputTokens != 7 {
		t.Fatalf("failed remote result = %+v, want usage=%+v lastInput=7", result, want)
	}
}

func TestRemoteRuntimePassesEveryModelProtocolAndUsage(t *testing.T) {
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolOpenAIResponses, modelconfig.ModelProtocolOpenAIChatCompletions, modelconfig.ModelProtocolAnthropicMessages} {
		t.Run(string(protocol), func(t *testing.T) {
			client, cleanup := startTestServerWithRuntime(t, testToken, testToken, protocolRuntime{expected: protocol})
			defer cleanup()
			request := testRequest(nil)
			request.Protocol, request.ToolDefinitions, request.ToolExecutor = protocol, nil, nil
			request.Budget = agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}
			result, err := client.Run(t.Context(), request)
			if err != nil || result.Text != string(protocol) || result.Usage.TotalTokens != 3 || result.LastInputTokens != 1 {
				t.Fatalf("Run()=%#v, %v", result, err)
			}
		})
	}
}

type budgetCaptureRuntime struct {
	started         chan struct{}
	timeout         time.Duration
	contextDeadline bool
}

func (runtime *budgetCaptureRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	runtime.timeout = request.Budget.Timeout
	_, runtime.contextDeadline = ctx.Deadline()
	close(runtime.started)
	return agentruntime.RuntimeResult{Text: "done"}, nil
}

func TestRemoteRuntimeTransportsZeroTimeoutWithoutAddingDeadline(t *testing.T) {
	runtime := &budgetCaptureRuntime{started: make(chan struct{})}
	client, cleanup := startTestServerWithRuntime(t, testToken, testToken, runtime)
	defer cleanup()
	request := testRequest(nil)
	request.ToolDefinitions = nil
	request.Budget = agentruntime.RuntimeBudget{MaxModelCalls: 1}
	result, err := client.Run(context.Background(), request)
	<-runtime.started
	if err != nil || result.Text != "done" || runtime.timeout != 0 || runtime.contextDeadline {
		t.Fatalf("Run() result=%#v err=%v timeout=%s contextDeadline=%t", result, err, runtime.timeout, runtime.contextDeadline)
	}
}

type blockingBudgetRuntime struct {
	started chan struct{}
}

func (runtime *blockingBudgetRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	if request.Budget.Timeout != 0 {
		return agentruntime.RuntimeResult{}, errors.New("zero timeout was not transported")
	}
	close(runtime.started)
	<-ctx.Done()
	return agentruntime.RuntimeResult{}, ctx.Err()
}

func TestRemoteRuntimeZeroTimeoutStillPropagatesCancellation(t *testing.T) {
	runtime := &blockingBudgetRuntime{started: make(chan struct{})}
	client, cleanup := startTestServerWithRuntime(t, testToken, testToken, runtime)
	defer cleanup()
	request := testRequest(nil)
	request.ToolDefinitions = nil
	request.Budget = agentruntime.RuntimeBudget{MaxModelCalls: 1}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := client.Run(ctx, request); done <- err }()
	select {
	case <-runtime.started:
	case <-time.After(time.Second):
		t.Fatal("remote runtime did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run() error=%v, want context canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("remote Run() did not stop after cancellation")
	}
}

func TestRemoteRuntimeRejectsNegativeTimeout(t *testing.T) {
	runtime := &budgetCaptureRuntime{started: make(chan struct{})}
	client, cleanup := startTestServerWithRuntime(t, testToken, testToken, runtime)
	defer cleanup()
	request := testRequest(nil)
	request.ToolDefinitions = nil
	request.Budget.Timeout = -time.Millisecond
	result, err := client.Run(t.Context(), request)
	if !errors.Is(err, ErrInvocation) || result.Presentation.FailureReason != "invalid_runtime_budget" {
		t.Fatalf("Run() result=%#v err=%v", result, err)
	}
	select {
	case <-runtime.started:
		t.Fatal("negative timeout reached remote runtime")
	default:
	}
}

func TestRemoteRuntimeKeepsPlatformToolExecutionOnClient(t *testing.T) {
	client, cleanup := startTestServer(t, testToken)
	defer cleanup()
	var calls atomic.Int32
	result, err := client.Run(t.Context(), testRequest(agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		calls.Add(1)
		if call.TurnID != "turn-1" || call.WorkspaceID != "workspace-1" || call.Name != "workspace_tasks__v1" {
			t.Fatalf("tool call = %#v", call)
		}
		return json.RawMessage(`{"count":2}`), nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != `{"count":2}` || result.Usage.ToolCalls != 1 || result.LastInputTokens != 3 || calls.Load() != 1 {
		t.Fatalf("result = %#v, calls = %d", result, calls.Load())
	}
}

func TestRemoteRuntimeRejectsWrongBearer(t *testing.T) {
	client, cleanup := startTestServerWithClientToken(t, testToken, "wrong-agent-bot-token-that-is-long-enough")
	defer cleanup()
	_, err := client.Run(t.Context(), testRequest(agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{"count":0}`), nil
	})))
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Run() error = %v, want %v", err, ErrUnavailable)
	}
}

func TestRemoteRuntimeRejectsInvalidCAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := NewClient(ClientConfig{Endpoint: "https://agent-bot.invalid:8090", Token: testToken, CAFile: path})
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("NewClient() error = %v, want %v", err, ErrInvalidConfig)
	}
}

func testRequest(executor agentruntime.RuntimeToolExecutor) agentruntime.RuntimeRequest {
	return agentruntime.RuntimeRequest{MaxOutputTokens: 131072,
		Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "platform-secret", Model: "gpt-test",
		TurnID: "turn-1", WorkspaceID: "workspace-1", TrustedContext: testTrustedContext, UserMessage: "show tasks",
		History:          []agentruntime.RuntimeMessage{{Role: "user", Text: "earlier"}, {Role: "assistant", Text: "answer"}},
		StructuredOutput: &agentruntime.StructuredOutput{Name: "task_list", Description: "One task list.", Schema: json.RawMessage(`{"type":"object"}`), Strict: true},
		ToolDefinitions:  []agentruntime.RuntimeToolDefinition{{Kind: agentruntime.RuntimeToolQuery, Name: "workspace_tasks", Version: "v1", Description: "List Workspace tasks.", InputSchema: json.RawMessage(`{"type":"object","required":["resource"],"properties":{"resource":{"type":"string"}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","required":["count"],"properties":{"count":{"type":"integer"}},"additionalProperties":false}`), Timeout: time.Second, MaxOutputBytes: 1024}},
		ToolExecutor:     executor, Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 2, MaxToolCalls: 1},
	}
}

func startTestServer(t *testing.T, token string) (*Client, func()) {
	return startTestServerWithClientToken(t, token, token)
}

func startTestServerWithClientToken(t *testing.T, serverToken, clientToken string) (*Client, func()) {
	return startTestServerWithRuntime(t, serverToken, clientToken, callbackRuntime{})
}

func startTestServerWithRuntime(t *testing.T, serverToken, clientToken string, runtime agentruntime.Runtime) (*Client, func()) {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	serverOptions, err := ServerOptions(serverToken)
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer(serverOptions...)
	implementation, err := NewServer(runtime, 2)
	if err != nil {
		t.Fatal(err)
	}
	agentbotv1.RegisterAgentBotServiceServer(grpcServer, implementation)
	go func() { _ = grpcServer.Serve(listener) }()
	client, err := NewClient(ClientConfig{Endpoint: "http://bufnet", Token: clientToken, AllowInsecure: true, DialOptions: []grpc.DialOption{grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() })}})
	if err != nil {
		grpcServer.Stop()
		_ = listener.Close()
		t.Fatal(err)
	}
	return client, func() { _ = client.Close(); grpcServer.Stop(); _ = listener.Close() }
}

func TestRemoteClientPoolsAndEvictsConnections(t *testing.T) {
	t.Parallel()
	pool := grpcpool.New(grpcpool.Config{})
	defer func() { _ = pool.Close() }()

	listener := bufconn.Listen(1 << 20)
	defer func() { _ = listener.Close() }()
	dialOpt := grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() })

	cfg := ClientConfig{
		Endpoint:      "http://agent-bot.test:8090",
		Token:         testToken,
		AllowInsecure: true,
		DialOptions:   []grpc.DialOption{dialOpt},
		Pool:          pool,
	}
	c1, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient 1: %v", err)
	}
	c2, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient 2: %v", err)
	}
	if c1.connection != c2.connection || pool.Len() != 1 {
		t.Fatalf("expected pooled connection reuse, len=%d", pool.Len())
	}
	_ = c1.Close()
	_ = c2.Close()
	if pool.Len() != 1 {
		t.Fatalf("expected connection to remain pooled after Close, len=%d", pool.Len())
	}
	pool.Evict("agent-bot.test:8090")
	if pool.Len() != 0 {
		t.Fatalf("expected Evict to clear pooled connection, len=%d", pool.Len())
	}
}

func BenchmarkRemoteNewClient(b *testing.B) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	serverOptions, err := ServerOptions(testToken)
	if err != nil {
		b.Fatal(err)
	}
	grpcServer := grpc.NewServer(serverOptions...)
	implementation, err := NewServer(callbackRuntime{}, 2)
	if err != nil {
		b.Fatal(err)
	}
	agentbotv1.RegisterAgentBotServiceServer(grpcServer, implementation)
	go func() { _ = grpcServer.Serve(listener) }()
	b.Cleanup(func() { grpcServer.Stop(); _ = listener.Close() })

	cfg := ClientConfig{Endpoint: "http://" + listener.Addr().String(), Token: testToken, AllowInsecure: true}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		client, err := NewClient(cfg)
		if err != nil {
			b.Fatal(err)
		}
		_ = client.Close()
	}
}
