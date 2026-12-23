import { SEED_FLOWS } from "./test/mock-seed";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { CoworkRun } from "../../api/generated/models";
import { HTTPClientError } from "../http-api";
import { FusionApiError, fusionError, HttpFusionAgentsApi, refusalIssues } from "./http-api";
import { fromDefinition } from "./kernel-mapping";
import type { KernelDefinition, KernelNode } from "./kernel-mapping";
import { displayTime } from "./time";

interface Call { method: string; path: string; query: URLSearchParams; body: Record<string, unknown> | null; headers: Record<string, string> }
type Reply = { status?: number; code?: string; info?: string; data?: unknown; total?: number };
type Handler = (call: Call) => Reply | Promise<Reply>;

const WS = "ws-1";
const node = (id: string, name: string): KernelNode => ({
  id, name, task: "做事", inputs: [], outputs: [], agentRef: { assetId: "hub-agent", releaseId: "hub-release", version: "1.0.0", digest: "a".repeat(64) }, model: "apigo::claude-sonnet-5", modelMode: "fixed", timeout: "20m", retries: "0", environment: [],
});
const definition = (id: string, patch: Partial<KernelDefinition> = {}): KernelDefinition => ({
  id, workspaceId: WS, name: `编排 ${id}`, description: "", revision: 2, executionClass: "job", activation: "manual",
  workGraph: { workNodes: [node("s1", "巡检")], edges: [] }, updatedAt: "2026-10-07T01:00:00Z", paused: false, ...patch,
});
const run = (id: string, patch: Partial<CoworkRun> = {}): CoworkRun => ({
  id, workspaceId: WS, definitionId: "f1", revision: 2, digest: "d", status: "succeeded", inputs: {}, createdBy: "u1",
  createdAt: "2026-10-07T01:00:00Z", updatedAt: "2026-10-07T01:00:00Z",
  nodes: [{ id: "s1", status: "succeeded", output: { result: "完成" }, attempts: [] } as unknown as CoworkRun["nodes"][number]], ...patch,
});

let calls: Call[] = [];
let routes: Record<string, Handler> = {};

function serve(table: Record<string, Handler | Reply["data"]>) {
  routes = Object.fromEntries(Object.entries({ "/api/v1/environment-config/environments/details": [], ...table }).map(([path, value]) => [path, typeof value === "function" ? value as Handler : () => ({ data: value })]));
}

beforeEach(() => {
  calls = [];
  vi.stubGlobal("fetch", vi.fn(async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, "http://console.test");
    const call: Call = { method: init.method ?? "GET", path: url.pathname, query: url.searchParams, body: init.body ? JSON.parse(String(init.body)) : null, headers: (init.headers ?? {}) as Record<string, string> };
    calls.push(call);
    const handler = routes[url.pathname];
    const reply = handler ? await handler(call) : { status: 404, code: "test.missing", info: url.pathname };
    const status = reply.status ?? 200;
    const total = reply.total ?? (Array.isArray(reply.data) ? reply.data.length : undefined);
    return new Response(JSON.stringify({ code: reply.code ?? "ok", info: reply.info ?? "", data: reply.data === undefined ? {} : reply.data, total }), { status });
  }));
});
afterEach(() => vi.unstubAllGlobals());

const callTo = (path: string) => calls.find((c) => c.path === `/api/v1/${path}`)!;
const api = () => new HttpFusionAgentsApi(WS);

