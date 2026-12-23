package eino

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type queryToolExecutor struct {
	calls  []workspaceagent.QueryToolCall
	result json.RawMessage
	err    error
	wait   bool
	onCall func()
}

type queryToolAuthorizer []workspaceagent.QueryToolRef

type unusedActionExecutor struct{}

func (unusedActionExecutor) Execute(context.Context, workspaceagent.ActionExecutionRequest) (workspaceagent.ActionResult, error) {
	return workspaceagent.ActionResult{}, errors.New("must not execute during proposal")
}

func (a queryToolAuthorizer) AuthorizedQueryTools(context.Context, workspaceagent.QueryToolAuthorizationRequest) ([]workspaceagent.QueryToolRef, error) {
	return a, nil
}

func (e *queryToolExecutor) ExecuteQuery(ctx context.Context, call workspaceagent.QueryToolCall) (json.RawMessage, error) {
	e.calls = append(e.calls, call)
	if e.onCall != nil {
		e.onCall()
	}
	if e.wait {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return e.result, e.err
}

func TestOpenAIResponsesRuntimeRunsQueryWithPlatformContext(t *testing.T) {
	t.Parallel()

	var requestBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/v1/responses" {
			http.Error(writer, "unexpected request", http.StatusNotFound)
			return
		}
		if got, want := request.Header.Get("Authorization"), "Bearer platform-secret"; got != want {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		if err := json.NewDecoder(request.Body).Decode(&requestBody); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"resp_1","object":"response","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"private chain"}]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"已完成查询"}]}],"usage":{"input_tokens":17,"output_tokens":5,"total_tokens":22}}`)
	}))
	defer server.Close()

	runtime, err := NewOpenAIResponses()
	if err != nil {
		t.Fatalf("NewOpenAIResponses() error = %v", err)
	}
	result, err := runtime.Run(context.Background(), agentruntime.RuntimeRequest{
		MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolOpenAIResponses,
		BaseURL:         server.URL,
		APIKey:          "platform-secret",
		Model:           "gpt-test",
		SystemPrompt:    "你是受控平台助手。",
		TrustedContext:  `{"userId":"user-a","workspaceId":"workspace-a","workspaceName":"Public","workspaceRole":"workspace_member"}`,
		UserMessage:     "查询任务状态",
		PersonalContext: "偏好：中文回答",
		StructuredOutput: &agentruntime.StructuredOutput{
			Name: "task_status", Description: "One task status response.", Strict: true,
			Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["status"],"properties":{"status":{"type":"string"}}}`),
		},
		Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1, MaxToolCalls: 0},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got, want := result.Text, "已完成查询"; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
	if got, want := result.Usage, (agentruntime.Usage{InputTokens: 17, OutputTokens: 5, TotalTokens: 22, ModelCalls: 1}); got != want {
		t.Errorf("Usage = %#v, want %#v", got, want)
	}
	if got, want := requestBody["model"], "gpt-test"; got != want {
		t.Errorf("model = %#v, want %q", got, want)
	}
	if got, want := requestBody["store"], false; got != want {
		t.Errorf("store = %#v, want false", got)
	}
	textConfig, ok := requestBody["text"].(map[string]any)
	if !ok {
		t.Fatalf("text = %#v, want structured output config", requestBody["text"])
	}
	format, ok := textConfig["format"].(map[string]any)
	if !ok || format["type"] != "json_schema" || format["name"] != "task_status" || format["strict"] != true {
		t.Fatalf("text.format = %#v", textConfig["format"])
	}
	schema, ok := format["schema"].(map[string]any)
	if !ok || schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Fatalf("text.format.schema = %#v", format["schema"])
	}
	input, ok := requestBody["input"].([]any)
	if !ok {
		t.Fatalf("input = %#v, want []any", requestBody["input"])
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"你是受控平台助手。", "查询任务状态", "偏好：中文回答", "TrustedRequestContext", `\"workspaceId\":\"workspace-a\"`, "Do not ask the user for identifiers already present"} {
		if !strings.Contains(string(encoded), expected) {
			t.Errorf("input %s does not contain %q", encoded, expected)
		}
	}
}

