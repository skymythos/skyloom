package workspaceagent_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmcp"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type coordinatorCapabilityRepository struct {
	*localEventRepository
	projects *threadToolRepository
}

func (r coordinatorCapabilityRepository) CallProject(ctx context.Context, user string, request api.Request) (json.RawMessage, error) {
	return r.projects.CallProject(ctx, user, request)
}

// 实际LocalCapabilities→MCP列表/调用验证：隐藏协调工具不能把主会话降为执行者，
// 缓存的命令名也不能绕过目录调用；普通执行Thread沿用同一工具并真实执行。
func TestLocalCoordinatorMCPRejectsCachedExecutionEvenWhenDispatchToolsAreHidden(t *testing.T) {
	for _, policy := range []string{"enabled", "hidden"} {
		t.Run(policy, func(t *testing.T) {
			for _, conversationID := range []string{"main", "thread-a"} {
				t.Run(conversationID, func(t *testing.T) { verifyCoordinatorCapabilities(t, conversationID, policy == "enabled") })
			}
		})
	}
}

func verifyCoordinatorCapabilities(t *testing.T, conversationID string, dispatchEnabled bool) {
	t.Helper()
	f := newThreadToolFixture(t)
	f.app.UseToolPolicy(&mutableAgentToolPolicy{allowed: dispatchEnabled})
	accepted, err := f.app.TurnsForTest().StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ProjectID: f.repo.project.ID, ConversationID: conversationID, ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex", Text: "coordinate", IdempotencyKey: "coordinate", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := f.repo.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "coordinator", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	running, _, err := f.repo.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	var registry *sessionmcp.Registry
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { registry.ServeHTTP(w, r) }))
	defer server.Close()
	registry, err = sessionmcp.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	tools := coordinatorExecutionFixture(t, &calls)
	repository := coordinatorCapabilityRepository{localEventRepository: &localEventRepository{Repository: f.repo}, projects: f.repo}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repository, Principals: &capabilityPrincipalResolver{principal: f.principal}, SessionCapabilities: registry, ProjectTools: f.app, WorkflowTools: &nativeWorkflowResolver{tools: tools}}})
	var local api.Accept
	if err = workspaceagent.ConvertLocal(accepted, &local); err != nil {
		t.Fatal(err)
	}
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: conversationID, TurnID: accepted.Turn.ID}
	endpoints, prompt, closeCapabilities, err := worker.LocalCapabilities(t.Context(), f.principal, run, local)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCapabilities()
	verifyCoordinatorRoutingPrompt(t, prompt, conversationID == "main", dispatchEnabled)
	verifyCoordinatorMCPCall(t, endpoints[0], conversationID != "main", &calls)
	tracker := workspaceagent.NewDesignEventTrackerForTest(workspaceagent.TestDesignEventTracker{Repository: repository, Lease: running})
	developmentTools, developmentPrompt, err := worker.SessionToolsForTest(t.Context(), f.principal, tracker, workspaceagent.DevelopmentToolProfile)
	if err != nil {
		t.Fatal(err)
	}
	verifyCoordinatorRoutingPrompt(t, developmentPrompt, conversationID == "main", dispatchEnabled)
	verifyCoordinatorToolExposure(t, developmentTools, "fixture_execute__v1", conversationID != "main")
	verifyCoordinatorToolExposure(t, developmentTools, "prepare_workflow__v1", conversationID != "main")
	verifyCoordinatorToolExposure(t, developmentTools, "project_thread_dispatch__v1", conversationID == "main" && dispatchEnabled)
	verifyCoordinatorToolExposure(t, developmentTools, "project_runtime_catalog__v1", conversationID == "main" && dispatchEnabled)
}

