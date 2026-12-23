package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceeino "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestGenerationRepairsProviderStructuredOutputViolationThroughRemoteRuntime(t *testing.T) {
	bad := "```json\n{\"flow\":{\"id\":\"generated\",\"title\":\"Implementation\",\"worknodes\":[]}}\n```"
	var requests []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body map[string]any
		if request.Method != http.MethodPost || request.URL.Path != "/v1/responses" || json.NewDecoder(request.Body).Decode(&body) != nil {
			http.Error(writer, "invalid request", http.StatusBadRequest)
			return
		}
		requests = append(requests, body)
		switch len(requests) {
		case 1:
			writePlanningOpenAIResponsesTextStream(writer, stagedAnalysisJSON)
		case 2:
			writePlanningOpenAIResponsesTextStream(writer, bad)
		case 3:
			writePlanningOpenAIResponsesTextStream(writer, stagedGeneratedJSON)
		default:
			http.Error(writer, "unexpected model call", http.StatusBadRequest)
		}
	}))
	defer server.Close()

	runtime, _ := workspaceeino.NewOpenAIResponses()
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{
		Runtime: remotePlanningRuntime(t, runtime),
		Models: PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
			return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: server.URL, APIKey: "fixture-secret", Model: "fixture-model"}, nil
		}),
		ToolSessions: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()},
	})
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := agent.Propose(identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}), runtimeAgentRequest())
	if err != nil || proposal.Source.Kind != SourceGenerated {
		t.Fatalf("Propose() proposal=%#v err=%v", proposal, err)
	}
	if len(requests) != 3 {
		t.Fatalf("provider calls=%d, want analysis, generation, repair", len(requests))
	}
	assertOpenAIStageRequest(t, requests[1], "flowplanner_proposal", 0)
	assertOpenAIStageRequest(t, requests[2], "flowplanner_proposal", 0)
	encodedRepair, _ := json.Marshal(requests[2]["input"])
	for _, want := range []string{"```json", `flow`, `additionalProperties`, `request`, `analysis`, `decision`, `generationDiscovery`, `queriedAssets`, `failedCandidate`} {
		if !strings.Contains(string(encodedRepair), want) {
			t.Errorf("repair request missing %q: %s", want, encodedRepair)
		}
	}
}

func TestGenerationRepairFailureDoesNotRelaxProposalContract(t *testing.T) {
	calls := 0
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{
		Models: runtimeAgentModelResolver(), ToolSessions: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()},
		Runtime: phaseRuntimeFunc(func(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			calls++
			switch calls {
			case 1:
				return agentruntime.RuntimeResult{Text: stagedAnalysisJSON, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
			case 2:
				return agentruntime.RuntimeResult{Text: `{}`, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
			case 3:
				if len(request.ToolDefinitions) != 0 || request.ToolExecutor != nil {
					t.Fatal("repair exposed planning tools")
				}
				return agentruntime.RuntimeResult{Text: `{"flow":{"worknodes":[]}}`, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
			default:
				t.Fatal("unexpected model call")
				return agentruntime.RuntimeResult{}, nil
			}
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = agent.Propose(runtimeAgentContext(t), runtimeAgentRequest()); !errors.Is(err, ErrPlanningFailed) || calls != 3 || !strings.Contains(err.Error(), "response is not one strict Proposal JSON object") {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestGenerationRepairEnforcesLocalProposalSchema(t *testing.T) {
	invalidModel := strings.Replace(stagedGeneratedJSON, `"model":"coding"`, `"model":"not-allowed"`, 1)
	unexpectedRuntime := strings.Replace(stagedGeneratedJSON, `"model":"coding"`, `"runtime":{},"model":"coding"`, 1)
	for name, candidate := range map[string]string{
		"missing required fields": `{"source":{"kind":"generated","flowId":"","version":"","digest":""}}`,
		"model outside enum":      invalidModel,
		"unexpected runtime":      unexpectedRuntime,
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			agent, err := NewRuntimeAgent(RuntimeAgentConfig{
				Models: runtimeAgentModelResolver(), ToolSessions: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()},
				Runtime: phaseRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
					calls++
					if calls == 1 {
						return agentruntime.RuntimeResult{Text: stagedAnalysisJSON, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
					}
					return agentruntime.RuntimeResult{Text: candidate, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
				}),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = agent.Propose(runtimeAgentContext(t), runtimeAgentRequest()); !errors.Is(err, ErrPlanningFailed) || calls != 3 || !strings.Contains(err.Error(), "response is not one strict Proposal JSON object") {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestGenerationRepairHonorsCancellationAndExplicitModelBudget(t *testing.T) {
	for _, test := range []struct {
		name   string
		budget agentruntime.RuntimeBudget
		cancel bool
	}{
		{name: "parent cancellation", cancel: true},
		{name: "explicit model budget", budget: agentruntime.RuntimeBudget{MaxModelCalls: 3}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(runtimeAgentContext(t))
			defer cancel()
			calls := 0
			agent, err := NewRuntimeAgent(RuntimeAgentConfig{
				Budget: test.budget, Models: runtimeAgentModelResolver(), ToolSessions: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()},
				Runtime: phaseRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
					calls++
					if calls == 1 {
						return agentruntime.RuntimeResult{Text: stagedAnalysisJSON, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
					}
					if test.cancel {
						cancel()
						return agentruntime.RuntimeResult{Text: "```json\n{}\n```", Usage: agentruntime.Usage{ModelCalls: 1}}, nil
					}
					return agentruntime.RuntimeResult{Text: "```json\n{}\n```", Usage: agentruntime.Usage{ModelCalls: 2}}, nil
				}),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = agent.Propose(ctx, runtimeAgentRequest()); !errors.Is(err, ErrPlanningFailed) || calls != 2 {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestGenerationRepairCannotIntroduceUnqueriedAsset(t *testing.T) {
	calls := 0
	repaired := strings.Replace(stagedGeneratedJSON, `"skills":[]`, `"skills":["unqueried-skill"]`, 1)
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{
		Models: runtimeAgentModelResolver(), ToolSessions: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()},
		Runtime: phaseRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			calls++
			switch calls {
			case 1:
				return agentruntime.RuntimeResult{Text: stagedAnalysisJSON, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
			case 2:
				return agentruntime.RuntimeResult{Text: "```json\n{}\n```", Usage: agentruntime.Usage{ModelCalls: 1}}, nil
			default:
				return agentruntime.RuntimeResult{Text: repaired, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
			}
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = agent.Propose(runtimeAgentContext(t), runtimeAgentRequest()); !errors.Is(err, ErrPlanningFailed) || calls != 3 || !strings.Contains(err.Error(), "was not returned as one unambiguous exact asset") {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}
