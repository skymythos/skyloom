package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type planTestRuntime struct{ calls int }

func (r *planTestRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	r.calls++
	tools, err := agentruntime.ResolveRuntimeTools(request)
	if err != nil {
		return agentruntime.RuntimeResult{}, err
	}
	if r.calls <= 2 {
		status := "in_progress"
		if r.calls == 2 {
			status = "completed"
		}
		for _, tool := range tools {
			if tool.Definition().ProviderName() == agentruntime.NativePlanTool {
				args, _ := json.Marshal(map[string]any{"entries": []map[string]string{{"content": "实现并验证功能", "status": status, "priority": "high"}}})
				_, err = tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: agentruntime.NativePlanTool, Arguments: args})
				if err != nil {
					return agentruntime.RuntimeResult{}, err
				}
			}
		}
	} else {
		for _, tool := range tools {
			if tool.Definition().ProviderName() != "skymythos_plan_finish__v1" {
				continue
			}
			_, err = tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: tool.Definition().ProviderName(), Arguments: json.RawMessage(`{"status":"completed","summary":"实现与验收完成","evidence":"已审查当前计划与执行结果，所有目标均满足。"}`)})
			if err != nil {
				return agentruntime.RuntimeResult{}, err
			}
		}
	}
	return agentruntime.RuntimeResult{Text: "接下来继续处理。", Usage: agentruntime.Usage{ModelCalls: 1, ToolCalls: 1}}, nil
}
func TestWorkerContinuesIncompletePlanAndVerifiesBeforeSuccess(t *testing.T) {
	repo := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repo)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "全部完成为止", IdempotencyKey: "plan-loop", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAgentSession})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &planTestRuntime{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{NativeInteractions: true, Repository: repo, Runtime: runtime, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{}, WorkerID: "plan-worker"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.calls != 3 || detail.Turns[0].Status != workspaceagent.TurnSucceeded {
		t.Fatalf("计划必须执行、续跑并验收后才能完成: calls=%d turn=%s", runtime.calls, detail.Turns[0].Status)
	}
}

type planRuntimeFunc func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error)

func (f planRuntimeFunc) Run(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return f(ctx, r)
}

func planFixture(t *testing.T, policy workspaceagent.PlanExecutionPolicy, extra []agentruntime.RuntimeTool) (*workspaceagent.PlanExecution, agentruntime.RuntimeRequest) {
	t.Helper()
	repo := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repo)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "执行并验证", IdempotencyKey: "fixture", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repo.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	tracker := workspaceagent.NewDesignEventTrackerForTest(workspaceagent.TestDesignEventTracker{Repository: repo, Lease: lease})
	native, err := workspaceagent.NewNativeInteractionTools(tracker)
	if err != nil {
		t.Fatal(err)
	}
	execution, err := workspaceagent.NewPlanExecution(tracker, policy, "model-secret")
	if err != nil {
		t.Fatal(err)
	}
	return execution, agentruntime.RuntimeRequest{TurnID: accepted.Turn.ID, WorkspaceID: "workspace-a", UserMessage: "执行并验证", AdditionalTools: append(native, extra...), Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 8, MaxToolCalls: 16}}
}
func planCall(t *testing.T, ctx context.Context, request agentruntime.RuntimeRequest, name, args string) json.RawMessage {
	t.Helper()
	tools, err := agentruntime.ResolveRuntimeTools(request)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Definition().ProviderName() == name {
			output, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: name, Arguments: json.RawMessage(args)})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return output
		}
	}
	t.Fatalf("missing tool %s", name)
	return nil
}

const pendingPlan = `{"entries":[{"content":"完成实现并验证","status":"in_progress","priority":"high"}]}`
const completedPlan = `{"entries":[{"content":"完成实现并验证","status":"completed","priority":"high"}]}`
const completedFinish = `{"status":"completed","summary":"完成","evidence":"已核对交付与原始目标。"}`

func receiptTool(t *testing.T, kind agentruntime.RuntimeToolKind, execute agentruntime.RuntimeToolExecutorFunc) []agentruntime.RuntimeTool {
	t.Helper()
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{Kind: kind, Name: "check_result", Version: "v1", Description: "读取或验证结果", InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 64 << 10}}, execute)
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

