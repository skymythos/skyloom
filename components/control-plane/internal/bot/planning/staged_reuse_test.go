package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

const stagedReuseDigest = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

var stagedReuseReference = PlanningAssetReference{Kind: PlanningAssetFlow, Name: "delivery-flow", Version: "2.3.0", Digest: stagedReuseDigest}

func TestRuntimeAgentReusesExactFlowWithoutGeneration(t *testing.T) {
	session := newStagedReuseSession()
	resolverCalls := 0
	model := modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.example/v1", APIKey: "secret", Model: "planner-model"}
	var phases []string
	runtime := phaseRuntimeFunc(func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		assertStagedModelBinding(t, request, model)
		phases = append(phases, planningPromptContract(request).Name)
		switch planningPromptContract(request).Name {
		case "flowplanner_task_analysis":
			if len(request.ToolDefinitions) != 0 || request.ToolExecutor != nil {
				t.Fatal("analysis exposed tools")
			}
			return stagedResult(`{"objective":"交付代码并验证","constraints":[],"deliverables":["patch"],"acceptanceCriteria":["tests pass"],"searchQuery":"delivery"}`), nil
		case "flowplanner_flow_decision":
			if names := stagedToolNames(request.ToolDefinitions); !reflect.DeepEqual(names, []string{PlanningToolFlowGet, PlanningToolFlowSearch}) {
				t.Fatalf("matching tools = %v", names)
			}
			if _, err := request.ToolExecutor.ExecuteRuntimeTool(ctx, agentruntime.RuntimeToolCall{WorkspaceID: request.WorkspaceID, Name: PlanningToolFlowGet + "__v1", Arguments: json.RawMessage(`{"name":"delivery-flow","version":"2.3.0","digest":"` + stagedReuseDigest + `"}`)}); err != nil {
				t.Fatalf("flow get: %v", err)
			}
			return stagedResult(`{"mode":"reuse","selected":{"kind":"flow","name":"delivery-flow","version":"2.3.0","digest":"` + stagedReuseDigest + `"},"assessments":[{"reference":{"kind":"flow","name":"delivery-flow","version":"2.3.0","digest":"` + stagedReuseDigest + `"},"suitable":true,"reason":"完整合同满足交付和验收"}],"reason":"复用已发布流程","confidence":0.96,"risk":"medium"}`), nil
		default:
			t.Fatalf("unexpected generation phase %q", planningPromptContract(request).Name)
			return agentruntime.RuntimeResult{}, errors.New("unexpected phase")
		}
	})
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: runtime, Models: PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
		resolverCalls++
		return model, nil
	}), ToolSessions: &runtimeAgentSessionFactory{session: session}})
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
	if err != nil {
		t.Fatal(err)
	}
	if resolverCalls != 1 || !reflect.DeepEqual(phases, []string{"flowplanner_task_analysis", "flowplanner_flow_decision"}) {
		t.Fatalf("resolver=%d phases=%v", resolverCalls, phases)
	}
	if !reflect.DeepEqual(session.calls, []string{PlanningToolFlowSearch + "__v1", PlanningToolFlowGet + "__v1"}) {
		t.Fatalf("tool calls = %v", session.calls)
	}
	if proposal.Source != (Source{Kind: SourceRelease, FlowID: stagedReuseReference.Name, Version: stagedReuseReference.Version, Digest: stagedReuseReference.Digest}) {
		t.Fatalf("source = %#v", proposal.Source)
	}
	if len(proposal.WorkNodes) != 1 || proposal.WorkNodes[0].Model != "coding" || !reflect.DeepEqual(proposal.WorkNodes[0].Outputs, []string{"patch"}) || proposal.WorkNodes[0].OutputContracts["patch"].MediaType != "text/x-diff" {
		t.Fatalf("worknodes = %#v", proposal.WorkNodes)
	}
	if proposal.Policy.TaskBudget.MaxTokens != 1234 || !proposal.Policy.Failure.BlockDependentStages {
		t.Fatalf("policy = %#v", proposal.Policy)
	}
	if proposal.Planning == nil || proposal.Planning.Decision.Mode != "reuse" || proposal.Planning.Decision.Selected == nil || *proposal.Planning.Decision.Selected != stagedReuseReference || proposal.Planning.Analysis.SearchQuery != "delivery" {
		t.Fatalf("planning = %#v", proposal.Planning)
	}
}

