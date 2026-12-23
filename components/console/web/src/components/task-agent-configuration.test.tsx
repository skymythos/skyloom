// @vitest-environment jsdom
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import type { ComposerSelection } from "../lib/composer-types";
import type { MarketplaceAsset, ModelProtocol } from "../lib/types";
import { TaskComposerCapabilities } from "./task-composer-capabilities";
import { TaskChatComposer, type TaskChatComposerProps } from "./task-chat-composer";

const HUB_ASSET: MarketplaceAsset = {
  id: "hub-agent", kind: "agent", name: "engineer", displayName: "工程师", scope: "workspace", status: "active", authorUserId: "u1", maintainerUserIds: [], tagRevision: 1, revision: 1, createdAt: "2026-10-27T01:00:00Z", updatedAt: "2026-10-27T01:00:00Z", latestVersion: "1.0.0",
  releases: [{ id: "hub-release", assetId: "hub-agent", version: "1.0.0", scope: "workspace", digest: "a".repeat(64), notes: "", publishedBy: "u1", publishedAt: "2026-10-27T01:00:00Z", content: {
    agentKind: "fusion_managed_role", schemaVersion: "v1", name: "engineer", version: "1.0.0", description: "完成工程任务并验证结果", instructions: "先核对需求，再验证结果。", defaultModel: { gatewayId: "gw", model: "model-1" }, capabilityRefs: [],
  } }],
};

