package flowplanner

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceeino "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	workspaceremote "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/remote"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
)

func TestRuntimeAgentStagedEmptyFlowCatalogWithOpenAIResponsesRuntime(t *testing.T) {
	var requests []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/v1/responses" {
			http.Error(writer, "unexpected request", http.StatusNotFound)
			return
		}
		if request.Header.Get("Authorization") != "Bearer fixture-secret" {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		requests = append(requests, body)
		switch len(requests) {
		case 1:
			writePlanningOpenAIResponsesTextStream(writer, `{"objective":"Generate an implementation Flow for the task.","constraints":[],"deliverables":[],"acceptanceCriteria":[],"searchQuery":"implementation"}`)
		case 2:
			writePlanningOpenAIResponsesTextStream(writer, `{"source":{"kind":"generated","flowId":"","version":"","digest":""},"explanation":"No published Flow matched the analyzed task.","confidence":0.9,"risk":"low","worknodes":[{"id":"implement","title":"Implement","kind":"generated","template":null,"prompt":"Implement the requested task.","model":"coding","dependsOn":[],"inputs":[],"outputs":["result"],"skills":[],"mcp":[],"promoteChanges":false}]}`)
		default:
			http.Error(writer, "unexpected model call", http.StatusBadRequest)
		}
	}))
	defer server.Close()

	einoRuntime, err := workspaceeino.NewOpenAIResponses()
	if err != nil {
		t.Fatal(err)
	}
	runtime := &recordingPlanningRuntime{inner: remotePlanningRuntime(t, einoRuntime)}
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{
		Runtime: runtime,
		Models: PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
			return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: server.URL, APIKey: "fixture-secret", Model: "fixture-model"}, nil
		}),
		ToolSessions: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()},
	})
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := agent.Propose(identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}), runtimeAgentRequest())
	if err != nil {
		t.Fatal(err)
	}
	if proposal.Source.Kind != SourceGenerated || proposal.Planning == nil || proposal.Planning.Decision.Mode != "generate" || len(proposal.AuthorizedAssets) != 0 {
		t.Fatalf("proposal = %#v", proposal)
	}
	if len(requests) != 2 {
		t.Fatalf("provider calls = %d, want analysis then generation", len(requests))
	}
	assertOpenAIStageRequest(t, requests[0], "flowplanner_task_analysis", 0)
	assertOpenAIStageRequest(t, requests[1], "flowplanner_proposal", 0)
	if len(runtime.requests) != 2 || runtime.requests[0].Budget.MaxModelCalls != 1 || runtime.requests[0].Budget.MaxToolCalls != 0 || runtime.requests[1].Budget.MaxModelCalls != 1 || runtime.requests[1].Budget.MaxToolCalls != 0 || runtime.requests[0].Budget.Timeout != 0 || runtime.requests[1].Budget.Timeout != 0 {
		t.Fatalf("staged runtime budgets = %#v", runtime.requests)
	}
}

// 覆盖生产规划的 Planner → RPC → Eino → HTTP 链路。
func remotePlanningRuntime(t *testing.T, runtime agentruntime.Runtime) agentruntime.Runtime {
	t.Helper()
	const token = "planning-fixture-token-32-bytes-long"
	listener := bufconn.Listen(1 << 20)
	t.Cleanup(func() { _ = listener.Close() })
	options, err := workspaceremote.ServerOptions(token)
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(options...)
	t.Cleanup(server.Stop)
	implementation, err := workspaceremote.NewServer(phaseRuntimeFunc(func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		if _, limited := ctx.Deadline(); limited || request.Budget.Timeout != 0 {
			return agentruntime.RuntimeResult{}, fmt.Errorf("RPC 为不限时规划附加了期限：%v", request.Budget.Timeout)
		}
		return runtime.Run(ctx, request)
	}), 2)
	if err != nil {
		t.Fatal(err)
	}
	agentbotv1.RegisterAgentBotServiceServer(server, implementation)
	go func() { _ = server.Serve(listener) }()
	client, err := workspaceremote.NewClient(workspaceremote.ClientConfig{
		Endpoint: "http://bufnet", Token: token, AllowInsecure: true,
		DialOptions: []grpc.DialOption{grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) })},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestRuntimeAgentStagedGenerationAllowsMoreThanLegacyToolBudgetWithOpenAIResponses(t *testing.T) {
	const generationToolCalls = 17
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/responses" {
			http.Error(writer, "unexpected request", http.StatusNotFound)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		if _, present := body["max_tool_calls"]; present {
			http.Error(writer, "unlimited planner budget must omit max_tool_calls", http.StatusBadRequest)
			return
		}
		requests++
		switch {
		case requests == 1:
			writePlanningOpenAIResponsesTextStream(writer, stagedAnalysisJSON)
		case requests <= generationToolCalls+1:
			writePlanningOpenAIResponsesToolStream(writer, "call_1", "worknode_search__v1", "{}")
		default:
			writePlanningOpenAIResponsesTextStream(writer, stagedGeneratedJSON)
		}
	}))
	defer server.Close()

	runtime, _ := workspaceeino.NewOpenAIResponses()
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: runtime, Models: PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
		return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: server.URL, APIKey: "fixture-secret", Model: "fixture-model"}, nil
	}), ToolSessions: &runtimeAgentSessionFactory{session: newIncompleteWorkNodeSession()}})
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := agent.Propose(identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}), runtimeAgentRequest())
	if err != nil || proposal.Source.Kind != SourceGenerated || requests != generationToolCalls+2 {
		t.Fatalf("Propose() proposal=%#v err=%v provider requests=%d", proposal, err, requests)
	}
}