func TestRuntimeAgentGeneratesOnlyAfterAllFlowCandidatesAreUnsuitable(t *testing.T) {
	session := newStagedReuseSession()
	var phases []string
	runtime := phaseRuntimeFunc(func(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		phases = append(phases, planningPromptContract(request).Name)
		switch planningPromptContract(request).Name {
		case "flowplanner_task_analysis":
			return stagedResult(`{"objective":"交付代码并验证","constraints":[],"deliverables":["patch"],"acceptanceCriteria":["tests pass"],"searchQuery":"delivery"}`), nil
		case "flowplanner_flow_decision":
			return stagedResult(`{"mode":"generate","selected":null,"assessments":[{"reference":{"kind":"flow","name":"delivery-flow","version":"2.3.0","digest":"` + stagedReuseDigest + `"},"suitable":false,"reason":"候选缺少指定验收步骤"}],"reason":"需要生成任务专用流程","confidence":0.8,"risk":"low"}`), nil
		case "flowplanner_proposal":
			if names := stagedToolNames(request.ToolDefinitions); len(names) != 0 || request.ToolExecutor != nil {
				t.Fatalf("generation tools = %v", names)
			}
			return stagedResult(`{"source":{"kind":"generated","flowId":"","version":"","digest":""},"explanation":"生成任务专用流程","confidence":0.8,"risk":"low","worknodes":[{"id":"implement","title":"Implement","kind":"generated","template":null,"prompt":"Implement the task.","model":"coding","dependsOn":[],"inputs":["task.input"],"outputs":["patch"],"skills":[],"mcp":[],"promoteChanges":false}]}`), nil
		default:
			return agentruntime.RuntimeResult{}, errors.New("unexpected phase")
		}
	})
	proposal, err := newStagedReuseAgent(t, runtime, session).Propose(runtimeAgentContext(t), runtimeAgentRequest())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(phases, []string{"flowplanner_task_analysis", "flowplanner_flow_decision", "flowplanner_proposal"}) || proposal.Source.Kind != SourceGenerated {
		t.Fatalf("phases=%v proposal=%#v", phases, proposal)
	}
	if proposal.Planning == nil || proposal.Planning.Decision.Mode != "generate" || len(proposal.Planning.Decision.Assessments) != 1 {
		t.Fatalf("planning = %#v", proposal.Planning)
	}
}

func TestRuntimeAgentDoesNotGenerateAfterFlowSearchFailure(t *testing.T) {
	session := newStagedReuseSession()
	session.searchErr = errors.New("catalog unavailable")
	calls := 0
	runtime := phaseRuntimeFunc(func(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		calls++
		if planningPromptContract(request).Name != "flowplanner_task_analysis" {
			t.Fatalf("unexpected phase after search failure: %s", planningPromptContract(request).Name)
		}
		return stagedResult(`{"objective":"交付代码并验证","constraints":[],"deliverables":["patch"],"acceptanceCriteria":["tests pass"],"searchQuery":"delivery"}`), nil
	})
	_, err := newStagedReuseAgent(t, runtime, session).Propose(runtimeAgentContext(t), runtimeAgentRequest())
	if !errors.Is(err, ErrPlanningFailed) || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

type stagedReuseSession struct {
	definitions []agentruntime.RuntimeToolDefinition
	calls       []string
	queried     []PlanningAssetReference
	searchErr   error
}

func newStagedReuseSession() *stagedReuseSession {
	names := []string{PlanningToolFlowSearch, PlanningToolFlowGet, PlanningToolWorkNodeSearch, PlanningToolWorkNodeGet, PlanningToolSkillSearch, PlanningToolSkillGet, PlanningToolMCPSearch, PlanningToolMCPGet}
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(names))
	for _, name := range names {
		output := json.RawMessage(`{"type":"object"}`)
		if strings.HasSuffix(name, "_search") {
			output = json.RawMessage(`{"type":"array","items":{"type":"object"}}`)
		}
		definitions = append(definitions, agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery, Name: name, Version: PlanningToolVersion, Description: "query", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: output, Timeout: time.Second, MaxOutputBytes: 64 << 10})
	}
	return &stagedReuseSession{definitions: definitions}
}

