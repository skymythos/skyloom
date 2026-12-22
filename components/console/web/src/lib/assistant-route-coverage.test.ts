import { existsSync, readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { resolveAssistantPageContext } from "./assistant-page-context";

/** 从真实 JSX 提取路由，新增正式页面必须显式声明页面语义。 */
function readRouteTokens(source: string): string[] {
  const tokens: string[] = [];
  for (let i = 0; i < source.length; ) {
    if (source.startsWith("</Route>", i)) {
      tokens.push("</Route>");
      i += 8;
      continue;
    }
    if (source.startsWith("<Route", i) && /[\s>]/.test(source[i + 6] ?? "")) {
      const start = i;
      i += 6;
      let braces = 0;
      while (i < source.length) {
        const ch = source[i];
        if (ch === "{") braces++;
        else if (ch === "}" && braces > 0) braces--;
        else if (ch === ">" && braces === 0) {
          tokens.push(source.slice(start, i + 1));
          i++;
          break;
        }
        i++;
      }
      continue;
    }
    i++;
  }
  return tokens;
}

function routes(file: string, prefix = ""): string[] {
  const source = readFileSync(new URL(file, import.meta.url), "utf8");
  const result: string[] = [];
  const parents: string[] = [prefix];
  for (const tag of readRouteTokens(source)) {
    if (tag === "</Route>") { parents.pop(); continue; }
    const path = /\bpath="([^"]+)"/.exec(tag)?.[1] ?? "";
    const parent = parents.at(-1) ?? "";
    let full = parent;
    if (path) full = path.startsWith("/") ? path : `${parent}/${path}`;
    if (!tag.endsWith("/>")) { parents.push(full); continue; }
    if (!path || path === "*" || path === "agents/*" || /(?:Navigate|\w*Redirect)/.test(tag)) continue;
    if (full.startsWith("/w/:workspaceId/") || full.startsWith("/account/")) result.push(full);
  }
  return result.filter(path => path !== "/w/:workspaceId/onboarding");
}

const expected: Record<string, string> = {
  "/account/profile": "account.profile",
  "/account/preferences": "account.preferences",
  inbox: "work.inbox", chat: "fusion-bot.chat", "group-chats": "groupchat.list",
  "my-ai": "employees.skybot", "my-ai/agents/new": "employees.create", "my-ai/agents/:assetId": "employees.definition", skybot: "employees.skybot", "skybot/schedules": "skybot.schedules",
  tasks: "tasks.list", "tasks/new": "tasks.new", "tasks/:taskId": "tasks.detail",
  "development-environments": "development-environments.list",
  "personal-environment": "personal-environment",
  "agents/connections": "cowork.connections",
  "cowork/dashboard": "cowork.dashboard",
  "agents/managed": "autopilot.managed", "agents/managed/new": "autopilot.managed.create", "agents/managed/:agentId": "autopilot.managed.detail",
  "agents/sessions": "autopilot.sessions", "agents/sessions/:sessionId": "autopilot.sessions.detail",
  "agents/flows": "cowork.flows", "agents/flows/new": "cowork.flows.create", "agents/flows/:flowId": "cowork.flows.detail", "agents/flows/:flowId/run": "cowork.flows.run",
  "agents/runs": "cowork.runs", "agents/runs/:runId": "cowork.runs.detail", "agents/environments": "cowork.environments",
  observability: "observability.runs", "observability/session/:sessionId": "observability.session", "observability/:runId/worknodes/:workNodeId": "observability.worknode", "observability/:runId/context": "observability.context", "observability/:runId": "observability.run",
  runtimes: "runtimes.list", "runtimes/:taskId": "runtimes.task", "runtimes/:taskId/terminal": "runtimes.terminal",
  knowledge: "knowledge.home", "knowledge/search": "knowledge.search", "knowledge/quality": "knowledge.quality", "knowledge/bases/:knowledgeBaseId": "knowledge.base.documents", "knowledge/bases/:knowledgeBaseId/documents/:documentId": "knowledge.document", "knowledge/projects/:projectId": "knowledge.project", "knowledge/projects/:projectId/pages/*": "knowledge.project.document", "knowledge/projects/:projectId/decisions": "knowledge.project.decisions",
  "knowledge/sync": "knowledge.sync.list", "knowledge/sync/new": "knowledge.sync.new", "knowledge/sync/tasks/:taskId": "knowledge.sync.detail", "knowledge/sync/tasks/:taskId/edit": "knowledge.sync.edit",
  flows: "flows.list", "flows/:flowId": "flows.detail", worknodes: "worknodes.list", "worknodes/:worknodeName": "worknodes.detail",
  marketplace: "marketplace.catalog", "marketplace/templates/:assetId": "marketplace.template", "marketplace/flows/:flowId": "marketplace.flow", "marketplace/worknodes/:worknodeName": "marketplace.worknode", "marketplace/skills/:capabilityId": "marketplace.skill", "marketplace/mcps/new": "marketplace.mcp.create", "marketplace/mcps/:capabilityId": "marketplace.mcp",
  connectors: "connectors", "connectors/mcp/:capabilityId": "connectors.mcp", "workspace-settings": "workspace-settings.basic",
  "openapi-keys": "openapi-keys.list", "openapi-keys/new": "openapi-keys.new", "openapi-keys/:keyId": "openapi-keys.detail", "openapi-keys/:keyId/edit": "openapi-keys.edit",
  settings: "settings.organizations", "settings/enterprise-im/:enterpriseProvider": "settings.enterprise-im",
};
const hasEE = existsSync(new URL("../edition/ee.tsx", import.meta.url));
const EE_ROUTE_KEYS = new Set([
  "group-chats",
  "observability/session/:sessionId",
  "observability/:runId/worknodes/:workNodeId",
  "observability/:runId/context",
  "observability/:runId",
  "knowledge/sync",
  "knowledge/sync/new",
  "knowledge/sync/tasks/:taskId",
  "knowledge/sync/tasks/:taskId/edit",
  "knowledge/quality",
]);

