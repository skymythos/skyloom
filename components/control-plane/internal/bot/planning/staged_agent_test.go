package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

type phaseRuntimeFunc func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error)

func (f phaseRuntimeFunc) Run(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return f(ctx, r)
}

func TestRuntimeAgentAnalysisPrecedesAssetSession(t *testing.T) {
	factory := &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}
	calls := 0
	runtime := phaseRuntimeFunc(func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		calls++
		if factory.calls != 0 || len(r.ToolDefinitions) != 0 || r.ToolExecutor != nil {
			t.Fatal("任务分析前已创建资产会话或开放检索工具")
		}
		return agentruntime.RuntimeResult{}, errors.New("analysis unavailable")
	})
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: runtime, Models: runtimeAgentModelResolver(), ToolSessions: factory})
	if err != nil {
		t.Fatal(err)
	}
	_, err = agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
	if !errors.Is(err, ErrPlanningFailed) || calls != 1 || factory.calls != 0 {
		t.Fatalf("calls=%d sessions=%d err=%v", calls, factory.calls, err)
	}
}

const stagedAnalysisJSON = `{"objective":"完成任务","constraints":[],"deliverables":["result"],"acceptanceCriteria":["满足输入要求"],"searchQuery":"task"}`
const stagedGeneratedJSON = `{"source":{"kind":"generated","flowId":"","version":"","digest":""},"explanation":"检索无候选，生成任务流程。","confidence":0.9,"risk":"low","worknodes":[{"id":"execute","title":"Execute","kind":"generated","template":null,"prompt":"完成任务","model":"coding","dependsOn":[],"inputs":["task.input"],"outputs":["result"],"skills":[],"mcp":[],"promoteChanges":false}]}`

func TestUnlimitedPlanningRespectsCallerCancellation(t *testing.T) {
	for _, mode := range []string{"cancel", "deadline"} {
		t.Run(mode, func(t *testing.T) {
			ctx := runtimeAgentContext(t)
			var cancel context.CancelFunc
			if mode == "deadline" {
				ctx, cancel = context.WithTimeout(ctx, 30*time.Millisecond)
			} else {
				ctx, cancel = context.WithCancel(ctx)
			}
			defer cancel()
			calls := 0
			factory := &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}
			agent, err := NewRuntimeAgent(RuntimeAgentConfig{
				Models: runtimeAgentModelResolver(), ToolSessions: factory,
				Runtime: phaseRuntimeFunc(func(runCtx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
					calls++
					if mode == "cancel" {
						if _, limited := runCtx.Deadline(); limited || request.Budget.Timeout != 0 {
							t.Fatal("不限时规划被隐式增加期限")
						}
						cancel()
					} else if request.Budget.Timeout <= 0 || request.Budget.Timeout > 30*time.Millisecond {
						t.Fatalf("未继承调用方剩余期限：%v", request.Budget.Timeout)
					}
					select {
					case <-runCtx.Done():
						return agentruntime.RuntimeResult{}, runCtx.Err()
					case <-time.After(time.Second):
						t.Fatal("规划没有响应调用方取消")
						return agentruntime.RuntimeResult{}, nil
					}
				}),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := agent.Propose(ctx, runtimeAgentRequest()); !errors.Is(err, ErrPlanningFailed) || calls != 1 || factory.calls != 0 {
				t.Fatalf("取消后继续规划：calls=%d sessions=%d err=%v", calls, factory.calls, err)
			}
		})
	}
}

func TestStagedAnalysisRejectsInvalidOutputBeforeDiscovery(t *testing.T) {
	for _, raw := range []string{`null`, `{}`, `{"objective":"x","constraints":[],"deliverables":[],"acceptanceCriteria":[],"searchQuery":""}`, stagedAnalysisJSON + ` {}`} {
		factory := &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}
		agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: phaseRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			return agentruntime.RuntimeResult{Text: raw}, nil
		}), Models: runtimeAgentModelResolver(), ToolSessions: factory})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = agent.Propose(runtimeAgentContext(t), runtimeAgentRequest()); !errors.Is(err, ErrPlanningFailed) || factory.calls != 0 {
			t.Fatalf("sessions=%d err=%v", factory.calls, err)
		}
	}
}

