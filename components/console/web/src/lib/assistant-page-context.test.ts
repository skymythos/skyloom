import { describe, expect, it } from "vitest";
import { resolveAssistantPageContext } from "./assistant-page-context";
import { translate } from "./i18n";

describe("助手页面语义目录", () => {
  it.each([
    ["/w/demo/chat", "fusion-bot.chat", "agentbot"],
    ["/w/demo/tasks", "tasks.list", "workflow"],
    ["/w/demo/agents/flows", "cowork.flows", "cowork"],
    ["/w/demo/knowledge", "knowledge.home", "knowledge"],
    ["/w/demo/marketplace", "marketplace.catalog", "marketplace"],
    ["/w/demo/settings", "settings.organizations", "settings"],
  ] as const)("覆盖正式页面 %s", (pathname, pageId, feature) => {
    const context = resolveAssistantPageContext(pathname);
    expect(context.pageId).toBe(pageId);
    expect(context.feature).toBe(feature);
    expect(context.help).toHaveLength(2);
    expect(context.suggestions.length).toBeGreaterThanOrEqual(2);
  });

  it("优先解析新建页、详情、图谱文档和运行子页", () => {
    expect(resolveAssistantPageContext("/w/ws/tasks/new").pageId).toBe("tasks.new");
    expect(resolveAssistantPageContext("/w/ws/tasks/task-1/observability").pageId).toBe("tasks.observability");
    expect(resolveAssistantPageContext("/w/ws/agents/flows").pageId).toBe("cowork.flows");
    expect(resolveAssistantPageContext("/w/ws/knowledge/projects/project-1/pages/architecture").pageId).toBe("knowledge.project.document");
    expect(resolveAssistantPageContext("/w/ws/observability/session/session-1").pageId).toBe("observability.session");
  });

  it("按路径提取受支持的资源，并不为新建页编造 ID", () => {
    const workbench = resolveAssistantPageContext("/w/ws/agents/flows/flow-1/run", "?runId=run-1&trial=1");
    expect(workbench.pageId).toBe("cowork.flows.run");
    expect(workbench.resources).toEqual([{ kind: "cowork_definition", id: "flow-1" }, { kind: "cowork_run", id: "run-1" }]);
    expect(resolveAssistantPageContext("/w/ws/agents/runs/run-1").resources).toEqual([{ kind: "cowork_run", id: "run-1" }]);
    expect(resolveAssistantPageContext("/w/ws/marketplace/mcps/mcp_1").resources).toEqual([{ kind: "mcp", id: "mcp_1" }]);
    expect(resolveAssistantPageContext("/w/ws/tasks/new").resources).toEqual([]);
  });

  it("区分 SkyBot 与 Automations，并保留当前工作区链接", () => {
    expect(resolveAssistantPageContext("/w/ws/chat").title).toBe("SkyBot");
    const flow = resolveAssistantPageContext("/w/ws/agents/flows/definition-1");
    expect(flow.title).toContain("Automations");
    expect(flow.links.every((item) => item.path.startsWith("/w/ws/"))).toBe(true);
    expect(resolveAssistantPageContext("/account/preferences").pageId).toBe("account.preferences");
    expect(resolveAssistantPageContext("/account/ai-work-preferences").links).toEqual([{ label: "AI 工作偏好", path: "/account/ai-work-preferences" }]);
  });

  it("仅保留每页业务白名单参数，并过滤敏感和搜索正文", () => {
    const context = resolveAssistantPageContext("/w/ws/knowledge/bases/base-1", "?tab=graph&documentId=doc-1&token=secret&api_key=key&graph=private%20text&q=search");
    expect(context.view).toEqual({ tab: "graph", documentId: "doc-1" });
    expect(JSON.stringify(context)).not.toContain("secret");
    expect(JSON.stringify(context)).not.toContain("private text");
    const traces = resolveAssistantPageContext("/w/ws/agents/runs", "?flow=f1&status=failed&q=private%20query&token=secret");
    expect(traces.title).toBe("Automation 轨迹");
    expect(traces.view).toEqual({ flow: "f1", status: "failed" });
    expect(JSON.stringify(traces)).not.toContain("private query");
  });

  it("容错处理非法编码和未知路由", () => {
    expect(() => resolveAssistantPageContext("/w/%E0%A4%A/tasks/%E0%A4%A", "?tab=%E0%A4%A")).not.toThrow();
    const context = resolveAssistantPageContext("/w/ws/not-a-route?token=secret");
    expect(context.pageId).toBe("unknown");
    expect(context.title).toBe("未识别页面");
    expect(context.resources).toEqual([]);
  });

  it("冻结聊天、设置与观测页面的实际业务语境", () => {
    const chat = resolveAssistantPageContext("/w/ws/chat", "?conversation=conv-1&project=project-1&environment=machine%3Alocal&token=secret");
    expect(chat.resources).toEqual([{ kind: "conversation", id: "conv-1" }, { kind: "project", id: "project-1" }]);
    expect(chat.view).toEqual({ conversation: "conv-1", project: "project-1", environment: "machine:local" });
    expect(resolveAssistantPageContext("/w/ws/settings", "?section=platform-knowledge-models").help.join(" ")).toContain("AI Gateway");
    expect(resolveAssistantPageContext("/w/ws/settings/environments").title).toBe("环境变量设置");
    for (const context of [resolveAssistantPageContext("/w/ws/observability"), resolveAssistantPageContext("/w/ws/knowledge"), resolveAssistantPageContext("/w/ws/marketplace")]) expect(context.help.join(" ")).not.toContain("终端");
  });

  it.each([
    ["platform-chat-agent", "chat-agent", "chatAgentTitle", "chatAgentDescription"],
    ["platform-memory", "memory", "memoryTitle", "memoryDescription"],
    ["platform-agent-cli", "agent-cli", "agentCLITitle", "agentCLIDescription"],
  ] as const)("解析平台模型设置语义：%s", (section, page, titleKey, descriptionKey) => {
    const context = resolveAssistantPageContext("/w/ws/settings", `?section=${section}`);
    expect(context.pageId).toBe(`settings.platform.${page}`);
    expect(context.title).toBe(translate("zh-CN", `settings.modelSettings.${titleKey}`));
    expect(context.description).toBe(translate("zh-CN", `settings.modelSettings.${descriptionKey}`));
    expect(context.feature).toBe("settings");
  });
});