const inventory = [
  ...routes("../app.tsx"),
  ...routes("../pages/fusion-agents/routes.tsx", "/w/:workspaceId/agents"),
  ...(hasEE ? routes("../edition/ee.tsx", "/w/:workspaceId") : []),
];
const expectedForEdition = Object.fromEntries(
  Object.entries(expected).filter(([key]) => hasEE || !EE_ROUTE_KEYS.has(key)),
);
const keyFor = (path: string) => path.replace(/^\/w\/:workspaceId\//, "");
const sampleFor = (path: string) => path.replace(/:workspaceId/g, "ws").replace(/:[A-Za-z]+/g, "resource-1").replace(/\*/g, "architecture");

describe("正式业务路由助手覆盖", () => {
  it("移除旧 Marketplace 与 Cowork 环境路由，统一暴露 Automations 环境入口", () => {
    const paths = inventory.map(keyFor);
    expect(paths).toContain("agents/environments");
    expect(paths).not.toContain("cowork/environments");
    expect(paths).not.toContain("cowork/environments/:environmentId");
    expect(paths).not.toContain("marketplace/environments/:environmentId");
  });

  it("实际路由库存与显式预期一一对应", () => {
    expect(inventory.map(keyFor).sort()).toEqual(Object.keys(expectedForEdition).sort());
  });
  it.each([
    "cowork/environments",
    "cowork/environments/:environmentId",
    "marketplace/environments/:environmentId",
    "settings/environments",
  ])("旧环境入口 %s 仅保留跳转，不计为独立业务页面", route => {
    const source = readFileSync(new URL("../app.tsx", import.meta.url), "utf8");
    const declaration = source.match(new RegExp(`<Route\\s+path="${route}"\\s+element=\\{<LegacyWorkspaceRedirect\\s+target="([^"]+)"`));
    expect(declaration?.[1]).toBe("agents/environments");
    expect(inventory).not.toContain(`/w/:workspaceId/${route}`);
    if (hasEE) expect(inventory).toContain("/w/:workspaceId/agents/environments");
  });
  it.each(inventory)("%s 具有明确且安全的页面语义", route => {
    const context = resolveAssistantPageContext(sampleFor(route));
    expect(context.pageId).toBe(expected[keyFor(route)]);
    expect(context.pageId).not.toBe("unknown");
    expect(context.help.length).toBeGreaterThan(0);
    expect(context.suggestions.length).toBeGreaterThan(0);
    for (const resource of context.resources) {
      expect(resource.id).toMatch(/^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/);
      expect(resource.id).not.toBe("new");
      expect(resource.kind).toMatch(/^[a-z][a-z_]*$/);
    }
    if (route.endsWith("/new")) expect(context.resources).toEqual([]);
    const unsafe = resolveAssistantPageContext(sampleFor(route).replace(/resource-1/g, "%3Cscript%3E"));
    expect(unsafe.resources).toEqual([]);
  });
});

it.each([
  ["platform-members", "", "settings.platform.members"],
  ["workspaces", "", "settings.platform.workspaces"],
  ["enterprise-connectors", "", "settings.platform.im"],
  ["connectors", "", "settings.platform.im"],
  ["connectors", "org-a", "settings.connectors"],
  ["enterprise", "org-a", "settings.connectors"],
  ["identity", "org-a", "settings.connectors"],
  ["content", "org-a", "settings.connectors"],
  ["enterprise-connectors", "org-a", "settings.members"],
  ["team-members", "org-a", "settings.team.members"],
  ["gateways", "", "settings.platform.ai-gateway"],
  ["gateways", "org-a", "settings.gateways"],
  ["git", "", "settings.platform.git"],
  ["git", "org-a", "settings.git"],
  ["sandbox", "", "settings.platform.sandbox"],
  ["sandbox", "org-a", "settings.sandbox"],
  ["members", "", "settings.team.roster"],
  ["members", "org-a", "settings.members"],
  ["usage", "", "settings.account.usage"],
  ["", "", "settings.organizations"],
  ["", "org-a", "settings.members"],
])("设置语义与组织范围一致：%s %s", (section, organization, pageId) => {
  const context = resolveAssistantPageContext("/w/ws/settings", `?section=${section}&organization=${organization}`);
  expect(context.pageId).toBe(pageId);
});

it.each(["basic", "members", "models", "credentials", "policy"])("工作区设置分区：%s", section => {
  const context = resolveAssistantPageContext("/w/ws/workspace-settings", `?section=${section}`);
  expect(context.pageId).toBe(`workspace-settings.${section}`);
  expect(context.description.length).toBeGreaterThan(0);
});

it("聊天保留群聊、Thread、员工与项目范围，过滤正文和敏感参数", () => {
  const group = resolveAssistantPageContext("/w/ws/chat", "?groupChat=group-a&token=secret&q=private");
  expect(group.pageId).toBe("groupchat.detail");
  expect(group.view).toEqual({ groupChat: "group-a" });
  const thread = resolveAssistantPageContext("/w/ws/chat", "?conversation=conv-a&thread=thread-a&workspace=1&employeeId=e1&project=p1&projectRole=discussion&panel=files");
  expect(thread.pageId).toBe("fusion-bot.thread");
  expect(thread.view).toMatchObject({ thread: "thread-a", workspace: "1", employeeId: "e1", projectRole: "discussion", panel: "files" });
  expect(thread.resources).toEqual([{ kind: "conversation", id: "conv-a" }, { kind: "project", id: "p1" }]);
  expect(JSON.stringify(group)).not.toMatch(/secret|private/);
});

it("文档和观测节点使用父资源身份，模板不把资产ID误当Flow定义名", () => {
  const document = resolveAssistantPageContext("/w/ws/knowledge/bases/kb1/documents/doc1");
  expect(document.resources).toEqual([{ kind: "knowledge_base", id: "kb1" }]);
  expect(document.view.documentId).toBe("doc1");
  const node = resolveAssistantPageContext("/w/ws/observability/run1/worknodes/node1");
  expect(node.resources).toEqual([{ kind: "observability_run", id: "run1" }]);
  expect(node.view.workNodeId).toBe("node1");
  const template = resolveAssistantPageContext("/w/ws/marketplace/templates/asset1");
  expect(template.resources).toEqual([]);
  expect(template.view.assetId).toBe("asset1");
});

it("侧栏选中Thread不冒充会话工作区，观测兼容跳转保留最终视图", () => {
  expect(resolveAssistantPageContext("/w/ws/chat", "?thread=t1&panel=threads").pageId).toBe("fusion-bot.chat");
  expect(resolveAssistantPageContext("/w/ws/observability/run1", "?view=context&workNodeId=n1&attempt=2&token=secret").view).toEqual({ view: "context", workNodeId: "n1", attempt: "2" });
});

it("独立SkyBot设置保留当前页签", () => {
  expect(resolveAssistantPageContext("/w/ws/skybot", "?tab=memory&token=secret").view).toEqual({ section: "skybot", tab: "memory" });
});

it("知识检索工作台保留范围与模式参数并过滤原始查询词", () => {
  const scoped = resolveAssistantPageContext("/w/ws/knowledge/search", "?mode=direct&knowledgeBaseId=kb-1&conversation=conv-1&q=secret-query");
  expect(scoped.pageId).toBe("knowledge.search");
  expect(scoped.resources).toEqual([{ kind: "knowledge_base", id: "kb-1" }]);
  expect(scoped.view).toEqual({ mode: "direct", knowledgeBaseId: "kb-1", conversation: "conv-1" });
  expect(JSON.stringify(scoped)).not.toContain("secret-query");

  const global = resolveAssistantPageContext("/w/ws/knowledge/search");
  expect(global.pageId).toBe("knowledge.search");
  expect(global.resources).toEqual([]);
});
