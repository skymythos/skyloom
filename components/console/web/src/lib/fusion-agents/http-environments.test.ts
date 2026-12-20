import { environmentVariableDrafts, newEnvironmentVariable } from "../environment-variable-draft";
import type { EnvironmentVariable } from "../environment-config-api";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { LogicalEnvironment } from "../environment-config-api";
import { HttpFusionAgentsApi } from "./http-api";
import {
  EnvironmentConflictError,
  EnvironmentInUseError,
  EnvironmentSaveIncompleteError,
  environmentError,
  runEnvironment,
} from "./http-environments";
import { displayTime } from "./time";

interface Call {
  method: string;
  path: string;
  query: URLSearchParams;
  body: Record<string, unknown> | null;
}
type Reply = { status?: number; code?: string; data?: unknown };

const WS = "ws-1";
const PREFIX = "/api/v1/environment-config";
const env = (id: string, patch: Partial<LogicalEnvironment> = {}): LogicalEnvironment => ({
  id,
  workspaceId: WS,
  name: `环境 ${id}`,
  revision: 2,
  createdAt: "",
  updatedAt: "",
  ...patch,
});
const SKILL_REF = "skill/11111111-1111-4111-8111-111111111111@0.3.0";
const skill = (ref: string) => ({ kind: "skill" as const, name: "summarize", ref, digest: "d" });

let calls: Call[] = [];
let routes: Record<string, (call: Call) => Reply> = {};

beforeEach(() => {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init: RequestInit = {}) => {
      const url = new URL(input, "http://console.test");
      const call: Call = {
        method: init.method ?? "GET",
        path: url.pathname.slice(PREFIX.length),
        query: url.searchParams,
        body: init.body ? JSON.parse(String(init.body)) : null,
      };
      calls.push(call);
      const reply = routes[call.path]?.(call) ?? { status: 404, code: "test.missing" };
      const status = reply.status ?? 200;
      return { ok: status < 400, status, json: async () => ({ code: reply.code ?? "ok", info: "", data: reply.data }) };
    }),
  );
});
afterEach(() => vi.unstubAllGlobals());

function serve(table: Record<string, unknown>) {
  routes = Object.fromEntries(
    Object.entries(table).map(([path, value]) => [
      path,
      typeof value === "function" ? (value as (call: Call) => Reply) : () => ({ data: value }),
    ]),
  );
}

const posts = (path: string) => calls.filter((c) => c.method === "POST" && c.path === path).map((c) => c.body);

describe("environment mapping", () => {
  it("maps environment_config.invalid to a general validation error rather than name/description too long", () => {
    const err = environmentError({ code: "environment_config.invalid" }) as Error;
    expect(err.message).not.toContain("太长");
    expect(err.message).toContain("校验未通过");
  });

  it("keeps configured values and lists every flow among the users", () => {
    const mapped = runEnvironment(
      env("dev", { description: "开发集群" }),
      [
        { key: "GITHUB_TOKEN", configured: true, revision: 3, updatedAt: "2026-10-07T08:30:12Z" },
        { key: "OLD", configured: false, revision: 0 },
        { key: "NO_TIME", configured: true, revision: 1 },
      ],
      [
        { kind: "flow", id: "f1", name: "巡检", stepIds: ["s1"] },
        { kind: "flow", id: "f2", name: "值班" },
      ],
    );
    expect(mapped).toEqual({
      id: "dev",
      name: "环境 dev",
      description: "开发集群",
      revision: 2,
      scope: "workspace",
      workspaceId: WS,
      assetValues: [],
      values: [
        { key: "GITHUB_TOKEN", updatedAt: displayTime("2026-10-07T08:30:12Z") },
        { key: "NO_TIME", updatedAt: "" },
      ],
      usedBy: [
        { flowId: "f1", flowName: "巡检", valueKeys: [], capabilities: [] },
        { flowId: "f2", flowName: "值班", valueKeys: [], capabilities: [] },
      ],
    });
  });

  it("keeps workspace ownership and legacy platform scope for row authorization", () => {
    expect(runEnvironment(env("shared", { workspaceId: "source" }), [], [])).toMatchObject({ workspaceId: "source", scope: "workspace" });
    expect(runEnvironment(env("legacy", { workspaceId: undefined }), [], [])).toMatchObject({ workspaceId: undefined, scope: "platform" });
  });

  it("maps server codes and keeps other errors", () => {
    expect(environmentError({ code: "environment_config.revision_conflict" })).toBeInstanceOf(EnvironmentConflictError);
    const users = environmentError({ code: "environment.in_use", data: { users: [{ kind: "flow", id: "f1", name: "巡检" }] } });
    expect(users).toBeInstanceOf(EnvironmentInUseError);
    expect((users as EnvironmentInUseError).users.map((u) => u.flowName)).toEqual(["巡检"]);
    expect((environmentError({ code: "environment.in_use" }) as EnvironmentInUseError).users).toEqual([]);
    const other = { code: "other" };
    expect(environmentError(other)).toBe(other);
    expect(environmentError(null)).toBe(null);
  });
});