func verifyCoordinatorRoutingPrompt(t *testing.T, prompt string, coordinator, dispatchEnabled bool) {
	t.Helper()
	if !coordinator {
		if strings.Contains(prompt, workspaceagent.ProjectThreadRoutingPrompt) || strings.Contains(prompt, workspaceagent.ProjectThreadSummaryPrompt) {
			t.Fatal("执行 Thread 被装配了主会话分流或汇报职责")
		}
		if dispatchEnabled && !strings.Contains(prompt, workspaceagent.ProjectExecutionThreadRolePrompt) {
			t.Fatal("执行 Thread 缺少内置执行角色提示")
		}
		if dispatchEnabled {
			for _, required := range []string{"prepare_workflow__v1", "start_workflow__v1", "get_workflow__v1", "Task Flow", "Employee"} {
				if !strings.Contains(prompt, required) {
					t.Fatalf("执行 Thread 缺少二级规划或协作提示：%s", required)
				}
			}
		}
		if !dispatchEnabled && strings.Contains(prompt, workspaceagent.ProjectExecutionThreadRolePrompt) {
			t.Fatal("隐藏策略下仍保留了项目提示")
		}
		if !strings.Contains(prompt, "按当前规划模式准备 Workflow") {
			t.Fatal("执行 Thread 丢失既有 Workflow 指令")
		}
		return
	}
	if !strings.Contains(prompt, workspaceagent.ProjectThreadRoutingPrompt) || !strings.Contains(prompt, "本机执行与文件写入不可用") {
		t.Fatal("主会话缺少分流规则或执行限制")
	}
	for _, instruction := range []string{workspaceagent.ProjectThreadSummaryPrompt, "只呈现验收结论", "读取不等于需要在主会话展示", "普通进度", "受管提问/批准流程", "不编造链接",
		"open=true", "existingThreadId", "持久排队", "open=false", "创建新的 workItemId 和 Thread",
		"关闭页面标签不等于关闭业务 Thread", "尚未落库", "复用原 workItemId", "省略 runtimeId、modelRef",
		"project_thread_delivery_capture__v1", "Route A", "Route B", "Route C", "Route D",
		"project_runtime_catalog__v1", "dependencies", "Task Flow", "严禁提及或呼叫 @平台助手",
		"只读交付", "不越权替用户点 accepted",
	} {
		if !strings.Contains(prompt, instruction) {
			t.Fatalf("主会话缺少摘要汇报合同：%s", instruction)
		}
	}
	for _, instruction := range []string{"文件和命令由开发机本地执行", "Work on files and run commands locally", "按当前规划模式准备 Workflow"} {
		if strings.Contains(prompt, instruction) {
			t.Fatalf("主会话仍收到普通执行者指令：%s", instruction)
		}
	}
}

func verifyCoordinatorToolExposure(t *testing.T, tools []agentruntime.RuntimeTool, name string, expected bool) {
	t.Helper()
	found := false
	for _, tool := range tools {
		found = found || tool.Definition().ProviderName() == name
	}
	if found != expected {
		t.Fatalf("tool %s exposure=%v, want %v", name, found, expected)
	}
}

func coordinatorExecutionFixture(t *testing.T, calls *atomic.Int32) []agentruntime.RuntimeTool {
	t.Helper()
	var definitions []agentruntime.RuntimeToolDefinition
	for _, kind := range []agentruntime.RuntimeToolKind{agentruntime.RuntimeToolQuery, agentruntime.RuntimeToolCommand, agentruntime.RuntimeToolProposal} {
		name := "fixture_status"
		switch kind {
		case agentruntime.RuntimeToolCommand:
			name = "fixture_execute"
		case agentruntime.RuntimeToolProposal:
			name = "prepare_workflow"
		}
		definitions = append(definitions, agentruntime.RuntimeToolDefinition{Kind: kind, Name: name, Version: "v1", Description: "fixture", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024})
	}
	tools, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if call.Name == "fixture_execute__v1" || call.Name == "prepare_workflow__v1" {
			calls.Add(1)
		}
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

type coordinatorAuthTransport struct{ headers []native.HTTPHeader }

func (tr coordinatorAuthTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	for _, header := range tr.headers {
		request.Header.Set(header.Name, header.Value)
	}
	return http.DefaultTransport.RoundTrip(request)
}

func verifyCoordinatorMCPCall(t *testing.T, endpoint native.MCPServer, allowed bool, calls *atomic.Int32) {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "coordinator-test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: endpoint.URL, HTTPClient: &http.Client{Transport: coordinatorAuthTransport{headers: endpoint.Headers}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	status, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "fixture_status__v1", Arguments: map[string]any{}})
	if err != nil || status.IsError {
		t.Fatalf("只读证据工具不可用：%+v %v", status, err)
	}
	for _, name := range []string{"fixture_execute__v1", "prepare_workflow__v1"} {
		found := false
		for _, tool := range listed.Tools {
			found = found || tool.Name == name
		}
		if found != allowed {
			t.Fatalf("%s exposure=%v expected=%v", name, found, allowed)
		}
		before := calls.Load()
		result, callErr := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if allowed && (callErr != nil || result.IsError || calls.Load() != before+1) {
			t.Fatalf("ordinary Thread %s=%+v %v calls=%d", name, result, callErr, calls.Load())
		}
		if !allowed && ((callErr == nil && !result.IsError) || calls.Load() != before) {
			t.Fatalf("cached %s bypassed coordinator: %+v %v calls=%d", name, result, callErr, calls.Load())
		}
	}
}
