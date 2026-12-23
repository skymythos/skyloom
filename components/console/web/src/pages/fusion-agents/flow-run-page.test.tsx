// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { CoworkRun } from "../../api/generated/models";
import { HttpFusionAgentsApi } from "../../lib/fusion-agents/http-api";
import type { KernelDefinition, KernelNode } from "../../lib/fusion-agents/kernel-mapping";
import { agentsReadCache } from "../../lib/fusion-agents/queries";
import { POLL_MS } from "../../lib/fusion-agents/api-context";
import { HUB_AGENT } from "../../lib/fusion-agents/test/hub-fixture";
import { FusionAgentsRoutes } from "./routes";

const node: KernelNode = {
  id: "s1", name: "分诊", agentRef: HUB_AGENT.agentRef, task: "处理 {{{input.text}}} {{{input.priority}}} {{{input.urgent}}} {{{input.context}}}",
  model: "m1", modelMode: "fixed", outputs: [], timeout: "20m", retries: "0", inputs: [
    { name: "text", type: "string", required: true, source: "task:text" },
    { name: "priority", type: "number", required: false, source: "task:priority" },
    { name: "urgent", type: "boolean", required: false, source: "task:urgent" },
    { name: "context", type: "object", required: false, source: "task:context" },
  ],
};
const published: KernelDefinition = { id: "f1", workspaceId: "w1", name: "Issue 分诊", revision: 2, description: "", activation: "manual", executionClass: "job", workGraph: { workNodes: [node], edges: [] }, environmentId: "dev", publishedRevision: 2 };
const draft: KernelDefinition = { ...published, revision: 3, name: "Issue 分诊（草稿）", workGraph: { workNodes: [{ ...node, task: "处理 {{{input.draftOnly}}}", inputs: [{ name: "draftOnly", type: "string", required: true, source: "task:draftOnly" }] }], edges: [] } };
type Call = { path: string; method: string; body: Record<string, unknown>; query: URLSearchParams; key: string | null };
type Reply = { status?: number; code?: string; info?: string; data?: unknown };
type Handler = (call: Call) => Reply | Promise<Reply>;
let calls: Call[], routes: Record<string, Handler>, currentRun: CoworkRun;

function run(status = "queued", inputs: Record<string, unknown> = {}): CoworkRun {
  return { id: "r1", workspaceId: "w1", definitionId: "f1", definitionName: "Issue 分诊", revision: 2, digest: "d", status, inputs, createdBy: "u1", createdAt: "2026-10-27T01:00:00Z", updatedAt: "2026-10-27T01:00:00Z", nodes: [{ id: "s1", status: status === "queued" ? "pending" : status, output: status === "succeeded" ? { result: "已完成真实接口投影" } : undefined }] } as CoworkRun;
}

beforeAll(async () => { await import("./flow-run-page"); });
beforeEach(() => {
  calls = []; currentRun = run();
  routes = {
    "cowork/definition-get": () => ({ data: draft }),
    "cowork/revision-get": () => ({ data: { definition: published } }),
    "cowork/run-create": (call) => { currentRun = run("queued", Object.fromEntries(Object.entries(call.body.inputs as Record<string, unknown>).sort(([a], [b]) => a.localeCompare(b)))); return { data: currentRun }; },
    "cowork/run-trial": (call) => { currentRun = { ...run("queued", call.body.inputs as Record<string, unknown>), revision: 3, trial: true }; return { data: currentRun }; },
    "cowork/run-get": () => ({ data: currentRun }),
    "cowork/run-cancel": () => { currentRun = { ...currentRun, status: "canceled" }; return { data: currentRun }; },
    "cowork/wait-list": () => ({ data: [] }),
  };
  vi.stubGlobal("fetch", vi.fn(async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, "http://console.test");
    const call: Call = { path: url.pathname.replace("/api/v1/", ""), method: init.method ?? "GET", body: init.body ? JSON.parse(String(init.body)) : {}, query: url.searchParams, key: new Headers(init.headers).get("Idempotency-Key") };
    calls.push(call);
    const reply = await (routes[call.path]?.(call) ?? { status: 404, code: "test.missing" });
    const status = reply.status ?? 200;
    return { status, ok: status < 400, headers: new Headers(), json: async () => ({ code: reply.code ?? "ok", info: reply.info ?? "", data: reply.data }) };
  }));
});
afterEach(() => { cleanup(); vi.useRealTimers(); vi.unstubAllGlobals(); });