describe("HttpFusionAgentsApi environments", () => {
  it("lists environments with values, users and capabilities", async () => {
    serve({
      "/environments": [env("dev", { capabilities: [skill(SKILL_REF)] }), env("idle")],
      "/environments/details": [
        {
          environmentId: "dev",
          values: [{ key: "TOKEN", configured: true, revision: 1, updatedAt: "2026-10-07T01:00:00Z" }],
          users: [{ kind: "flow", id: "f1", name: "巡检" }],
        },
      ],
    });
    const api = new HttpFusionAgentsApi(WS);
    const [listed, idle] = await api.listEnvironments();
    expect(listed.values.map((v) => v.key)).toEqual(["TOKEN"]);
    expect(listed.usedBy.map((u) => u.flowName)).toEqual(["巡检"]);
    expect(idle).toMatchObject({ id: "idle", values: [], usedBy: [] });
    expect(calls.find((c) => c.path === "/environments")!.query.get("workspaceId")).toBe(WS);
    expect(calls.find((c) => c.path === "/environments/details")!.query.get("workspaceId")).toBe(WS);
    expect(listed).not.toHaveProperty("capabilities");
  });

  it("sends two requests for a list of any size", async () => {
    const ids = Array.from({ length: 45 }, (_, i) => `env-${i}`);
    serve({
      "/environments": ids.map((id) => env(id)),
      "/environments/details": ids.map((environmentId) => ({
        environmentId,
        values: [{ key: "TOKEN", configured: true, revision: 1 }],
        users: [],
      })),
    });
    const listed = await new HttpFusionAgentsApi(WS).listEnvironments();
    expect(listed).toHaveLength(45);
    expect(listed.every((e) => e.values.length === 1)).toBe(true);
    expect(calls.map((c) => c.path).sort()).toEqual(["/environments", "/environments/details"]);
  });

  it("reports detail failures instead of treating unknown values as missing", async () => {
    serve({ "/environments": [env("dev")], "/environments/details": () => ({ status: 500, code: "internal" }) });
    await expect(new HttpFusionAgentsApi(WS).listEnvironments()).rejects.toMatchObject({ code: "internal" });
  });

  it("returns a saved environment without details when they cannot be read", async () => {
    serve({
      "/environments/save": ({ body }: Call) => ({ data: { ...env("new"), ...(body!.environment as object), id: "new", revision: 1 } }),
    });
    const created = await new HttpFusionAgentsApi(WS).createEnvironment({ name: "生产", description: "", values: [], assetValues: [] });
    expect(created).toMatchObject({ id: "new", values: [], usedBy: [] });
  });

  it.each([undefined, "source-workspace"])("keeps the owning workspace %s when saving from another workspace", async (workspaceId) => {
    const current = env("shared", { workspaceId });
    serve({
      "/environments": [current],
      "/environments/details": [{ environmentId: "shared", values: [], users: [] }],
      "/environments/save": ({ body }: Call) => ({ data: { ...current, ...(body!.environment as object), revision: 3 } }),
    });
    const api = new HttpFusionAgentsApi(WS);
    await api.listEnvironments();
    await api.saveEnvironment("shared", { name: "修改环境", description: "", values: [], assetValues: [] });
    expect(posts("/environments/save")[0]).toMatchObject({
      environment: { id: "shared", workspaceId: workspaceId ?? "" },
      expectedRevision: 2,
    });
  });

  it("saves the environment with its loaded revisions, writes new values in parallel and reads nothing back", async () => {
    const loaded = env("dev", { revision: 4, instructions: "只读", capabilities: [skill(SKILL_REF)] });
    serve({
      "/environments": [loaded],
      "/environments/details": [
        {
          environmentId: "dev",
          values: [
            { key: "TOKEN", configured: true, revision: 3 },
            { key: "KEEP", configured: true, revision: 2, updatedAt: "2026-10-07T01:00:00Z" },
          ],
          users: [{ kind: "flow", id: "f1", name: "巡检" }],
        },
      ],
      "/environments/save": ({ body }: Call) => ({ data: { ...loaded, ...(body!.environment as object), revision: 5 } }),
      "/platform-values/save": ({ body }: Call) => ({
        data: { key: body!.key, configured: true, revision: (body!.expectedRevision as number) + 1 },
      }),
    });
    // 两个值都开始写入后才返回：逐个写入时第一个请求不会返回。
    const reply = vi.mocked(fetch).getMockImplementation()!;
    let started = 0;
    let release = () => {};
    const both = new Promise<void>((resolve) => {
      release = resolve;
    });
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith("/platform-values/save") && ++started === 2) release();
      if (String(input).endsWith("/platform-values/save")) await both;
      return reply(input, init);
    });
    const api = new HttpFusionAgentsApi(WS);
    const listener = vi.fn();
    api.subscribe(listener);
    await api.listEnvironments();
    calls = [];
    const saved = await api.saveEnvironment("dev", {
      name: " 开发 ",
      description: "",
      values: [{ key: "TOKEN", value: "new" }, { key: "KEEP" }, { key: "NEW_KEY", value: "v" }],
      assetValues: [],
    });
    expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual([
      "POST /environments/save",
      "POST /platform-values/save",
      "POST /platform-values/save",
    ]);
    expect(started).toBe(2);
    expect(posts("/environments/save")).toEqual([
      { expectedRevision: 4, environment: { id: "dev", workspaceId: WS, name: "开发", description: "", instructions: "只读" } },
    ]);
    expect(posts("/platform-values/save")).toEqual([
      { environmentId: "dev", key: "TOKEN", value: "new", expectedRevision: 3 },
      { environmentId: "dev", key: "NEW_KEY", value: "v", expectedRevision: 0 },
    ]);
    expect(saved).toMatchObject({ revision: 5, usedBy: [{ flowId: "f1", flowName: "巡检" }] });
    expect(saved.values.map((v) => v.key)).toEqual(["KEEP", "TOKEN", "NEW_KEY"]);
    expect(listener).toHaveBeenCalledWith({ keys: ["environments"] });
    calls = [];
    await api.saveEnvironment("dev", { name: "开发", description: "", values: [{ key: "TOKEN", value: "again" }], assetValues: [] });
    expect(posts("/platform-values/save")).toEqual([{ environmentId: "dev", key: "TOKEN", value: "again", expectedRevision: 4 }]);
  });

  it("reads the value revisions once when the list had no details", async () => {
    const loaded = env("dev", { revision: 4 });
    serve({
      "/environments": [loaded],
      "/environments/details": () => ({ status: 500, code: "internal" }),
      "/environments/save": ({ body }: Call) => ({ data: { ...loaded, ...(body!.environment as object), revision: 5 } }),
      "/platform-values": [{ key: "TOKEN", configured: true, revision: 3 }],
      "/platform-values/save": ({ body }: Call) => ({ data: { key: body!.key, configured: true, revision: 4 } }),
    });
    const api = new HttpFusionAgentsApi(WS);
    await expect(api.listEnvironments()).rejects.toMatchObject({ code: "internal" });
    await api.saveEnvironment("dev", { name: "开发", description: "", values: [{ key: "TOKEN", value: "new" }], assetValues: [] });
    expect(calls.filter((c) => c.path === "/platform-values")).toHaveLength(1);
    expect(posts("/platform-values/save")).toEqual([{ environmentId: "dev", key: "TOKEN", value: "new", expectedRevision: 3 }]);
  });

  it("does not write a capability list when editing an environment", async () => {
    serve({
      "/environments": [env("dev", { capabilities: [skill(SKILL_REF)] })],
      "/environments/details": [{ environmentId: "dev", values: [], users: [] }],
      "/environments/save": env("dev", { revision: 3 }),
    });
    const api = new HttpFusionAgentsApi(WS);
    await api.listEnvironments();
    await api.saveEnvironment("dev", { name: "开发", description: "", values: [], assetValues: [] });
    expect(posts("/environments/save")[0]!.environment).not.toHaveProperty("capabilities");
  });

  it("reads and saves only the configuration needed by the Agent, keeping revisions and secrets out of results", async () => {
    const ref = "mcp/22222222-2222-4222-8222-222222222222@1.0.0";
    serve({
      "/environments": [env("dev")],
      "/environments/details": [{ environmentId: "dev", values: [], users: [] }],
      "/artifact-values": () => ({
        data: [
          { key: "URL", configured: true, revision: 3, updatedAt: "2026-10-07T01:00:00Z" },
          ...(posts("/artifact-values/save").length ? [{ key: "TOKEN", configured: true, revision: 4 }] : []),
        ],
      }),
      "/environments/save": env("dev", { revision: 3 }),
      "/artifact-values/save": ({ body }: Call) => ({ data: { key: body!.key, configured: true, revision: 4 } }),
    });
    const api = new HttpFusionAgentsApi(WS);
    const [loaded] = await api.listEnvironments([
      { id: ref, ref, kind: "mcp", name: "GitHub", version: "1.0.0", template: { platformKeys: [], ownKeys: ["URL", "TOKEN"] } },
    ]);
    expect(loaded.assetValues).toEqual([{ capabilityId: ref, key: "URL", updatedAt: displayTime("2026-10-07T01:00:00Z") }]);
    expect(calls.find((c) => c.path === "/artifact-values")?.query.get("workspaceId")).toBe(WS);
    const saved = await api.saveEnvironment("dev", {
      name: "Dev",
      description: "",
      values: [],
      assetValues: [
        { capabilityId: ref, key: "URL", value: "https://new.example.com" },
        { capabilityId: ref, key: "TOKEN", value: "secret" },
      ],
    });
    expect(posts("/artifact-values/save")).toEqual([
      {
        environmentId: "dev",
        artifactKind: "mcp",
        artifactId: "22222222-2222-4222-8222-222222222222",
        artifactVersion: "1.0.0",
        workspaceId: WS,
        key: "URL",
        value: "https://new.example.com",
        expectedRevision: 3,
      },
      {
        environmentId: "dev",
        artifactKind: "mcp",
        artifactId: "22222222-2222-4222-8222-222222222222",
        artifactVersion: "1.0.0",
        workspaceId: WS,
        key: "TOKEN",
        value: "secret",
        expectedRevision: 0,
      },
    ]);
    expect(JSON.stringify(saved)).not.toContain("secret");
    expect(saved.assetValues.map((v) => v.key)).toEqual(["URL", "TOKEN"]);
    await api.saveEnvironment("dev", {
      name: "Dev",
      description: "",
      values: [],
      assetValues: [{ capabilityId: ref, key: "TOKEN", value: "rotated" }],
    });
    expect(posts("/artifact-values/save").at(-1)).toMatchObject({ key: "TOKEN", expectedRevision: 4 });
  });

  it("reports a revision conflict, reloads the revision and notifies listeners", async () => {
    let revision = 4;
    serve({
      "/environments": () => ({ data: [env("dev", { revision })] }),
      "/environments/save": ({ body }: Call) =>
        body!.expectedRevision === revision
          ? { data: env("dev", { revision: revision + 1 }) }
          : { status: 409, code: "environment_config.revision_conflict" },
      "/platform-values": [],
      "/environments/used-by": [],
      "/environments/details": [],
    });
    const api = new HttpFusionAgentsApi(WS);
    const listener = vi.fn();
    api.subscribe(listener);
    await api.listEnvironments();
    revision = 6;
    const input = { name: "开发", description: "", values: [], assetValues: [] };
    await expect(api.saveEnvironment("dev", input)).rejects.toBeInstanceOf(EnvironmentConflictError);
    expect(listener).toHaveBeenCalledTimes(1);
    await api.listEnvironments();
    await expect(api.saveEnvironment("dev", input)).resolves.toMatchObject({ revision: 7 });
  });

  it("creates an environment with revision 0", async () => {
    serve({
      "/environments/save": ({ body }: Call) => ({ data: { ...env("new"), ...(body!.environment as object), id: "new", revision: 1 } }),
      "/platform-values/save": { key: "TOKEN", configured: true, revision: 1 },
      "/platform-values": [{ key: "TOKEN", configured: true, revision: 1 }],
      "/environments/used-by": [],
      "/environments/details": [],
    });
    const created = await new HttpFusionAgentsApi(WS).createEnvironment({
      name: "生产",
      description: "线上",
      values: [{ key: "TOKEN", value: "x" }],
      assetValues: [],
    });
    expect(posts("/environments/save")[0]).toMatchObject({
      expectedRevision: 0,
      environment: { workspaceId: WS, name: "生产", description: "线上" },
    });
    expect(posts("/platform-values/save")).toEqual([{ environmentId: "new", key: "TOKEN", value: "x", expectedRevision: 0 }]);
    expect(created.values.map((v) => v.key)).toEqual(["TOKEN"]);
  });

  it("deletes with the current revision and reports the users on 409", async () => {
    serve({ "/environments": [env("dev", { revision: 7 }), env("busy")], "/environments/delete": { environmentId: "dev" } });
    const api = new HttpFusionAgentsApi(WS);
    await api.deleteEnvironment("dev");
    expect(posts("/environments/delete")).toEqual([{ environmentId: "dev", expectedRevision: 7 }]);
    routes["/environments/delete"] = () => ({
      status: 409,
      code: "environment.in_use",
      data: { users: [{ kind: "flow", id: "f2", name: "值班" }] },
    });
    const error = await api.deleteEnvironment("busy").catch((e: unknown) => e);
    expect(error).toBeInstanceOf(EnvironmentInUseError);
    expect((error as EnvironmentInUseError).messageKey).toBe("agents.environments.error.inUse");
    expect((error as Error).message).toBe("还有流程在用这个环境，先给它们换一个");
    await expect(api.deleteEnvironment("gone")).rejects.toThrow("找不到这个环境，刷新后再试");
  });
});

