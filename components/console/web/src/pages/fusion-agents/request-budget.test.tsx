import { HUB_ASSET } from "../../lib/fusion-agents/test/hub-fixture";
// @vitest-environment jsdom
// 每条操作路径的请求预算：打开页面、写入和每分钟轮询分别发出多少个请求。fetch 被替换，只统计请求路径。

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { CoworkRun } from "../../api/generated/models";
import { HttpFusionAgentsApi } from "../../lib/fusion-agents/http-api";
import type { KernelDefinition, KernelNode } from "../../lib/fusion-agents/kernel-mapping";
import { agentsReadCache } from "../../lib/fusion-agents/queries";
import { FusionAgentsRoutes } from "./routes";

beforeAll(async () => {
  await Promise.all([import("./flows-page"), import("./flow-editor-page"), import("./flow-run-page"), import("./run-pages"), import("./environments-page")]);
}, 30_000);

// 头像动画用 setInterval，推进一分钟时会触发上千次。请求预算与它无关。
vi.mock("../../components/agent-avatar", () => ({ AssistantAvatar: () => null }));

interface Call {
  method: string;
  path: string;
  query: string;
  body: Record<string, unknown> | null;
}
type Handler = (call: Call) => unknown;

const WS = "w1";
const AT = "2026-10-07T01:00:00Z";
const node: KernelNode = {
  id: "s1",
  name: "巡检",
  task: "做事",
  inputs: [],
  outputs: [],
  agentRef: { assetId: "hub-agent", releaseId: "hub-release", version: "1.0.0", digest: "a".repeat(64) },
  model: "m1",
  modelMode: "fixed",
  timeout: "20m",
  retries: "0",
  environment: [],
};
const definition = (patch: Partial<KernelDefinition> = {}): KernelDefinition => ({
  id: "f1",
  workspaceId: WS,
  name: "编排 f1",
  description: "",
  revision: 2,
  executionClass: "job",
  activation: "manual",
  environmentId: "env-a",
  workGraph: { workNodes: [node], edges: [] },
  updatedAt: AT,
  paused: false,
  publishedRevision: 2,
  ...patch,
});
const run = (status: string, patch: Partial<CoworkRun> = {}): CoworkRun =>
  ({
    id: "r1",
    workspaceId: WS,
    definitionId: "f1",
    definitionName: "编排 f1",
    revision: 2,
    digest: "d",
    status,
    inputs: {},
    createdBy: "u1",
    createdAt: AT,
    updatedAt: AT,
    nodes: [],
    ...patch,
  }) as CoworkRun;
const tokenVariable = {
  key: "TOKEN",
  binding: { kind: "literal" },
  secret: true,
  revision: 3,
  configured: true,
  resolution: { status: "resolved", secret: true, missingKeys: [] },
};
const wait = {
  id: "r1:s1",
  workspaceId: WS,
  runId: "r1",
  nodeId: "s1",
  definitionId: "f1",
  definitionName: "编排 f1",
  stepName: "巡检",
  approvers: ["u1"],
  status: "open",
  createdAt: AT,
};

let calls: Call[] = [];
let routes: Record<string, Handler> = {};

