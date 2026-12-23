// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { CoworkRun, AutomationToolCall } from "../../api/generated/models";
import { HttpFusionAgentsApi } from "../../lib/fusion-agents/http-api";
import type { KernelDefinition, KernelNode } from "../../lib/fusion-agents/kernel-mapping";
import { agentsReadCache } from "../../lib/fusion-agents/queries";
import { FusionAgentsRoutes } from "./routes";

vi.mock("../../components/agent-avatar", () => ({ AssistantAvatar: () => null }));
// Monaco 的引擎和 worker 属于浏览器边界；父页面、结果查看器和编辑器配置保持真实。
vi.mock("@monaco-editor/react", () => ({
  default: ({ value, language, path, options }: { value: string; language: string; path: string; options: { ariaLabel: string; readOnly: boolean; wordWrap: string } }) => <textarea aria-label={options.ariaLabel} value={value} readOnly={options.readOnly} data-language={language} data-path={path} data-word-wrap={options.wordWrap} />,
  loader: { config: vi.fn() },
}));

// SDK 模块转换在准备阶段完成，UI 断言不依赖测试进程的懒加载编译速度。
beforeAll(async () => { await Promise.all([import("../../components/monaco-file-viewer"), import("./run-pages")]); }, 30_000);

const WS = "w1";
const AT = "2026-10-07T01:00:00Z";
const workNode = (id: string, name: string, model = "model-config", fallbackModel = ""): KernelNode => ({ id, name, task: "p", inputs: [], outputs: [], agentRef: { assetId: "hub-agent", releaseId: "hub-release", version: "1.0.0", digest: "a".repeat(64) }, model, modelMode: "fixed", timeout: "60m", retries: "0" });

const threeStepDef = (): KernelDefinition => ({
  id: "f1", workspaceId: WS, name: "三步夹具", description: "", revision: 2, executionClass: "job", activation: "manual", environmentId: "env-a",
  policy: { budgetUsd: 2 },
  workGraph: {
    workNodes: [workNode("ok", "成功步", "model-a"), workNode("bad", "失败步", "model-b", "model-b-fallback"), workNode("wait", "等待步", "model-c")],
    edges: [{ source: "ok", target: "bad" }, { source: "bad", target: "wait" }],
  },
  updatedAt: AT, paused: false, publishedRevision: 2,
});

const fixtureRun = (): CoworkRun => ({
  id: "r-fixture", workspaceId: WS, definitionId: "f1", definitionName: "三步夹具", revision: 2, digest: "d", status: "failed", failure: "node_failed:bad",
  activeMillis: 65_000,
 usage:{inputTokens:0,outputTokens:0,costMicros:800_000,costKnown:true}, inputs: {}, createdBy: "u1", createdAt: AT, updatedAt: "2026-10-07T01:01:05Z",
  environments: {
    "env-a": {
      environmentId: "env-a", revision: 3,
      capabilities: [
        { kind: "skill", name: "报告技能", ref: "skill/report@1.0.0", digest: "sha256:aaa111" },
        { kind: "mcp", name: "工单检索", ref: "mcp/tickets@2.1.0", digest: "sha256:bbb222" },
        { kind: "cli", name: "kubectl", ref: "cli/kubectl@1.30.0", digest: "sha256:ccc333" },
      ],
    },
  },
  models: [{ ref: "gw::claude-x", gatewayId: "gw", model: "claude-x", modelId: "claude-x-2026", protocol: "anthropic", pricing: {}, gatewayRevision: 4, credentialRevision: 7, credentialSource: "platform" }],
  nodes: [
    { id: "ok", status: "succeeded", attempt: 1, model: "model-a", output: { result: "ok output" }, startedAt: "2026-10-07T01:00:05Z", finishedAt: "2026-10-07T01:00:20Z", usage: { inputTokens: 100, outputTokens: 50, costMicros: 500_000, costKnown: true } },
    {
      id: "bad", status: "failed", attempt: 2, model: "model-b-fallback", error: "boom", output: { result: "partial" },
      startedAt: "2026-10-07T01:00:25Z", finishedAt: "2026-10-07T01:01:00Z", usage: { inputTokens: 80, outputTokens: 40, costMicros: 300_000, costKnown: true },
      attempts: [
        { runId: "r-fixture", id: "a1", nodeId: "bad", number: 1, generation: 1, status: "failed", model: "model-b", error: "try1" },
        { runId: "r-fixture", id: "a2", nodeId: "bad", number: 2, generation: 1, status: "failed", model: "model-b-fallback", error: "boom" },
      ],
    },
    { id: "wait", status: "waiting", attempt: 0 },
  ],
});