func TestRuntimeClassifiesOutputTokenLimits(t *testing.T) {
	tests := []struct {
		name     string
		protocol modelconfig.ModelProtocol
		response string
	}{
		{name: "responses partial JSON", protocol: modelconfig.ModelProtocolOpenAIResponses, response: `{"id":"resp_limited","object":"response","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"{\"objective\":"}]}],"usage":{"input_tokens":3,"output_tokens":4096,"total_tokens":4099}}`},
		{name: "chat partial JSON", protocol: modelconfig.ModelProtocolOpenAIChatCompletions, response: `{"id":"chat_limited","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"{\"objective\":"},"finish_reason":"length"}],"usage":{"prompt_tokens":3,"completion_tokens":4096,"total_tokens":4099}}`},
		{name: "anthropic empty text", protocol: modelconfig.ModelProtocolAnthropicMessages, response: `{"id":"message_limited","type":"message","role":"assistant","model":"test","content":[],"stop_reason":"max_tokens","usage":{"input_tokens":3,"output_tokens":4096}}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(writer, test.response)
			}))
			defer server.Close()

			runtime, _ := New()
			result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: test.protocol, BaseURL: server.URL, APIKey: "fixture-secret", Model: "fixture-model", UserMessage: "return JSON", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}})
			if !errors.Is(err, ErrInvocation) || result.Presentation.FailureReason != "output_token_limit" {
				t.Fatalf("Run() result=%#v err=%v", result, err)
			}
		})
	}
}

func TestOpenAIResponsesRuntimeUsesTrustedWorkspaceWithoutAskingUser(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			input, _ := json.Marshal(body["input"])
			tools, _ := json.Marshal(body["tools"])
			if !strings.Contains(string(input), `\"workspaceId\":\"workspace-1\"`) || strings.Contains(string(tools), "workspaceId") {
				_, _ = io.WriteString(writer, `{"id":"resp_missing_context","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"请提供 Conversation Workspace ID。"}]}]}`)
				return
			}
			_, _ = io.WriteString(writer, `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"development_environments_list__v1","arguments":"{}"}]}`)
			return
		}
		_, _ = io.WriteString(writer, `{"id":"resp_final","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"当前 Workspace 没有开发机。"}]}]}`)
	}))
	defer server.Close()

	executor := &queryToolExecutor{result: json.RawMessage(`{"count":0}`)}
	runtime, _ := NewOpenAIResponses()
	result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
		MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: server.URL, APIKey: "platform-secret", Model: "gpt-test",
		TurnID: "turn-1", WorkspaceID: "workspace-1", TrustedContext: `{"userId":"user-1","workspaceId":"workspace-1","workspaceName":"Public","workspaceRole":"workspace_member"}`,
		UserMessage: "你知道我现在的开发机有哪些吗？",
		AdditionalTools: authorizedTestQueryTools(t, workspaceagent.QueryToolDefinition{
			Name: "development_environments_list", Version: "v1", Description: "List development environments in the Conversation Workspace.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
		}, executor),
		Budget: agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: 2, MaxToolCalls: 1},
	})
	if err != nil || result.Text != "当前 Workspace 没有开发机。" || result.Usage.ToolCalls != 1 || len(executor.calls) != 1 {
		t.Fatalf("Run() = %#v, %v; executor calls = %#v", result, err, executor.calls)
	}
	var arguments map[string]any
	if json.Unmarshal(executor.calls[0].Arguments, &arguments) != nil || arguments["workspaceId"] != "workspace-1" {
		t.Fatalf("bound tool arguments = %s", executor.calls[0].Arguments)
	}
}

func TestOpenAIResponsesBaseURLUsesCanonicalV1Path(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		base string
		want string
	}{
		{name: "gateway root", base: "https://gateway.example.com", want: "https://gateway.example.com/v1"},
		{name: "existing v1", base: "https://gateway.example.com/v1/", want: "https://gateway.example.com/v1"},
		{name: "custom compatible prefix", base: "https://gateway.example.com/openai/v1", want: "https://gateway.example.com/openai/v1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := openAIResponsesBaseURL(test.base); got != test.want {
				t.Fatalf("openAIResponsesBaseURL(%q) = %q, want %q", test.base, got, test.want)
			}
		})
	}
}

