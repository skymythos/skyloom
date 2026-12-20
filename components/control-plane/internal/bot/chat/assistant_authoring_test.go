package workspaceagent_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func authoringWorkerFixture(t *testing.T) (*workspaceagent.Service, *workspaceagent.Worker, *workerRuntime) {
	t.Helper()
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	proposals, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	runtime := &workerRuntime{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		Repository: repository, Runtime: runtime, Proposals: proposals,
		Principals:     workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}},
		PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}},
		Models:         workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "fixture", Model: "fixture"}},
		WorkerID:       "authoring-worker", LeaseTTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, worker, runtime
}

// 验证实际 Worker 交给模型的编写合同；不以模型替身证明真实模型能生成候选。
func TestAssistantAuthoringWorkerReceivesDraftProtocolAndFrozenRequest(t *testing.T) {
	for _, test := range []struct {
		name, pageID, kind, instruction, required string
	}{
		{"skill", "marketplace.skills", "skill", "起草完整 SKILL.md，包含 name 和 description。", "SKILL.md"},
		{"flow", "marketplace.flows", "flow", "起草完整 Flow YAML，包含 spec.worknodes。", "不启动 Workflow"},
		{"worknode", "marketplace.worknodes", "worknode", "起草完整 WorkNode YAML，包含 spec.prompt。", "不修改执行库"},
		{"employee field", "employees.create", "", "只润色员工工作指令，保留 {{input}}，不创建员工。", "不调用 prepare_employee_create"},
		{"text field", "knowledge.detail", "", "润色当前说明字段，保留代码、路径和引用。", "不包装为完整资源"},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, worker, runtime := authoringWorkerFixture(t)
			view := map[string]string{}
			if test.kind != "" {
				view = map[string]string{"operation": "create", "type": test.kind, "scope": "workspace", "creationRevision": "0"}
			}
			context, err := json.Marshal(map[string]any{"title": test.name, "page": map[string]any{"pageId": test.pageID, "view": view}, "authoring": map[string]string{"requestId": "creation-a", "instruction": test.instruction}})
			if err != nil {
				t.Fatal(err)
			}
			text := "请按我的要求编写" + workspaceagent.AssistantPageContextStart + string(context) + workspaceagent.AssistantPageContextEnd
			_, err = service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: text, IdempotencyKey: "authoring", ConversationType: workspaceagent.ConversationTypeAssistantChat, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
			if err != nil {
				t.Fatal(err)
			}
			if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
				t.Fatalf("ProcessOne=%v,%v", processed, processErr)
			}
			if runtime.request.UserMessage != text {
				t.Fatal("编写任务必须保留发送时的页面、请求身份与正文")
			}
			for _, required := range []string{"authoring.instruction", "fusion-field-draft", "不需要创建接口或表单工具", "用户确认", "不能声称资源已创建", test.required} {
				if !strings.Contains(runtime.request.SystemPrompt, required) {
					t.Errorf("实际模型请求缺少编写指引 %q", required)
				}
			}
			tool := localTool(runtime.request.AdditionalTools, workspaceagent.ProposalEmployeeProviderName)
			if !strings.Contains(tool.Definition().Description, "When the current message contains authoring") || !strings.Contains(tool.Definition().Description, "employee_draft") {
				t.Fatal("员工工具必须区分字段编写、表单回填和员工创建")
			}
		})
	}
}

// 测试模型实际收到的协议和当前请求；候选生成及依赖状态由客户端和真实模型另行验证。
func TestAssistantOrchestrationAuthoringWorkerReceivesScopedDependencyProtocol(t *testing.T) {
	for _, kind := range []string{"flow", "worknode"} {
		t.Run(kind, func(t *testing.T) {
			service, worker, runtime := authoringWorkerFixture(t)
			context, err := json.Marshal(map[string]any{
				"title": "编排创建",
				"page": map[string]any{"pageId": "workflow.create", "view": map[string]string{
					"operation": "create", "type": kind, "creationDraftId": "draft-a",
				}},
				"authoring": map[string]string{"requestId": "draft-a", "instruction": "库存为空；先准备 Skill，再创建 Employee。"},
			})
			if err != nil {
				t.Fatal(err)
			}
			text := "请创建" + workspaceagent.AssistantPageContextStart + string(context) + workspaceagent.AssistantPageContextEnd
			_, err = service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: text, IdempotencyKey: "orchestration-authoring", ConversationType: workspaceagent.ConversationTypeAssistantChat, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
			if err != nil {
				t.Fatal(err)
			}
			if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
				t.Fatalf("ProcessOne=%v,%v", processed, processErr)
			}
			if runtime.request.UserMessage != text {
				t.Fatal("编排创建必须保留本轮草稿身份和库存")
			}
			for _, required := range []string{
				"当前消息包含 authoring、page.view.operation=create、page.view.type 为 flow 或 worknode，且 page.view.creationDraftId 非空",
				"每次只输出最早尚未满足的一个阶段", "不得越过它输出后续阶段",
				"用户显式保存并发布", "真实可用的员工 ID", "保存失败或未发布均不算依赖完成",
				`{"stage":"skill","source":"完整 SKILL.md"}`,
				`{"stage":"employee","employee":{"displayName":"员工名称","description":"职责说明","instructions":"工作指令","capabilityRefs":[]}}`,
				`{"stage":"flow","source":"完整 Flow YAML"}`, `{"stage":"worknode","source":"完整 WorkNode YAML"}`,
				"stage 必须与页面类型一致", "不推断或编造", "不得调用写工具或 prepare_employee_create",
			} {
				if !strings.Contains(runtime.request.SystemPrompt, required) {
					t.Errorf("实际模型请求缺少编排创建指引 %q", required)
				}
			}
		})
	}
}