func TestStagedEmptyCatalogUsesAnalysisAndFreezesDecision(t *testing.T) {
	factory := &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}
	calls, resolutions := 0, 0
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{Models: PlanningModelResolverFunc(func(ctx context.Context) (modelconfig.FrozenModel, error) {
		resolutions++
		return runtimeAgentModelResolver().ResolvePlanningModel(ctx)
	}), ToolSessions: factory,
		Runtime: phaseRuntimeFunc(func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			calls++
			if _, limited := ctx.Deadline(); limited || r.Budget.Timeout != 0 {
				t.Fatalf("默认规划不应设置期限：deadline=%v timeout=%v", limited, r.Budget.Timeout)
			}
			switch calls {
			case 1:
				if factory.calls != 0 || r.ToolExecutor != nil || len(r.ToolDefinitions) != 0 || r.Budget.MaxModelCalls != 1 || r.Budget.MaxToolCalls != 0 {
					t.Fatal("analysis opened tools")
				}
				return agentruntime.RuntimeResult{Text: stagedAnalysisJSON, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
			case 2:
				if factory.calls != 1 || planningPromptContract(r).Name != "flowplanner_proposal" || len(r.ToolDefinitions) != 0 || r.ToolExecutor != nil || r.Budget.MaxModelCalls != 1 || r.Budget.MaxToolCalls != 0 {
					t.Fatalf("generation request = %+v", r.Budget)
				}
				var input struct {
					Request  Request
					Analysis TaskAnalysis
					Decision FlowDecision
				}
				if json.Unmarshal([]byte(r.UserMessage), &input) != nil || input.Analysis.Objective != "完成任务" || input.Decision.Mode != "generate" || len(input.Decision.Assessments) != 0 {
					t.Fatalf("generation input=%s", r.UserMessage)
				}
				return agentruntime.RuntimeResult{Text: stagedGeneratedJSON, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
			default:
				t.Fatal("unexpected matching/model call")
				return agentruntime.RuntimeResult{}, nil
			}
		})})
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(Config{Agent: agent})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.Plan(runtimeAgentContext(t), runtimeAgentRequest().Request)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || resolutions != 1 || snapshot.Planning == nil || snapshot.Planning.Decision.Mode != "generate" || VerifySnapshotDigest(snapshot) != nil {
		t.Fatalf("calls=%d resolutions=%d snapshot=%+v", calls, resolutions, snapshot)
	}
}

func TestStagedEmptyCatalogGeneratesWithDiscoveryBudgetOnly(t *testing.T) {
	calls := 0
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{
		Runtime: phaseRuntimeFunc(func(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			calls++
			if calls == 1 {
				return agentruntime.RuntimeResult{Text: stagedAnalysisJSON, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
			}
			if calls != 2 || len(request.ToolDefinitions) != 0 || request.ToolExecutor != nil || request.Budget.MaxModelCalls != 1 || request.Budget.MaxToolCalls != 0 {
				t.Fatalf("empty-catalog generation request = %#v", request)
			}
			return agentruntime.RuntimeResult{Text: stagedGeneratedJSON, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
		}),
		Models:       runtimeAgentModelResolver(),
		ToolSessions: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()},
		Budget:       agentruntime.RuntimeBudget{MaxToolCalls: 4},
	})
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
	if err != nil || calls != 2 || proposal.Source.Kind != SourceGenerated {
		t.Fatalf("proposal=%#v calls=%d err=%v", proposal, calls, err)
	}
}

