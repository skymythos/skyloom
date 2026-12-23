package application

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

type consoleModelStep struct {
	tool, arguments string
}

func consoleAnthropicFixture(t *testing.T, steps []consoleModelStep, inspect func([]byte)) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := int(calls.Add(1))
		var body json.RawMessage
		if r.URL.Path != "/v1/messages" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("unexpected Anthropic HTTP request")
			http.Error(w, "bad fixture request", http.StatusBadRequest)
			return
		}
		if inspect != nil {
			inspect(body)
		}
		w.Header().Set("Content-Type", "application/json")
		if call > len(steps) {
			_, _ = w.Write([]byte(`{"id":"final","type":"message","role":"assistant","model":"fixture","content":[{"type":"text","text":"请在确认卡批准，尚未发布。"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
			return
		}
		step := steps[call-1]
		_, _ = fmt.Fprintf(w, `{"id":"message-%d","type":"message","role":"assistant","model":"fixture","content":[{"type":"tool_use","id":"call-%d","name":%q,"input":%s}],"stop_reason":"tool_use","usage":{"input_tokens":3,"output_tokens":1}}`, call, call, step.tool, step.arguments)
	}))
	return server, calls
}

func consoleRuntimeRequest(server *httptest.Server, tools []agentruntime.RuntimeTool) agentruntime.RuntimeRequest {
	return agentruntime.RuntimeRequest{
		Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: server.URL, APIKey: "fixture-only-key", Model: "fixture", MaxOutputTokens: 2048,
		TurnID: "turn", WorkspaceID: "workspace-a", TrustedContext: `{"userId":"a","workspaceId":"workspace-a"}`, UserMessage: "帮我发布代码审查官",
		AdditionalTools: tools, SystemPrompt: consoleAssetOperationsPrompt,
		Budget: agentruntime.RuntimeBudget{Timeout: 5 * time.Second, MaxModelCalls: 8, MaxToolCalls: 16},
	}
}

func TestConsoleAnthropicRuntimeStopsRepeatedEmployeeFailureBeforeBudget(t *testing.T) {
	t.Parallel()
	_, tools, _, businessCalls := consoleEmployeeQueryFixture(t)
	steps := []consoleModelStep{
		{platformInvokeTool, `{"operationId":"employeesList","query":{"size":101}}`},
		{platformDescribeTool, `{"operationId":"employeesList"}`},
		{platformInvokeTool, `{"operationId":"employeesList","query":{"size":201}}`},
	}
	// Without the rejection fence this deterministic provider exhausts all eight calls.
	for range 5 {
		steps = append(steps, consoleModelStep{platformInvokeTool, `{"operationId":"employeesList","query":{"size":301}}`})
	}
	server, modelCalls := consoleAnthropicFixture(t, steps, nil)
	defer server.Close()
	runtime, err := eino.NewOpenAIResponses()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runtime.Run(t.Context(), consoleRuntimeRequest(server, tools))
	if !errors.Is(err, eino.ErrToolInvocation) || result.Presentation.FailureReason != "platform_operation_rejected" || modelCalls.Load() != 3 || *businessCalls != 2 {
		t.Fatalf("reason=%s err=%v modelCalls=%d businessCalls=%d", result.Presentation.FailureReason, err, modelCalls.Load(), *businessCalls)
	}
}

func TestConsoleAnthropicRuntimeQueriesEmployeeAndPreparesPublication(t *testing.T) {
	t.Parallel()
	_, tools, probe, businessCalls := consoleEmployeeQueryFixture(t)
	steps := []consoleModelStep{
		{platformInvokeTool, `{"operationId":"employeesList","query":{}}`},
		{platformDescribeTool, `{"operationId":"marketplaceAssetPublish"}`},
		{platformInvokeTool, `{"operationId":"marketplaceAssetPublish","body":{"assetId":"reviewer-definition","scope":"workspace","version":"1.0.0","notes":"first","expectedRevision":1}}`},
	}
	var proposalSeen atomic.Bool
	server, modelCalls := consoleAnthropicFixture(t, steps, func(body []byte) {
		if strings.Contains(string(body), `\"proposalId\":\"asset-publish-`) && strings.Contains(string(body), `\"executed\":false`) {
			proposalSeen.Store(true)
		}
	})
	defer server.Close()
	runtime, err := eino.NewOpenAIResponses()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runtime.Run(t.Context(), consoleRuntimeRequest(server, tools))
	if err != nil || result.Text != "请在确认卡批准，尚未发布。" || !proposalSeen.Load() || modelCalls.Load() != 4 || *businessCalls != 1 || len(probe.scopes) != 1 || probe.scopes[0].WorkspaceID != "workspace-a" {
		t.Fatalf("err=%v text=%q pending=%t modelCalls=%d businessCalls=%d scopes=%+v", err, result.Text, proposalSeen.Load(), modelCalls.Load(), *businessCalls, probe.scopes)
	}
}
