import { HUB_ASSET } from "../../lib/fusion-agents/test/hub-fixture";
// @vitest-environment jsdom
// 页面使用 HTTP 实现时发出的请求次数。fetch 被替换，只统计请求路径。各操作路径每分钟的请求预算见 request-budget.test.tsx。

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { CoworkFlowOverview, CoworkRun } from "../../api/generated/models";
import { POLL_MS } from "../../lib/fusion-agents/api-context";
import { HttpFusionAgentsApi } from "../../lib/fusion-agents/http-api";
import type { KernelDefinition, KernelNode } from "../../lib/fusion-agents/kernel-mapping";
import { agentsReadCache } from "../../lib/fusion-agents/queries";
import { FusionAgentsRoutes } from "./routes";

beforeAll(async () => {
  await Promise.all([
    import("./flows-page"),
    import("./flow-editor-page"),
    import("./flow-run-page"),
    import("./run-pages"),
    import("./environments-page"),
  ]);
}, 30_000);

interface Call { method: string; path: string; query: URLSearchParams; body: Record<string, unknown> | null }
type Reply = { status?: number; code?: string; data?: unknown };

const WS = "w1";
const managedAgentRef = { agentId: "ma-engineer", version: 1 };
const readyAgent = { ...managedAgentRef, name: "工程师", compatibility: "available", executionDigest: "digest" };
const node: KernelNode = { id: "s1", name: "巡检", task: "做事", inputs: [], outputs: [], agentRef: { assetId: "hub-agent", releaseId: "hub-release", version: "1.0.0", digest: "a".repeat(64) }, model: "m1", modelMode: "fixed", timeout: "20m", retries: "0", environment: [] };
const definition = (id: string, patch: Partial<KernelDefinition> = {}): KernelDefinition => ({
  id, workspaceId: WS, name: `编排 ${id}`, description: "", revision: 2, executionClass: "job", activation: "manual", environmentId: "env-a",
  workGraph: { workNodes: [node], edges: [] }, updatedAt: "2026-10-07T01:00:00Z", paused: false, ...patch,
});
const run = (status: string): CoworkRun => ({
  id: "r1", workspaceId: WS, definitionId: "f1", revision: 2, digest: "d", status, inputs: {}, createdBy: "u1",
  createdAt: "2026-10-07T01:00:00Z", updatedAt: "2026-10-07T01:00:00Z", nodes: [],
} as unknown as CoworkRun);
const summary = (id: string, patch: Partial<CoworkFlowOverview> = {}): CoworkFlowOverview => ({
  id, name: `编排 ${id}`, description: "", paused: false, draftRevision: 2, updatedAt: "2026-10-07T01:00:00Z", trigger: null, publishedRevision: null, publishedAt: null, lastRun: null, ...patch,
});

let calls: Call[] = [];
let routes: Record<string, (call: Call) => Reply> = {};

function serve(table: Record<string, unknown>) {
  routes = Object.fromEntries(Object.entries(table).map(([path, value]) => [`/api/v1/${path}`, typeof value === "function" ? value as (call: Call) => Reply : () => ({ data: value })]));
}

/** 环境、模型、成员和 IM 群：每个页面都可能读取。 */
const employee={employeeId:"employee-engineer",ownerUserId:"u1",displayName:"工程师",kind:"professional",revision:1,lifecycle:"active",readiness:{state:"ready"},configuration:{responsibility:"工程任务",instructions:"验证结果",capabilities:[],defaultModel:{gatewayId:"gw",model:"model-1"}}};
const BASE = {
 "employees/list":[employee],
 "employees/get":employee,
  "autopilot/published-agents": [readyAgent],
  "capability/list": [],
  "marketplace/asset-list": [HUB_ASSET],
  "marketplace/asset-get": HUB_ASSET,
  "git-connector/list-available": [],
  "user-git-credential/status": [],
  "cowork/concurrency-get": { workspaceId: WS, workspaceLimit: 4, automationLimit: 4, revision: 0 },
  "notification-connections/usable": [],
  "auth/me": { userId: "u1", displayName: "林舟", isAdmin: false },
  "enterprise-connector/connection-list": [],
  "environment-config/environments": [{ id: "env-a", workspaceId: WS, name: "开发", revision: 1, createdAt: "", updatedAt: "", capabilities: [] }],
  "environment-config/environments/details": [{ environmentId: "env-a", values: [{ key: "TOKEN", configured: true, revision: 3 }], users: [] }],
  "cowork/model-list": [{ key: "m1", modelId: "model-1", pricingKnown: true }],
  "workspace-access/member-directory": [{ userId: "u1", displayName: "林舟", kind: "human", status: "active" }],
  "lark/chat-binding-list": [],
};

