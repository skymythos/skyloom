package workspaceagent_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func TestNativeInteractionToolsPersistSnapshotsAndFenceAfterQuestion(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "检查代码", IdempotencyKey: "native", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	tracker := workspaceagent.NewDesignEventTrackerForTest(workspaceagent.TestDesignEventTracker{Repository: repository, Lease: lease})
	tools, err := workspaceagent.NewNativeInteractionTools(tracker)
	if err != nil {
		t.Fatal(err)
	}
	call := func(index int, arguments string) (json.RawMessage, error) {
		return tools[index].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: accepted.Turn.ID, WorkspaceID: "workspace-a", Name: tools[index].Definition().ProviderName(), Arguments: json.RawMessage(arguments)})
	}
	if _, err = call(0, `{"entries":[{"content":"检查实现","status":"in_progress","priority":"high"}]}`); err != nil {
		t.Fatal(err)
	}
	if _, err = call(0, `{"entries":[]}`); err != nil {
		t.Fatal(err)
	}
	if _, err = tools[1].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "other-turn", WorkspaceID: "workspace-a", Name: agentruntime.NativeAskUserTool, Arguments: json.RawMessage(`{"message":"越界"}`)}); err == nil {
		t.Fatal("跨 Turn 调用必须拒绝")
	}
	if _, err = call(1, `{"message":"   "}`); err == nil {
		t.Fatal("空问题必须拒绝")
	}
	output, err := call(1, `{"message":"需要哪种输出格式？","options":["Markdown","纯文本"]}`)
	if err != nil {
		t.Fatal(err)
	}
	text, waiting := agentruntime.NativeQuestionText(agentruntime.NativeAskUserTool, output)
	if !waiting || text != "需要哪种输出格式？\n- Markdown\n- 纯文本" {
		t.Fatalf("问题文本错误: %q", text)
	}
	if _, waiting = agentruntime.NativeQuestionText("untrusted_tool", output); waiting {
		t.Fatal("普通工具不能伪造等待状态")
	}
	if _, err = call(0, `{"entries":[]}`); err == nil {
		t.Fatal("提问后不可继续调用工具")
	}
	if _, err = call(1, `{"message":"再次提问"}`); err == nil {
		t.Fatal("同轮不可重复提问")
	}
	finalLease := tracker.CurrentLeaseForTest()
	if _, _, err = repository.Apply(t.Context(), finalLease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: finalLease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "native-answer", Role: "assistant", Text: text, CreatedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	var plans []workspaceagent.Event
	var questions []workspaceagent.Event
	for _, event := range detail.Events {
		if event.Type == workspaceagent.EventPlanUpdated {
			plans = append(plans, event)
		}
		if event.Type == workspaceagent.EventQuestionRequested {
			questions = append(questions, event)
		}
	}
	if len(plans) != 2 || string(plans[1].Data) != `{"entries":[]}` || len(questions) != 1 {
		t.Fatalf("事件不完整: %#v", detail.Events)
	}
	var question agentruntime.NativeQuestion
	if json.Unmarshal(questions[0].Data, &question) != nil || question.ID == "" {
		t.Fatal("问题必须有持久身份")
	}
}

type nativeWorkerRuntime struct{ called bool }

func (r *nativeWorkerRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	tools, err := agentruntime.ResolveRuntimeTools(request)
	if err != nil {
		return agentruntime.RuntimeResult{}, err
	}
	for _, tool := range tools {
		if tool.Definition().ProviderName() == "skymythos_ui_present__v1" {
			continue
		}
		args := `{"entries":[{"content":"等待用户选择格式","status":"in_progress","priority":"medium"}]}`
		if tool.Definition().ProviderName() == agentruntime.NativeAskUserTool {
			args = `{"message":"输出格式？"}`
		}
		output, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: tool.Definition().ProviderName(), Arguments: json.RawMessage(args)})
		if err != nil {
			return agentruntime.RuntimeResult{}, err
		}
		if text, waiting := agentruntime.NativeQuestionText(tool.Definition().ProviderName(), output); waiting {
			r.called = true
			return agentruntime.RuntimeResult{Text: text}, nil
		}
	}
	return agentruntime.RuntimeResult{Text: "普通回复"}, nil
}

func TestWorkerNativeToolsUseUpdatedLeaseAndOnlyAgentSessions(t *testing.T) {
	for _, kind := range []workspaceagent.ConversationType{workspaceagent.ConversationTypeAgentSession, workspaceagent.ConversationTypeAssistantChat} {
		t.Run(string(kind), func(t *testing.T) {
			repository := chattest.NewMemoryRepository()
			service, _ := workspaceagent.New(repository)
			accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "帮我处理", IdempotencyKey: "native-worker", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, ConversationType: kind})
			if err != nil {
				t.Fatal(err)
			}
			runtime := &nativeWorkerRuntime{}
			worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{NativeInteractions: true, Repository: repository, Runtime: runtime, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{}, WorkerID: "native-worker"})
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := worker.ProcessOne(t.Context()); err != nil || !ok {
				t.Fatalf("工作轮失败: %v", err)
			}
			detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
			if err != nil {
				t.Fatal(err)
			}
			if detail.Turns[0].Status != workspaceagent.TurnSucceeded || runtime.called != (kind == workspaceagent.ConversationTypeAgentSession) {
				t.Fatalf("原生工具注册或租约错误: %#v called=%v", detail.Turns, runtime.called)
			}
		})
	}
}