func TestPlanCannotClearReplaceOrPrematurelyFinish(t *testing.T) {
	for _, replacement := range []string{`{"entries":[]}`, `{"entries":[{"content":"换一个已经完成的小任务","status":"completed","priority":"low"}]}`} {
		t.Run(replacement, func(t *testing.T) {
			p, request := planFixture(t, workspaceagent.PlanExecutionPolicy{}, nil)
			runtime := planRuntimeFunc(func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
				planCall(t, ctx, r, agentruntime.NativePlanTool, pendingPlan)
				if output := planCall(t, ctx, r, agentruntime.NativePlanTool, replacement); !strings.Contains(string(output), "rejected") {
					t.Fatalf("删除未完成义务被接受: %s", output)
				}
				if output := planCall(t, ctx, r, agentruntime.NativePlanFinishTool, completedFinish); !strings.Contains(string(output), "rejected") {
					t.Fatalf("提前完成被接受: %s", output)
				}
				output := planCall(t, ctx, r, agentruntime.NativeAskUserTool, `{"message":"缺少验收标准，请补充。"}`)
				text, _ := agentruntime.NativeQuestionText(agentruntime.NativeAskUserTool, output)
				return agentruntime.RuntimeResult{Text: text}, nil
			})
			result, err := p.RunForTest(t.Context(), runtime, request)
			if err != nil || !strings.Contains(result.Text, "验收标准") || p.CompletePlanForTest() {
				t.Fatalf("result=%+v err=%v plan=%+v", result, err, p.StateForTest())
			}
		})
	}
}

func TestPlanCompletionRequiresFreshReviewReceipt(t *testing.T) {
	sideEffects := 0
	tool := receiptTool(t, agentruntime.RuntimeToolCommand, func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		sideEffects++
		return json.RawMessage(`{"exitCode":0,"stdout":"private-body","api_key":"another-secret"}`), nil
	})
	p, request := planFixture(t, workspaceagent.PlanExecutionPolicy{}, tool)
	calls := 0
	runtime := planRuntimeFunc(func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		calls++
		if calls == 1 {
			planCall(t, ctx, r, agentruntime.NativePlanTool, pendingPlan)
			planCall(t, ctx, r, "check_result__v1", `{}`)
			planCall(t, ctx, r, agentruntime.NativePlanTool, completedPlan)
			return agentruntime.RuntimeResult{Text: "实现完成。"}, nil
		}
		if !strings.Contains(r.History[len(r.History)-1].Text, `"reviewing":true`) {
			t.Fatal("没有进入验收轮")
		}
		stale := `{"status":"completed","summary":"完成","evidence":"复述旧结果","receiptIds":[1]}`
		if output := planCall(t, ctx, r, agentruntime.NativePlanFinishTool, stale); !strings.Contains(string(output), "rejected") {
			t.Fatalf("旧回执绕过验收: %s", output)
		}
		planCall(t, ctx, r, "check_result__v1", `{}`)
		output := planCall(t, ctx, r, agentruntime.NativePlanFinishTool, `{"status":"completed","summary":"已实现并验证","evidence":"本轮验证退出码为零","receiptIds":[2]}`)
		text, _ := agentruntime.NativePlanFinishText(agentruntime.NativePlanFinishTool, output)
		return agentruntime.RuntimeResult{Text: text}, nil
	})
	result, err := p.RunForTest(t.Context(), runtime, request)
	if err != nil || calls != 2 || sideEffects != 2 || result.Text != "已实现并验证" {
		t.Fatalf("calls=%d sideEffects=%d result=%+v err=%v", calls, sideEffects, result, err)
	}
	checkpoint := string(p.TrackerForTest().CurrentLeaseForTest().Job.Checkpoint)
	if strings.Contains(checkpoint, "private-body") || strings.Contains(checkpoint, "another-secret") || strings.Contains(checkpoint, `"arguments"`) {
		t.Fatal("持久化了原始工具敏感参数/内容")
	}
	if !strings.Contains(checkpoint, "outputSha256") || !strings.Contains(checkpoint, "exitCode") {
		t.Fatal("回执缺少摘要或摘要指纹")
	}
}