describe("HttpFusionAgentsApi flows", () => {
  it("lists flows from the flow summary with one request", async () => {
    const at = "2026-10-07T01:00:00Z";
    serve({
      "/api/v1/cowork/flow-summary-list": [
        { id: "f1", name: "编排 f1", description: "", paused: true, draftRevision: 3, updatedAt: at, trigger: { kind: "schedule", cron: "30 7 * * 1", timezone: "UTC" }, publishedRevision: 2, publishedAt: at, lastRun: { id: "new", status: "canceling", createdAt: at } },
        { id: "f2", name: "编排 f2", description: "", paused: false, draftRevision: 2, trigger: null, publishedRevision: null, publishedAt: null, lastRun: null },
      ],
    });
    const flows = await api().listFlows();
    expect(flows.map((f) => [f.id, f.state, f.changed, f.publishedRevision, f.lastRun, f.trigger])).toEqual([
      ["f1", "paused", true, 2, { id: "new", status: "running" }, expect.objectContaining({ kind: "schedule", frequency: "weekly", days: [1], time: "07:30", timezone: "UTC" })],
      ["f2", "draft", false, null, null, { kind: "manual" }],
    ]);
    expect(flows[1].updatedAt).toBe("");
    expect(calls.map((c) => c.path)).toEqual(["/api/v1/cowork/flow-summary-list"]);
    expect(callTo("cowork/flow-summary-list").query.get("workspaceId")).toBe(WS);
  });

  it("saves drafts in order with the latest revision and keeps the paused state", async () => {
    let revision = 2;
    serve({
      "/api/v1/cowork/definition-get": definition("f1", { paused: true, publishedRevision: 2 }),
      "/api/v1/cowork/definition-save": ({ body }: Call) => ({ data: { ...(body!.definition as object), revision: ++revision, paused: true, publishedRevision: 2 } }),
    });
    const client = api();
    const flow = await client.getFlow("f1");
    expect(calls.map((c) => c.path)).toEqual(["/api/v1/cowork/definition-get"]);
    expect([flow.state, flow.publishedRevision]).toEqual(["paused", 2]);
    const [first, second] = await Promise.all([client.saveFlow({ ...flow, name: "一" }), client.saveFlow({ ...flow, name: "二" })]);
    const saves = calls.filter((c) => c.path.endsWith("definition-save"));
    expect(saves.map((c) => c.body!.expectedRevision)).toEqual([2, 3]);
    expect(saves[0].body).toMatchObject({ workspaceId: WS, definition: { id: "f1", name: "一", revision: 2 } });
    expect(saves[0].headers["Idempotency-Key"]).toBeTruthy();
    expect([first.draftRevision, second.draftRevision, second.state, second.changed]).toEqual([3, 4, "paused", true]);
  });

  it("queues final saves behind in-flight draft saves and uses their acknowledged revision", async () => {
    let release!: () => void;
    const pending = new Promise<void>(resolve => { release = resolve; });
    let revision = 2;
    let runtimeRevision = 2;
    serve({
      "/api/v1/cowork/definition-save": async ({ body }: Call) => {
        if (body!.draftOnly) await pending;
        expect(body!.expectedRevision).toBe(revision);
        revision += 1;
        if (!body!.draftOnly) runtimeRevision = revision;
        return { data: { ...(body!.definition as object), revision, publishedRevision: runtimeRevision } };
      },
    });
    const client = api();
    const flow = fromDefinition(definition("f1", { publishedRevision: 2 }));
    const background = client.saveFlow({ ...flow, name: "编辑中" }, { draftOnly: true });
    await vi.waitFor(() => expect(calls).toHaveLength(1));
    const final = client.saveFlow({ ...flow, name: "完整保存" }, { draftOnly: false });
    await Promise.resolve();
    expect(calls).toHaveLength(1);
    release();
    const [draft, saved] = await Promise.all([background, final]);
    expect(draft).toMatchObject({ draftRevision: 3, publishedRevision: 2, changed: true });
    expect(saved).toMatchObject({ name: "完整保存", draftRevision: 4, publishedRevision: 4, changed: false });
    expect(calls.map(call => [call.body!.draftOnly, call.body!.expectedRevision])).toEqual([[true, 2], [false, 3]]);
  });

  it("takes the paused state and the published revision from the save reply", async () => {
    serve({ "/api/v1/cowork/definition-save": ({ body }: Call) => ({ data: { ...(body!.definition as object), revision: 6, paused: false, publishedRevision: 5 } }) });
    const flow = fromDefinition(definition("f1", { revision: 4, paused: true, publishedRevision: 3 }));
    const saved = await api().saveFlow(flow);
    expect([saved.state, saved.publishedRevision, saved.changed]).toEqual(["active", 5, true]);
    serve({ "/api/v1/cowork/definition-save": ({ body }: Call) => ({ data: { ...(body!.definition as object), revision: 7 } }) });
    expect(await api().saveFlow(flow)).toMatchObject({ state: "paused", publishedRevision: 3 });
  });

  it("creates and duplicates flows with a saved first revision", async () => {
    serve({
      "/api/v1/environment-config/environments": [{ id: "env-a", workspaceId: WS, name: "开发", revision: 1, createdAt: "", updatedAt: "" }],
      "/api/v1/environment-config/platform-values": [],
      "/api/v1/environment-config/environments/used-by": [],
      "/api/v1/cowork/model-list": [{ key: "apigo::claude-sonnet-5", modelId: "claude-sonnet-5", pricingKnown: true }],
      "/api/v1/cowork/definition-save": ({ body }: Call) => body!.draftOnly === true ? { data: { ...(body!.definition as object), revision: 1, publishedRevision: null } } : { status: 400, code: "cowork.invalid", info: "Incomplete final save" },
      "/api/v1/cowork/definition-get": ({ query }: Call) => {
        const source = definition("f1", { publishedRevision: 2 });
        const candidate = { ...source, authoringVersion: 2 as const, workGraph: { ...source.workGraph, workNodes: source.workGraph.workNodes.map(({ agentRef: _ref, model: _model, ...node }) => node) } };
        return { data: query.get("conversionPreview") ? { ...source, conversionPreview: { sourceRevision: source.revision, sourceDigest: "source", candidate } } : source };
      },
    });
    const client = api();
    const listener = vi.fn();
    client.subscribe(listener);
    const created = await client.createFlow();
    expect(created).toMatchObject({ name: "未命名流程", environmentId: "", authoringVersion: 2, state: "draft", draftRevision: 1 });
    expect(created.steps[0].agentRef).toBeUndefined();
    expect(callTo("cowork/definition-save").body!.definition).not.toHaveProperty("workGraph.workNodes.0.agentRef");
    expect(callTo("cowork/definition-save").body!.definition).not.toHaveProperty("workGraph.workNodes.0.model");
    expect(created.policy.budgetUsd).toBe(0);
    expect(callTo("cowork/definition-save").body!.expectedRevision).toBe(0);
    const copy = await client.duplicateFlow("f1");
    expect(copy).toMatchObject({ name: "编排 f1 副本", state: "draft", publishedRevision: null });
    expect(copy.id).not.toBe("f1");
    expect(copy.authoringVersion).toBe(2);
    expect(copy.steps[0].managedAgentRef).toBeUndefined();
    expect(calls.filter(call => call.path.endsWith("definition-save")).at(-1)?.body).not.toHaveProperty("conversionSourceDigest");
    expect(calls.filter(call => call.path.endsWith("definition-save")).map(call => call.body!.draftOnly)).toEqual([true, true]);
    expect(listener).toHaveBeenCalledTimes(2);
  });

  it("preserves the conversion preflight digest and uses a stable key when restoring a revision", async () => {
    const source = definition("f1", { publishedRevision: 2 });
    const candidate = { ...source, authoringVersion: 2 as const };
    serve({
      "/api/v1/cowork/definition-get": {
        ...source,
        conversionPreview: { sourceRevision: 2, sourceDigest: "sha256:source", candidate, reviewNodes: ["s1"] },
      },
      "/api/v1/cowork/definition-save": ({ body }: Call) => ({ data: { ...(body!.definition as object), revision: 3 } }),
      "/api/v1/cowork/definition-publish": { definition: { ...source, revision: 4 } },
    });
    const client = api();
    const preview = await client.getConversionPreview("f1");
    expect(Object.fromEntries(callTo("cowork/definition-get").query)).toMatchObject({ workspaceId: WS, definitionId: "f1", conversionPreview: "true" });
    expect(preview).toMatchObject({ sourceRevision: 2, reviewNodes: ["s1"] });
    await client.saveFlow(preview.candidate, { draftOnly: true });
    expect(callTo("cowork/definition-save").body).toMatchObject({ draftOnly: true, expectedRevision: 2, conversionSourceDigest: "sha256:source" });
    const restored = await client.restoreFlowRevision("f1", 1, 3, "same-restore-request");
    expect(restored.publishedRevision).toBe(4);
    expect(callTo("cowork/definition-publish").body).toEqual({ workspaceId: WS, definitionId: "f1", expectedRevision: 3, restoreRevision: 1 });
    expect(callTo("cowork/definition-publish").headers["Idempotency-Key"]).toBe("same-restore-request");
  });

  it.each([true, false])("creates a V2 draft without overriding the eventual Agent environment (available environment: %s)", async available => {
    const owned = { id: "env-owned", workspaceId: WS, name: "本工作区", revision: 1 };
    serve({
      "/api/v1/environment-config/environments": [
        { id: "default", name: "默认", revision: 1 },
        { id: "foreign", workspaceId: "other", name: "其他工作区", revision: 1 },
        ...(available ? [owned] : []),
      ],
      "/api/v1/cowork/definition-save": ({ body }: Call) => ({ data: { ...(body!.definition as object), revision: 1 } }),
    });
    const client = api();
    const created = await client.createFlow();
    expect(created.environmentId).toBe("");
    const payload = callTo("cowork/definition-save").body!;
    expect(payload.draftOnly).toBe(true);
    expect((payload.definition as KernelDefinition).environmentId).toBeUndefined();
    expect((await client.listEnvironments()).map(env => env.id)).toContain("default");
  });

  it("creates a flow without a default model when the model list is unavailable", async () => {
    serve({
      "/api/v1/environment-config/environments": [{ id: "env-a", workspaceId: WS, name: "开发", revision: 1, createdAt: "", updatedAt: "" }],
      "/api/v1/cowork/model-list": () => ({ status: 503, code: "cowork.unavailable", info: "worker unavailable" }),
      "/api/v1/cowork/definition-save": ({ body }: Call) => ({ data: { ...(body!.definition as object), revision: 1 } }),
    });
    const created = await api().createFlow();
    expect(created).toMatchObject({ environmentId: "", authoringVersion: 2, state: "draft", draftRevision: 1 });
    expect(created.steps[0].model).toBe("");
    expect(callTo("cowork/definition-save")).toBeDefined();
  });

  it("publishes with the draft revision and pauses, resumes and deletes with idempotency keys", async () => {
    serve({
      "/api/v1/cowork/definition-get": definition("f1", { revision: 4, publishedRevision: 4 }),
      "/api/v1/cowork/definition-publish": { definition: definition("f1", { revision: 4 }) },
      "/api/v1/cowork/definition-pause": definition("f1", { revision: 4, paused: true, publishedRevision: 4 }), "/api/v1/cowork/definition-resume": definition("f1", { revision: 4, publishedRevision: 4 }),
      "/api/v1/cowork/definition-delete": { deleted: true },
    });
    const client = api();
    const listener = vi.fn();
    client.subscribe(listener);
    expect(await client.transitionFlow("f1", "publish")).toBeNull();
    expect(callTo("cowork/definition-publish").body).toEqual({ workspaceId: WS, definitionId: "f1", expectedRevision: 4 });
    const paused = await client.transitionFlow("f1", "pause");
    const resumed = await client.transitionFlow("f1", "resume");
    expect([paused?.state, resumed?.state, resumed?.publishedRevision]).toEqual(["paused", "active", 4]);
    await client.deleteFlow("f1");
    for (const path of ["definition-publish", "definition-pause", "definition-resume", "definition-delete"]) {
      const call = callTo(`cowork/${path}`);
      expect([call.method, call.body!.definitionId, Boolean(call.headers["Idempotency-Key"])]).toEqual(["POST", "f1", true]);
    }
    expect(listener.mock.calls.map(([change]) => change)).toEqual([
      { keys: ["flows", "flow", "definition"], flow: undefined, stale: ["environments"] }, { keys: ["flows", "flow", "definition"], flow: paused, stale: ["environments"] },
      { keys: ["flows", "flow", "definition"], flow: resumed, stale: ["environments"] }, { keys: ["flows", "flow", "definition"], removedFlowId: "f1", stale: ["environments"] },
    ]);
  });

  it("publishes a known flow with one request and derives the published flow", async () => {
    let revision = 4;
    serve({
      "/api/v1/cowork/definition-get": definition("f1", { revision: 4, publishedRevision: 2 }),
      "/api/v1/cowork/definition-save": ({ body }: Call) => ({ data: { ...(body!.definition as object), revision: ++revision } }),
      "/api/v1/cowork/definition-publish": ({ body }: Call) => ({ data: { definition: definition("f1", { revision: body!.expectedRevision as number }) } }),
      "/api/v1/cowork/definition-pause": {},
    });
    const client = api();
    const flow = await client.getFlow("f1");
    calls = [];
    const listener = vi.fn();
    client.subscribe(listener);
    const saved = await client.saveFlow({ ...flow, name: "改名" });
    const published = await client.transitionFlow("f1", "publish", { ...saved, draftRevision: 3 });
    expect(calls.map((c) => c.path)).toEqual(["/api/v1/cowork/definition-save", "/api/v1/cowork/definition-publish"]);
    expect(callTo("cowork/definition-publish").body!.expectedRevision).toBe(5);
    expect(published).toMatchObject({ name: "改名", state: "active", changed: false, draftRevision: 5, publishedRevision: 5 });
    expect(listener.mock.calls.at(-1)![0]).toEqual({ keys: ["flows", "flow", "definition"], flow: published, stale: ["environments"] });
    const paused = await client.transitionFlow("f1", "pause", published!);
    expect(paused).toMatchObject({ state: "paused", publishedRevision: 5 });
    expect(calls.map((c) => c.path).at(-1)).toBe("/api/v1/cowork/definition-pause");
  });

  it("maps publish refusals to issues", () => {
    const t = (key: string, values?: Record<string, unknown>) => `${key}${values ? JSON.stringify(values) : ""}`;
    const invalid = fusionError(new HTTPClientError(400, "cowork.invalid", "Cowork run admission refused: deliver_target_invalid oc_x"));
    expect(refusalIssues(invalid, t as never)).toEqual([{ field: "deliverTo", message: expect.any(String) }]);
    expect(refusalIssues(fusionError(new HTTPClientError(400, "cowork.invalid", "bad graph")), t as never)).toEqual([{ message: "bad graph" }]);
    const refused = fusionError(new HTTPClientError(400, "capability.legacy_reference", "x", { nodeId: "s2", detail: "old@1" }));
    expect(refusalIssues(refused, t as never)).toEqual([{ stepId: "s2", message: expect.stringContaining("agents.steps.errorLegacy") }]);
    expect(refusalIssues(fusionError(new HTTPClientError(409, "cowork.conflict", "x")), t as never)).toBeNull();
    expect(refusalIssues(new Error("network"), t as never)).toBeNull();
  });

  it("names the step in capability errors on publish and run", async () => {
    const refusal = (code: string, detail = "skill/abc@1.0.0") => ({ status: 400, code, info: "refused", data: { code, nodeId: "s1", detail } });
    serve({
      "/api/v1/cowork/definition-get": definition("f1", { revision: 4, publishedRevision: 4 }),
      "/api/v1/cowork/definition-publish": () => refusal("capability.unresolved"),
      "/api/v1/cowork/run-trial": () => refusal("capability.legacy_reference", "old@1.0.0"),
    });
    const client = api();
    const published = await client.transitionFlow("f1", "publish").catch((e: unknown) => e) as FusionApiError;
    expect(published.code).toBe("capability.unresolved");
    expect(published.message).toBe("步骤“巡检”的能力版本不可用（skill/abc@1.0.0），请检查 Agent 配置");
    expect(published.messageKey).toBe("agents.steps.errorUnresolved");
    const trial = await client.requestRun({ flowId: "f1", inputs: {}, trial: true, idempotencyKey: "k" }).catch((e: unknown) => e) as FusionApiError;
    expect(trial.message).toBe("步骤“巡检”用了旧版能力（old@1.0.0），重新选一次");
  });


});