type recordingPlanningRuntime struct {
	inner    agentruntime.Runtime
	requests []agentruntime.RuntimeRequest
}

func (runtime *recordingPlanningRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	runtime.requests = append(runtime.requests, request)
	return runtime.inner.Run(ctx, request)
}

func assertOpenAIStageRequest(t *testing.T, body map[string]any, outputName string, tools int) {
	t.Helper()
	if body["model"] != "fixture-model" || body["store"] != false {
		t.Fatalf("provider request metadata = %#v", body)
	}
	if _, present := body["text"]; present {
		t.Fatalf("planner requested provider-native output format: %#v", body["text"])
	}
	var input []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	raw, _ := json.Marshal(body["input"])
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	var instructions string
	for _, message := range input {
		if message.Role == "system" || message.Role == "developer" {
			instructions += message.Content
		}
	}
	contract := planningPromptContract(agentruntime.RuntimeRequest{SystemPrompt: instructions})
	if contract == nil || contract.Name != outputName {
		t.Fatalf("missing terminal contract %q", outputName)
	}
	var schema map[string]any
	if json.Unmarshal(contract.Schema, &schema) != nil || schema["type"] != "object" || schema["additionalProperties"] != false || !strings.Contains(instructions, "Required terminal JSON Schema") {
		t.Fatalf("missing strict local schema: %s", contract.Schema)
	}
	if tools == 0 {
		if _, present := body["tools"]; present {
			t.Fatalf("analysis unexpectedly exposed tools: %#v", body["tools"])
		}
		return
	}
	providerTools, ok := body["tools"].([]any)
	if !ok || len(providerTools) != tools {
		t.Fatalf("provider tools = %#v, want %d", body["tools"], tools)
	}
}

func writePlanningOpenAIChatStream(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	chunk, _ := json.Marshal(map[string]any{
		"id":     "chat-fixture",
		"object": "chat.completion.chunk",
		"choices": []any{
			map[string]any{
				"index":         0,
				"delta":         map[string]any{"role": "assistant", "content": text},
				"finish_reason": "stop",
			},
		},
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunk)
}

func writePlanningOpenAIResponsesTextStream(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	message := map[string]any{
		"id":      "msg_fixture",
		"type":    "message",
		"role":    "assistant",
		"status":  "completed",
		"content": []any{map[string]any{"type": "output_text", "text": text}},
	}
	response := map[string]any{
		"id":     "resp_fixture",
		"object": "response",
		"status": "completed",
		"output": []any{message},
		"usage":  map[string]int{"input_tokens": 7, "output_tokens": 5, "total_tokens": 12},
	}
	writeResponsesSSE(w, "response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": "resp_fixture", "object": "response", "status": "in_progress", "output": []any{}}})
	writeResponsesSSE(w, "response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": "msg_fixture", "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}}})
	writeResponsesSSE(w, "response.output_text.delta", map[string]any{"type": "response.output_text.delta", "item_id": "msg_fixture", "output_index": 0, "content_index": 0, "delta": text})
	writeResponsesSSE(w, "response.output_text.done", map[string]any{"type": "response.output_text.done", "item_id": "msg_fixture", "output_index": 0, "content_index": 0, "text": text})
	writeResponsesSSE(w, "response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": message})
	writeResponsesSSE(w, "response.completed", map[string]any{"type": "response.completed", "response": response})
}