function marketplace(options: { owned?: boolean; failSave?: boolean; asset?: MarketplaceAsset; modelProtocols?: ModelProtocol[] } = {}) {
  let failSave = options.failSave;
  let asset: MarketplaceAsset = options.asset ?? { ...structuredClone(HUB_ASSET), authorUserId: options.owned === false ? "other" : "u1", draft: { content: { ...(HUB_ASSET.releases[0].content as object), version: "1.0.1" }, revision: 1, updatedBy: "u1", updatedAt: HUB_ASSET.updatedAt } };
  const writes: { path: string; body: Record<string, unknown>; key: string | null }[] = [];
  const sourceWorkspaceId = asset.authorUserId === "u1" ? "w1" : "foreign-workspace";
  asset = { ...asset, maintenanceWorkspaceId: asset.maintenanceWorkspaceId || sourceWorkspaceId, originWorkspaceId: asset.originWorkspaceId || sourceWorkspaceId };
  vi.stubGlobal("fetch", vi.fn(async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, "http://console.test");
    const path = url.pathname;
    const body = init.body ? JSON.parse(String(init.body)) : {};
    if (init.method === "POST") writes.push({ path, body, key: new Headers(init.headers).get("Idempotency-Key") });
    let data: unknown = [];
    if (path.endsWith("/auth/me")) data = { userId: "u1", workspaceMemberships: [{ workspaceId: "w1", role: "workspace_member" }] };
    if (path.endsWith("/asset-get")) data = asset;
    if (path.endsWith("/asset-list") && url.searchParams.get("scope") === asset.scope && url.searchParams.get("kind") === "agent") data = [asset];
    if (path.endsWith("/asset-list") && url.searchParams.get("scope") === "workspace" && ["skill", "mcp"].includes(url.searchParams.get("kind") ?? "")) {
      const kind = url.searchParams.get("kind") as "skill" | "mcp";
      data = [{ ...HUB_ASSET, id: kind === "skill" ? "11111111-1111-4111-8111-111111111111" : "22222222-2222-4222-8222-222222222222", kind, name: kind + "-tool", displayName: kind + " helper", releases: [{ ...HUB_ASSET.releases[0], content: kind === "skill" ? { description: "Review skill" } : { mcpServers: { remote: { type: "http", url: "https://mcp.example.test" } } } }] }];
    }
    if (path.endsWith("/agent-role-tag-list")) {
      data = { items: [
        { id: "architect", label: "架构师", builtin: true, customized: false, sortOrder: 10, revision: 1, updatedBy: "system", createdAt: HUB_ASSET.createdAt, updatedAt: HUB_ASSET.updatedAt },
        { id: "developer", label: "开发工程师", builtin: true, customized: false, sortOrder: 20, revision: 1, updatedBy: "system", createdAt: HUB_ASSET.createdAt, updatedAt: HUB_ASSET.updatedAt },
        { id: "reviewer", label: "代码审查员", builtin: true, customized: false, sortOrder: 30, revision: 1, updatedBy: "system", createdAt: HUB_ASSET.createdAt, updatedAt: HUB_ASSET.updatedAt },
        { id: "tester", label: "测试工程师", builtin: true, customized: false, sortOrder: 40, revision: 1, updatedBy: "system", createdAt: HUB_ASSET.createdAt, updatedAt: HUB_ASSET.updatedAt },
      ] };
    }
    if (path.endsWith("/agent-runtime/catalog")) data = ["claude", "codex", "pi", "deepseek"].map(runtimeId => ({ runtimeId, displayName: runtimeId, modelProtocols: runtimeId === "codex" ? ["openai-responses"] : runtimeId === "claude" ? ["anthropic-messages"] : ["anthropic-messages", "openai-responses", "openai-chat-completions"], requiresTokenCapacities: ["pi", "deepseek"].includes(runtimeId) }));
    if (path.endsWith("/model/list-available")) data = [{ gatewayId: "gw", logicalName: "model-1", modelId: "model-1", protocol: "anthropic-messages", supportedProtocols: options.modelProtocols ?? ["anthropic-messages", "openai-responses"], contextWindowTokens: 100000, maxOutputTokens: 10000 }];
    if (path.endsWith("/model-list-available")) data = { models: [{ modelRef: { gatewayId: "gw", model: "model-1" }, displayName: "Model One" }], defaultModelRef: { gatewayId: "gw", model: "model-1" } };
    if (path.endsWith("/asset-save-draft") && failSave) { failSave = false; return new Response(JSON.stringify({ code: "conflict", message: "revision_conflict" }), { status: 409 }); }
    if (path.endsWith("/asset-create")) data = asset = { ...asset, id: "new-agent", name: body.name, displayName: body.displayName, authorUserId: "u1", maintenanceWorkspaceId: body.workspaceId || "w1", originWorkspaceId: body.workspaceId || "w1", scope: body.scope, revision: 1, releases: [], draft: { content: body.content, revision: 1, updatedBy: "u1", updatedAt: HUB_ASSET.updatedAt } };
    if (path.endsWith("/asset-save-draft")) {
      const revision = asset.revision + 1;
      const version = `0.0.0-save.${revision}`;
      const snapshot = { ...HUB_ASSET.releases[0], assetId: asset.id, scope: body.targetScope ?? asset.scope, id: "configured-release", version, digest: "b".repeat(64), content: body.content };
      data = asset = { ...asset, scope: body.targetScope ?? asset.scope, revision, latestVersion: version, releases: [...asset.releases, snapshot], draft: { content: body.content, revision, updatedBy: "u1", updatedAt: HUB_ASSET.updatedAt } };
    }
    return new Response(JSON.stringify({ code: "ok", data, ...(Array.isArray(data) ? { total: data.length } : {}) }));
  }));
  return { writes };
}

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
const options: ComposerSelection = {
  agents: [{ id: HUB_ASSET.id, version: "1.0.0" }], skills: [{ id: "skill", version: "2.0.0" }],
  mcpSelection: { environmentId: "env", artifacts: [] }, documents: [{ name: "context.md", text: "保留附件" }],
  actionMode: "confirm_each", workMode: "plan", thinking: { configId: "effort", value: "high" },
};
function Selection() {
  const [value, setValue] = useState(options);
  return <><TaskComposerCapabilities workspaceId="w1" value={value} onChange={patch => setValue(current => ({ ...current, ...patch }))} /><output aria-label="任务配置">{JSON.stringify(value)}</output></>;
}
function mount(children = <Selection />) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(<QueryClientProvider client={client}><MemoryRouter>{children}</MemoryRouter></QueryClientProvider>);
}
async function configure(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "添加上下文" }));
  await user.click(await screen.findByRole("button", { name: "配置 Agent" }));
  return screen.getByRole("dialog", { name: "配置 Agent" });
}
const selected = () => JSON.parse(screen.getByLabelText("任务配置").textContent!);

