package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type nativeWorkflowResolver struct {
	turn  workspaceagent.Turn
	tools []agentruntime.RuntimeTool
	err   error
}

func (r *nativeWorkflowResolver) ResolveTurnTools(_ context.Context, _ iam.Principal, turn workspaceagent.Turn) ([]agentruntime.RuntimeTool, string, error) {
	r.turn = turn
	return r.tools, "按当前规划模式准备 Workflow，待确认计划不启动。", r.err
}

// 原生 CLI 曾绕过 Eino 工具装配；此测试通过真实 Worker 路由验证工具和冻结模式
// 都抵达开发机 MCP 桥。权限撤销或 Turn 结束后，旧工具不能再次触发底层操作。
func TestNativeSessionReceivesWorkflowToolsWithLeaseAndPrincipalFencing(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	principals := &capabilityPrincipalResolver{principal: principal}
	calls := 0
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{Kind: agentruntime.RuntimeToolProposal, Name: "workflow_fixture", Version: "v1", Description: "会话规划测试工具", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		calls++
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	resolver := &nativeWorkflowResolver{tools: tools}
	bridge := &localCapabilityBridge{}
	native := &nativeSessionFixture{run: func(ctx context.Context, _ iam.Principal, req agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
		if req.WorkMode != "plan" || len(req.MCPServers) != 1 || !strings.Contains(req.Context, "待确认计划不启动") || len(businessTools(t, bridge.tools)) != 1 {
			t.Fatalf("原生工具装配缺失: mode=%s, servers=%d, tools=%d", req.WorkMode, len(req.MCPServers), len(bridge.tools))
		}
		call := agentruntime.RuntimeToolCall{TurnID: req.TurnID, WorkspaceID: req.WorkspaceID, Name: "workflow_fixture__v1", Arguments: json.RawMessage(`{}`)}
		if _, err := localTool(bridge.tools, "workflow_fixture__v1").Execute(ctx, call); err != nil {
			t.Fatal(err)
		}
		principals.principal.WorkspaceIDs = nil
		if _, err := localTool(bridge.tools, "workflow_fixture__v1").Execute(ctx, call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
			t.Fatalf("权限撤销仍可执行: %v", err)
		}
		principals.principal = principal
		return emit(agentbotv1.Event{Sequence: 1, Kind: "completed", Text: "计划已准备"})
	}}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{RequireAgentSessions: true, AgentSessions: native, RequireSessionCapabilities: true, SessionCapabilities: bridge, WorkflowTools: resolver, Repository: repository, Runtime: &workerRuntime{}, Principals: principals, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses}}, WorkerID: "native-workflow", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: "codex", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "规划一个复杂开发任务", IdempotencyKey: "native-workflow", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, WorkMode: workspaceagent.WorkModePlan})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("ProcessOne=%v,%v", processed, err)
	}
	if resolver.turn.ID != accepted.Turn.ID || resolver.turn.ConversationID != accepted.Conversation.ID || !resolver.turn.Model.Equal(accepted.Turn.Model) || resolver.turn.WorkMode != workspaceagent.WorkModePlan {
		t.Fatal("Workflow resolver 未收到冻结 Turn")
	}
	if _, err := localTool(bridge.tools, "workflow_fixture__v1").Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: accepted.Turn.ID, WorkspaceID: "workspace-a", Name: "workflow_fixture__v1", Arguments: json.RawMessage(`{}`)}); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("终态 Turn 仍可执行: %v", err)
	}
	if calls != 1 {
		t.Fatalf("底层调用=%d, want 1", calls)
	}
}

func TestWorkflowToolsAreNotExposedToCoworkServiceProfile(t *testing.T) {
	resolver := &nativeWorkflowResolver{err: errors.New("must not resolve")}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{WorkflowTools: resolver}})
	tools, prompt, err := worker.SessionToolsForTest(t.Context(), iam.Principal{}, &workspaceagent.DesignEventTracker{}, workspaceagent.SessionToolProfileForTest(workspaceagent.TestSessionToolProfile{Prompt: "Platform MCP tools."}))
	if err != nil || len(businessTools(t, tools)) != 0 || strings.Contains(prompt, "待确认计划") {
		t.Fatalf("Cowork 服务身份意外获得个人 Chat Workflow 工具: %v", err)
	}
}