func writePlanningOpenAIResponsesToolStream(w http.ResponseWriter, callID, name, arguments string) {
	w.Header().Set("Content-Type", "text/event-stream")
	call := map[string]any{"id": "fc_1", "type": "function_call", "status": "completed", "call_id": callID, "name": name, "arguments": arguments}
	response := map[string]any{"id": "resp_fixture", "object": "response", "status": "completed", "output": []any{call}}
	writeResponsesSSE(w, "response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": "resp_fixture", "object": "response", "status": "in_progress", "output": []any{}}})
	writeResponsesSSE(w, "response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": "fc_1", "type": "function_call", "status": "in_progress", "call_id": callID, "name": name, "arguments": ""}})
	writeResponsesSSE(w, "response.function_call_arguments.delta", map[string]any{"type": "response.function_call_arguments.delta", "item_id": "fc_1", "output_index": 0, "delta": arguments})
	writeResponsesSSE(w, "response.function_call_arguments.done", map[string]any{"type": "response.function_call_arguments.done", "item_id": "fc_1", "output_index": 0, "arguments": arguments})
	writeResponsesSSE(w, "response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": call})
	writeResponsesSSE(w, "response.completed", map[string]any{"type": "response.completed", "response": response})
}

func writeResponsesSSE(w http.ResponseWriter, event string, payload map[string]any) {
	encoded, _ := json.Marshal(payload)
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, encoded)
}

func writePlanningAnthropicStream(t *testing.T, w http.ResponseWriter, message map[string]any) {
	t.Helper()
	w.Header().Set("Content-Type", "text/event-stream")
	emit := func(kind string, value map[string]any) {
		value["type"] = kind
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Error(err)
			return
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, encoded)
	}
	usage, ok := message["usage"].(map[string]int)
	if !ok {
		usage = map[string]int{"input_tokens": 7, "output_tokens": 5}
	}
	emit("message_start", map[string]any{"message": map[string]any{"id": message["id"], "type": "message", "role": "assistant", "model": message["model"], "content": []any{}, "usage": map[string]int{"input_tokens": usage["input_tokens"], "output_tokens": 0}}})
	for index, raw := range message["content"].([]any) {
		block := raw.(map[string]any)
		var start, delta map[string]any
		if block["type"] == "tool_use" {
			start = map[string]any{"type": "tool_use", "id": block["id"], "name": block["name"], "input": map[string]any{}}
			input, err := json.Marshal(block["input"])
			if err != nil {
				t.Error(err)
				return
			}
			delta = map[string]any{"type": "input_json_delta", "partial_json": string(input)}
		} else {
			start = map[string]any{"type": "text", "text": ""}
			delta = map[string]any{"type": "text_delta", "text": block["text"]}
		}
		emit("content_block_start", map[string]any{"index": index, "content_block": start})
		emit("content_block_delta", map[string]any{"index": index, "delta": delta})
		emit("content_block_stop", map[string]any{"index": index})
	}
	emit("message_delta", map[string]any{"delta": map[string]any{"stop_reason": message["stop_reason"]}, "usage": map[string]int{"output_tokens": usage["output_tokens"]}})
	emit("message_stop", map[string]any{})
}

// 推理模型在生成分析 JSON 前可能消耗超过 4096 token，规划必须采用冻结能力。
func TestStagedAnalysisWithAnthropicModelOutputCapacity(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int  `json:"max_tokens"`
			Stream    bool `json:"stream"`
		}
		if r.URL.Path != "/v1/messages" || json.NewDecoder(r.Body).Decode(&body) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		calls++
		if !body.Stream {
			t.Error("expected streaming request")
		}
		if body.MaxTokens != 65536 {
			t.Errorf("request output capacity=%d, want frozen model 65536", body.MaxTokens)
		}
		text, stop := stagedAnalysisJSON, "end_turn"
		if calls > 1 {
			text = stagedGeneratedJSON
		}
		if body.MaxTokens < 8192 {
			text = `{"objective":`
			stop = "max_tokens"
		}
		w.Header().Set("Content-Type", "application/json")
		writePlanningAnthropicStream(t, w, map[string]any{"id": "msg_analysis", "type": "message", "role": "assistant", "model": "reasoning-model", "content": []any{map[string]any{"type": "text", "text": text}}, "stop_reason": stop, "usage": map[string]int{"input_tokens": 5000, "output_tokens": 6000}})
	}))
	defer server.Close()
	runtime, _ := workspaceeino.New()
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: runtime, Models: PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
		return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: server.URL, APIKey: "fixture", Model: "reasoning-model", Capabilities: modelv1.Capabilities{MaxOutputTokens: 65536}}, nil
	}), ToolSessions: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}})
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
	if err != nil {
		t.Fatal(err)
	}
	if proposal.Planning == nil || proposal.Planning.Analysis.Objective != "完成任务" || calls != 2 {
		t.Fatalf("analysis did not complete: calls=%d", calls)
	}
}