type Handler = (call: { body: Record<string, unknown> | null }) => unknown;

let routes: Record<string, Handler>;

beforeEach(() => {
  const def = threeStepDef();
  const run = fixtureRun();
  routes = {
    "/api/v1/environment-config/environments": () => [{ id: "env-a", workspaceId: WS, name: "开发", revision: 1, createdAt: AT, updatedAt: AT, capabilities: [] }],
    "/api/v1/environment-config/environments/details": () => [{ environmentId: "env-a", values: [], users: [] }],
    "/api/v1/lark/chat-binding-list": () => [{ externalChatId: "oc_release", chatType: "group", enabled: true, name: "发布群" }],
    "/api/v1/cowork/run-get": () => run,
    "/api/v1/cowork/run-tools": () => ({ items: [], availability: "unavailable", contentAllowed: false }),
    "/api/v1/cowork/revision-get": () => ({ definition: def, revision: 2 }),
    "/api/v1/cowork/wait-list": () => [],
  };
  vi.stubGlobal("fetch", vi.fn(async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, "http://console.test");
    const handler = routes[url.pathname];
    const body = init.body ? JSON.parse(String(init.body)) : null;
    if (!handler) {
      return { ok: false, status: 404, headers: new Headers(), json: async () => ({ code: "test.missing", info: "", data: null }) };
    }
    return { ok: true, status: 200, headers: new Headers(), json: async () => ({ code: "ok", info: "", data: handler({ body }) }) };
  }));
});

afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