func TestPlanStopsOnBudgetFailureAndNoProgress(t *testing.T) {
	cases := []struct {
		name, reason, stage string
		limit, expected     int
	}{
		{name: "无进展", expected: 4},
		{name: "窗口总预算", limit: 2, expected: 2},
		{name: "工具预算", reason: "tool_budget_exhausted", stage: "runtime_loop", expected: 1},
		{name: "提供方失败", reason: "upstream_unavailable", stage: "model_request", expected: 1},
		{name: "超时", reason: "timeout", stage: "model_request", expected: 1},
		{name: "模型预算无实际进展", reason: "model_budget_exhausted", stage: "runtime_loop", expected: 1},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			p, request := planFixture(t, workspaceagent.PlanExecutionPolicy{MaxWindows: test.limit}, nil)
			calls := 0
			result, err := p.RunForTest(t.Context(), planRuntimeFunc(func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
				calls++
				if calls == 1 {
					planCall(t, ctx, r, agentruntime.NativePlanTool, pendingPlan)
				}
				if test.reason != "" {
					return agentruntime.RuntimeResult{Presentation: agentruntime.RuntimePresentation{FailureStage: test.stage, FailureReason: test.reason}}, errors.New("fixture")
				}
				return agentruntime.RuntimeResult{Text: "稍后继续"}, nil
			}), request)
			if err == nil || calls != test.expected {
				t.Fatalf("calls=%d expected=%d result=%+v err=%v", calls, test.expected, result, err)
			}
		})
	}
}

func TestPlanModelBudgetBoundaryCarriesProgress(t *testing.T) {
	actual := 0
	tools := receiptTool(t, agentruntime.RuntimeToolQuery, func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		actual++
		return json.RawMessage(`{"success":true}`), nil
	})
	p, request := planFixture(t, workspaceagent.PlanExecutionPolicy{}, tools)
	calls := 0
	_, err := p.RunForTest(t.Context(), planRuntimeFunc(func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		calls++
		if calls == 1 {
			planCall(t, ctx, r, agentruntime.NativePlanTool, pendingPlan)
			planCall(t, ctx, r, "check_result__v1", `{}`)
			return agentruntime.RuntimeResult{Presentation: agentruntime.RuntimePresentation{FailureStage: "runtime_loop", FailureReason: "model_budget_exhausted"}}, errors.New("remote boundary")
		}
		if !strings.Contains(r.History[len(r.History)-1].Text, "check_result__v1") {
			t.Fatal("下一窗口缺失执行回执")
		}
		output := planCall(t, ctx, r, agentruntime.NativeAskUserTool, `{"message":"需要一个必要输入"}`)
		text, _ := agentruntime.NativeQuestionText(agentruntime.NativeAskUserTool, output)
		return agentruntime.RuntimeResult{Text: text}, nil
	}), request)
	if err != nil || calls != 2 || actual != 1 || p.StateForTest().Usage.ModelCalls != 8 {
		t.Fatalf("calls=%d executions=%d usage=%+v err=%v", calls, actual, p.StateForTest().Usage, err)
	}
}

func TestPlanRecoveryKeepsBudgetAndFencesUncertainCommand(t *testing.T) {
	for _, checkpoint := range []string{`{}`, `{"planExecutionVersion":0}`, `{"planExecutionVersion":1,"windows":16,"active":true}`, `{"planExecutionVersion":1,"inFlight":"write_file__v1","active":true}`} {
		t.Run(checkpoint, func(t *testing.T) {
			p, request := planFixture(t, workspaceagent.PlanExecutionPolicy{}, nil)
			p.TrackerForTest().MuPtrForTest().Lock()
			(*(*p.TrackerPtrForTest()).LeasePtrForTest()).Job.Checkpoint = json.RawMessage(checkpoint)
			p.TrackerForTest().MuPtrForTest().Unlock()
			restored, err := workspaceagent.NewPlanExecution(p.TrackerForTest(), workspaceagent.PlanExecutionPolicy{}, "")
			if strings.Contains(checkpoint, `Version":0`) {
				if err == nil {
					t.Fatal("接受未知版本")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			_, err = restored.RunForTest(t.Context(), planRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
				calls++
				return agentruntime.RuntimeResult{Text: "普通问答"}, nil
			}), request)
			if checkpoint == `{}` {
				if err != nil || calls != 1 {
					t.Fatalf("初始化失败: %d %v", calls, err)
				}
			} else if err == nil || calls != 0 {
				t.Fatalf("恢复越过总预算或重放了未确认副作用: %d %v", calls, err)
			}
		})
	}
}