func (session *stagedReuseSession) ToolDefinitions() []agentruntime.RuntimeToolDefinition {
	return cloneRuntimeToolDefinitions(session.definitions)
}

func (session *stagedReuseSession) ExecuteRuntimeTool(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	session.calls = append(session.calls, call.Name)
	switch call.Name {
	case PlanningToolFlowSearch + "__v1":
		if session.searchErr != nil {
			return nil, session.searchErr
		}
		session.queried = append(session.queried, stagedReuseReference)
		return json.RawMessage(`[{"reference":{"kind":"flow","name":"delivery-flow","version":"2.3.0","digest":"` + stagedReuseDigest + `"},"title":"Delivery"}]`), nil
	case PlanningToolFlowGet + "__v1":
		session.queried = append(session.queried, stagedReuseReference)
		return json.RawMessage(`{"reference":{"kind":"flow","name":"delivery-flow","version":"2.3.0","digest":"` + stagedReuseDigest + `"},"content":{"title":"Delivery","description":"authoritative","worknodes":[{"id":"implement","title":"Implement","kind":"generated","prompt":"Authoritative prompt.","model":"catalog-model","inputs":["task.input"],"outputs":["patch"],"outputContracts":{"patch":{"mediaType":"text/x-diff","required":true}}}],"policy":{"taskBudget":{"maxTokens":1234},"recovery":{"maxAttemptsPerStage":2},"failure":{"blockDependentStages":true}}}}`), nil
	case PlanningToolWorkNodeSearch + "__v1", PlanningToolSkillSearch + "__v1", PlanningToolMCPSearch + "__v1":
		return json.RawMessage(`[]`), nil
	default:
		return json.RawMessage(`{}`), nil
	}
}

func (session *stagedReuseSession) QueriedAssets() []PlanningAssetReference {
	return append([]PlanningAssetReference(nil), session.queried...)
}

func newStagedReuseAgent(t *testing.T, runtime agentruntime.Runtime, session PlanningToolSession) *RuntimeAgent {
	t.Helper()
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: runtime, Models: runtimeAgentModelResolver(), ToolSessions: &runtimeAgentSessionFactory{session: session}})
	if err != nil {
		t.Fatal(err)
	}
	return agent
}

func stagedResult(text string) agentruntime.RuntimeResult {
	return agentruntime.RuntimeResult{Text: text, Usage: agentruntime.Usage{ModelCalls: 1}}
}

func stagedToolNames(definitions []agentruntime.RuntimeToolDefinition) []string {
	result := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		result = append(result, definition.Name)
	}
	slicesSort(result)
	return result
}

func slicesSort(values []string) {
	for index := 1; index < len(values); index++ {
		for current := index; current > 0 && values[current] < values[current-1]; current-- {
			values[current], values[current-1] = values[current-1], values[current]
		}
	}
}

func assertStagedModelBinding(t *testing.T, request agentruntime.RuntimeRequest, model modelconfig.FrozenModel) {
	t.Helper()
	if request.Protocol != model.Protocol || request.BaseURL != model.BaseURL || request.APIKey != model.APIKey || request.Model != model.Model {
		t.Fatalf("model binding = %#v", request)
	}
}

var _ PlanningToolSession = (*stagedReuseSession)(nil)