function renderRun(search = "") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const api = new HttpFusionAgentsApi(WS, { cache: agentsReadCache(client, WS) });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/w/${WS}/agents/runs/r-fixture${search}`]}>
        <Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

async function showInformation() {
  await userEvent.setup().click(await screen.findByRole("tab", { name: "运行信息" }));
}

describe("Run detail steps", () => {
  it.each([
    { language: "markdown", text: "**结论**：纽约\n\n| 项目 | 数据 |\n| --- | --- |\n| 气温 | 5°C |\n\n" + "完整的长结果。".repeat(200) + "\n末尾原文\n" },
    { language: "json", text: '{\n  "city": "纽约",\n  "temperatures": [5, 1],\n  "enabled": false\n}\n' },
  ])("shows and copies the complete $language result source in run information", async ({ language, text }) => {
    const run = fixtureRun();
    run.status = "succeeded";
    run.failure = undefined;
    run.nodes = [{ ...run.nodes[0], output: { result: text } }];
    run.inputs = { city: "纽约" };
    routes["/api/v1/cowork/run-get"] = () => run;
    const user = userEvent.setup();
    const write = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    renderRun();
    await showInformation();
    const source = await screen.findByRole("textbox", { name: "运行结果原文" });
    expect((source as HTMLTextAreaElement).value).toBe(text);
    expect((source as HTMLTextAreaElement).readOnly).toBe(true);
    expect(source.getAttribute("data-language")).toBe(language);
    expect(source.getAttribute("data-word-wrap")).toBe("on");
    expect(source.getAttribute("data-path")).toContain(`/runs/${WS}/r-fixture/result.`);
    await user.type(source, "不能修改");
    expect((source as HTMLTextAreaElement).value).toBe(text);
    await user.click(screen.getByRole("button", { name: "复制原文" }));
    expect(write).toHaveBeenLastCalledWith(text);
    const section = screen.getByRole("heading", { name: "运行结果原文" }).closest("section")!;
    expect(within(section).getByRole("status").textContent).toBe("已复制");
    expect(screen.getByRole("heading", { name: "输入" }).closest("section")!.textContent).toContain("city纽约");
    await user.click(screen.getByRole("tab", { name: "轨迹" }));
    await showInformation();
    expect((await screen.findByRole("textbox", { name: "运行结果原文" }) as HTMLTextAreaElement).value).toBe(text);
  });

  it("reports result copy failure and lets the user retry", async () => {
    const run = fixtureRun();
    routes["/api/v1/cowork/run-get"] = () => ({ ...run, status: "succeeded", nodes: [run.nodes[0]] });
    const user = userEvent.setup();
    const write = vi.spyOn(navigator.clipboard, "writeText").mockRejectedValueOnce(new Error("Permission denied")).mockResolvedValue();
    renderRun();
    await showInformation();
    const button = screen.getByRole("button", { name: "复制原文" });
    await user.click(button);
    expect(screen.getByText("复制失败，请重试")).toBeTruthy();
    expect((button as HTMLButtonElement).disabled).toBe(false);
    await user.click(button);
    expect(write).toHaveBeenCalledTimes(2);
    expect(screen.getByText("已复制")).toBeTruthy();
    expect(screen.queryByText("复制失败，请重试")).toBeNull();
  });

  it("shows small costs consistently in the run summary and node trace details", async () => {
    const run = fixtureRun();
    run.usage = { inputTokens: 100, outputTokens: 50, costMicros: 4479, costKnown: true };
    run.nodes![0].usage = run.usage;
    routes["/api/v1/cowork/run-get"] = () => run;
    renderRun();
    await showInformation();
    const costField = screen.getAllByText("总费用").find((element) => element.closest("[data-slot=page-field]"))!.closest("[data-slot=page-field]")!;
    expect(costField.textContent).toContain("< US$0.01 / US$2.00");
    await userEvent.click(screen.getByRole("tab", { name: "轨迹" }));
    await userEvent.click(screen.getByRole("button", { name: "查看 成功步 的轨迹" }));
    expect(within(screen.getByRole("complementary", { name: "事件详情" })).getByText("< US$0.01")).toBeTruthy();
  });

  it("renders summary with budget, topo-ordered steps, model column, and expands failed step details", async () => {
    const user = userEvent.setup();
    renderRun();
    expect(await screen.findByRole("heading", { name: "三步夹具" })).toBeTruthy();
    expect(screen.getByRole("region", { name: "轨迹时间概览" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "汇总" })).toBeNull();
    await showInformation();
    expect(screen.getByText("步骤「失败步」失败：会话执行未能完成，请查看下方技术详情或联系管理员排查。")).toBeTruthy();
    expect(screen.getByText("（node_failed:bad）")).toBeTruthy();
    expect(screen.queryByText("运行失败：node_failed:bad")).toBeNull();
    expect(screen.getByText("1m 5s")).toBeTruthy();
    expect(screen.getByText("1 / 3")).toBeTruthy();
    const costField = screen.getAllByText("总费用").find((element) => element.closest("[data-slot=page-field]"))?.closest("[data-slot=page-field]");
    expect(costField?.textContent).toMatch(/0\.80/);
    expect(costField?.textContent).toMatch(/\/\s*.*2\.00/);
    await user.click(screen.getByRole("tab", { name: "轨迹" }));
    expect(screen.queryByRole("complementary", { name: "事件详情" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "查看 失败步 的轨迹" }));
    expect(screen.getByText("model-b（实际 model-b-fallback）")).toBeTruthy();
    const stepsTable = screen.getByRole("table", { name: "执行轨迹" });
    const order = stepsTable.textContent ?? "";
    expect(order.indexOf("成功步")).toBeLessThan(order.indexOf("失败步"));
    expect(order.indexOf("失败步")).toBeLessThan(order.indexOf("等待步"));
    expect(screen.getByRole("button", { name: "查看 失败步 的轨迹" }).getAttribute("aria-current")).toBe("true");
    await user.click(screen.getByRole("tab", { name: "重试记录" }));
    const failedPanel = screen.getByRole("complementary", { name: "事件详情" });
    expect(within(failedPanel).getByText("try1")).toBeTruthy();
    const attemptsBlock = within(failedPanel).getByText("尝试记录").parentElement!;
    expect(within(attemptsBlock).getAllByText(/失败/).length).toBe(2);
    expect(within(attemptsBlock).queryByText(/failed/i)).toBeNull();
    expect(within(attemptsBlock).queryByText("使用了备用模型")).toBeNull();
    await user.click(screen.getByRole("button", { name: "查看 成功步 的轨迹" }));
    const successPanel = screen.getByRole("complementary", { name: "事件详情" });
    expect(within(successPanel).getByText("ok output")).toBeTruthy();
    expect(within(successPanel).getByText("model-a")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "前往调高时间上限" })).toBeNull();
  });

  it("shows a direct jump link to flow-policy limits when the run stops due to timeout", async () => {
    const timedOut = fixtureRun();
    timedOut.failure = "run_timeout";
    routes["/api/v1/cowork/run-get"] = () => timedOut;
    renderRun();
    await screen.findByRole("heading", { name: "三步夹具" });
    await showInformation();
    expect(screen.getByText("等了太久，已停止。调高时间上限再试")).toBeTruthy();
    const link = screen.getByRole("link", { name: "前往调高时间上限" });
    expect(link.getAttribute("href")).toBe(`/w/${WS}/agents/flows/f1#flow-policy`);
  });

  it("searches the ledger without losing stable node order and resets an empty search", async () => {
    const user = userEvent.setup();
    renderRun();
    await screen.findByRole("table", { name: "执行轨迹" });
    await user.type(screen.getByLabelText("搜索轨迹"), "boom");
    const table = screen.getByRole("table", { name: "执行轨迹" });
    expect(within(table).queryByRole("button", { name: "查看 成功步 的轨迹" })).toBeNull();
    expect(within(table).getByRole("button", { name: "查看 失败步 的轨迹" })).toBeTruthy();
    expect(within(table).getAllByRole("button", { name: "仅看节点 失败步" }).length).toBeGreaterThan(0);
    await user.clear(screen.getByLabelText("搜索轨迹"));
    await user.type(screen.getByLabelText("搜索轨迹"), "不存在");
    expect(screen.queryByRole("table", { name: "执行轨迹" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "清除筛选" }));
    expect(within(screen.getByRole("table", { name: "执行轨迹" })).getAllByRole("button", { name: /查看 .+ 的轨迹/ })).toHaveLength(3);
  });

  it("inspects frozen inputs and exact node data with keyboard operable tabs", async () => {
    const run = fixtureRun();
    run.inputs = { count: 0, enabled: false, context: { ticket: 42 } };
    routes["/api/v1/cowork/run-get"] = () => run;
    const user = userEvent.setup();
    renderRun();
    await screen.findByRole("table", { name: "执行轨迹" });
    await user.click(screen.getByRole("button", { name: "查看 失败步 的轨迹" }));
    screen.getByRole("tab", { name: "概览" }).focus();
    await user.keyboard("{ArrowRight}");
    const input = screen.getByRole("tabpanel", { name: "输入" });
    expect(within(input).getByText("p")).toBeTruthy();
    expect(within(input).getByText("0")).toBeTruthy();
    expect(within(input).getByText("false")).toBeTruthy();
    expect(within(input).getByText("42")).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "原始数据" }));
    expect(JSON.parse(screen.getByLabelText("节点原始数据").textContent!)).toMatchObject({ id: "bad", attempt: 2, error: "boom" });
    await user.click(screen.getByRole("button", { name: "查看 等待步 的轨迹" }));
    expect(screen.getByText("暂无输出")).toBeTruthy();
    const panel = screen.getByRole("complementary", { name: "事件详情" });
    expect(within(panel).getAllByText("未记录")).toHaveLength(2);
    expect(within(panel).queryByText("0ms")).toBeNull();
    await user.click(screen.getByRole("tab", { name: "重试记录" }));
    expect(screen.getByText("暂无尝试记录")).toBeTruthy();
  });

  it("folds steps and opens the selected record in a dismissible inspector", async () => {
    const user = userEvent.setup();
    renderRun();
    const table = await screen.findByRole("table", { name: "执行轨迹" });
    await user.click(screen.getByRole("button", { name: "收起步骤" }));
    expect(within(table).queryByRole("button", { name: "查看 成功步 的任务上下文" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "展开步骤" }));
    await user.click(screen.getByRole("button", { name: "查看 失败步 第 1 次尝试" }));
    expect(screen.getByRole("tab", { name: "重试记录" }).getAttribute("aria-selected")).toBe("true");
    await user.click(screen.getByRole("button", { name: "关闭详情" }));
    expect(screen.queryByRole("complementary", { name: "事件详情" })).toBeNull();
    expect(document.activeElement).toBe(screen.getByLabelText("搜索轨迹"));
    await user.click(screen.getByRole("button", { name: "查看 成功步 的轨迹" }));
    await user.click(screen.getByRole("tab", { name: "输出" }));
    expect(screen.getByRole("tab", { name: "输出" }).getAttribute("aria-selected")).toBe("true");
    expect(within(screen.getByRole("complementary", { name: "事件详情" })).getByText("ok output")).toBeTruthy();
    screen.getByRole("tab", { name: "输出" }).focus();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("complementary", { name: "事件详情" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "耗时" }));
    expect(screen.getByRole("button", { name: "耗时" }).getAttribute("aria-pressed")).toBe("false");
    await user.click(screen.getByRole("link", { name: "查看 等待步 的轨迹" }));
    expect(screen.getByRole("tab", { name: "概览" }).getAttribute("aria-selected")).toBe("true");
    await user.click(screen.getByRole("button", { name: "运行输入" }));
    expect(screen.getByRole("tab", { name: "输入" }).getAttribute("aria-selected")).toBe("true");
    await user.click(screen.getByRole("tab", { name: "概览" }));
    expect(within(screen.getByRole("complementary", { name: "事件详情" })).queryByText("模型")).toBeNull();
  });

  it("keeps artifact deep links in the run information view", async () => {
    renderRun("?artifact=s3%3A%2F%2Fbucket%2Freport.md");
    const info = await screen.findByRole("tab", { name: "运行信息" });
    expect(info.getAttribute("aria-selected")).toBe("true");
    expect(screen.getByTestId("run-dag")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "轨迹时间概览" })).toBeNull();
  });

  it("focuses a node, locates failures and follows a frozen upstream input", async () => {
    const def = threeStepDef();
    def.workGraph.workNodes[1].inputs = [{ name: "report", type: "string", required: true, source: "worknode:ok:result" }];
    routes["/api/v1/cowork/revision-get"] = () => ({ definition: def, revision: 2 });
    const user = userEvent.setup();
    renderRun();
    await user.click(await screen.findByRole("combobox", { name: "节点" }));
    await user.click(screen.getByRole("option", { name: "成功步 · 已完成" }));
    expect(screen.queryByRole("button", { name: "查看 失败步 的轨迹" })).toBeNull();
    expect(screen.getByRole("button", { name: "查看 成功步 的轨迹" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "定位失败节点" }));
    expect(screen.getByRole("combobox", { name: "节点" }).textContent).toContain("失败步");
    await user.click(screen.getByRole("tab", { name: "输入" }));
    await user.click(screen.getByRole("button", { name: "查看来源节点 成功步" }));
    expect(screen.getByRole("combobox", { name: "节点" }).textContent).toContain("成功步");
    expect(screen.queryByRole("complementary", { name: "事件详情" })).toBeNull();
    expect(document.activeElement).toBe(screen.getByLabelText("搜索轨迹"));
    await user.click(screen.getByRole("combobox", { name: "节点" }));
    await user.click(screen.getByRole("option", { name: "全部节点 · 3" }));
    expect(screen.getByRole("button", { name: "查看 等待步 的轨迹" })).toBeTruthy();
  });

  it("selects the exact overview node after filtering and restores focus on close", async () => {
    const user = userEvent.setup();
    renderRun();
    await user.click(await screen.findByRole("combobox", { name: "节点" }));
    await user.click(screen.getByRole("option", { name: "成功步 · 已完成" }));
    const overview = screen.getByRole("region", { name: "轨迹时间概览" });
    await user.click(within(overview).getByRole("link", { name: "查看 失败步 的轨迹" }));
    expect(screen.getByRole("combobox", { name: "节点" }).textContent).toContain("失败步");
    const inspector = screen.getByRole("complementary", { name: "事件详情" });
    expect(within(inspector).getByText("boom")).toBeTruthy();
    expect(within(inspector).queryByText("ok output")).toBeNull();
    const record = screen.getByRole("button", { name: "查看 失败步 的轨迹" });
    expect(record.getAttribute("aria-current")).toBe("true");
    await user.click(screen.getByRole("button", { name: "关闭详情" }));
    expect(document.activeElement).toBe(screen.getByLabelText("搜索轨迹"));
  });

  it("keeps a single node in the full-width stream without redundant node navigation", async () => {
    const def = threeStepDef(), run = fixtureRun();
    def.workGraph.workNodes = [def.workGraph.workNodes[0]];
    def.workGraph.edges = [];
    run.nodes = [run.nodes[0]];
    run.status = "succeeded";
    routes["/api/v1/cowork/revision-get"] = () => ({ definition: def, revision: 2 });
    routes["/api/v1/cowork/run-get"] = () => run;
    renderRun();
    await screen.findByRole("table", { name: "执行轨迹" });
    expect(screen.queryByRole("combobox", { name: "节点" })).toBeNull();
    expect(screen.queryByRole("button", { name: "仅看节点 成功步" })).toBeNull();
    expect(screen.queryByRole("complementary", { name: "事件详情" })).toBeNull();
    expect(screen.getByRole("button", { name: "查看 成功步 的轨迹" })).toBeTruthy();
  });

  it("colors DAG nodes by step status and keeps the canvas read-only", async () => {
    renderRun();
    await showInformation();
    const dag = await screen.findByTestId("run-dag");
    expect(screen.getByRole("group", { name: /步骤依赖图/ })).toBe(dag);
    const status = (name: string) => within(dag).getByText(name).closest("[data-status]")?.getAttribute("data-status");
    expect(status("成功步")).toBe("succeeded");
    expect(status("失败步")).toBe("failed");
    expect(status("等待步")).toBe("waiting");
    expect(within(dag).getByText("成功步").closest("[data-status]")?.className).toMatch(/border-success/);
    expect(within(dag).getByText("失败步").closest("[data-status]")?.className).toMatch(/border-destructive/);
    expect(within(dag).getByText("等待步").closest("[data-status]")?.className).toMatch(/border-warning/);
    expect(within(dag).getByText("等待恢复")).toBeTruthy();
    expect(within(dag).queryByRole("button", { name: /添加|新增/ })).toBeNull();
  });

  it("lists frozen environment capabilities and model bindings in disclosures", async () => {
    const user = userEvent.setup();
    renderRun();
    await showInformation();
    await screen.findByTestId("run-dag");
    const env = screen.getByRole("button", { name: /环境 开发 · 版本 3/ }).closest("[data-slot=disclosure]") as HTMLElement;
    expect(env.getAttribute("data-state")).toBe("closed");
    await user.click(within(env).getByRole("button", { name: /环境 开发/ }));
    expect(env.getAttribute("data-state")).toBe("open");
    const rows = within(env).getAllByRole("row").slice(1).map((r) => within(r).getAllByRole("cell").map((c) => c.textContent));
    expect(rows).toEqual([
      ["skill", "报告技能", "skill/report@1.0.0", "sha256:aaa111"],
      ["mcp", "工单检索", "mcp/tickets@2.1.0", "sha256:bbb222"],
      ["cli", "kubectl", "cli/kubectl@1.30.0", "sha256:ccc333"],
    ]);
    const models = screen.getByRole("button", { name: /^模型/ }).closest("[data-slot=disclosure]") as HTMLElement;
    await user.click(within(models).getByRole("button", { name: /^模型/ }));
    const cells = within(within(models).getAllByRole("row")[1]!).getAllByRole("cell").map((c) => c.textContent);
    expect(cells).toEqual(["gw::claude-x", "claude-x", "anthropic", "4", "7", "平台"]);
  });

  it("shows IM delivery status on the destination row for each backend state", async () => {
    const states = [
      { status: "pending" as const, label: "待发" },
      { status: "sent" as const, label: "已发送" },
      { status: "failed" as const, label: "发送失败", lastError: "delivery failed: forbidden" },
    ];
    for (const state of states) {
      cleanup();
      routes["/api/v1/cowork/run-get"] = () => ({
        ...fixtureRun(),
        status: "succeeded",
        deliverTo: { externalChatId: "oc_release" },
        delivery: {
          status: state.status,
          attempts: state.status === "failed" ? 8 : state.status === "pending" ? 0 : 1,
          lastError: state.lastError,
          updatedAt: AT,
        },
      });
      renderRun();
      await showInformation();
      expect(await screen.findByText("去向")).toBeTruthy();
      expect(screen.getByText("oc_release")).toBeTruthy();
      expect(screen.getByRole("status", { name: new RegExp(state.label) })).toBeTruthy();
    }
  });

  it("labels platform IM delivery without exposing Bot or member identifiers", async () => {
    routes["/api/v1/cowork/run-get"] = () => ({ ...fixtureRun(), status: "succeeded", deliverTo: { platformBotId: "platform-bot-current", externalUserId: "ou_me" }, delivery: { status: "sent", attempts: 1, updatedAt: AT } });
    renderRun();
    await showInformation();
    expect(await screen.findByText("平台 IM 私聊")).toBeTruthy();
    expect(screen.queryByText(/platform-bot-current|ou_me/)).toBeNull();
  });

  it("shows API trigger source with token id", async () => {
    const run = fixtureRun();
    routes["/api/v1/cowork/run-get"] = () => ({
      ...run,
      trigger: { kind: "api", eventId: "req-key-1", source: "api:fsk_abc123", type: "cowork.run.requested" },
    });
    renderRun();
    expect(await screen.findByRole("heading", { name: "三步夹具" })).toBeTruthy();
    await showInformation();
    const card = screen.getByRole("heading", { name: "触发来源" }).closest("section")!;
    expect(within(card).getByText("API")).toBeTruthy();
    expect(within(card).getByText("fsk_abc123")).toBeTruthy();
    expect(within(card).getByText("令牌 ID")).toBeTruthy();
  });
});