func TestPlanQueryFailureDoesNotCreateUncertainSideEffect(t *testing.T) {
	for _, kind := range []agentruntime.RuntimeToolKind{agentruntime.RuntimeToolQuery, agentruntime.RuntimeToolCommand} {
		t.Run(string(kind), func(t *testing.T) {
			tools := receiptTool(t, kind, func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
				return nil, errors.New("interrupted")
			})
			p, request := planFixture(t, workspaceagent.PlanExecutionPolicy{}, tools)
			wrapped, err := p.ToolsForTest(request)
			if err != nil {
				t.Fatal(err)
			}
			for _, tool := range wrapped {
				if tool.Definition().ProviderName() == "check_result__v1" {
					_, err = tool.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: "check_result__v1", Arguments: json.RawMessage(`{}`)})
					if err == nil {
						t.Fatal("失败未传播")
					}
				}
			}
			restored, err := workspaceagent.NewPlanExecution(p.TrackerForTest(), workspaceagent.PlanExecutionPolicy{}, "")
			if err != nil {
				t.Fatal(err)
			}
			if (restored.StateForTest().InFlight != "") != (kind == agentruntime.RuntimeToolCommand) {
				t.Fatalf("inFlight=%q kind=%s", restored.StateForTest().InFlight, kind)
			}
		})
	}
}

func TestPlanBlockedAndCancellationDoNotContinue(t *testing.T) {
	t.Run("blocked", func(t *testing.T) {
		p, request := planFixture(t, workspaceagent.PlanExecutionPolicy{}, nil)
		calls := 0
		result, err := p.RunForTest(t.Context(), planRuntimeFunc(func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			calls++
			planCall(t, ctx, r, agentruntime.NativePlanTool, pendingPlan)
			planCall(t, ctx, r, agentruntime.NativePlanFinishTool, `{"status":"blocked","summary":"缺少实际执行环境","evidence":"当前工具不提供执行入口"}`)
			return agentruntime.RuntimeResult{Text: "阻塞"}, nil
		}), request)
		if err == nil || calls != 1 || result.Presentation.FailureReason != "plan_blocked" || !strings.Contains(result.Presentation.FailureMessage, "执行环境") {
			t.Fatalf("result=%+v calls=%d err=%v", result, calls, err)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		p, request := planFixture(t, workspaceagent.PlanExecutionPolicy{}, nil)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		calls := 0
		_, err := p.RunForTest(ctx, planRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			calls++
			return agentruntime.RuntimeResult{Text: "invalid"}, nil
		}), request)
		if err == nil || calls != 0 {
			t.Fatal("取消后继续执行")
		}
	})
}

