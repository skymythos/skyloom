package flowplanner

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceeino "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

// 从 Planner 公开入口注入模型输出，验证具体原因不会在服务包装时丢失。
func TestPlannerAnalysisFailureDiagnostics(t *testing.T) {
	for _, test := range []struct {
		name, raw string
		want      []string
	}{
		{"empty", " \n", []string{"[empty_response]"}},
		{"unclosed fence", "```json\n" + stagedAnalysisJSON, []string{"[json_syntax]", "byte 1", "Markdown"}},
		{"truncated", `{"objective":"private-value`, []string{"[json_syntax]", "incomplete", "byte"}},
		{"trailing", stagedAnalysisJSON + ` {}`, []string{"[json_syntax]", "byte"}},
		{"missing", strings.Replace(stagedAnalysisJSON, `,"searchQuery":"task"`, "", 1), []string{"[schema_validation]", "required", "searchQuery"}},
		{"null root", `null`, []string{"[schema_validation]", "expected object", "got null"}},
		{"wrong type", strings.Replace(stagedAnalysisJSON, `"constraints":[]`, `"constraints":"private-value"`, 1), []string{"/constraints", "expected array", "got string"}},
		{"null list", strings.Replace(stagedAnalysisJSON, `"constraints":[]`, `"constraints":null`, 1), []string{"/constraints", "expected array", "got null"}},
		{"additional", strings.Replace(stagedAnalysisJSON, `"objective":`, `"private-property":"private-value","objective":`, 1), []string{"additionalProperties", "1 unexpected"}},
		{"blank", strings.Replace(stagedAnalysisJSON, `"searchQuery":"task"`, `"searchQuery":"  "`, 1), []string{"[semantic_validation]", "/searchQuery", "non-blank"}},
		{"blank item", strings.Replace(stagedAnalysisJSON, `"constraints":[]`, `"constraints":["  "]`, 1), []string{"[semantic_validation]", "/constraints/0", "non-blank"}},
		{"item type", strings.Replace(stagedAnalysisJSON, `"constraints":[]`, `"constraints":[{}]`, 1), []string{"/constraints/0", "expected string", "got object"}},
		{"max chars", strings.Replace(stagedAnalysisJSON, `"searchQuery":"task"`, `"searchQuery":"`+strings.Repeat("a", 513)+`"`, 1), []string{"/searchQuery", "maxLength", "513", "512", "characters"}},
		{"max bytes", strings.Replace(stagedAnalysisJSON, `"searchQuery":"task"`, `"searchQuery":"`+strings.Repeat("中", 171)+`"`, 1), []string{"/searchQuery", "maxBytes", "513", "512", "bytes"}},
		{"max items", strings.Replace(stagedAnalysisJSON, `"constraints":[]`, `"constraints":[`+strings.Repeat(`"x",`, 32)+`"x"]`, 1), []string{"/constraints", "maxItems", "33", "32"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			factory := &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}
			agent, err := NewRuntimeAgent(RuntimeAgentConfig{
				Runtime: phaseRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
					calls++
					return agentruntime.RuntimeResult{Text: test.raw}, nil
				}), Models: runtimeAgentModelResolver(), ToolSessions: factory,
			})
			if err != nil {
				t.Fatal(err)
			}
			service, err := New(Config{Agent: agent})
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.Plan(runtimeAgentContext(t), runtimeAgentRequest().Request)
			if !errors.Is(err, ErrPlanningFailed) || calls != 1 || factory.calls != 0 {
				t.Fatalf("err=%v calls=%d sessions=%d", err, calls, factory.calls)
			}
			for _, want := range append(test.want, "planner agent:", "invalid task analysis:") {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("missing %q in %v", want, err)
				}
			}
			for _, secret := range []string{"private-value", "private-property"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("model content leaked: %v", err)
				}
			}
		})
	}
}

// HTTP 200 和正常 SSE 结束只代表模型调用成功，合同错误仍须沿 RPC 后的规划链路报告。
func TestPlannerAnalysisDiagnosticsThroughRemoteRuntime(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		text := strings.Replace(stagedAnalysisJSON, `"constraints":[]`, `"constraints":"private-value"`, 1)
		writePlanningAnthropicStream(t, w, map[string]any{"id": "fixture", "type": "message", "role": "assistant", "model": "fixture", "content": []any{map[string]any{"type": "text", "text": text}}, "stop_reason": "end_turn"})
	}))
	defer server.Close()
	runtime, err := workspaceeino.New()
	if err != nil {
		t.Fatal(err)
	}
	factory := &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{
		Runtime: remotePlanningRuntime(t, runtime),
		Models: PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
			return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: server.URL, APIKey: "fixture-secret", Model: "fixture-model", Capabilities: modelv1.Capabilities{MaxOutputTokens: 65536}}, nil
		}), ToolSessions: factory,
	})
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(Config{Agent: agent})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Plan(runtimeAgentContext(t), runtimeAgentRequest().Request)
	if !errors.Is(err, ErrPlanningFailed) || !errors.Is(err, ErrInvalidProposal) || calls != 1 || factory.calls != 0 {
		t.Fatalf("err=%v calls=%d sessions=%d", err, calls, factory.calls)
	}
	for _, want := range []string{"planner agent:", "invalid task analysis:", "[schema_validation]", "/constraints", "expected array, got string"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	for _, secret := range []string{"private-value", "fixture-secret"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatal("model content or credential leaked into task failure")
		}
	}
}

func TestPlanningDecisionDiagnosticsDoNotEchoModelValues(t *testing.T) {
	for _, test := range []struct{ raw, path, rule string }{
		{`{"mode":"private-value","selected":null,"assessments":[],"reason":"ok","confidence":0.8,"risk":"low"}`, "/mode", "enum"},
		{`{"mode":"reuse","selected":{"kind":"private-value","name":"flow","version":"1","digest":"abc"},"assessments":[],"reason":"ok","confidence":0.8,"risk":"low"}`, "/selected/kind", "const"},
		{`{"mode":"generate","selected":null,"assessments":[{"private-property":"private-value"}],"reason":"ok","confidence":0.8,"risk":"low"}`, "/assessments/0", "required"},
	} {
		var decision FlowDecision
		err := decodePlanningOutput(test.raw, decisionStructuredOutput(), &decision)
		if !errors.Is(err, ErrInvalidProposal) {
			t.Fatalf("expected contract failure, got %v", err)
		}
		for _, want := range []string{"[schema_validation]", test.path, test.rule} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("missing %q in %v", want, err)
			}
		}
		if strings.Contains(err.Error(), "private-") || len(err.Error()) > 2048 {
			t.Fatalf("unsafe diagnostic: %v", err)
		}
	}
}