const count = (path: string, from: Call[] = calls) => from.filter((c) => c.path === `/api/v1/${path}`).length;

beforeEach(() => {
  calls = [];
  vi.stubGlobal("fetch", vi.fn(async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, "http://console.test");
    const call: Call = { method: init.method ?? "GET", path: url.pathname, query: url.searchParams, body: init.body ? JSON.parse(String(init.body)) : null };
    calls.push(call);
    const reply = routes[url.pathname]?.(call) ?? { status: 404, code: "test.missing" };
    const status = reply.status ?? 200;
    return { ok: status < 400, status, headers: new Headers(), json: async () => ({ code: reply.code ?? "ok", info: "", data: reply.data, ...(Array.isArray(reply.data) ? { total: reply.data.length } : {}) }) };
  }));
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

function renderAt(path: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const api = new HttpFusionAgentsApi(WS, { cache: agentsReadCache(client, WS) });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/w/${WS}/agents/${path}`]}>
        <Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return client;
}

/** 推进一次轮询，等待请求返回。 */
async function tick() {
  await act(async () => { vi.advanceTimersByTime(POLL_MS); });
  await act(async () => { await Promise.resolve(); });
}

describe("Fusion Agents request counts", () => {
  it("opens client-side Stage 1 without creating a server draft and submits only on explicit save", async () => {
    let saved: KernelDefinition | undefined;
    serve({ ...BASE, "cowork/flow-summary-list": [],
      "cowork/definition-save": ({ body }: Call) => {
        const input = body!.definition as KernelDefinition;
        const revision = saved?.revision ?? 0;
        if (body!.expectedRevision !== revision) return { status: 409, code: "cowork.conflict" };
        if (!body!.draftOnly && input.workGraph.workNodes.some(node => !node.managedAgentRef || !node.task?.trim())) return { status: 400, code: "cowork.invalid" };
        saved = JSON.parse(JSON.stringify({ ...input, revision: revision + 1, publishedRevision: body!.draftOnly ? saved?.publishedRevision ?? null : revision + 1 }, (key, value) => key === "task" && value === "" ? undefined : value));
        return { data: saved };
      },
      "cowork/definition-get": () => ({ data: saved }),

    });
    renderAt("flows");
    const user = userEvent.setup();
    await user.click((await screen.findAllByRole("button", { name: "新建流程" }))[0]);
    expect(await screen.findByRole("heading", { name: "你想自动化什么工作？" })).toBeTruthy();
    expect(count("cowork/definition-save")).toBe(0);
    await user.click(screen.getByRole("tab", { name: "表单自己创建" }));
    expect(await screen.findByLabelText("名称")).toBeTruthy();
    expect(screen.getByRole("tab", { name: "表单自己创建" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(count("marketplace/asset-get")).toBe(0);
    await waitFor(() => expect(count("autopilot/published-agents")).toBe(1));
    expect(count("employees/list")).toBe(0);
    expect(screen.queryByRole("alert")).toBeNull();
    const prompt = screen.getByLabelText("Prompt");
    fireEvent.change(screen.getByLabelText("名称"), { target: { value: "每日巡检" } });
    // 未填写 Prompt 前保存提示填写 Prompt；显式保存前不向服务端写入。
    expect(count("cowork/definition-save")).toBe(0);
    await user.click(screen.getByRole("button", { name: "保存并启用" }));
    expect((await screen.findByRole("alert")).textContent).toContain("填写 Prompt");
    fireEvent.change(prompt, { target: { value: "检查服务并给出结论" } });
    const selector = screen.getByRole("button", { name: "选择发布版本" });
    expect(selector.compareDocumentPosition(screen.getByLabelText("Prompt")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(count("cowork/definition-publish")).toBe(0);
    expect(count("cowork/definition-save")).toBe(0);
    await user.click(selector);
    const dialog = await screen.findByRole("dialog", { name: "选择发布版本" });
    expect(document.activeElement).toBe(screen.getByLabelText("搜索 Agent 或版本"));
    await user.click(await within(dialog).findByRole("radio", { name: "工程师 · v1" }));
    await user.click(within(dialog).getByRole("button", { name: "确认绑定" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.queryByRole("alert")).toBeNull();
    expect(count("cowork/definition-save")).toBe(0);
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(() => expect(saved?.revision).toBe(1));
    expect(saved!.workGraph.workNodes[0].task).toBe("检查服务并给出结论");
    expect(saved!.workGraph.workNodes[0].managedAgentRef).toEqual(managedAgentRef);
    expect(saved!.authoringVersion).toBe(2);
    expect(saved!.publishedRevision).toBeNull();
    const beforeFinal = saved!.revision;
    await user.click(await screen.findByRole("button", { name: "保存并启用" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "确认保存并启用" }));
    await waitFor(() => expect(saved!.publishedRevision).toBe(beforeFinal + 1));
    expect(calls.filter(call => call.path.endsWith("cowork/definition-save")).at(-1)!.body).toMatchObject({ draftOnly: false, expectedRevision: beforeFinal });
    await waitFor(() => expect(document.querySelector('[data-slot="page-meta"]')?.textContent).toMatch(/^运行已启用/));
    expect(count("employees/list")).toBe(0);
    expect(count("cowork/node-assign")).toBe(0);
  });

  it("preserves failed final-save input and retries the final mode without advancing the revision", async () => {
    const { agentRef: _legacy, model: _model, modelMode: _mode, ...authored } = node;
    let saved = definition("f1", { authoringVersion: 2, publishedRevision: 2, workGraph: { workNodes: [{ ...authored, managedAgentRef }], edges: [] } });
    let fail = true;
    serve({ ...BASE,
      "cowork/definition-get": () => ({ data: saved }),
      "cowork/definition-save": ({ body }: Call) => {
        expect(body!.draftOnly).toBe(false);
        expect(body!.expectedRevision).toBe(saved.revision);
        if (fail) return { status: 503, code: "cowork.unavailable" };
        saved = { ...(body!.definition as KernelDefinition), revision: saved.revision + 1, publishedRevision: saved.revision + 1 };
        return { data: saved };
      },
    });
    const client = renderAt("flows/f1");
    const user = userEvent.setup();
    const name = await screen.findByLabelText("名称") as HTMLInputElement;
    fireEvent.change(name, { target: { value: "保留最终保存输入" } });
    await user.click(screen.getByRole("button", { name: "保存并生效" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "确认覆盖并生效" }));
    await waitFor(() => expect(document.querySelector('[data-slot="save-status"]')?.getAttribute("data-status")).toBe("failed"));
    expect(name.value).toBe("保留最终保存输入");
    expect(saved.revision).toBe(2);
    expect(client.getQueryData(["fusion-agents", WS, "flow", "f1"])).toMatchObject({ name: "编排 f1" });
    fail = false;
    await user.click(within(document.querySelector('[data-slot="save-status"]') as HTMLElement).getByRole("button", { name: "重试" }));
    await waitFor(() => expect(document.querySelector('[data-slot="save-status"]')?.getAttribute("data-status")).toBe("saved"));
    expect(saved).toMatchObject({ name: "保留最终保存输入", revision: 3, publishedRevision: 3 });
    expect(calls.filter(call => call.path.endsWith("cowork/definition-save")).map(call => call.body!.draftOnly)).toEqual([false, false]);
  });

  it("does not poll the flow list", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    serve({ ...BASE, "cowork/flow-summary-list": [summary("f1")] });
    renderAt("flows");
    expect(await screen.findByText("编排 f1")).toBeTruthy();
    const loaded = calls.length;
    await tick();
    expect(calls.length).toBe(loaded);
  });

  it("opens a new flow without creating server records or reloading the list it leaves and reads the environments once", async () => {
    serve({
      ...BASE, "cowork/flow-summary-list": [summary("f1")],
    });
    const user = userEvent.setup();
    renderAt("flows");
    await screen.findByText("编排 f1");
    const before = calls.length;
    await user.click(screen.getByRole("button", { name: "新建流程" }));
    expect(await screen.findByRole("heading", { name: "你想自动化什么工作？" })).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "表单自己创建" }));
    expect(await screen.findByLabelText("名称")).toBeTruthy();
    const after = calls.slice(before);
    expect(after.filter((c) => c.method === "POST")).toEqual([]);
    for (const path of ["cowork/flow-summary-list", "cowork/definition-get", "cowork/definition-save", "environment-config/environments", "environment-config/environments/details"]) {
      expect(count(path, after)).toBe(0);
    }
  });

  it("marks the flow list stale after a run without reading it again", async () => {
    serve({
      ...BASE, "cowork/flow-summary-list": [summary("f1", { publishedRevision: 2 })],
      "cowork/definition-get": definition("f1", { publishedRevision: 2 }), "cowork/run-create": { ...run("running"), id: "r2" }, "cowork/run-get": run("running"),
      "cowork/revision-get": { definition: definition("f1") }, "cowork/wait-list": [],
    });
    const user = userEvent.setup();
    const client = renderAt("flows");
    await user.click(await screen.findByRole("button", { name: "运行 编排 f1" }));
    const runButton = await screen.findByRole("button", { name: "运行" });
    const before = calls.length;
    await user.click(runButton);
    expect(await screen.findByText("编排 f1")).toBeTruthy();
    await waitFor(() => expect(count("cowork/run-get", calls.slice(before))).toBe(1));
    const after = calls.slice(before);
    expect(after.filter((c) => c.method === "POST").map((c) => c.path)).toEqual(["/api/v1/cowork/run-create"]);
    expect(count("cowork/flow-summary-list", after)).toBe(0);
    expect(client.getQueryState(["fusion-agents", WS, "flows"])?.isInvalidated).toBe(true);
  });

  it("pauses from the list with one write and one list read", async () => {
    serve({ ...BASE, "cowork/flow-summary-list": [summary("f1", { publishedRevision: 2 })], "cowork/definition-pause": definition("f1", { paused: true, publishedRevision: 2 }) });
    const user = userEvent.setup();
    renderAt("flows");
    await user.click(await screen.findByRole("button", { name: "编排 f1的更多操作" }));
    const before = calls.length;
    await user.click(await screen.findByRole("menuitem", { name: "暂停" }));
    await waitFor(() => expect(count("cowork/flow-summary-list", calls.slice(before))).toBe(1));
    const after = calls.slice(before).map((c) => `${c.method} ${c.path}`).sort();
    expect(after).toEqual(["GET /api/v1/cowork/flow-summary-list", "POST /api/v1/cowork/definition-pause"]);
  });

  it("reads the inputs of a run before it runs it again from the list", async () => {
    serve({
      ...BASE, "cowork/run-list": [{ ...run("failed"), definitionName: "编排 f1" }],
      "cowork/run-get": { ...run("failed"), inputs: { text: "原来的输入" } },
      "cowork/definition-get": definition("f1", { publishedRevision: 2 }), "cowork/run-create": { ...run("running"), id: "r2" },
      "cowork/revision-get": { definition: definition("f1") },
    });
    const user = userEvent.setup();
    renderAt("runs");
    await user.click(await screen.findByRole("button", { name: "重新运行 r1" }));
    await waitFor(() => expect(count("cowork/run-create")).toBe(1));
    expect(calls.find((c) => c.path.endsWith("run-create"))!.body).toMatchObject({ definitionId: "f1", revision: 2, inputs: { text: "原来的输入" } });
    expect(count("cowork/definition-list")).toBe(0);
  });

  it("derives the capability catalog from the environment list", async () => {
    serve(BASE);
    renderAt("environments");
    expect(await screen.findByText("开发")).toBeTruthy();
    await waitFor(() => expect(count("environment-config/environments/details")).toBe(1));
    expect(count("environment-config/environments")).toBe(1);
  });
});