func TestOpenAIResponsesRuntimeRejectsCommandBudgetAndRedactsSecrets(t *testing.T) {
	t.Parallel()

	runtime, err := NewOpenAIResponses()
	if err != nil {
		t.Fatalf("NewOpenAIResponses() error = %v", err)
	}
	_, err = runtime.Run(context.Background(), agentruntime.RuntimeRequest{
		MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolOpenAIResponses,
		BaseURL:     "https://gateway.example.test/v1",
		APIKey:      "must-not-leak",
		Model:       "gpt-test",
		UserMessage: "hello",
		Budget:      agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1, MaxToolCalls: 1},
	})
	if err == nil {
		t.Fatal("Run() error = nil, want command/tool budget rejection")
	}
	if strings.Contains(err.Error(), "must-not-leak") || strings.Contains(err.Error(), "gateway.example.test") {
		t.Fatalf("Run() leaked secret-bearing configuration: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Error(writer, "upstream token must-not-leak", http.StatusUnauthorized)
	}))
	defer server.Close()
	_, err = runtime.Run(context.Background(), agentruntime.RuntimeRequest{
		MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolOpenAIResponses,
		BaseURL:     server.URL,
		APIKey:      "must-not-leak",
		Model:       "gpt-test",
		UserMessage: "hello",
		Budget:      agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1},
	})
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run() error = %v, want sanitized upstream failure", err)
	}
	if strings.Contains(err.Error(), "must-not-leak") || strings.Contains(err.Error(), server.URL) {
		t.Fatalf("Run() leaked secret-bearing upstream detail: %v", err)
	}
}

func TestOpenAIResponsesRuntimeRejectsInvalidStructuredOutputBeforeProviderCall(t *testing.T) {
	t.Parallel()
	runtime, _ := NewOpenAIResponses()
	for _, output := range []*agentruntime.StructuredOutput{
		{Name: "invalid name", Schema: json.RawMessage(`{"type":"object"}`), Strict: true},
		{Name: "valid_name", Schema: json.RawMessage(`{"type":"array"}`), Strict: true},
		{Name: "valid_name", Schema: json.RawMessage(`{`), Strict: true},
	} {
		_, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
			MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "gpt-test",
			UserMessage: "return JSON", StructuredOutput: output,
			Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1},
		})
		if !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("Run() error = %v for output %#v", err, output)
		}
	}
}

func TestOpenAIResponsesRuntimeHonorsTurnTimeout(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		select {
		case <-request.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	defer func() {
		server.CloseClientConnections()
		server.Close()
	}()

	runtime, err := NewOpenAIResponses()
	if err != nil {
		t.Fatalf("NewOpenAIResponses() error = %v", err)
	}
	_, err = runtime.Run(context.Background(), agentruntime.RuntimeRequest{
		MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolOpenAIResponses,
		BaseURL:     server.URL,
		APIKey:      "platform-secret",
		Model:       "gpt-test",
		UserMessage: "hello",
		Budget:      agentruntime.RuntimeBudget{Timeout: 20 * time.Millisecond, MaxModelCalls: 1},
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run() error = %v, want context deadline exceeded", err)
	}
}

func TestOpenAIResponsesRuntimeExecutesOnlyAuthorizedVersionedQueryTool(t *testing.T) {
	t.Parallel()

	var requestBodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		requestBodies = append(requestBodies, body)
		writer.Header().Set("Content-Type", "application/json")
		if len(requestBodies) == 1 {
			_, _ = io.WriteString(writer, `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_task_status__v1","arguments":"{\"taskId\":\"task-1\"}"}],"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}`)
			return
		}
		_, _ = io.WriteString(writer, `{"id":"resp_final","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"任务仍在运行。"}]}],"usage":{"input_tokens":4,"output_tokens":5,"total_tokens":9}}`)
	}))
	defer server.Close()

	executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
	runtime, _ := NewOpenAIResponses()
	result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
		MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: server.URL, APIKey: "platform-secret", Model: "gpt-test",
		TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "任务怎么样？",
		AdditionalTools: authorizedTestQueryTools(t, workspaceagent.QueryToolDefinition{
			Name: "get_task_status", Version: "v1", Description: "Read one task status.",
			InputSchema:  json.RawMessage(`{"type":"object","properties":{"taskId":{"type":"string"}},"required":["taskId"]}`),
			OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
		}, executor),
		Budget: agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: 2, MaxToolCalls: 1},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Text != "任务仍在运行。" {
		t.Fatalf("Text = %q", result.Text)
	}
	if got, want := result.Usage, (agentruntime.Usage{InputTokens: 14, OutputTokens: 7, TotalTokens: 21, ModelCalls: 2, ToolCalls: 1}); got != want {
		t.Fatalf("Usage = %#v, want %#v", got, want)
	}
	if result.LastInputTokens != 4 {
		t.Fatalf("LastInputTokens = %d, want 4", result.LastInputTokens)
	}
	if len(executor.calls) != 1 {
		t.Fatalf("executor calls = %#v", executor.calls)
	}
	call := executor.calls[0]
	var callArguments map[string]any
	if json.Unmarshal(call.Arguments, &callArguments) != nil || call.TurnID != "turn-1" || call.WorkspaceID != "workspace-1" || call.Name != "get_task_status" || call.Version != "v1" || callArguments["taskId"] != "task-1" || callArguments["workspaceId"] != "workspace-1" {
		t.Fatalf("query call = %#v", call)
	}
	if len(requestBodies) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(requestBodies))
	}
	encodedFirst, _ := json.Marshal(requestBodies[0])
	if !strings.Contains(string(encodedFirst), `get_task_status__v1`) || strings.Contains(string(encodedFirst), `delete`) {
		t.Fatalf("first provider request tools = %s", encodedFirst)
	}
	encodedSecond, _ := json.Marshal(requestBodies[1]["input"])
	if !strings.Contains(string(encodedSecond), `function_call_output`) || !strings.Contains(string(encodedSecond), `running`) {
		t.Fatalf("second provider input = %s", encodedSecond)
	}
}