describe("HttpFusionAgentsApi connector events", () => {
  it("reads workspace readiness metadata and keeps unavailable sources disabled", async () => {
    const sources = [
      { id: "jira-site", name: "Jira Site", provider: "jira", ready: false, reason: "not_configured" },
      { id: "github-com", name: "GitHub", provider: "github", ready: true },
      { id: "github-off", name: "GitHub Off", provider: "github", ready: false, reason: "disabled" },
      { id: "linear-com", name: "Linear Workspace", provider: "linear", ready: true },
    ];
    serve({ "/api/v1/connector-events/connectors": { connectors: sources } });
    expect(await api().listEventConnectors()).toEqual([sources[1], sources[2], sources[3], sources[0]]);
    expect(callTo("connector-events/connectors").query.get("workspaceId")).toBe(WS);
    expect(calls).toHaveLength(1);
  });

  it("fails closed when readiness cannot be read without requesting secrets", async () => {
    serve({ "/api/v1/connector-events/connectors": { status: 503, code: "cowork.unavailable", info: "unavailable", data: null } });
    await expect(api().listEventConnectors()).rejects.toThrow();
    expect(calls).toHaveLength(1);
    expect(calls[0].path).toBe("/api/v1/connector-events/connectors");
  });

  it("reads the event catalog from the response envelope", async () => {
    const catalog = { providers: [{ provider: "github", events: [{ type: "github.push", description: "推送", fields: [{ name: "repository", type: "string", description: "仓库" }] }] }] };
    serve({ "/api/v1/connector-events/catalog": catalog });
    expect(await api().getConnectorEventCatalog()).toEqual(catalog);
  });
});

