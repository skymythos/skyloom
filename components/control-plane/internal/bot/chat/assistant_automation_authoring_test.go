package workspaceagent_test

import (
	"encoding/json"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"strings"
	"testing"
)

func automationAuthoringMessage(t *testing.T, operation, kind, draftID string) string {
	t.Helper()
	page, err := json.Marshal(map[string]any{
		"title": "创建 Automation", "page": map[string]any{"pageId": "agents.flow.create", "view": map[string]string{
			"operation": operation, "type": kind, "creationDraftId": draftID,
		}},
		"authoring": map[string]string{"requestId": "automation-request", "instruction": "从已发布版本中选择审查 Agent；保留当前环境和触发方式。"},
		"configurationInventory": map[string]any{
			"publishedAgents": map[string]any{"items": []map[string]any{{"agentId": "reviewer", "version": 3, "name": "审查"}}},
			"timezone":        "Asia/Shanghai", "environments": []map[string]string{{"id": "environment-a", "name": "开发环境"}},
			"deliveryTargets": []map[string]string{{"kind": "direct", "label": "本人私聊", "value": "chat-a"}},
			"eventConnectors": []map[string]any{{"id": "github-com", "provider": "github", "ready": true}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return "请准备 Automation" + workspaceagent.AssistantPageContextStart + string(page) + workspaceagent.AssistantPageContextEnd
}

func startAssistantAuthoringTurn(t *testing.T, service *workspaceagent.Service, worker *workspaceagent.Worker, text, conversationID, key string) workspaceagent.Acceptance {
	t.Helper()
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", Text: text, ConversationID: conversationID,
		IdempotencyKey: key, ConversationType: workspaceagent.ConversationTypeAssistantChat,
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("ProcessOne=%v,%v", processed, err)
	}
	return accepted
}

// 验证真实 Worker 请求的范围判定与协议，模型替身不证明模型实际生成或流程创建成功。
func TestAssistantAutomationAuthoringWorkerScopesCreationProtocol(t *testing.T) {
	for _, test := range []struct {
		name, operation, kind, draftID string
		want                           bool
	}{
		{"automation create", "create", "automation", "draft-a", true},
		{"existing automation", "edit", "automation", "draft-a", false},
		{"missing operation", "", "automation", "draft-a", false},
		{"missing draft", "create", "automation", "", false},
		{"blank draft", "create", "automation", "  ", false},
		{"flow template", "create", "flow", "draft-a", false},
		{"worknode template", "create", "worknode", "draft-a", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, worker, runtime := authoringWorkerFixture(t)
			message := automationAuthoringMessage(t, test.operation, test.kind, test.draftID)
			startAssistantAuthoringTurn(t, service, worker, message, "", test.name)
			if runtime.request.UserMessage != message {
				t.Fatal("Automation 草稿和发布目录必须原样交给模型")
			}
			if got := strings.Contains(runtime.request.SystemPrompt, "Automation 专属创建协议"); got != test.want {
				t.Fatalf("Automation 创建协议=%v, want %v", got, test.want)
			}
		})
	}
}

func TestAssistantAutomationAuthoringWorkerReceivesPublishedAgentAndDraftBoundaries(t *testing.T) {
	service, worker, runtime := authoringWorkerFixture(t)
	startAssistantAuthoringTurn(t, service, worker, automationAuthoringMessage(t, "create", "automation", "draft-a"), "", "automation")
	for _, required := range []string{
		"configurationInventory.publishedAgents.items", "匹配理由", "省略 managedAgentRef", "待绑定草稿",
		`{"stage":"automation","source":"JSON 字符串"}`,
		`"authoringVersion":2`, `"mode":"single"`, `"mode":"multi"`, `"managedAgentRef"`, `"agentId"`, `"version"`, `"dependsOn"`,
		"不得使用 agentRef、employeeId、model、rolePrompt、capabilities", "不得成环", "环境、触发方式和结果投递", "prepare_workflow",
		"/api/v1/employee/worknode-definition", "fusion-field-draft", "简短中文说明",
	} {
		if !strings.Contains(runtime.request.SystemPrompt, required) {
			t.Errorf("Automation Worker 请求缺少约束 %q", required)
		}
	}
}

func TestAssistantAutomationAuthoringWorkerReceivesOptionalConfigurationProtocol(t *testing.T) {
	service, worker, runtime := authoringWorkerFixture(t)
	message := automationAuthoringMessage(t, "create", "automation", "draft-a")
	startAssistantAuthoringTurn(t, service, worker, message, "", "automation-configuration")
	if runtime.request.UserMessage != message || !strings.Contains(runtime.request.UserMessage, `"configurationInventory"`) {
		t.Fatal("模型必须收到本轮页面配置目录，不能另取历史目录")
	}
	for _, required := range []string{
		"可选 environmentId、trigger、deliverTo", "未提供的字段保留当前左侧草稿", "已授权环境的真实 ID",
		"target.value", "null 清除", "无唯一目录映射则先问", "目录未加载或读取失败",
		"manual、schedule、event", `{"kind":"manual"}`, "frequency、minute、time、days、cron、timezone",
		"minute/hourly/daily/weekdays/weekly/custom", "schedule 使用页面 timezone 或现有草稿时区", "不得猜测 UTC",
		"每天9点执行并私信我", "不强迫用户再手填", "ready 的事件 connector", "真实 catalog",
		"当前草稿已绑定且属于同 connector", "合并后的草稿运行 flowIssues",
		"不得创建 unsupported 或 webhook", "不得生成新 secret、通知连接、policy 或身份冻结配置",
	} {
		if !strings.Contains(runtime.request.SystemPrompt, required) {
			t.Errorf("Automation Worker 请求缺少可选配置约束 %q", required)
		}
	}
	if strings.Contains(runtime.request.SystemPrompt, "环境、触发方式和结果投递沿用当前左侧草稿，候选不覆盖这些字段") {
		t.Fatal("可选配置协议不得继续保留强制手填的旧限制")
	}
}

func TestAssistantAutomationAuthoringDoesNotCarryToLaterTurn(t *testing.T) {
	service, worker, runtime := authoringWorkerFixture(t)
	first := startAssistantAuthoringTurn(t, service, worker, automationAuthoringMessage(t, "create", "automation", "draft-a"), "", "first")
	for index, text := range []string{
		automationAuthoringMessage(t, "edit", "automation", "draft-a"),
		"解释当前页面，不继续创建" + workspaceagent.AssistantPageContextStart + `{"association":"none"}` + workspaceagent.AssistantPageContextEnd,
		"另一个问题，没有页面编写上下文",
	} {
		startAssistantAuthoringTurn(t, service, worker, text, first.Conversation.ID, string(rune('a'+index)))
		if strings.Contains(runtime.request.SystemPrompt, "Automation 专属创建协议") {
			t.Fatal("历史创建上下文不得继续激活当前回合的 Automation 创建协议")
		}
	}
}

func TestAssistantAutomationAuthoringRejectsUnboundContext(t *testing.T) {
	for _, body := range []string{
		`{broken}`,
		`{"authoring":{},"page":null}`,
		`{"page":{"view":{"operation":"create","type":"automation","creationDraftId":"draft-a"}}}`,
		`{"authoring":null,"page":{"view":{"operation":"create","type":"automation","creationDraftId":"draft-a"}}}`,
		`{"association":"none","authoring":{},"page":{"view":{"operation":"create","type":"automation","creationDraftId":"draft-a"}}}`,
	} {
		text := "请创建" + workspaceagent.AssistantPageContextStart + body + workspaceagent.AssistantPageContextEnd
		if got := workspaceagent.AssistantAutomationAuthoringPrompt(workspaceagent.ConversationTypeAssistantChat, text); got != "" {
			t.Fatalf("无有效绑定的上下文启用了 Automation 协议: %s", body)
		}
	}
	message := automationAuthoringMessage(t, "create", "automation", "draft-a")
	for _, test := range []struct {
		kind workspaceagent.ConversationType
		text string
	}{
		{workspaceagent.ConversationTypeAgentSession, message},
		{workspaceagent.ConversationTypeAssistantChat, message + "尾部普通文本"},
		{workspaceagent.ConversationTypeAssistantChat, "普通文本"},
	} {
		if got := workspaceagent.AssistantAutomationAuthoringPrompt(test.kind, test.text); got != "" {
			t.Fatalf("未绑定的会话或尾部启用了 Automation 协议: %s", test.kind)
		}
	}
}