func TestOpenAIResponsesRuntimePersistsProposalWithoutExecutingCommand(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		writer.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			_, _ = io.WriteString(writer, `{"id":"resp_proposal","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"prepare_development_environment_create__v1","arguments":"{\"summary\":\"创建开发机\",\"name\":\"frontend-lab\",\"size\":\"standard\"}"}]}`)
			return
		}
		_, _ = io.WriteString(writer, `{"id":"resp_final","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"已生成待确认提案。"}]}]}`)
	}))
	defer server.Close()
	repository := chattest.NewMemoryProposalRepository()
	service, err := workspaceagent.NewProposalService(repository)
	if err != nil {
		t.Fatal(err)
	}
	tool, err := workspaceagent.NewAuthorizedProposalTool(service, "chat-1", "turn-1", "workspace-1", "user-1")
	if err != nil {
		t.Fatal(err)
	}
	runtime, _ := NewOpenAIResponses()
	result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: server.URL, APIKey: "platform-secret", Model: "gpt-test", TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "帮我创建开发机", AdditionalTools: turnTestRuntimeTools(t, workspaceagent.TurnRuntimeTools{ProposalTool: tool}), Budget: agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: 2, MaxToolCalls: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "已生成待确认提案。" || result.Usage.ToolCalls != 1 {
		t.Fatalf("result = %#v", result)
	}
	proposals := repository.ListProposals(t.Context(), "user-1", "workspace-1", "chat-1")
	if len(proposals) != 1 || proposals[0].Status != workspaceagent.ProposalPending || proposals[0].Kind != workspaceagent.ActionDevelopmentEnvironmentCreate || !strings.Contains(string(proposals[0].Payload), `"workspaceId":"workspace-1"`) {
		t.Fatalf("proposals = %#v", proposals)
	}
	if calls != 2 {
		t.Fatalf("provider calls = %d", calls)
	}
}

func TestOpenAIResponsesRuntimeRejectsUnlistedProviderToolCall(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"delete_resource__v1","arguments":"{}"}]}`)
	}))
	defer server.Close()

	executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
	runtime, _ := NewOpenAIResponses()
	_, err := runtime.Run(t.Context(), queryRuntimeRequest(t, server.URL, executor, 2, 1, 1024, time.Second))
	if !errors.Is(err, ErrToolUnavailable) {
		t.Fatalf("Run() error = %v, want ErrToolUnavailable", err)
	}
	if len(executor.calls) != 0 {
		t.Fatalf("unauthorized executor calls = %#v", executor.calls)
	}
}

func TestOpenAIResponsesRuntimeRejectsArgumentsOutsideAuthorizedInputSchema(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_task_status__v1","arguments":"{}"}]}`)
	}))
	defer server.Close()

	executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
	tools := authorizedTestQueryTools(t, workspaceagent.QueryToolDefinition{
		Name: "get_task_status", Version: "v1", Description: "Read one task status.",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{"taskId":{"type":"string"}},"required":["taskId"],"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
	}, executor)
	runtime, _ := NewOpenAIResponses()
	_, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
		MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: server.URL, APIKey: "platform-secret", Model: "gpt-test",
		TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "任务怎么样？", AdditionalTools: tools,
		Budget: agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: 2, MaxToolCalls: 1},
	})
	if !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("Run() error = %v, want ErrInvalidRequest", err)
	}
	if len(executor.calls) != 0 {
		t.Fatalf("schema-invalid call reached executor: %#v", executor.calls)
	}
}