func TestStagedGenerationCannotChangeRouteOrIgnoreForbiddenTools(t *testing.T) {
	for _, mode := range []string{"release", "forbidden-tool", "tool-budget"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			runtime := phaseRuntimeFunc(func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
				calls++
				if calls == 1 {
					return agentruntime.RuntimeResult{Text: stagedAnalysisJSON}, nil
				}
				result := stagedGeneratedJSON
				switch mode {
				case "release":
					result = strings.Replace(result, `"kind":"generated","flowId":"","version":"","digest":""`, `"kind":"release","flowId":"unseen","version":"1.0.0","digest":"`+strings.Repeat("a", 64)+`"`, 1)
				case "forbidden-tool":
					_, _ = r.ToolExecutor.ExecuteRuntimeTool(ctx, agentruntime.RuntimeToolCall{WorkspaceID: r.WorkspaceID, Name: "flow_search__v1", Arguments: json.RawMessage(`{}`)})
				case "tool-budget":
					for index := 0; index < 16; index++ {
						_, _ = r.ToolExecutor.ExecuteRuntimeTool(ctx, agentruntime.RuntimeToolCall{WorkspaceID: r.WorkspaceID, Name: "worknode_search__v1", Arguments: json.RawMessage(`{}`)})
					}
				}
				return agentruntime.RuntimeResult{Text: result}, nil
			})
			session := newRuntimeAgentSession()
			if mode == "forbidden-tool" || mode == "tool-budget" {
				session.incomplete[PlanningToolWorkNodeSearch+"__"+PlanningToolVersion] = true
			}
			agent := newRuntimeAgentForTest(t, runtime, session)
			if mode == "tool-budget" {
				var err error
				agent, err = NewRuntimeAgent(RuntimeAgentConfig{
					Runtime: runtime, Models: runtimeAgentModelResolver(), ToolSessions: &runtimeAgentSessionFactory{session: session},
					Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 12, MaxToolCalls: 16},
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest()); !errors.Is(err, ErrPlanningFailed) {
				t.Fatalf("error=%v", err)
			}
		})
	}
}

func TestStagedGenerationAllowsMoreThanLegacyToolBudgetWhenUnspecified(t *testing.T) {
	const generatedToolCalls = 17
	calls := 0
	session := newRuntimeAgentSession()
	session.incomplete[PlanningToolWorkNodeSearch+"__"+PlanningToolVersion] = true
	agent := newRuntimeAgentForTest(t, phaseRuntimeFunc(func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		calls++
		if calls == 1 {
			return agentruntime.RuntimeResult{Text: stagedAnalysisJSON, Usage: agentruntime.Usage{ModelCalls: 1}}, nil
		}
		if calls != 2 || request.Budget.MaxModelCalls != 0 || request.Budget.MaxToolCalls != 0 {
			t.Fatalf("generation request budget = %#v", request.Budget)
		}
		for index := 0; index < generatedToolCalls; index++ {
			if _, err := request.ToolExecutor.ExecuteRuntimeTool(ctx, agentruntime.RuntimeToolCall{
				TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: PlanningToolWorkNodeSearch + "__" + PlanningToolVersion, Arguments: json.RawMessage(`{}`),
			}); err != nil {
				t.Fatalf("tool call %d/%d failed: %v", index+1, generatedToolCalls, err)
			}
		}
		return agentruntime.RuntimeResult{Text: stagedGeneratedJSON, Usage: agentruntime.Usage{ModelCalls: 18, ToolCalls: generatedToolCalls}}, nil
	}), session)

	proposal, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
	if err != nil {
		t.Fatalf("Propose() error = %v", err)
	}
	if calls != 2 || proposal.Source.Kind != SourceGenerated {
		t.Fatalf("calls=%d proposal=%#v", calls, proposal)
	}
}

func TestStagedTotalBudgetCannotResetAfterAnalysis(t *testing.T) {
	for _, mode := range []string{"models", "timeout", "reported-overrun"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			budget := agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 2, MaxToolCalls: 16}
			if mode == "timeout" {
				budget.Timeout = 20 * time.Millisecond
				budget.MaxModelCalls = 12
			}
			runtime := phaseRuntimeFunc(func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
				calls++
				if mode == "timeout" {
					<-ctx.Done()
					return agentruntime.RuntimeResult{}, ctx.Err()
				}
				used := 1
				if mode == "reported-overrun" {
					used = 3
				}
				return agentruntime.RuntimeResult{Text: stagedAnalysisJSON, Usage: agentruntime.Usage{ModelCalls: used}}, nil
			})
			agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: runtime, Models: runtimeAgentModelResolver(), ToolSessions: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}, Budget: budget})
			if err != nil {
				t.Fatal(err)
			}
			wantCalls := 1
			if mode == "models" {
				// An empty complete discovery exposes no generation tools, so the
				// final allowed model call may run; the repair would be a third call
				// and must still fail under the shared two-call budget.
				wantCalls = 2
			}
			if _, err = agent.Propose(runtimeAgentContext(t), runtimeAgentRequest()); !errors.Is(err, ErrPlanningFailed) || calls != wantCalls {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}