describe("HttpFusionAgentsApi runs and waits", () => {
  it("reads the published Prompt parameters and preserves text inputs when replaying a run", async () => {
    const inputs = { priority: "0", urgent: "false", context: '{"nested":["a","b"]}' };
    const fields = Object.keys(inputs).map((name) => ({ name, type: "string" as const, required: false, source: `task:${name}` }));
    const frozen = definition("f1", { name: "冻结版本", revision: 7, workGraph: { workNodes: [{ ...node("s1", "分诊"), task: "处理 {{{input.priority}}} {{{input.urgent}}} {{{input.context}}}", inputs: fields }], edges: [] } });
    serve({
      "/api/v1/cowork/revision-get": { definition: frozen },
      "/api/v1/cowork/run-get": run("r-old", { revision: 7, inputs }),
      "/api/v1/cowork/run-create": run("r-new", { revision: 7, inputs }),
    });
    const client = api();
    expect(await client.getFlow("f1", 7)).toMatchObject({ name: "冻结版本", draftRevision: 7, publishedRevision: 7, changed: false, steps: [{ inputs: fields }] });
    expect(callTo("cowork/revision-get").query.get("revision")).toBe("7");
    const previous = await client.getRun("r-old");
    expect(previous.inputs).toEqual(inputs);
    await client.requestRun({ flowId: "f1", inputs: previous.inputs, trial: false, revision: 7, idempotencyKey: "replay" });
    expect(callTo("cowork/run-create").body?.inputs).toEqual(inputs);
    expect(calls.some((call) => call.path.endsWith("definition-get"))).toBe(false);
  });

  it("starts manual runs on the published revision and trial runs on the draft", async () => {
    serve({
      "/api/v1/cowork/definition-get": ({ query }: Call) => ({ data: definition(query.get("definitionId")!, { publishedRevision: query.get("definitionId") === "f1" ? 3 : null }) }),
      "/api/v1/cowork/run-create": run("r-manual"), "/api/v1/cowork/run-trial": run("r-trial"),
    });
    const client = api();
    expect(await client.requestRun({ flowId: "f1", inputs: { text: "x" }, trial: false, idempotencyKey: "k1" })).toEqual({ runId: "r-manual" });
    expect(await client.requestRun({ flowId: "f1", inputs: {}, trial: true, idempotencyKey: "k2" })).toEqual({ runId: "r-trial" });
    const manual = callTo("cowork/run-create");
    expect([manual.body, manual.headers["Idempotency-Key"]]).toEqual([{ workspaceId: WS, definitionId: "f1", revision: 3, inputs: { text: "x" } }, "k1"]);
    const trial = callTo("cowork/run-trial");
    expect([trial.body, trial.headers["Idempotency-Key"]]).toEqual([{ workspaceId: WS, definitionId: "f1", inputs: {} }, "k2"]);
    await expect(client.requestRun({ flowId: "f2", inputs: {}, trial: false, idempotencyKey: "k3" })).rejects.toThrow("流程还没发布");
    expect(calls.some((c) => c.path.endsWith("flow-catalog"))).toBe(false);
  });

  it("forwards optional scope payload on cowork/run-trial", async () => {
    serve({ "/api/v1/cowork/run-trial": run("r-scoped") });
    const client = api();
    expect(await client.requestRun({ flowId: "f1", inputs: { window: "24h" }, trial: true, scope: { targetNodeId: "s2", includeUpstream: false, upstreamOutputs: { s1: '{"ok":true}' } }, idempotencyKey: "k2-scoped" })).toEqual({ runId: "r-scoped" });
    expect(callTo("cowork/run-trial").body).toEqual({
      workspaceId: WS,
      definitionId: "f1",
      inputs: { window: "24h" },
      scope: { targetNodeId: "s2", includeUpstream: false, upstreamOutputs: { s1: '{"ok":true}' } },
    });
  });

  it("filters scoped trial flowSteps and projected steps to executed nodes", async () => {
    const def = definition("f-multi", {
      workGraph: {
        workNodes: [node("s1", "收集"), node("s2", "分析"), node("s3", "摘要")],
        edges: [{ source: "s1", target: "s2" }, { source: "s2", target: "s3" }],
      },
    });
    serve({
      "/api/v1/cowork/definition-get": def,
      "/api/v1/cowork/run-get": run("r-scoped", {
        definitionId: "f-multi",
        trial: true,
        status: "succeeded",
        nodes: [{ id: "s2", status: "succeeded", attempt: 1, output: { result: "step2 done" } }],
      }),
    });
    const detail = await api().getRun("r-scoped");
    expect(detail.steps.map((s) => s.id)).toEqual(["s2"]);
    expect(detail.flowSteps.map((s) => s.id)).toEqual(["s2"]);
  });

  it("lists runs with the frozen flow name and the server conclusion and no definition read", async () => {
    serve({ "/api/v1/cowork/run-list": [
      run("b", { definitionId: "gone", definitionName: "旧名称", status: "failed", failure: "run_timeout", nodes: [], conclusion: null, activeMillis: 65000, usage: { inputTokens: 20, outputTokens: 10, costMicros: 500000, costKnown: true } }),
      run("a", { definitionName: "", nodes: [], trial: true, conclusion: null }),
      run("c", { definitionName: "编排 f1", nodes: [], conclusion: "完成" }),
    ] });
    const runs = await api().listRuns();
    expect(runs).toEqual([
      { id: "b", flowId: "gone", flowName: "旧名称", revision: 2, source: expect.any(String), trial: false, status: "failed", conclusion: expect.stringContaining("agents.runs.failure.timeout"), createdAt: displayTime("2026-10-07T01:00:00Z"), usage: { inputTokens: 20, outputTokens: 10, costMicros: 500000, costKnown: true }, activeMillis: 65000 },
      { id: "a", flowId: "f1", flowName: "f1", revision: 2, source: expect.stringContaining("agents.runs.source.trial"), trial: true, status: "succeeded", conclusion: expect.stringContaining("agents.runs.conclusion.succeeded"), createdAt: displayTime("2026-10-07T01:00:00Z"), usage: null, activeMillis: null },
      { id: "c", flowId: "f1", flowName: "编排 f1", revision: 2, source: expect.stringContaining("agents.runs.source.manual"), trial: false, status: "succeeded", conclusion: "完成", createdAt: displayTime("2026-10-07T01:00:00Z"), usage: null, activeMillis: null },
    ]);
    expect(calls.map((c) => c.path)).toEqual(["/api/v1/cowork/run-list"]);
  });

  it("projects a run with the frozen revision, the draft for trials and a name-only fallback", async () => {
    const runIds: Record<string, Partial<CoworkRun>> = { t: { trial: true }, x: { definitionId: "gone", definitionName: "旧名称" }, y: { definitionId: "gone" } };
    serve({
      "/api/v1/cowork/run-get": ({ query }: Call) => ({ data: run(query.get("runId")!, runIds[query.get("runId")!] ?? {}) }),
      "/api/v1/cowork/revision-get": ({ query }: Call) => (query.get("definitionId") === "gone" ? { status: 404, code: "cowork.not_found" } : { data: { definition: definition("f1", { name: "冻结版本" }) } }),
      "/api/v1/cowork/definition-get": ({ query }: Call) => ({ data: definition(query.get("definitionId")!, { name: "当前草稿" }) }),
    });
    const client = api();
    expect((await client.getRun("r")).flowName).toBe("冻结版本");
    expect(callTo("cowork/revision-get").query.get("revision")).toBe("2");
    expect((await client.getRun("t")).flowName).toBe("当前草稿");
    expect(callTo("cowork/definition-get").query.get("definitionId")).toBe("f1");
    expect((await client.getRun("x")).flowName).toBe("旧名称");
    expect((await client.getRun("y")).flowName).toBe("gone");
  });

  it("starts a manual run on the revision the caller knows without reading the catalog", async () => {
    serve({ "/api/v1/cowork/run-create": run("r-known") });
    const client = api();
    const listener = vi.fn();
    client.subscribe(listener);
    expect(await client.requestRun({ flowId: "f1", inputs: {}, trial: false, idempotencyKey: "k", revision: 7 })).toEqual({ runId: "r-known" });
    expect(listener).toHaveBeenCalledWith({ keys: ["runs", "run"], stale: ["flows"] });
    expect(calls.map((c) => c.path)).toEqual(["/api/v1/cowork/run-create"]);
    expect(callTo("cowork/run-create").body!.revision).toBe(7);
  });

  it("cancels runs and presigns artifact downloads", async () => {
    serve({ "/api/v1/cowork/run-cancel": { accepted: true }, "/api/v1/cowork/artifact-download": { url: "https://s3/x", expiresAt: "" } });
    const client = api();
    const listener = vi.fn();
    client.subscribe(listener);
    await client.cancelRun("r1");
    expect(listener).toHaveBeenCalledWith({ keys: ["runs", "run", "waits"], stale: ["flows"] });
    expect(callTo("cowork/run-cancel").body).toEqual({ workspaceId: WS, runId: "r1" });
    expect(await client.artifactDownloadUrl("r1", "s3://b/x")).toBe("https://s3/x");
    expect(Object.fromEntries(callTo("cowork/artifact-download").query)).toEqual({ workspaceId: WS, runId: "r1", uri: "s3://b/x" });
  });

  it("does not fetch or resolve removed approvals", async () => {
    serve({});
    const client = api();
    expect(await client.listWaits()).toEqual([]);
    await expect(client.resolveWait("r1:s1", { kind: "reject" })).rejects.toThrow();
    expect(calls).toEqual([]);
  });
});