it("Task 共用 Market 配置，保存和关闭均保留当前选择，显式应用只更新 Agent", async () => {
  const { writes } = marketplace({ failSave: true });
  mount(); const user = userEvent.setup(); const dialog = await configure(user);
  const instructions = await within(dialog).findByLabelText("Prompt") as HTMLTextAreaElement;
  await user.type(instructions, "保留本地修改");
  await user.click(within(dialog).getByRole("button", { name: "保存" }));
  await within(dialog).findByRole("alert"); expect(instructions.value).toContain("保留本地修改");
  expect(selected()).toEqual(options);
  await user.click(within(dialog).getByRole("button", { name: "保存" }));
  const apply = within(dialog).getByRole("button", { name: "应用到当前任务" });
  await waitFor(() => expect((apply as HTMLButtonElement).disabled).toBe(false));
  expect(selected()).toEqual(options);
  expect(within(dialog).queryByRole("button", { name: "发布 Agent" })).toBeNull();
  expect(writes.filter(call => call.path.endsWith("/asset-save-draft")).map(call => call.body.expectedRevision)).toEqual([1, 1]);
  expect(writes.filter(call => call.path.endsWith("/asset-publish"))).toHaveLength(0);
  await user.click(apply); await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(selected()).toEqual({ ...options, agents: [{ id: HUB_ASSET.id, version: "0.0.0-save.2" }] });
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "添加上下文" }));
  expect(writes.every(call => !call.path.includes("employees/") && !call.path.includes("automation/"))).toBe(true);
});

it("Task 配置他人的 Agent 时复制最新保存内容，不修改原资产", async () => {
  const asset = structuredClone(HUB_ASSET); asset.authorUserId = "other"; asset.latestVersion = "2.0.0";
  asset.releases.push({ ...asset.releases[0], id: "newer", version: "2.0.0", content: { ...asset.releases[0].content as object, instructions: "最新保存的员工配置" } });
  const { writes } = marketplace({ asset }); mount(); const user = userEvent.setup(); const dialog = await configure(user);
  await user.click(await within(dialog).findByRole("button", { name: "复制并配置" }));
  expect((within(dialog).getByLabelText("Prompt") as HTMLTextAreaElement).value).toBe("最新保存的员工配置");
  await waitFor(() => expect(within(dialog).getByRole("combobox", { name: "模型" }).textContent).toContain("Model One"));
  await user.click(within(dialog).getByRole("button", { name: "创建员工" }));
  await user.click(await within(dialog).findByRole("button", { name: "保存" }));
  await waitFor(() => expect((within(dialog).getByRole("button", { name: "应用到当前任务" }) as HTMLButtonElement).disabled).toBe(false));
  await user.click(within(dialog).getByRole("button", { name: "应用到当前任务" }));
  expect(selected().agents).toEqual([{ id: "new-agent", version: "0.0.0-save.2" }]);
  expect(writes.filter(call => call.path.endsWith("/asset-save-draft") || call.path.endsWith("/asset-publish")).every(call => call.body.assetId === "new-agent")).toBe(true);
});

const composerProps: TaskChatComposerProps = { workspaceId: "w1", taskId: "t1", workNodeId: "code", sessionId: "s1", attempt: 1, runtimeId: "claude", offeredModels: [], modelSwitchSupported: false, canSend: true, running: false, sending: false, placeholder: "继续输入", onSend: async () => {} };
function taskNetwork() {
  const market = marketplace(); const fetchMarket = globalThis.fetch;
  vi.stubGlobal("fetch", vi.fn(async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, "http://console.test");
    if (url.pathname.endsWith("/action-mode-get")) return new Response(JSON.stringify({ code: "ok", data: { requestedMode: "smart_approval", workspaceMaximum: { mode: "automatic", revision: 1 }, userDefault: { mode: "smart_approval", revision: 1 } } }));
    if (url.pathname.endsWith("/session/composer")) return new Response(JSON.stringify({ code: "ok", data: url.searchParams.get("kind") === "queue" ? { sessionId: "s1", revision: 1, paused: false, items: [] } : { workModes: [{ id: "default", name: "默认模式" }] } }));
    const response = await fetchMarket(input, init);
    if (url.pathname.endsWith("/session/composer/send")) return new Response(JSON.stringify({ code: "ok", data: { sessionId: "s1", revision: 2, paused: false, items: [] } }));
    return response;
  }));
  return market;
}