it("usage and event context links target the active Automations routes", () => {
  const context = resolveAssistantPageContext("/w/ws/cowork/dashboard");
  expect(context.links.some(link => link.path === "/w/ws/agents/flows")).toBe(true);
});

it.each([
  ["my-ai/agents/new", "", "employees.create", "创建员工", []],
  ["my-ai/agents/agent-a", "?employee=e1&version=1.0.0", "employees.definition", "员工定义详情", [{ kind: "agent", id: "agent-a" }, { kind: "employee", id: "e1" }]],
  ["my-ai", "?section=market&scope=workspace&filter=mine", "employees.market", "员工市场", []],
  ["my-ai", "?section=creations", "employees.market", "员工市场", []],
  ["my-ai", "?section=employees&employee=e1&tab=memory", "employees.detail", "协作员工", [{ kind: "employee", id: "e1" }]],
  ["my-ai", "?section=skybot", "employees.skybot", "SkyBot", []],
  ["my-ai", "?section=memory", "employees.skybot", "SkyBot", []],
  ["my-ai", "?train=e1", "employees.formation", "从工作经验创建员工", [{ kind: "employee", id: "e1" }]],
] as const)("员工页面语义与资源类型：%s %s", (path, search, pageId, title, resources) => {
  const context = resolveAssistantPageContext(`/w/ws/${path}`, search);
  expect(context.pageId).toBe(pageId);
  expect(context.title).toContain(title);
  expect(context.feature).toBe("agentbot");
  expect(context.resources).toEqual(resources);
  expect(context.help).toHaveLength(2);
  expect(context.links.every(link => link.path.startsWith("/w/ws/"))).toBe(true);
});

it("员工创建页不将查询参数或表单正文误当已存在资源", () => {
  const context = resolveAssistantPageContext("/w/ws/my-ai/agents/new", "?employee=e1&scope=workspace&token=secret&q=private&instructions=private");
  expect(context.resources).toEqual([]);
  expect(context.view).toEqual({ employee: "e1", scope: "workspace" });
  expect(JSON.stringify(context)).not.toMatch(/secret|private/);
  expect(resolveAssistantPageContext("/w/ws/my-ai/agents/%E0%A4%A").resources).toEqual([]);
  expect(resolveAssistantPageContext("/w/ws/my-ai/agents/a/invalid").pageId).toBe("unknown");
  expect(resolveAssistantPageContext("/w/ws/my-ai", "?section=creations").view.filter).toBe("mine");
});

it("员工页面帮助支持英文", () => {
  const context = resolveAssistantPageContext("/w/ws/my-ai/agents/new", "", (key, values) => translate("en", key, values));
  expect(context.title).toBe("Create employee");
  expect(context.help.join(" ")).toContain("Prompt");
  expect(context.help.join(" ")).not.toMatch(/[\u4e00-\u9fff]/);
});