function Location() { const location = useLocation(); return <output aria-label="location">{location.pathname}{location.search}</output>; }
function setup(path = "flows/f1/run") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const api = new HttpFusionAgentsApi("w1", { cache: agentsReadCache(client, "w1") });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/w1/agents/${path}`]}><Location /><Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes></MemoryRouter></QueryClientProvider>);
  return client;
}
async function fillParameters() {
  const user = userEvent.setup();
  for (const [name, value] of Object.entries({ text: "登录后空白", priority: "0", urgent: "false", context: '{"labels":["bug"],"nested":{"count":2}}' })) {
    fireEvent.change(await screen.findByLabelText(name, { exact: true }), { target: { value } });
  }
  return user;
}
const pathCalls = (path: string) => calls.filter((call) => call.path === path);
async function poll() { await act(async () => { vi.advanceTimersByTime(POLL_MS); }); await act(async () => { await Promise.resolve(); }); }

describe("formal flow run workbench", () => {
  it("uses the published input schema and keeps the default page restrained", async () => {
    setup();
    expect(await screen.findByRole("heading", { name: "Issue 分诊" })).toBeTruthy();
    expect(screen.getByLabelText("text", { exact: true })).toBeTruthy();
    expect(screen.queryByLabelText("draftOnly")).toBeNull();
    expect(screen.getAllByRole("heading")).toHaveLength(1);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.querySelector('[data-slot="page-meta"], [data-slot="badge"]')).toBeNull();
    expect(screen.queryByRole("columnheader", { name: "说明" })).toBeNull();
    expect(pathCalls("cowork/revision-get")[0].query.get("revision")).toBe("2");
    expect(pathCalls("cowork/run-get")).toHaveLength(0);
  });

  it("sends text inputs and presents live status and results on the same page", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    setup();
    const user = await fillParameters();
    await user.click(screen.getByRole("button", { name: "运行" }));
    expect(await screen.findByText("排队中")).toBeTruthy();
    expect(screen.queryByText("输入已修改")).toBeNull();
    expect(pathCalls("cowork/run-create")[0].body).toMatchObject({ workspaceId: "w1", definitionId: "f1", revision: 2, inputs: { text: "登录后空白", priority: "0", urgent: "false", context: '{"labels":["bug"],"nested":{"count":2}}' } });
    expect(pathCalls("cowork/run-create")[0].key).toBeTruthy();
    expect(screen.getByLabelText("location").textContent).toBe("/w/w1/agents/flows/f1/run?runId=r1");
    fireEvent.change(screen.getByLabelText("text", { exact: true }), { target: { value: "下一次的输入" } });
    expect(screen.getByText("输入已修改")).toBeTruthy();
    currentRun = { ...currentRun, status: "running" };
    await poll();
    expect(await screen.findByText("运行中")).toBeTruthy();
    currentRun = run("succeeded", currentRun.inputs);
    await poll();
    expect(await screen.findByText("已完成真实接口投影")).toBeTruthy();
    expect(screen.getByRole("button", { name: "运行" }).hasAttribute("disabled")).toBe(false);
    await user.click(screen.getByRole("tab", { name: "原始数据" }));
    const frozen = JSON.parse(screen.getByLabelText("原始数据", { selector: "pre" }).textContent!);
    expect(frozen.inputs).toMatchObject({ text: "登录后空白", priority: "0", urgent: "false" });
    const before = pathCalls("cowork/run-get").length;
    await poll();
    expect(pathCalls("cowork/run-get")).toHaveLength(before);
    expect(pathCalls("cowork/revision-get")).toHaveLength(1);
  });

  it("submits provided parameters while leaving missing ones absent", async () => {
    setup();
    const text = await screen.findByLabelText("text", { exact: true });
    fireEvent.change(text, { target: { value: "已填写的参数" } });
    await userEvent.click(screen.getByRole("button", { name: "运行" }));
    await screen.findByText("排队中");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.queryByRole("checkbox")).toBeNull();
    expect(screen.queryByRole("combobox")).toBeNull();
    expect(screen.queryByText("必填")).toBeNull();
    expect((text as HTMLTextAreaElement).value).toBe("已填写的参数");
    expect(pathCalls("cowork/run-create")[0].body.inputs).toEqual({ text: "已填写的参数" });
  });
  it("compares only caller inputs when the backend injects cross-run state", async () => {
    routes["cowork/revision-get"] = () => ({ data: { definition: { ...published, state: { from: "worknode:s1:state", input: "previous_state" }, workGraph: { ...published.workGraph, workNodes: [{ ...node, outputs: [{ name: "state", type: "object", required: false }], inputs: [...node.inputs, { name: "previous_state", type: "object", required: false, source: "task:previous_state" }] }] } } } });
    routes["cowork/run-create"] = (call) => { currentRun = run("queued", { ...(call.body.inputs as Record<string, unknown>), previous_state: { seen: ["older"] } }); return { data: currentRun }; };
    setup(); const user = await fillParameters();
    expect(screen.queryByLabelText("previous_state")).toBeNull();
    await user.click(screen.getByRole("button", { name: "运行" }));
    await screen.findByText("排队中");
    expect(pathCalls("cowork/run-create")[0].body.inputs).not.toHaveProperty("previous_state");
    expect(screen.queryByText("输入已修改")).toBeNull();
  });

  it("clears input values and runs without supplying missing parameters", async () => {
    setup();
    const user = await fillParameters();
    await user.click(screen.getByRole("button", { name: "参数操作" }));
    await user.click(screen.getByRole("menuitem", { name: "清空参数" }));
    expect((screen.getByLabelText("text", { exact: true }) as HTMLTextAreaElement).value).toBe("");
    await user.click(screen.getByRole("button", { name: "运行" }));
    await screen.findByText("排队中");
    expect(pathCalls("cowork/run-create")[0].body.inputs).toEqual({});
  });
  it("recovers an uncertain request with the same body and key", async () => {
    let fail = true;
    routes["cowork/run-create"] = (call) => { if (fail) throw new TypeError("Failed to fetch"); currentRun = run("queued", call.body.inputs as Record<string, unknown>); return { data: currentRun }; };
    setup(); const user = await fillParameters();
    await user.click(screen.getByRole("button", { name: "运行" }));
    const retry = await screen.findByRole("button", { name: "确认上次运行" });
    expect((screen.getByLabelText("text", { exact: true }) as HTMLTextAreaElement).disabled).toBe(true);
    fail = false; await user.click(retry);
    await screen.findByText("排队中");
    const requests = pathCalls("cowork/run-create");
    expect(requests).toHaveLength(2);
    expect(requests[0].key).toBe(requests[1].key);
    expect(requests[0].body).toEqual(requests[1].body);
  });

  it("allows abandoning uncertain 503 recovery to edit inputs and start a new request", async () => {
    routes["cowork/run-create"] = () => ({ status: 503, code: "cowork.unavailable", info: "unavailable" });
    setup();
    const user = await fillParameters();
    await user.click(screen.getByRole("button", { name: "运行" }));
    expect(await screen.findByRole("button", { name: "确认上次运行" })).toBeTruthy();
    const startNew = screen.getByRole("button", { name: "重新发起" });
    expect((screen.getByLabelText("text", { exact: true }) as HTMLTextAreaElement).disabled).toBe(true);
    await user.click(startNew);
    expect(screen.queryByRole("button", { name: "确认上次运行" })).toBeNull();
    expect((screen.getByLabelText("text", { exact: true }) as HTMLTextAreaElement).disabled).toBe(false);
    routes["cowork/run-create"] = (call) => { currentRun = run("queued", call.body.inputs as Record<string, unknown>); return { data: currentRun }; };
    fireEvent.change(screen.getByLabelText("text", { exact: true }), { target: { value: "修改后新发起" } });
    await user.click(screen.getByRole("button", { name: "运行" }));
    await screen.findByText("排队中");
    const requests = pathCalls("cowork/run-create");
    expect(requests).toHaveLength(2);
    expect(requests[0].key).not.toBe(requests[1].key);
  });

  it("allows edits after a definite server refusal and sends a fresh request", async () => {
    routes["cowork/run-create"] = () => ({ status: 422, code: "cowork.invalid", info: "input rejected" });
    setup(); const user = await fillParameters();
    await user.click(screen.getByRole("button", { name: "运行" }));
    await screen.findByRole("alert");
    expect((screen.getByLabelText("text", { exact: true }) as HTMLTextAreaElement).disabled).toBe(false);
    expect(screen.queryByRole("button", { name: "确认上次运行" })).toBeNull();
    routes["cowork/run-create"] = () => ({ data: currentRun });
    await user.click(screen.getByRole("button", { name: "运行" }));
    await screen.findByText("排队中");
    expect(pathCalls("cowork/run-create")[0].key).not.toBe(pathCalls("cowork/run-create")[1].key);
  });

  it("runs the saved draft with the trial endpoint", async () => {
    setup("flows/f1/run?trial=1");
    await screen.findByLabelText("draftOnly", { exact: true });
    const user = userEvent.setup();
    await user.type(screen.getByLabelText("draftOnly", { exact: true }), "草稿输入");
    await user.click(screen.getByRole("button", { name: "试运行" }));
    await screen.findByText("排队中");
    expect(pathCalls("cowork/run-trial")[0].body.inputs).toEqual({ draftOnly: "草稿输入" });
    expect(pathCalls("cowork/run-trial")[0].body).not.toHaveProperty("revision");
    expect(pathCalls("cowork/run-create")).toHaveLength(0);
    expect(pathCalls("cowork/revision-get")).toHaveLength(0);
  });

  it("cancels through the API and waits for the backend status", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    setup(); const user = await fillParameters();
    await user.click(screen.getByRole("button", { name: "运行" }));
    await screen.findByText("排队中");
    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(await screen.findByText("已取消")).toBeTruthy();
    expect(pathCalls("cowork/run-cancel")[0].body).toMatchObject({ runId: "r1" });
  });

  it("rejects cross-flow run URLs and keeps read failures recoverable", async () => {
    currentRun = { ...currentRun, definitionId: "other-flow" };
    setup("flows/f1/run?runId=r1");
    expect(await screen.findByText("这次运行不属于当前流程。")).toBeTruthy();
    expect(screen.queryByLabelText("原始数据", { selector: "pre" })).toBeNull();
  });

  it("submits keyboard triggers once and ignores ordinary Enter", async () => {
    setup();
    await fillParameters();
    const input = screen.getByLabelText("text", { exact: true });
    fireEvent.change(input, { target: { value: "键盘输入" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(pathCalls("cowork/run-create")).toHaveLength(0);
    fireEvent.keyDown(input, { key: "Enter", ctrlKey: true });
    fireEvent.keyDown(input, { key: "Enter", ctrlKey: true });
    await screen.findByText("排队中");
    expect(pathCalls("cowork/run-create")).toHaveLength(1);
  });

  it("renders failed backend results without navigation or a dialog", async () => {
    currentRun = { ...run("failed"), failure: "node_failed:s1", nodes: [{ id: "s1", status: "failed", error: "上游服务不可用" }] as CoworkRun["nodes"] };
    setup("flows/f1/run?runId=r1");
    expect(await screen.findByText(/分诊.*上游服务不可用/)).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByLabelText("location").textContent).toBe("/w/w1/agents/flows/f1/run?runId=r1");
  });
});
