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
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

type forbiddenGroupWorkflow struct{}

func (forbiddenGroupWorkflow) ResolveTurnTools(context.Context, iam.Principal, workspaceagent.Turn) ([]agentruntime.RuntimeTool, string, error) {
	return nil, "", errors.New("private workflow resolver reached")
}

type forbiddenGroupCollaboration struct{}

func (forbiddenGroupCollaboration) ResolveTurnTools(context.Context, iam.Principal, string, string, string) ([]agentruntime.RuntimeTool, string, error) {
	return nil, "", errors.New("private collaboration resolver reached")
}

type forbiddenGroupMCP struct{}

func (forbiddenGroupMCP) ResolveSelectedMCP(context.Context, iam.Principal, string, string, *artifactruntime.Selection) ([]native.MCPServer, error) {
	return nil, errors.New("private external MCP resolver reached")
}

type nativeAssistantOperationFixture struct {
	workspaceagent.TurnToolResolver
	tools                         []agentruntime.RuntimeTool
	calls                         int
	ask                           string
	principal                     iam.Principal
	workspace, conversation, turn string
}

func (f *nativeAssistantOperationFixture) ResolveNativeTurnTools(_ context.Context, principal iam.Principal, workspace, conversation, turn string, ask agentruntime.RuntimeTool) ([]agentruntime.RuntimeTool, string, error) {
	f.calls++
	f.ask = ask.Definition().ProviderName()
	f.principal, f.workspace, f.conversation, f.turn = principal, workspace, conversation, turn
	return f.tools, "NATIVE_OPERATION_POLICY", nil
}

func TestLocalGroupCapabilitiesExcludePrivateResolversAndKeepGroupMemory(t *testing.T) {
	ctx, f := newGroupDiscoveryFixture(t)
	f.worker.ConfigPtrForTest().WorkflowTools = forbiddenGroupWorkflow{}
	f.worker.ConfigPtrForTest().CollaborationTools = forbiddenGroupCollaboration{}
	f.worker.ConfigPtrForTest().SelectedMCP = forbiddenGroupMCP{}
	f.worker.ConfigPtrForTest().Proposals = &workspaceagent.ProposalService{}
	f.worker.ConfigPtrForTest().GroupMemories = &groupMemoryFixture{}
	operations := &nativeAssistantOperationFixture{}
	f.worker.ConfigPtrForTest().AssistantOperations = operations
	f.accepted.Conversation.AgentBotID = "assistant"
	f.accepted.Turn.MCPSelection = json.RawMessage(`{}`)
	f.accepted.Turn.DesignSession = json.RawMessage(`{}`)
	f.accepted.Turn.Instructions.Sources = append(f.accepted.Turn.Instructions.Sources, workspaceagent.PlatformAssistantAssignment().Source)
	meta := systemskills.PlatformDocsMeta()
	f.accepted.Turn.Instructions.Sources = append(f.accepted.Turn.Instructions.Sources, workspaceagent.InstructionSource{Kind: "system_skill", ID: systemskills.PlatformDocsSkillID, Name: meta.Name, Version: meta.Version, Digest: meta.Digest, Enabled: true}, workspaceagent.InstructionSource{Kind: "system_skill", ID: "public", Enabled: true, Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("public instructions")}}}, workspaceagent.InstructionSource{Kind: "selected_skill", ID: "private", Enabled: true, Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("PRIVATE_SKILL")}}})
	servers, prompt, closeBridge, err := f.worker.LocalCapabilities(ctx, f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	if operations.calls != 0 || len(servers) != 2 || strings.Contains(prompt, "project_lookup__v1") || strings.Contains(prompt, "NATIVE_OPERATION_POLICY") {
		t.Fatal("private capability injected into shared group")
	}
	allowed := map[string]bool{workspaceagent.NativeAskUserTool: true, "skymythos_ui_present__v1": true, "system_skill_read__v1": true, "group_memory_list__v1": true, "group_memory_remember__v1": true}
	for _, tool := range f.bridge.tools {
		if !allowed[tool.Definition().ProviderName()] {
			t.Fatalf("private tool exposed: %s", tool.Definition().ProviderName())
		}
	}
	if len(f.bridge.tools) != len(allowed) {
		t.Fatalf("missing shared tools: %d", len(f.bridge.tools))
	}
	skill := localTool(f.bridge.tools, "system_skill_read__v1")
	call := agentruntime.RuntimeToolCall{TurnID: f.run.TurnID, WorkspaceID: f.run.WorkspaceID, Name: "system_skill_read__v1", Arguments: json.RawMessage(`{"skillId":"public","path":"SKILL.md"}`)}
	if output, err := skill.Execute(ctx, call); err != nil || !strings.Contains(string(output), "public instructions") {
		t.Fatalf("public frozen skill: %s %v", output, err)
	}
	call.Arguments = json.RawMessage(`{"skillId":"builtin:skymythos-platform-docs","path":"zh/im-integration/feishu.md"}`)
	if output, err := skill.Execute(ctx, call); err != nil || !strings.Contains(string(output), "open.feishu.cn") {
		t.Fatalf("embedded platform docs in group session: %s %v", output, err)
	}
	call.Arguments = json.RawMessage(`{"skillId":"private","path":"SKILL.md"}`)
	if _, err := skill.Execute(ctx, call); err == nil {
		t.Fatal("private selected skill exposed")
	}
	list := localTool(f.bridge.tools, "group_memory_list__v1")
	call.Name, call.Arguments = "group_memory_list__v1", json.RawMessage(`{"workspaceId":"workspace-a"}`)
	if _, err := list.Execute(ctx, call); err != nil {
		t.Fatalf("authorized group memory missing: %v", err)
	}
	f.principals.principal.WorkspaceIDs = nil
	if _, err := list.Execute(ctx, call); err == nil {
		t.Fatal("revoked actor retained group tools")
	}
}