func queryRuntimeRequest(t *testing.T, baseURL string, executor workspaceagent.QueryToolExecutor, maxModelCalls, maxToolCalls, maxOutputBytes int, toolTimeout time.Duration) agentruntime.RuntimeRequest {
	t.Helper()
	return agentruntime.RuntimeRequest{
		MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: baseURL, APIKey: "platform-secret", Model: "gpt-test",
		TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "任务怎么样？",
		AdditionalTools: authorizedTestQueryTools(t, workspaceagent.QueryToolDefinition{
			Name: "get_task_status", Version: "v1", Description: "Read one task status.",
			InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
			Timeout: toolTimeout, MaxOutputBytes: maxOutputBytes,
		}, executor),
		Budget: agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: maxModelCalls, MaxToolCalls: maxToolCalls},
	}
}

func authorizedTestQueryTools(t *testing.T, definition workspaceagent.QueryToolDefinition, executor workspaceagent.QueryToolExecutor) []agentruntime.RuntimeTool {
	t.Helper()
	registry, err := workspaceagent.NewQueryToolRegistry(workspaceagent.QueryToolRegistration{Definition: definition, Executor: executor})
	if err != nil {
		t.Fatalf("NewQueryToolRegistry() error = %v", err)
	}
	tools, err := registry.ResolveForTurn(t.Context(), queryToolAuthorizer{{Name: definition.Name, Version: definition.Version}}, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-1", WorkspaceID: "workspace-1"})
	if err != nil {
		t.Fatalf("ResolveForTurn() error = %v", err)
	}
	return turnTestRuntimeTools(t, workspaceagent.TurnRuntimeTools{QueryTools: tools})
}

func TestOpenAIResponsesRuntimeEnforcesQueryToolOutputAndTimeoutLimits(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_task_status__v1","arguments":"{}"}]}`)
	}))
	defer server.Close()
	runtime, _ := NewOpenAIResponses()
	run := func(t *testing.T, executor *queryToolExecutor, maxOutputBytes int, toolTimeout time.Duration) ([]agentruntime.RuntimeCallPhase, error) {
		t.Helper()
		request := queryRuntimeRequest(t, server.URL, executor, 2, 1, maxOutputBytes, toolTimeout)
		var phases []agentruntime.RuntimeCallPhase
		request.Observer = agentruntime.RuntimeObserverFunc(func(_ context.Context, call agentruntime.RuntimeCallObservation) {
			if call.Kind == agentruntime.RuntimeCallTool {
				phases = append(phases, call.Phase)
			}
		})
		_, err := runtime.Run(t.Context(), request)
		return phases, err
	}
	assertFailedObservation := func(t *testing.T, phases []agentruntime.RuntimeCallPhase) {
		t.Helper()
		if len(phases) != 2 || phases[0] != agentruntime.RuntimeCallStarted || phases[1] != agentruntime.RuntimeCallFailed {
			t.Fatalf("tool observation phases = %v, want [started failed]", phases)
		}
	}

	t.Run("output cap", func(t *testing.T) {
		executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
		phases, err := run(t, executor, 8, time.Second)
		if !errors.Is(err, ErrToolOutputTooLarge) {
			t.Fatalf("Run() error = %v, want ErrToolOutputTooLarge", err)
		}
		assertFailedObservation(t, phases)
	})

	t.Run("invalid output", func(t *testing.T) {
		executor := &queryToolExecutor{result: json.RawMessage(`[]`)}
		phases, err := run(t, executor, 1024, time.Second)
		if !errors.Is(err, ErrToolInvocation) {
			t.Fatalf("Run() error = %v, want ErrToolInvocation", err)
		}
		assertFailedObservation(t, phases)
	})

	t.Run("per tool timeout", func(t *testing.T) {
		executor := &queryToolExecutor{wait: true}
		phases, err := run(t, executor, 1024, 10*time.Millisecond)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run() error = %v, want context deadline exceeded", err)
		}
		assertFailedObservation(t, phases)
	})
}