func TestPostgresWorkerPlanLoopPersistsCheckpointAndCompletes(t *testing.T) {
	repo, pool, workspaceID, userID := newPostgresFixture(t, "plan-loop")
	service, _ := workspaceagent.New(repo)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "全部完成为止", IdempotencyKey: "plan-loop", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: workspaceagent.ConversationTypeAgentSession})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &planTestRuntime{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{NativeInteractions: true, Repository: repo, Runtime: runtime, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: userID, WorkspaceIDs: []string{workspaceID}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{}, WorkerID: "plan-worker"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	var checkpoint []byte
	var status string
	if err = pool.QueryRow(t.Context(), `SELECT checkpoint,state FROM workspace_agent_turn_jobs WHERE turn_id=$1`, accepted.Turn.ID).Scan(&checkpoint, &status); err != nil {
		t.Fatal(err)
	}
	var state workspaceagent.PlanExecutionState
	if err = json.Unmarshal(checkpoint, &state); err != nil {
		t.Fatal(err)
	}
	if status != "succeeded" || runtime.calls != 3 || state.Windows != 3 || state.Outcome != "completed" || state.InFlight != "" {
		t.Fatalf("status=%s calls=%d checkpoint=%+v", status, runtime.calls, state)
	}
}

func TestWorkerQuestionAnswerResumesDurablePlan(t *testing.T) {
	repo := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repo)
	first, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "全部完成", IdempotencyKey: "ask-first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	runtime := planRuntimeFunc(func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		calls++
		switch calls {
		case 1:
			planCall(t, ctx, r, agentruntime.NativePlanTool, pendingPlan)
			output := planCall(t, ctx, r, agentruntime.NativeAskUserTool, `{"message":"输出格式？"}`)
			text, _ := agentruntime.NativeQuestionText(agentruntime.NativeAskUserTool, output)
			return agentruntime.RuntimeResult{Text: text}, nil
		case 2:
			if len(r.History) == 0 || !strings.Contains(r.History[len(r.History)-1].Text, "完成实现并验证") {
				t.Fatal("用户答复后丢失未完成计划")
			}
			planCall(t, ctx, r, agentruntime.NativePlanTool, completedPlan)
			return agentruntime.RuntimeResult{Text: "实现完成，继续验收。"}, nil
		default:
			output := planCall(t, ctx, r, agentruntime.NativePlanFinishTool, completedFinish)
			text, _ := agentruntime.NativePlanFinishText(agentruntime.NativePlanFinishTool, output)
			return agentruntime.RuntimeResult{Text: text}, nil
		}
	})
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{NativeInteractions: true, Repository: repo, Runtime: runtime, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{}, WorkerID: "ask-worker"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	detail, _ := service.GetConversation(t.Context(), "user-a", "workspace-a", first.Conversation.ID)
	var question agentruntime.NativeQuestion
	for _, event := range detail.Events {
		if event.Type == workspaceagent.EventQuestionRequested {
			_ = json.Unmarshal(event.Data, &question)
		}
	}
	if question.ID == "" {
		t.Fatal("未保存问题")
	}
	second, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: first.Conversation.ID, Text: "Markdown", IdempotencyKey: "ask-answer", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, QuestionResponse: &workspaceagent.QuestionResponse{TurnID: first.Turn.ID, QuestionID: question.ID, Action: workspaceagent.QuestionResponseAccept, Answer: "Markdown"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	detail, _ = service.GetConversation(t.Context(), "user-a", "workspace-a", first.Conversation.ID)
	for _, turn := range detail.Turns {
		if turn.ID == second.Turn.ID && turn.Status != workspaceagent.TurnSucceeded {
			t.Fatalf("续跑失败: %+v", turn)
		}
	}
	if calls != 3 {
		t.Fatalf("回答后没有恢复执行和验收: calls=%d", calls)
	}
}

func TestPlanApprovalAndAuthorizationChangesStopBeforeFurtherWork(t *testing.T) {
	t.Run("approval", func(t *testing.T) {
		tools := receiptTool(t, agentruntime.RuntimeToolCommand, func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			return json.RawMessage(`{"status":"confirmation_required"}`), nil
		})
		p, r := planFixture(t, workspaceagent.PlanExecutionPolicy{}, tools)
		result, err := p.RunForTest(t.Context(), planRuntimeFunc(func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			planCall(t, ctx, r, agentruntime.NativePlanTool, pendingPlan)
			output := planCall(t, ctx, r, "check_result__v1", `{}`)
			text, _ := agentruntime.PlanApprovalText(output)
			return agentruntime.RuntimeResult{Text: text}, nil
		}), r)
		if err != nil || p.StateForTest().Outcome != "awaiting_approval" || !strings.Contains(result.Text, "确认") {
			t.Fatalf("result=%+v state=%+v err=%v", result, p.StateForTest(), err)
		}
	})
	t.Run("authorization", func(t *testing.T) {
		p, r := planFixture(t, workspaceagent.PlanExecutionPolicy{}, nil)
		checks := 0
		calls := 0
		(*p.RefreshContextPtrForTest()) = func(ctx context.Context) (context.Context, error) {
			checks++
			if checks > 2 {
				return ctx, errors.New("revoked")
			}
			return ctx, nil
		}
		result, err := p.RunForTest(t.Context(), planRuntimeFunc(func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			calls++
			planCall(t, ctx, r, agentruntime.NativePlanTool, pendingPlan)
			return agentruntime.RuntimeResult{Text: "继续"}, nil
		}), r)
		if err == nil || calls != 1 || result.Presentation.FailureReason != "plan_authorization_changed" {
			t.Fatalf("calls=%d result=%+v err=%v", calls, result, err)
		}
	})
}