const typedVariable = (key: string, patch: Partial<EnvironmentVariable> = {}): EnvironmentVariable => ({
  key,
  binding: { kind: "literal" },
  secret: true,
  configured: true,
  revision: 3,
  resolution: { status: "resolved", secret: true, missingKeys: [] },
  ...patch,
});
describe("typed环境与正式HTTP适配", () => {
  it("新变量状态优先旧同名状态，未解析引用不被当作可执行值", async () => {
    const variables = [
      typedVariable("TOKEN", {
        binding: { kind: "envRef", key: "ABSENT" },
        resolution: { status: "missing", secret: true, missingKeys: ["ABSENT"] },
      }),
    ];
    serve({
      "/environments": [env("dev", { capabilities: [skill(SKILL_REF)], capabilitiesConfigured: true })],
      "/environments/details": [{ environmentId: "dev", values: [{ key: "TOKEN", configured: true, revision: 2 }], variables, users: [] }],
    });
    const [result] = await new HttpFusionAgentsApi(WS).listEnvironments();
    expect(result.variables).toEqual(variables);
    expect(result.values).toEqual([]);
    expect(result.availableCapabilities).toEqual([skill(SKILL_REF)]);
    expect(result.capabilitiesConfigured).toBe(true);
  });
  it("显式空能力清单与实际变量值一起保存，引用外观文本与CAS贯穿请求", async () => {
    const previous = typedVariable("TOKEN");
    const next = typedVariable("TOKEN", {
      binding: { kind: "literal", value: "env.MCP_WEATHER_KEY" },
      revision: 4,
    });
    serve({
      "/environments": [env("dev")],
      "/environments/details": [{ environmentId: "dev", values: [], variables: [previous], users: [] }],
      "/environments/save": env("dev", { revision: 3, capabilities: [], capabilitiesConfigured: true }),
      "/variables/save": next,
      "/variables": [next],
    });
    const api = new HttpFusionAgentsApi(WS);
    await api.listEnvironments();
    const result = await api.saveEnvironment("dev", {
      name: "开发",
      description: "",
      values: [],
      assetValues: [],
      capabilities: [],
      variables: environmentVariableDrafts([next]).map((variable) => ({ ...variable, revision: 3 })),
    });
    expect(posts("/environments/save")[0]!.environment).toMatchObject({ capabilities: [] });
    expect(posts("/variables/save")).toEqual([
      { environmentId: "dev", key: "TOKEN", binding: { kind: "literal", value: "env.MCP_WEATHER_KEY" }, secret: true, expectedRevision: 3 },
    ]);
    expect(result.values.map((value) => value.key)).toEqual(["TOKEN"]);
    expect(result.variables?.[0].revision).toBe(4);
  });
  it("绕过表单新增引用也在保存环境或删除变量前被拒绝", async () => {
    serve({ "/environments": [env("dev")], "/environments/details": [{ environmentId: "dev", values: [], variables: [typedVariable("DELETE_ME")], users: [] }] });
    const api = new HttpFusionAgentsApi(WS);
    await api.listEnvironments();
    await expect(api.saveEnvironment("dev", {
      name: "开发", description: "", values: [], assetValues: [], variables: [{ ...newEnvironmentVariable("ALIAS"), binding: { kind: "envRef", key: "TOKEN" } }],
    })).rejects.toMatchObject({ messageKey: "environment.bindings.actualValueRequired" });
    expect(calls.filter((call) => call.method === "POST")).toEqual([]);
  });
  it("新环境部分失败返回已创建ID，重试更新同一环境和自身已完成的变量版本", async () => {
    let writes = 0;
    serve({
      "/environments/save": (call: Call) => ({ data: env("created", { revision: Number(call.body!.expectedRevision) + 1 }) }),
      "/variables/save": (call: Call) => {
        writes++;
        return writes === 2
          ? { status: 503, code: "environment_config.unavailable" }
          : { data: typedVariable(String(call.body!.key), { revision: Number(call.body!.expectedRevision) + 1 }) };
      },
      "/variables": [],
    });
    const api = new HttpFusionAgentsApi(WS);
    const input = {
      name: "新环境",
      description: "",
      values: [],
      assetValues: [],
      variables: [
        { ...newEnvironmentVariable("FIRST"), binding: { kind: "literal" as const, value: "one" } },
        { ...newEnvironmentVariable("SECOND"), binding: { kind: "literal" as const, value: "two" } },
      ],
    };
    const failed = await api.createEnvironment(input).catch((error) => error);
    expect(failed).toBeInstanceOf(EnvironmentSaveIncompleteError);
    if(!(failed instanceof EnvironmentSaveIncompleteError)) throw failed;
    expect(failed.environment.id).toBe("created");
    expect(failed.written[0]!.revision).toBe(1);
    await api.saveEnvironment(failed.environment.id, {
      ...input,
      variables: input.variables.map((variable) => ({ ...variable, revision: variable.key === "FIRST" ? 1 : 0 })),
    });
    expect(posts("/environments/save").map((call) => call!.expectedRevision)).toEqual([0, 1]);
    expect(posts("/variables/save").map((call) => [call!.key, call!.expectedRevision])).toEqual([
      ["FIRST", 0],
      ["SECOND", 0],
      ["FIRST", 1],
      ["SECOND", 0],
    ]);
  });
});