func TestOpenAIResponsesRuntimeStopsBeforeToolCallBeyondTurnBudget(t *testing.T) {
	t.Parallel()

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		requests++
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_task_status__v1","arguments":"{}"}]}`)
	}))
	defer server.Close()

	executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
	runtime, _ := NewOpenAIResponses()
	_, err := runtime.Run(t.Context(), queryRuntimeRequest(t, server.URL, executor, 3, 1, 1024, time.Second))
	if !errors.Is(err, ErrToolBudgetExhausted) {
		t.Fatalf("Run() error = %v, want ErrToolBudgetExhausted", err)
	}
	if len(executor.calls) != 1 || requests != 2 {
		t.Fatalf("executor calls = %d, provider requests = %d; want 1, 2", len(executor.calls), requests)
	}
}

func TestOpenAIResponsesRuntimeAllowsMoreThanLegacyBudgetsWhenUnspecified(t *testing.T) {
	const toolCalls = 17
	providerCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		providerCalls++
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		if _, present := body["max_tool_calls"]; present {
			http.Error(writer, "zero budget must not be sent as max_tool_calls", http.StatusBadRequest)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		if providerCalls <= toolCalls {
			_, _ = io.WriteString(writer, `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_task_status__v1","arguments":"{}"}]}`)
			return
		}
		_, _ = io.WriteString(writer, `{"id":"resp_final","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"完成"}]}]}`)
	}))
	defer server.Close()

	executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
	runtime, _ := NewOpenAIResponses()
	result, err := runtime.Run(t.Context(), queryRuntimeRequest(t, server.URL, executor, 0, 0, 1024, time.Second))
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Text != "完成" || result.Usage.ModelCalls != toolCalls+1 || result.Usage.ToolCalls != toolCalls || len(executor.calls) != toolCalls || providerCalls != toolCalls+1 {
		t.Fatalf("result=%#v executor=%d provider=%d", result, len(executor.calls), providerCalls)
	}
}

func TestOpenAIResponsesRuntimeUnlimitedLoopStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_task_status__v1","arguments":"{}"}]}`)
	}))
	defer server.Close()

	executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`), onCall: cancel}
	runtime, _ := NewOpenAIResponses()
	_, err := runtime.Run(ctx, queryRuntimeRequest(t, server.URL, executor, 0, 0, 1024, time.Second))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context canceled", err)
	}
	if len(executor.calls) != 1 {
		t.Fatalf("executor calls = %d, want 1", len(executor.calls))
	}
}

func TestOpenAIResponsesRuntimeStopsAtModelCallBudget(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_task_status__v1","arguments":"{}"}]}`)
	}))
	defer server.Close()

	executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
	runtime, _ := NewOpenAIResponses()
	_, err := runtime.Run(t.Context(), queryRuntimeRequest(t, server.URL, executor, 2, 2, 1024, time.Second))
	if !errors.Is(err, ErrModelBudgetExhausted) {
		t.Fatalf("Run() error = %v, want ErrModelBudgetExhausted", err)
	}
	if len(executor.calls) != 2 {
		t.Fatalf("executor calls = %d, want 2", len(executor.calls))
	}
}

func TestOpenAIResponsesRuntimeAllowsFinalResponseAfterEightToolRounds(t *testing.T) {
	t.Parallel()

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		requests++
		writer.Header().Set("Content-Type", "application/json")
		if requests <= 8 {
			_, _ = fmt.Fprintf(writer, `{"id":"resp_tool_%d","object":"response","output":[{"id":"fc_%d","type":"function_call","status":"completed","call_id":"call_%d","name":"get_task_status__v1","arguments":"{}"}]}`, requests, requests, requests)
			return
		}
		_, _ = io.WriteString(writer, `{"id":"resp_final","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"规划完成"}]}]}`)
	}))
	defer server.Close()

	executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
	runtime, _ := NewOpenAIResponses()
	result, err := runtime.Run(t.Context(), queryRuntimeRequest(t, server.URL, executor, 9, 8, 1024, time.Second))
	if err != nil || result.Text != "规划完成" {
		t.Fatalf("Run() = %#v, %v", result, err)
	}
	if result.Usage.ModelCalls != 9 || result.Usage.ToolCalls != 8 || len(executor.calls) != 8 || requests != 9 {
		t.Fatalf("usage = %#v, executor calls = %d, provider requests = %d", result.Usage, len(executor.calls), requests)
	}
}

func turnTestRuntimeTools(t *testing.T, request workspaceagent.TurnRuntimeTools) []agentruntime.RuntimeTool {
	t.Helper()
	tools, err := workspaceagent.ResolveTurnRuntimeTools(request)
	if err != nil {
		t.Fatal(err)
	}
	return tools
}