/** 旧的读取接口 definition-list 也应答：页面不再请求它时，断言能直接看出来。未登记的路径返回 404，但请求同样记入 calls。 */
function serve(patch: Record<string, unknown> = {}) {
  let revision = 2;
  const table: Record<string, unknown> = {
    "marketplace/asset-get": HUB_ASSET,
    "cowork/concurrency-get": { workspaceId: WS, workspaceLimit: 4, automationLimit: 4, revision: 0 },
    "cowork/flow-memory-list": { available: true, enabled: false, canEdit: true, items: [], nextCursor: "" },
    "notification-connections/usable": [],
    "enterprise-connector/connection-list": [],
    "environment-config/environments": [
      { id: "env-a", workspaceId: WS, name: "开发", revision: 1, createdAt: "", updatedAt: "", capabilities: [] },
    ],
    "environment-config/environments/details": [
      {
        environmentId: "env-a",
        variables: [tokenVariable],
        values: [{ key: "TOKEN", configured: true, revision: 3 }],
        users: [{ kind: "flow", id: "f1", name: "编排 f1" }],
      },
    ],
    "environment-config/variables": [tokenVariable],
    "environment-config/environments/save": {
      id: "env-a",
      workspaceId: WS,
      name: "开发",
      revision: 2,
      createdAt: "",
      updatedAt: "",
      capabilities: [],
    },
    "cowork/model-list": [{ key: "m1", modelId: "model-1", pricingKnown: true }],
    "agent-runtime/catalog": [],
    "model/list-available": [],
    "workspace-access/member-directory": [{ userId: "u1", displayName: "林舟", kind: "human", status: "active" }],
    "lark/chat-binding-list": [],
    "lark/delivery-target-list": [],
    "openapi-keys/list": [],
    "auth/me": { userId: "u1", displayName: "林舟", isAdmin: false, workspaceMemberships: [{ workspaceId: WS, role: "workspace_member" }] },
    "cowork/flow-summary-list": [
      {
        id: "f1",
        name: "编排 f1",
        description: "",
        paused: false,
        draftRevision: 2,
        updatedAt: AT,
        trigger: { kind: "schedule", cron: "0 9 * * *", timezone: "UTC" },
        publishedRevision: 2,
        publishedAt: AT,
        lastRun: null,
      },
    ],
    "cowork/definition-list": [definition()],
    "cowork/definition-get": definition({ revision: 3 }),
    "cowork/definition-save": ({ body }: Call) => ({
      ...(body!.definition as object),
      revision: ++revision,
      paused: false,
      publishedRevision: 2,
    }),
    "cowork/definition-publish": ({ body }: Call) => ({ definition: definition({ revision: body!.expectedRevision as number }) }),
    "cowork/run-create": run("running", { id: "r2" }),
    "cowork/run-get": run("running"),
    "cowork/run-tools": { items: [], availability: "partial", contentAllowed: false },
    "cowork/revision-get": { definition: definition() },
    "cowork/run-list": [],
    "cowork/wait-list": [],
    ...patch,
  };
  routes = Object.fromEntries(
    Object.entries(table).map(([path, value]) => [`/api/v1/${path}`, typeof value === "function" ? (value as Handler) : () => value]),
  );
}

beforeEach(() => {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init: RequestInit = {}) => {
      const url = new URL(input, "http://console.test");
      const call: Call = {
        method: init.method ?? "GET",
        path: url.pathname,
        query: url.search,
        body: init.body ? JSON.parse(String(init.body)) : null,
      };
      calls.push(call);
      const handler = routes[url.pathname] as Handler | undefined;
      const status = handler ? 200 : 404;
      return {
        ok: status < 400,
        status,
        headers: new Headers(),
        json: async () => ({ code: handler ? "ok" : "test.missing", info: "", data: handler?.(call) }),
      };
    }),
  );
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
        <Routes>
          <Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} />
          <Route path="/w/w1/inbox" element={<h1>统一待办</h1>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

/** 等待进行中的请求和它们引起的读取结束。 */
async function settle() {
  for (let i = 0; i < 3; i += 1)
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 20));
    });
}

/** 推进一分钟，按 1 秒一步，让各个间隔都按时触发。 */
async function oneMinute() {
  for (let second = 0; second < 60; second += 1) {
    await act(async () => {
      vi.advanceTimersByTime(1000);
    });
    await act(async () => {
      await Promise.resolve();
    });
  }
  await settle();
}

const paths = (from: Call[]) => from.map((c) => `${c.method} ${c.path.replace("/api/v1/", "")}`).sort();
const since = (start: number) => paths(calls.slice(start));

/** 统计页面打开后一分钟内的请求。 */
async function perMinute(path: string, text: string) {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", "Date"] });
  renderAt(path);
  expect(await screen.findByText(text)).toBeTruthy();
  await settle();
  const start = calls.length;
  await oneMinute();
  return since(start);
}

const times = (n: number, value: string) => Array.from({ length: n }, () => value);