describe("Run detail state source", () => {
  it("links to the run the flow state came from", async () => {
    routes["/api/v1/cowork/run-get"] = () => ({ ...fixtureRun(), state: { fromRunId: "r-previous", status: "loaded" } });
    renderRun();
    await showInformation();
    expect(await screen.findByRole("heading", { name: "跨运行状态" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "r-previous" }).getAttribute("href")).toBe(`/w/${WS}/agents/runs/r-previous`);
  });
  it("shows no state section for a flow without state", async () => {
    renderRun();
    await screen.findByRole("heading", { name: "三步夹具" });
    await showInformation();
    expect(screen.queryByRole("heading", { name: "跨运行状态" })).toBeNull();
  });
});


const toolCall = (id: string, nodeId: string, attempt: number): AutomationToolCall => ({ id, nodeId, attempt, attemptId: `a${attempt}`, generation: 1, runtimeGeneration: 1, sessionId: "session", toolCallId: "same-name", name: "bash", kind: "execute", status: "completed", sequence: attempt, startedAt: AT, observedAt: AT, updatedAt: AT, finishedAt: "2026-10-07T01:00:02Z" });

describe("Real tool calls in Run trace", () => {
  it("interleaves node calls, reveals content only on expand and retains retry identity", async () => {
    const user = userEvent.setup();
    const first = toolCall("one", "bad", 1), second = toolCall("two", "bad", 2), parallel = toolCall("three", "ok", 1);
    const content = vi.fn(({ body }: { body: Record<string, unknown> | null }) => ({ ...(body?.callId === "two" ? second : first), input: { text: '{"count":0,"enabled":false}', truncated: false }, output: { text: "long result", truncated: true } }));
    routes["/api/v1/cowork/run-tools"] = () => ({ items: [first, second, parallel], availability: "available", contentAllowed: true });
    routes["/api/v1/cowork/run-tool-content"] = content;
    renderRun();
    const buttons = await screen.findAllByRole("button", { name: "查看工具 bash · 第 1 次执行" });
    expect(buttons).toHaveLength(2);
    expect(content).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "查看 失败步 的轨迹" }));
    expect(screen.getByRole("complementary", { name: "事件详情" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "查看工具 bash · 第 2 次执行" }));
    expect(screen.queryByRole("complementary", { name: "事件详情" })).toBeNull();
    const details = await screen.findByRole("region", { name: "bash 调用明细" });
    expect(await within(details).findByText("long result")).toBeTruthy();
    expect(within(details).getByLabelText("调用参数").textContent).toContain('"enabled": false');
    expect(within(details).getByText("正文已截断，仅保留脱敏后的前 64 KiB")).toBeTruthy();
    expect(content).toHaveBeenCalledWith({ body: expect.objectContaining({ runId: "r-fixture", callId: "two", reveal: true }) });
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("region", { name: "bash 调用明细" })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "查看工具 bash · 第 2 次执行" }));
    await user.click(screen.getByRole("button", { name: "调用" }));
    expect(screen.queryByRole("button", { name: /查看工具 bash/ })).toBeNull();
    await user.click(screen.getByRole("button", { name: "调用" }));
    expect(screen.getAllByRole("button", { name: /查看工具 bash/ })).toHaveLength(3);
    await user.click(screen.getByRole("combobox", { name: "执行次数" }));
    await user.click(screen.getByRole("option", { name: "失败步 · 第 2 次执行" }));
    expect(screen.getByRole("button", { name: "查看工具 bash · 第 2 次执行" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "查看工具 bash · 第 1 次执行" })).toBeNull();
  });

  it("keeps metadata visible but does not fetch restricted content", async () => {
    const user = userEvent.setup();
    routes["/api/v1/cowork/run-tools"] = () => ({ items: [{ ...toolCall("one", "bad", 2), status: "unknown", startedAt: undefined, finishedAt: undefined }], availability: "partial", contentAllowed: false });
    const content = vi.fn(); routes["/api/v1/cowork/run-tool-content"] = content;
    renderRun();
    await user.click(await screen.findByRole("button", { name: "查看工具 bash · 第 2 次执行" }));
    expect(screen.getByText("结果未收到")).toBeTruthy();
    expect(screen.getByText("仅运行发起人和工作区管理员可查看工具正文")).toBeTruthy();
    expect(content).not.toHaveBeenCalled();
  });
});


it("loads more tool calls and retries an unavailable content read", async () => {
  const user = userEvent.setup();
  let pages = 0;
  routes["/api/v1/cowork/run-tools"] = () => ++pages === 1 ? { items: [toolCall("one", "ok", 1)], nextCursor: "100", availability: "available", contentAllowed: true } : { items: [toolCall("two", "bad", 2)], availability: "available", contentAllowed: true };
  let reads = 0;
  routes["/api/v1/cowork/run-tool-content"] = () => { if (++reads === 1) throw new Error("offline"); return { ...toolCall("two", "bad", 2), input: { text: "false", truncated: false }, output: { text: "0", truncated: false } }; };
  renderRun();
  await user.click(await screen.findByRole("button", { name: "加载更多工具调用" }));
  await user.click(await screen.findByRole("button", { name: "查看工具 bash · 第 2 次执行" }));
  expect(await screen.findByText("无法读取调用明细")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "重试读取" }));
  const region = screen.getByRole("region", { name: "bash 调用明细" });
  expect(await within(region).findByText("false")).toBeTruthy();
  expect(within(region).getByLabelText("返回结果").textContent).toBe("0");
});