describe("HttpFusionAgentsApi options", () => {
  it("lists models, active human members and bound groups", async () => {
    serve({
      "/api/v1/cowork/model-list": [{ key: "apigo::claude-sonnet-5", modelId: "claude-sonnet-5", pricingKnown: true }, { key: "raw", modelId: "", pricingKnown: false }],
      "/api/v1/workspace-access/member-directory": [
        { userId: "u1", displayName: "林舟", kind: "human", status: "active" },
        { userId: "u2", displayName: "", kind: "human", status: "active" },
        { userId: "u3", displayName: "停用", kind: "human", status: "suspended" },
        { userId: "bot", displayName: "助手", kind: "service", status: "active" },
      ],
      "/api/v1/lark/chat-binding-list": [{ externalChatId: "oc_1", chatType: "group", enabled: true }, { externalChatId: "oc_2", chatType: "group", enabled: false }, { externalChatId: "ou_1", chatType: "direct", enabled: true }],
    });
    const client = api();
    expect(await client.listMembers()).toEqual([{ id: "u1", name: "林舟" }, { id: "u2", name: "u2" }]);
    expect(calls.find((call) => call.path === "/api/v1/workspace-access/member-directory")?.query.get("workspaceId")).toBe(WS);
    expect(calls.some((call) => call.path === "/api/v1/workspace-access/get")).toBe(false);
    expect(await client.listGroups()).toEqual([{ chatId: "oc_1", name: "oc_1" }]);
    serve({
      "/api/v1/lark/delivery-target-list": [
        { kind: "group", label: "oc_1", externalChatId: "oc_1" },
        { kind: "direct", label: "我和机器人的私聊", externalChatId: "oc_me" },
        { kind: "user", label: "林舟", externalUserId: "ou_lin" },
        { kind: "platformDirect", label: "平台 IM 私聊", platformBotId: "platform-bot-current", externalUserId: "ou_me" },
        { kind: "user", label: "ou_raw", externalUserId: "ou_raw" },
        { kind: "user", label: "", externalUserId: "ou_empty" },
      ],
    });
    expect(await client.listDeliveryTargets()).toEqual([
      { kind: "group", label: "oc_1", value: "oc_1" },
      { kind: "direct", label: "我和机器人的私聊", value: "oc_me" },
      { kind: "user", label: "林舟", value: "user:ou_lin" },
      { kind: "platformDirect", label: "平台 IM 私聊", value: "platform:platform-bot-current:ou_me" },
    ]);
  });

  it("lists no members when the member directory is null", async () => {
    serve({ "/api/v1/workspace-access/member-directory": null });
    expect(await api().listMembers()).toEqual([]);
  });
});