func TestPlanProgressBoundedWithoutDroppingObligations(t *testing.T) {
	p, request := planFixture(t, workspaceagent.PlanExecutionPolicy{}, nil)
	for index := 0; index < 40; index++ {
		(*p.StatePtrForTest()).Entries = append(p.StateForTest().Entries, workspaceagent.PlanEntry{ID: fmt.Sprintf("step-%075d", index), Content: strings.Repeat("完整中文任务正文", 100), Status: "in_progress", Priority: "high"})
	}
	for index := 0; index < 256; index++ {
		(*p.StatePtrForTest()).Receipts = append(p.StateForTest().Receipts, workspaceagent.ExecutionReceipt{ID: index + 1, Tool: "check_result__v1", Output: "{}", OutputSHA256: strings.Repeat("a", 64), ArgumentsSHA256: strings.Repeat("b", 64), Succeeded: true})
	}
	(*p.StatePtrForTest()).LastText = strings.Repeat("上次进展", 4000)
	text, err := p.ProgressTextForTest()
	if err != nil || len(text) > 8<<10 {
		t.Fatalf("len=%d err=%v", len(text), err)
	}
	var projection struct {
		Plan []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"plan"`
	}
	if err = json.Unmarshal([]byte(text[strings.Index(text, "\n")+1:]), &projection); err != nil {
		t.Fatal(err)
	}
	if len(projection.Plan) != 40 {
		t.Fatal("截断丢失了未完成义务")
	}
	for i, entry := range projection.Plan {
		if entry.ID != p.StateForTest().Entries[i].ID || entry.Status != "in_progress" {
			t.Fatal("计划身份或状态丢失")
		}
	}
	wrapped, err := p.ToolsForTest(request)
	if err != nil {
		t.Fatal(err)
	}
	request.AdditionalTools = wrapped
	output := planCall(t, t.Context(), request, workspaceagent.NativePlanReadTool, `{"offset":35,"limit":5}`)
	if !strings.Contains(string(output), p.StateForTest().Entries[39].Content) {
		t.Fatal("无法分页读取完整计划正文")
	}
	if len(p.StateForTest().Receipts) != 256 {
		t.Fatal("读取计划错误地生成了验收证据")
	}
}

type planCheckpointFaultRepository struct {
	workspaceagent.Repository
	saves int
}

func (r *planCheckpointFaultRepository) Apply(ctx context.Context, lease workspaceagent.Lease, update workspaceagent.Update) (workspaceagent.Lease, workspaceagent.Event, error) {
	if update.Event.Type == workspaceagent.EventPlanExecution {
		r.saves++
		if r.saves == 2 {
			return workspaceagent.Lease{}, workspaceagent.Event{}, errors.New("checkpoint write interrupted")
		}
	}
	return r.Repository.Apply(ctx, lease, update)
}
func TestNativePlanEventAndRecoveryStateAreAtomic(t *testing.T) {
	for _, name := range []string{agentruntime.NativePlanTool, agentruntime.NativeAskUserTool} {
		t.Run(name, func(t *testing.T) {
			p, request := planFixture(t, workspaceagent.PlanExecutionPolicy{}, nil)
			(*(*p.TrackerPtrForTest()).RepositoryPtrForTest()) = &planCheckpointFaultRepository{Repository: p.TrackerForTest().RepositoryForTest()}
			tools, err := p.ToolsForTest(request)
			if err != nil {
				t.Fatal(err)
			}
			args := pendingPlan
			if name == agentruntime.NativeAskUserTool {
				args = `{"message":"需要必要输入"}`
			}
			for _, tool := range tools {
				if tool.Definition().ProviderName() == name {
					_, err = tool.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: name, Arguments: json.RawMessage(args)})
					if err == nil {
						t.Fatal("未注入事件写入后的中断")
					}
				}
			}
			restored, err := workspaceagent.NewPlanExecution(p.TrackerForTest(), workspaceagent.PlanExecutionPolicy{}, "")
			if err != nil {
				t.Fatal(err)
			}
			if name == agentruntime.NativePlanTool && (!restored.StateForTest().Active || len(restored.StateForTest().Entries) != 1) {
				t.Fatal("计划事件已写入但恢复状态丢失")
			}
			if name == agentruntime.NativeAskUserTool && (restored.StateForTest().Outcome != "awaiting_user" || restored.StateForTest().Summary != "需要必要输入") {
				t.Fatal("问题事件已写入但等待状态丢失")
			}
		})
	}
}

func TestPlanUpdateByIDPreservesFullContent(t *testing.T) {
	p, request := planFixture(t, workspaceagent.PlanExecutionPolicy{}, nil)
	tools, err := p.ToolsForTest(request)
	if err != nil {
		t.Fatal(err)
	}
	request.AdditionalTools = tools
	planCall(t, t.Context(), request, agentruntime.NativePlanTool, pendingPlan)
	id := p.StateForTest().Entries[0].ID
	args, _ := json.Marshal(map[string]any{"entries": []map[string]string{{"id": id, "status": "completed", "priority": "high"}}})
	output := planCall(t, t.Context(), request, agentruntime.NativePlanTool, string(args))
	if !strings.Contains(string(output), "updated") || p.StateForTest().Entries[0].Content != "完成实现并验证" {
		t.Fatalf("正文被预览或空值覆盖: %s %+v", output, p.StateForTest().Entries)
	}
}
