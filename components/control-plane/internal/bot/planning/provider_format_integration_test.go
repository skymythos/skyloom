package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceeino "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

// 兼容网关可支持消息协议而不支持原生 JSON Schema 扩展。
// 经生产 RPC 边界重放拒绝条件，确保规划仍由本地合同约束。
func TestPlannerWorksWithoutProviderStructuredOutput(t *testing.T) {
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolAnthropicMessages, modelconfig.ModelProtocolOpenAIChatCompletions, modelconfig.ModelProtocolOpenAIResponses} {
		t.Run(string(protocol), func(t *testing.T) {
			capabilities := plannerExecutionCapabilities("machine")
			capabilities.Profile.ModelID = "deepseek"
			capabilities.Features.MCP = "unsupported"
			capabilities.Seal()
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					http.Error(w, "invalid JSON", http.StatusBadRequest)
					return
				}
				calls++
				_, chatFormat := body["response_format"]
				_, anthropicFormat := body["output_config"]
				_, responsesFormat := body["text"]
				if chatFormat || anthropicFormat || responsesFormat {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"This response_format type is unavailable now"}}`)
					return
				}
				encoded, _ := json.Marshal(body)
				if !strings.Contains(string(encoded), "Required terminal JSON Schema") || !strings.Contains(string(encoded), "additionalProperties") {
					t.Error("planning request lost its terminal JSON contract")
				}
				if !strings.Contains(string(encoded), capabilities.Revision) || !strings.Contains(string(encoded), "executionCapabilities") {
					t.Error("planning phase lost the selected execution capability snapshot")
				}
				text := stagedAnalysisJSON
				if calls > 1 {
					text = stagedGeneratedJSON
				}
				switch protocol {
				case modelconfig.ModelProtocolAnthropicMessages:
					writePlanningAnthropicStream(t, w, map[string]any{"id": "fixture", "type": "message", "role": "assistant", "model": "fixture", "content": []any{map[string]any{"type": "text", "text": text}}, "stop_reason": "end_turn"})
				case modelconfig.ModelProtocolOpenAIChatCompletions:
					writePlanningOpenAIChatStream(w, text)
				case modelconfig.ModelProtocolOpenAIResponses:
					writePlanningOpenAIResponsesTextStream(w, text)
				}
			}))
			defer server.Close()
			runtime, err := workspaceeino.New()
			if err != nil {
				t.Fatal(err)
			}
			agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: remotePlanningRuntime(t, runtime), Models: PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
				return modelconfig.FrozenModel{Protocol: protocol, BaseURL: server.URL, APIKey: "fixture", Model: "fixture-model", Capabilities: modelv1.Capabilities{MaxOutputTokens: 65536}}, nil
			}), ToolSessions: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}})
			if err != nil {
				t.Fatal(err)
			}
			request := runtimeAgentRequest()
			request.Request.Policy.ExecutionCapabilities = capabilities
			service, err := New(Config{Agent: agent})
			if err != nil {
				t.Fatal(err)
			}
			proposal, err := service.Plan(runtimeAgentContext(t), request.Request)
			if err != nil || proposal.Source.Kind != SourceGenerated || proposal.Planning == nil || calls != 2 {
				t.Fatalf("planning failed: err=%v source=%s calls=%d", err, proposal.Source.Kind, calls)
			}
			if proposal.ExecutionCapabilities == nil || proposal.ExecutionCapabilities.Revision != capabilities.Revision || proposal.WorkNodes[0].AgentRuntime.Name != "claude" {
				t.Fatalf("execution capability binding lost: %#v", proposal)
			}
		})
	}
}

// An upstream error during generation must survive the RPC boundary as its
// declared category, never trigger JSON repair or publish a partial proposal.
func TestPlannerPreservesGenerationStreamFailureThroughRemoteRuntime(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			writePlanningAnthropicStream(t, w, map[string]any{"id": "fixture", "type": "message", "role": "assistant", "model": "fixture", "content": []any{map[string]any{"type": "text", "text": stagedAnalysisJSON}}, "stop_reason": "end_turn"})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"private-provider-message\"}}\n\n")
	}))
	defer server.Close()
	runtime, err := workspaceeino.New()
	if err != nil {
		t.Fatal(err)
	}
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: remotePlanningRuntime(t, runtime), Models: PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
		return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: server.URL, APIKey: "fixture", Model: "fixture-model", Capabilities: modelv1.Capabilities{MaxOutputTokens: 65536}}, nil
	}), ToolSessions: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
	if !errors.Is(err, ErrPlanningFailed) || !strings.Contains(err.Error(), "finalize proposal: generation:") || !strings.Contains(err.Error(), "[model_response/upstream_unavailable] HTTP 200") || calls != 2 {
		t.Fatalf("failure=%v calls=%d", err, calls)
	}
	if strings.Contains(err.Error(), "private-provider-message") {
		t.Fatal("provider body leaked into planning failure")
	}
}

func TestPlannerValidatesMatchingContractLocally(t *testing.T) {
	valid := `{"mode":"generate","selected":null,"assessments":[{"reference":{"kind":"flow","name":"delivery-flow","version":"2.3.0","digest":"` + stagedReuseDigest + `"},"suitable":false,"reason":"缺少验收步骤"}],"reason":"生成流程","confidence":0.8,"risk":"low"}`
	for name, invalid := range map[string]string{
		"missing confidence": strings.Replace(valid, `"confidence":0.8,`, "", 1),
		"missing selected":   strings.Replace(valid, `"selected":null,`, "", 1),
		"missing suitable":   strings.Replace(valid, `"suitable":false,`, "", 1),
		"null confidence":    strings.Replace(valid, `"confidence":0.8`, `"confidence":null`, 1),
		"unknown field":      strings.Replace(valid, `"risk":"low"`, `"risk":"low","extra":true`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			runtime := phaseRuntimeFunc(func(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
				calls++
				if request.StructuredOutput != nil {
					t.Fatal("planner requested provider-native output enforcement")
				}
				if calls == 1 {
					return stagedResult(stagedAnalysisJSON), nil
				}
				return stagedResult(invalid), nil
			})
			agent := newStagedReuseAgent(t, runtime, newStagedReuseSession())
			_, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
			if !errors.Is(err, ErrPlanningFailed) || !strings.Contains(err.Error(), "invalid flow decision") || calls != 2 {
				t.Fatalf("invalid matching result escaped local validation: calls=%d err=%v", calls, err)
			}
		})
	}
}