func TestLocalGroupGenericQueriesAreAbsent(t *testing.T) {
	ctx, f := newGroupDiscoveryFixture(t)
	registry, err := workspaceagent.NewQueryToolRegistry(workspaceagent.QueryToolRegistration{Definition: workspaceagent.QueryToolDefinition{Name: "get_private_task", Version: "v1", Description: "Private task", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}, Executor: &recordingQueryExecutor{}})
	if err != nil {
		t.Fatal(err)
	}
	f.worker.ConfigPtrForTest().QueryTools = registry
	// 无个人授权器；群路径必须完全跳过解析，不能先取回私人资料再过滤名称。
	_, _, closeBridge, err := f.worker.LocalCapabilities(ctx, f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	for _, tool := range f.bridge.tools {
		if tool.Definition().ProviderName() == "get_private_task__v1" {
			t.Fatal("private generic query exposed")
		}
	}
}

func TestLocalGroupCapabilitiesRemainRestrictedWithoutAudienceContext(t *testing.T) {
	_, f := newGroupDiscoveryFixture(t)
	f.worker.ConfigPtrForTest().WorkflowTools = forbiddenGroupWorkflow{}
	f.worker.ConfigPtrForTest().CollaborationTools = forbiddenGroupCollaboration{}
	f.worker.ConfigPtrForTest().SelectedMCP = forbiddenGroupMCP{}
	f.accepted.Turn.MCPSelection = json.RawMessage(`{}`)
	_, _, closeBridge, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	for _, tool := range f.bridge.tools {
		if strings.HasPrefix(tool.Definition().ProviderName(), "project_") {
			t.Fatal("detached group regained private project tools")
		}
	}
}

func TestLocalGroupLarkCLINeverOpensPersonalConnection(t *testing.T) {
	ctx, f := newGroupDiscoveryFixture(t)
	resolver := &testCLILeaseResolver{}
	f.worker.ConfigPtrForTest().LarkCLI = resolver
	for _, callCtx := range []context.Context{ctx, t.Context()} {
		connections, closeLease, err := f.worker.LocalLarkCLI(callCtx, f.principal, f.run, f.accepted)
		if err != nil || len(connections) != 0 || closeLease == nil || resolver.authorize != nil {
			t.Fatalf("group got personal CLI: %v %v", connections, err)
		}
		closeLease()
	}
}

func TestNativeAssistantOperationsUseQuestionEndpoint(t *testing.T) {
	f := newDiscoveryFixture(t)
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{Kind: agentruntime.RuntimeToolCommand, Name: "platform_operation_invoke", Version: "v1", Description: "Confirm operation", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Hour, MaxOutputBytes: 1024, Interaction: agentruntime.RuntimeInteractionUserQuestion}}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	operations := &nativeAssistantOperationFixture{tools: tools}
	f.worker.ConfigPtrForTest().AssistantOperations = operations
	f.accepted.Conversation.AgentBotID = "assistant"
	_, prompt, closeBridge, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	if operations.calls != 1 || operations.ask != workspaceagent.NativeAskUserTool || !strings.Contains(prompt, "NATIVE_OPERATION_POLICY") {
		t.Fatal("personal assistant operation contract lost")
	}
	found := false
	for i, scope := range f.bridge.scopes {
		for _, tool := range f.bridge.opened[i] {
			if tool.Definition().ProviderName() != "platform_operation_invoke__v1" {
				continue
			}
			found = true
			if !strings.HasSuffix(scope, ":question") {
				t.Fatal("interactive operation has ordinary MCP deadline")
			}
		}
	}
	if !found {
		t.Fatal("operation tool missing")
	}
}