describe("fusionError", () => {
  it("maps server codes to translated messages and keeps other errors", () => {
    const inUse = fusionError(new HTTPClientError(409, "cowork.flow_in_use", "in use", { code: "flow_in_use" }));
    expect(inUse).toBeInstanceOf(FusionApiError);
    expect((inUse as Error).message).toBe("还有运行没结束，结束后再删除");
    expect((inUse as FusionApiError).messageKey).toBe("agents.ui.error.flowActive");
    expect((fusionError(new HTTPClientError(409, "cowork.flow_active", "active")) as Error).message).toBe("还有运行没结束，结束后再删除");
    expect((fusionError(new HTTPClientError(409, "cowork.conflict", "x")) as Error).message).toBe("流程刚被改过，刷新后再试");
    const invalid = fusionError(new HTTPClientError(400, "cowork.invalid", "bad graph")) as FusionApiError;
    expect([invalid.code, invalid.reason, invalid.message]).toEqual(["cowork.invalid", "bad graph", "请求没有通过：bad graph"]);
    const refused = fusionError(new HTTPClientError(400, "capability.legacy_reference", "x", { code: "capability.legacy_reference", nodeId: "s2" })) as FusionApiError;
    expect([refused.code, refused.nodeId]).toEqual(["capability.legacy_reference", "s2"]);
    const plain = new Error("network");
    expect(fusionError(plain)).toBe(plain);
  });

  it("maps errors from the flow read", async () => {
    serve({ "/api/v1/cowork/definition-get": () => ({ status: 403, code: "cowork.forbidden" }) });
    await expect(api().getFlow("f1")).rejects.toThrow("你没有权限做这件事");
  });
});