func TestRuntimeAgentStagedGenerationAllowsMoreThanLegacyToolBudgetWithAnthropic(t *testing.T) {
	const generationToolCalls = 17
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/messages" {
			http.Error(writer, "unexpected request", http.StatusNotFound)
			return
		}
		var body struct {
			MaxTokens int  `json:"max_tokens"`
			Stream    bool `json:"stream"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil || body.MaxTokens != 65536 || !body.Stream {
			http.Error(writer, "missing frozen output capacity", http.StatusBadRequest)
			return
		}
		requests++
		writer.Header().Set("Content-Type", "application/json")
		if requests == 1 {
			writePlanningAnthropicStream(t, writer, map[string]any{"id": "analysis", "type": "message", "role": "assistant", "model": "fixture", "content": []any{map[string]any{"type": "text", "text": stagedAnalysisJSON}}, "stop_reason": "end_turn"})
			return
		}
		if requests <= generationToolCalls+1 {
			writePlanningAnthropicStream(t, writer, map[string]any{"id": "tool", "type": "message", "role": "assistant", "model": "fixture", "content": []any{map[string]any{"type": "tool_use", "id": "call_1", "name": "worknode_search__v1", "input": map[string]any{}}}, "stop_reason": "tool_use"})
			return
		}
		writePlanningAnthropicStream(t, writer, map[string]any{"id": "final", "type": "message", "role": "assistant", "model": "fixture", "content": []any{map[string]any{"type": "text", "text": stagedGeneratedJSON}}, "stop_reason": "end_turn"})
	}))
	defer server.Close()

	runtime, _ := workspaceeino.New()
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: runtime, Models: PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
		return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: server.URL, APIKey: "fixture", Model: "fixture", Capabilities: modelv1.Capabilities{MaxOutputTokens: 65536}}, nil
	}), ToolSessions: &runtimeAgentSessionFactory{session: newIncompleteWorkNodeSession()}})
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
	if err != nil || proposal.Source.Kind != SourceGenerated || requests != generationToolCalls+2 {
		t.Fatalf("Propose() proposal=%#v err=%v provider requests=%d", proposal, err, requests)
	}
}

func TestRuntimeAgentStagedGenerationAllowsAnthropicToolBatchBeyondLegacyBudget(t *testing.T) {
	const generationToolCalls = 17
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/messages" {
			http.Error(writer, "unexpected request", http.StatusNotFound)
			return
		}
		var body struct {
			MaxTokens int  `json:"max_tokens"`
			Stream    bool `json:"stream"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil || body.MaxTokens != 65536 || !body.Stream {
			http.Error(writer, "missing frozen output capacity", http.StatusBadRequest)
			return
		}
		requests++
		writer.Header().Set("Content-Type", "application/json")
		if requests == 1 {
			writePlanningAnthropicStream(t, writer, map[string]any{"id": "analysis", "type": "message", "role": "assistant", "model": "fixture", "content": []any{map[string]any{"type": "text", "text": stagedAnalysisJSON}}, "stop_reason": "end_turn"})
			return
		}
		if requests == 2 {
			content := make([]any, 0, generationToolCalls)
			for i := 0; i < generationToolCalls; i++ {
				content = append(content, map[string]any{"type": "tool_use", "id": "call_" + string(rune('a'+i)), "name": "worknode_search__v1", "input": map[string]any{}})
			}
			writePlanningAnthropicStream(t, writer, map[string]any{"id": "tool", "type": "message", "role": "assistant", "model": "fixture", "content": content, "stop_reason": "tool_use"})
			return
		}

		writePlanningAnthropicStream(t, writer, map[string]any{"id": "final", "type": "message", "role": "assistant", "model": "fixture", "content": []any{map[string]any{"type": "text", "text": stagedGeneratedJSON}}, "stop_reason": "end_turn"})
	}))
	defer server.Close()

	runtime, _ := workspaceeino.New()
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: runtime, Models: PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
		return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: server.URL, APIKey: "fixture", Model: "fixture", Capabilities: modelv1.Capabilities{MaxOutputTokens: 65536}}, nil
	}), ToolSessions: &runtimeAgentSessionFactory{session: newIncompleteWorkNodeSession()}})
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
	if err != nil || proposal.Source.Kind != SourceGenerated || requests != 3 {
		t.Fatalf("Propose() proposal=%#v err=%v provider requests=%d", proposal, err, requests)
	}
}

func newIncompleteWorkNodeSession() *runtimeAgentSession {
	session := newRuntimeAgentSession()
	session.incomplete[PlanningToolWorkNodeSearch+"__"+PlanningToolVersion] = true
	return session
}