func TestNativeAssistantOperationsExcludeAssignedEmployee(t *testing.T) {
	f := newDiscoveryFixture(t)
	operations := &nativeAssistantOperationFixture{}
	f.worker.ConfigPtrForTest().AssistantOperations = operations
	f.accepted.Conversation.AgentBotID = "assistant"
	turn := workspaceagent.Turn{Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "employee_assignment", ID: "employee", Enabled: true}}}}
	if _, _, err := f.worker.LocalAssistantOperationToolsForTest(t.Context(), f.principal, f.run, f.accepted, turn, agentruntime.RuntimeTool{}); err != nil || operations.calls != 0 {
		t.Fatal("employee acquired personal assistant operations")
	}
}

func TestGroupInstructionDownloadAndSharingPolicy(t *testing.T) {
	_, shared := sharedFixture(t)
	instruction, err := workspaceagent.GroupInstruction(shared)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"单纯出现 URL 不代表下载请求", "不得自动下载", "不能授予权限", "先转到个人环境", "真人明确选择并分享到群"} {
		if !strings.Contains(instruction.Content, text) {
			t.Fatalf("missing group policy: %s", text)
		}
	}
}

func TestNativeResourceCandidateRestrictedToBuiltin(t *testing.T) {
	for _, tt := range []struct {
		name, employeeID string
		want             bool
	}{
		{"builtin", workspaceagent.PlatformAssistantEmployeeID, true}, {"ordinary", "employee", false}, {"unassigned", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newDiscoveryFixture(t)
			service, _ := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
			f.worker.ConfigPtrForTest().Proposals = service
			f.worker.ConfigPtrForTest().AssistantOperations = &nativeAssistantOperationFixture{}
			if tt.employeeID != "" {
				f.accepted.Turn.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{{Kind: "employee_assignment", ID: tt.employeeID, Version: "1", Enabled: true}}}
			}
			_, _, closeBridge, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
			if err != nil {
				t.Fatal(err)
			}
			defer closeBridge()
			found := false
			for _, tool := range f.bridge.tools {
				if tool.Definition().ProviderName() == workspaceagent.ProposalResourceProviderName {
					found = true
				}
			}
			if found != tt.want {
				t.Fatalf("tool present = %v, want %v", found, tt.want)
			}
		})
	}
}