it("真实 Task Composer 内创建、保存 Agent 不发送消息，关闭后输入与当前选择保留", async () => {
  const { writes } = taskNetwork(); mount(<TaskChatComposer {...composerProps} />); const user = userEvent.setup();
  const input = screen.getByRole("textbox", { name: "发送 Agent Session 消息" }) as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: "保留当前任务正文" } });
  await user.click(screen.getByRole("button", { name: "添加上下文" }));
  await user.click(await screen.findByRole("checkbox", { name: /工程师/ }));
  await user.click(screen.getByRole("button", { name: "新建 Agent" }));
  const dialog = screen.getByRole("dialog", { name: "新建 Agent" });
  await user.type(within(dialog).getByLabelText("名称 *"), "任务助手");
  await user.type(within(dialog).getByLabelText("Prompt"), "核对事实，保留证据。");
  await waitFor(() => expect(within(dialog).getByRole("combobox", { name: "模型" }).textContent).toContain("Model One"));
  await user.click(within(dialog).getByRole("button", { name: "创建员工" }));
  await within(dialog).findByRole("region", { name: "编辑 Agent" });
  expect(writes.filter(call => call.path.endsWith("/asset-create"))).toHaveLength(1);
  expect(writes.some(call => call.path.includes("session-composer-send"))).toBe(false);
  await user.keyboard("{Escape}");
  expect(input.value).toBe("保留当前任务正文");
  input.closest("form")!.requestSubmit();
  await waitFor(() => expect(writes.find(call => call.path.endsWith("/session/composer/send"))?.body).toMatchObject({ message: "保留当前任务正文", composer: { agents: [{ id: HUB_ASSET.id, version: "1.0.0" }] } }));
});

it("保存员工配置后关闭弹窗不会自动切换 Task 发送引用", async () => {
  const { writes } = taskNetwork(); mount(<TaskChatComposer {...composerProps} />); const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "添加上下文" }));
  await user.click(await screen.findByRole("checkbox", { name: /工程师/ }));
  await user.click(screen.getByRole("button", { name: "配置 Agent" }));
  const dialog = screen.getByRole("dialog", { name: "配置 Agent" });
  await user.click(await within(dialog).findByRole("button", { name: "保存" }));
  await waitFor(() => expect((within(dialog).getByRole("button", { name: "应用到当前任务" }) as HTMLButtonElement).disabled).toBe(false));
  await user.keyboard("{Escape}");
  const input = screen.getByRole("textbox", { name: "发送 Agent Session 消息" }); fireEvent.change(input, { target: { value: "使用原固定版本" } });
  input.closest("form")!.requestSubmit();
  await waitFor(() => expect(writes.find(call => call.path.endsWith("/session/composer/send"))?.body).toMatchObject({ composer: { agents: [{ id: HUB_ASSET.id, version: "1.0.0" }] } }));
});

it("真实 Task Composer 显式应用后发送保存的配置，配置动作本身不发送消息", async () => {
  const { writes } = taskNetwork(); mount(<TaskChatComposer {...composerProps} />); const user = userEvent.setup();
  const input = screen.getByRole("textbox", { name: "发送 Agent Session 消息" }); fireEvent.change(input, { target: { value: "按新版本核对" } });
  await user.click(screen.getByRole("button", { name: "添加上下文" }));
  await user.click(await screen.findByRole("checkbox", { name: /工程师/ }));
  await user.click(screen.getByRole("button", { name: "配置 Agent" }));
  const dialog = screen.getByRole("dialog", { name: "配置 Agent" });
  await user.click(await within(dialog).findByRole("button", { name: "保存" }));
  const apply = within(dialog).getByRole("button", { name: "应用到当前任务" });
  await waitFor(() => expect((apply as HTMLButtonElement).disabled).toBe(false));
  await user.click(apply);
  expect(writes.some(call => call.path.endsWith("/session/composer/send"))).toBe(false);
  expect((input as HTMLTextAreaElement).value).toBe("按新版本核对");
  input.closest("form")!.requestSubmit();
  await waitFor(() => expect(writes.find(call => call.path.endsWith("/session/composer/send"))?.body).toMatchObject({ message: "按新版本核对", composer: { agents: [{ id: HUB_ASSET.id, version: "0.0.0-save.2" }] } }));
});

it("非运行且不可发送的任务不请求 session/composer 队列与配置接口", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>(async () => new Response(JSON.stringify({ code: "ok", data: {} })));
  vi.stubGlobal("fetch", fetch);
  mount(<TaskChatComposer {...composerProps} canSend={false} running={false} />);
  await waitFor(() => expect(screen.getByRole("textbox", { name: "发送 Agent Session 消息" })).toBeTruthy());
  expect(fetch.mock.calls.some(([input]) => String(input).includes("/session/composer"))).toBe(false);
});