describe("Fusion Agents request budget", () => {
  it("opens the flow list with the flow summary and the environment list", async () => {
    serve();
    renderAt("flows");
    expect(await screen.findByText("编排 f1")).toBeTruthy();
    // 启动方式取自流程摘要的 trigger，不读取定义。
    expect(screen.getByRole("columnheader", { name: "启动方式" })).toBeTruthy();
    expect(screen.getByRole("cell", { name: "每天 09:00 (UTC)" })).toBeTruthy();
    await settle();
    expect(paths(calls)).toEqual([
      "GET cowork/flow-summary-list",
      "GET environment-config/environments",
      "GET environment-config/environments/details",
    ]);
  });

  it("opens the run list with one request and shows the conclusion of the run list", async () => {
    serve({
      "cowork/run-list": [
        run("succeeded", { conclusion: "巡检完成，没有异常" }),
        run("failed", { id: "r2", failure: "run_timeout", conclusion: null }),
      ],
    });
    renderAt("runs");
    expect(await screen.findByText("巡检完成，没有异常")).toBeTruthy();
    expect(screen.getByText("等了太久，已停止。调高时间上限再试")).toBeTruthy();
    await settle();
    expect(paths(calls)).toEqual(["GET cowork/run-list"]);
  });

  it("opens the editor with one definition read and one memory read", async () => {
    serve();
    renderAt("flows/f1");
    expect(await screen.findByRole("button", { name: "保存并生效" })).toBeTruthy();
    expect(await screen.findByRole("switch", { name: "启用流程记忆" })).toBeTruthy();
    await settle();
    expect(paths(calls)).toEqual([
      "GET agent-runtime/catalog",
      "GET cowork/concurrency-get",
      "GET cowork/definition-get",
      "GET cowork/flow-memory-list",
      "GET environment-config/environments",
      "GET environment-config/environments/details",
      "GET git-connector/list-available",
      "GET lark/delivery-target-list",
      "GET marketplace/asset-get",
      "GET model/list-available",
      "GET notification-connections/usable",
      "GET user-git-credential/status",
    ]);
    await userEvent.setup().click(screen.getByRole("button", { name: "API 调用与令牌" }));
    await waitFor(() => expect(paths(calls)).toContain("GET openapi-keys/list"));
    await settle();
    expect(paths(calls)).toEqual([
      "GET agent-runtime/catalog",
      "GET auth/me",
      "GET cowork/concurrency-get",
      "GET cowork/definition-get",
      "GET cowork/flow-memory-list",
      "GET environment-config/environments",
      "GET environment-config/environments/details",
      "GET git-connector/list-available",
      "GET lark/delivery-target-list",
      "GET marketplace/asset-get",
      "GET model/list-available",
      "GET notification-connections/usable",
      "GET openapi-keys/list",
      "GET user-git-credential/status",
    ]);
  });

  it("opens a scheduled flow with one schedule preview and reads a changed cron once", async () => {
    serve({
      "cowork/definition-get": definition({
        revision: 3,
        activation: "event",
        trigger: { kind: "schedule", cron: "0 9 * * 1-5", timezone: "Asia/Shanghai" },
      }),
      "cowork/schedule-preview": () => ({ nextRuns: ["2026-10-12T09:00:00+08:00", "2026-10-13T09:00:00+08:00"] }),
    });
    const user = userEvent.setup();
    renderAt("flows/f1");
    const list = await screen.findByRole("list", { name: "接下来 5 次" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    await settle();
    const preview = calls.filter((c) => c.path.endsWith("cowork/schedule-preview"));
    expect(preview).toHaveLength(1);
    const query = new URLSearchParams(preview[0].query);
    expect([query.get("cron"), query.get("timezone"), query.get("count"), query.get("workspaceId")]).toEqual([
      "0 9 * * 1-5",
      "Asia/Shanghai",
      "5",
      WS,
    ]);
    const start = calls.length;
    await user.click(screen.getByRole("combobox", { name: "频率" }));
    await user.click(await screen.findByRole("option", { name: "每天" }));
    await waitFor(() => expect(since(start)).toContain("GET cowork/schedule-preview"));
    await settle();
    expect(since(start).filter((c) => c === "GET cowork/schedule-preview")).toHaveLength(1);
  });

  it("saves the runnable configuration with one save request", async () => {
    const { agentRef: _legacy, model: _model, modelMode: _mode, ...authored } = node;
    const managedAgentRef = { agentId: "ma-engineer", version: 1 };
    serve({
      "cowork/definition-get": definition({ authoringVersion: 2, workGraph: { workNodes: [{ ...authored, managedAgentRef }], edges: [] } }),
      "autopilot/published-agents": [{ ...managedAgentRef, name: "工程师", compatibility: "available", executionDigest: "digest" }],
    });
    const user = userEvent.setup();
    renderAt("flows/f1");
    const publish = await screen.findByRole("button", { name: "保存并生效" });
    await settle();
    const start = calls.length;
    await user.click(publish);
    await user.click(await screen.findByRole("button", { name: "确认覆盖并生效" }));
    await waitFor(() => expect(document.querySelector('[data-slot="page-meta"]')?.textContent).toMatch(/^运行已启用/));
    await settle();
    expect(since(start)).toEqual(["POST cowork/definition-save"]);
  });

  it("runs from the list and reads only the definition, pinned revision and run", async () => {
    serve();
    const user = userEvent.setup();
    renderAt("flows");
    await settle();
    const start = calls.length;
    await user.click(await screen.findByRole("button", { name: "运行 编排 f1" }));
    await user.click(await screen.findByRole("button", { name: "运行" }));
    await waitFor(() => expect(paths(calls)).toContain("GET cowork/run-get"));
    await settle();
    expect(since(start)).toEqual(["GET cowork/definition-get", "GET cowork/revision-get", "GET cowork/run-get", "POST cowork/run-create"]);
  });

  it("polls a running run every 4 seconds and reads its frozen revision once", async () => {
    serve();
    expect(await perMinute("runs/r1", "编排 f1")).toEqual([...times(15, "GET cowork/run-get"), ...times(15, "GET cowork/run-tools")]);
  });

  it("polls a legacy waiting run without approval requests", async () => {
    serve({ "cowork/run-get": run("waiting"), "cowork/wait-list": [wait] });
    expect(await perMinute("runs/r1", "编排 f1")).toEqual([...times(15, "GET cowork/run-get"), ...times(15, "GET cowork/run-tools")]);
  });

  it("polls a trial run without reading the definitions again", async () => {
    serve({ "cowork/run-get": run("running", { trial: true }), "cowork/definition-get": definition({ revision: 2 }) });
    expect(await perMinute("runs/r1", "编排 f1")).toEqual([...times(15, "GET cowork/run-get"), ...times(15, "GET cowork/run-tools")]);
  });

  it("stops polling a run after it ends", async () => {
    serve({ "cowork/run-get": run("succeeded") });
    expect(await perMinute("runs/r1", "编排 f1")).toEqual([]);
  });

  it("polls the run list every 4 seconds while a run is in progress", async () => {
    serve({ "cowork/run-list": [run("running")] });
    expect(await perMinute("runs", "r1")).toEqual(times(15, "GET cowork/run-list"));
  });

  it("polls the run list every 30 seconds when no run is in progress", async () => {
    serve({ "cowork/run-list": [run("succeeded")] });
    expect(await perMinute("runs", "r1")).toEqual(times(2, "GET cowork/run-list"));
  });

  it("does not poll removed Automation endpoints after the Inbox redirect", async () => {
    serve({ "cowork/wait-list": [wait] });
    expect(await perMinute("inbox", "统一待办")).toEqual([]);
    expect(paths(calls)).not.toContain("GET cowork/wait-list");
  });

  it("saves an environment and reads the list again", async () => {
    serve();
    const user = userEvent.setup();
    renderAt("environments");
    await user.click(await screen.findByRole("button", { name: "编辑 开发" }));
    await settle();
    const start = calls.length;
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await settle();
    expect(since(start)).toEqual([
      "GET environment-config/environments",
      "GET environment-config/environments/details",
      "GET environment-config/variables",
      "POST environment-config/environments/save",
    ]);
  });
});
