import { describe, expect, it } from "vitest";
import type { CoworkFlowOverview, CoworkTrigger } from "../../api/generated/models";
import type { FlowDefinition, FlowStep } from "./contract";
import { bindSteps, triggerLabel } from "./flow-rules";
import { fromDefinition, fromOverview, toDefinition, type KernelDefinition } from "./kernel-mapping";
import { browserTimeZone, newSchedule } from "./schedule";
import { displayTime } from "./time";

const SKILL = "11111111-1111-4111-8111-111111111111";
const CLI = "22222222-2222-4222-8222-222222222222";
const MCP = "33333333-3333-4333-8333-333333333333";

const step = (id: string, name: string, patch: Partial<FlowStep> = {}): FlowStep => ({
  id, name, agentRef: { assetId: "hub-agent", releaseId: "hub-release", version: "1.0.0", digest: "a".repeat(64) }, task: "", model: "", inputs: [], capabilities: [], environment: [],
  dependsOn: [], ...patch,
});

function multiFlow(patch: Partial<FlowDefinition> = {}): FlowDefinition {
  const steps = bindSteps([
    step("triage", "分诊", { task: "判断类型。\nIssue：{{text}}", capabilities: [`skill/${SKILL}@1.2.0`, `cli/${CLI}@2.62.0`] }),
    step("fix", "修复", {
      task: "修复问题。\n复现：{{分诊}}\n再看 {{分诊}}", dependsOn: ["triage"], environmentId: "env-b",
      capabilities: [`mcp/${MCP}@1.4.0`], environment: [{ name: "GITHUB_TOKEN", valueFromEnvironment: "GITHUB_TOKEN" }],
    }),
  ]);
  return {
    id: "flow-1", workspaceId: "ws-1", name: "修 Bug", mode: "multi", environmentId: "env-a", steps,
    notifications: [], trigger: { ...newSchedule("Europe/Berlin"), frequency: "weekly", days: [1], time: "07:30", cron: "30 7 * * 1" }, deliverTo: "oc_group",
    policy: { budgetUsd: 2.5, timeoutMinutes: 90, whenBusy: "skip" },
    state: "active", changed: true, draftRevision: 4, publishedRevision: 3, updatedAt: displayTime("2026-10-07T01:00:00Z"), ...patch,
  };
}

/** 模拟服务端：JSON 往返，并补上 paused 与 updatedAt。 */
const stored = (def: KernelDefinition, paused = false): KernelDefinition => ({ ...JSON.parse(JSON.stringify(def)), paused, updatedAt: "2026-10-07T01:00:00Z" });

describe("toDefinition", () => {
  const def = toDefinition(multiFlow());
  const [triage, fix] = def.workGraph.workNodes;

  it("maps steps to work nodes with empty outputs and edges", () => {
    expect(def).toMatchObject({ id: "flow-1", workspaceId: "ws-1", name: "修 Bug", revision: 4, executionClass: "job", activation: "event", environmentId: "env-a" });
    expect(def.workGraph.edges).toEqual([{ source: "triage", target: "fix" }]);
    expect(triage).toMatchObject({ outputs: [], agentRef: { assetId: "hub-agent", releaseId: "hub-release", version: "1.0.0", digest: "a".repeat(64) }, timeout: "60m", retries: "0" });
    expect(fix).toMatchObject({ agentRef: { assetId: "hub-agent", releaseId: "hub-release", version: "1.0.0", digest: "a".repeat(64) }, environmentId: "env-b", environment: [{ name: "GITHUB_TOKEN", valueFromEnvironment: "GITHUB_TOKEN" }] });
  });
  it("binds each step reference to result and files", () => {
    expect(triage.inputs).toEqual([{ name: "text", type: "string", required: false, source: "task:text" }]);
    expect(fix.inputs).toEqual([
      { name: "triage_result", type: "string", required: true, source: "worknode:triage:result" },
      { name: "triage_files", type: "file[]", required: false, source: "worknode:triage:files" },
    ]);
    expect(triage.task).toBe("判断类型。\nIssue：{{{input.text}}}");
    expect(fix.task).toBe("修复问题。\n复现：{{{input.triage_result}}}\n再看 {{{input.triage_result}}}");
    const spaced = multiFlow();
    spaced.steps[1].task = "复现：{{ 分诊 }}";
    expect(toDefinition(spaced).workGraph.workNodes[1].task).toBe("复现：{{{input.triage_result}}}");
    const tripleBrace = multiFlow();
    tripleBrace.steps[1].task = "复现：{{{input.triage_result}}} 与 {{{input.分诊_result}}}";
    expect(toDefinition(tripleBrace).workGraph.workNodes[1].task).toBe("复现：{{{input.triage_result}}} 与 {{{input.triage_result}}}");
  });
  it("does not serialize the removed approval", () => {
    expect(triage.approval).toBeUndefined();
    expect(fix.approval).toBeUndefined();
  });
  it("maps policy, trigger and delivery", () => {
    expect(def.policy).toEqual({ budgetUsd: 2.5, timeoutMinutes: 90, whenBusy: "skip" });
    expect(def.trigger).toEqual({ kind: "schedule", cron: "30 7 * * 1", timezone: "Europe/Berlin" });
    expect(def.deliverTo).toEqual({ externalChatId: "oc_group" });
    const platform = toDefinition(multiFlow({ deliverTo: "platform:platform-bot-current:ou_me" }));
    expect(platform.deliverTo).toEqual({ platformBotId: "platform-bot-current", externalUserId: "ou_me" });
    expect(fromDefinition(stored(platform)).deliverTo).toBe("platform:platform-bot-current:ou_me");
    expect(toDefinition(multiFlow({ deliverTo: "platform:platform-bot-current" })).deliverTo).toBeUndefined();
    expect(fromDefinition(stored({ ...platform, deliverTo: { platformBotId: "platform-bot-current", externalChatId: "oc_group" } })).deliverTo).toBeNull();
    const member = toDefinition(multiFlow({ deliverTo: "user:ou_lin" }));
    expect(member.deliverTo).toEqual({ externalUserId: "ou_lin" });
    expect(fromDefinition(stored(member)).deliverTo).toBe("user:ou_lin");
  });
  it("omits empty delivery and empty environment", () => {
    const single = toDefinition(multiFlow({ mode: "single", environmentId: "", deliverTo: null, trigger: { kind: "manual" }, policy: { budgetUsd: 0, timeoutMinutes: 15, whenBusy: "queue" } }));
    expect(single).not.toHaveProperty("deliverTo");
    expect(single).not.toHaveProperty("environmentId");
    expect(single.activation).toBe("manual");
    expect(single.trigger).toEqual({ kind: "manual" });
    expect(single.workGraph.workNodes[1]).not.toHaveProperty("environmentId");
    expect(single.workGraph.workNodes[0].timeout).toBe("15m");
  });
  it("maps a webhook event to the webhook trigger", () => {
    expect(toDefinition(multiFlow({ trigger: { kind: "webhook" }, policy: { budgetUsd: 1, timeoutMinutes: 0, whenBusy: "queue" } }))).toMatchObject({ trigger: { kind: "webhook" }, activation: "event" });
  });
  it("maps an event trigger through the kernel and back", () => {
    const event = { kind: "event" as const, connectorId: "github-com", eventTypes: ["github.pull_request.opened", "github.issues.opened"], subject: "acme/widgets", filters: { branch: "main", label: "urgent" }, mapping: { text: "title" } };
    const def = toDefinition(multiFlow({ trigger: event }));
    expect(def).toMatchObject({ activation: "event", trigger: { kind: "event", connectorId: "github-com", eventTypes: ["github.pull_request.opened", "github.issues.opened"], subject: "acme/widgets", filters: { branch: "main", label: "urgent" }, mapping: { text: "title" } } });
    expect(fromDefinition(stored(def), { publishedRevision: 3 }).trigger).toEqual(event);
  });
  it("trims blank event fields and de-duplicates event types on save", () => {
    const flow = multiFlow({ trigger: { kind: "event", connectorId: " github-com ", eventTypes: ["github.push", " github.push ", "github.issues.opened"], subject: "  ", mapping: { text: "" } } });
    expect(toDefinition(flow).trigger).toEqual({ kind: "event", connectorId: "github-com", eventTypes: ["github.push", "github.issues.opened"] });
  });
});

describe("legacy capability fields", () => {
  it("never writes skills, mcps or inheritEnvironmentCapabilities", () => {
    for (const node of toDefinition(multiFlow()).workGraph.workNodes) {
      expect("skills" in node).toBe(false);
      expect("mcps" in node).toBe(false);
      expect("inheritEnvironmentCapabilities" in node).toBe(false);
    }
  });

});

// 回归：未知触发方式不能回退成 manual，否则保存会用手动触发覆盖服务端的配置。
describe("unknown kernel trigger kinds", () => {
  const unknown = { kind: "event_v2", connectorId: "github-com", retry: 2 };
  it("keeps the raw trigger through load and save", () => {
    const def = stored(toDefinition(multiFlow()));
    def.trigger = unknown as unknown as CoworkTrigger;
    const flow = fromDefinition(def, { publishedRevision: 3 });
    expect(flow.trigger).toEqual({ kind: "unsupported", raw: unknown });
    expect(flow.trigger.kind).not.toBe("manual");
    expect(toDefinition(flow).trigger).toEqual(unknown);
  });
  it("does not mark a flow with an unknown trigger as manual in the list", () => {
    const row = fromOverview({ id: "flow-1", name: "巡检", description: "", paused: false, draftRevision: 4, updatedAt: "2026-10-07T01:00:00Z", trigger: unknown as unknown as CoworkTrigger, publishedRevision: 3, publishedAt: "2026-10-06T01:00:00Z", lastRun: null });
    expect(row.trigger).toEqual({ kind: "unsupported", raw: unknown });
    expect(triggerLabel(row.trigger)).toBe("不支持的触发方式（event_v2）");
  });
});

describe("fromDefinition", () => {
  it("round trips progress notifications without rewriting authored steps", () => {
    const flow = multiFlow({ notifyOnProgressOnly: true });
    const storedDefinition = stored(toDefinition(flow));
    expect(storedDefinition.notifyOnProgressOnly).toBe(true);
    expect(toDefinition(fromDefinition(storedDefinition))).toEqual(toDefinition(flow));
    expect(toDefinition(flow).workGraph).toEqual(toDefinition({ ...flow, notifyOnProgressOnly: false }).workGraph);
    expect(toDefinition({ ...flow, notifyOnProgressOnly: false })).not.toHaveProperty("notifyOnProgressOnly");
  });
  it("keeps the fields of this release through a round trip", () => {
    const flow = multiFlow();
    const back = fromDefinition(stored(toDefinition(flow)), { publishedRevision: 3 });
    expect(toDefinition(back)).toEqual(toDefinition(flow));
  });
  it("keeps webhook, manual and empty delivery through a round trip", () => {
    const webhook = multiFlow({ trigger: { kind: "webhook" }, deliverTo: null });
    expect(fromDefinition(stored(toDefinition(webhook)), { publishedRevision: 3 })).toMatchObject({ trigger: webhook.trigger, deliverTo: null });
    const manual = multiFlow({ trigger: { kind: "manual" } });
    expect(fromDefinition(stored(toDefinition(manual)), { publishedRevision: 3 }).trigger).toEqual({ kind: "manual" });
    const schedule = multiFlow({ trigger: newSchedule("Asia/Shanghai") });
    expect(toDefinition(schedule)).toMatchObject({ trigger: { kind: "schedule", cron: "0 9 * * *", timezone: "Asia/Shanghai" }, activation: "event" });
    expect(fromDefinition(stored(toDefinition(schedule)), { publishedRevision: 3 }).trigger).toEqual(schedule.trigger);
  });
  // 回归：保存时不能用浏览器时区覆盖保存的时区，也不能把界面不能表示的 Cron 改成每天 09:00。
  it("keeps the stored timezone and a custom cron when the flow is saved again", () => {
    expect(browserTimeZone()).not.toBe("Pacific/Chatham");
    const def = stored(toDefinition(multiFlow()));
    def.trigger = { kind: "schedule", cron: "0 9-17/2 * * 1-5", timezone: "Pacific/Chatham" };
    const flow = fromDefinition(def, { publishedRevision: 3 });
    expect(flow.trigger).toMatchObject({ kind: "schedule", frequency: "custom", cron: "0 9-17/2 * * 1-5", timezone: "Pacific/Chatham" });
    expect(toDefinition(flow).trigger).toEqual({ kind: "schedule", cron: "0 9-17/2 * * 1-5", timezone: "Pacific/Chatham" });
    def.trigger = { kind: "schedule", cron: "0 9 * * 1-5", timezone: "Pacific/Chatham" };
    expect(toDefinition(fromDefinition(def, { publishedRevision: 3 })).trigger).toEqual({ kind: "schedule", cron: "0 9 * * 1-5", timezone: "Pacific/Chatham" });
  });
  it("derives state and changed", () => {
    const def = stored(toDefinition(multiFlow()));
    expect(fromDefinition(def, { publishedRevision: null })).toMatchObject({ state: "draft", changed: false, publishedRevision: null });
    expect(fromDefinition(def, { publishedRevision: 4 })).toMatchObject({ state: "active", changed: false });
    expect(fromDefinition(stored(def, true), { publishedRevision: 3 })).toMatchObject({ state: "paused", changed: true });
  });
  it("fills defaults for a sparse definition", () => {
    const def = stored(toDefinition(multiFlow({ steps: [step("only", "唯一", { task: "做事" })] })));
    delete def.policy;
    delete def.environmentId;
    delete def.updatedAt;
    def.trigger = { kind: "schedule", cron: "*/5 * * * *" };
    def.workGraph.workNodes[0].environment = [{ name: "MODE", value: "fast" }];
    delete def.workGraph.workNodes[0].approval;
    const flow = fromDefinition(def, { publishedRevision: null });
    expect(flow).toMatchObject({ mode: "single", environmentId: "", updatedAt: "", policy: { budgetUsd: 0, timeoutMinutes: 0, whenBusy: "queue" }, trigger: { kind: "schedule", frequency: "custom", cron: "*/5 * * * *", timezone: "UTC" } });
    expect(flow.steps[0]).toMatchObject({ environment: [{ name: "MODE", value: "fast" }] });
    def.trigger = { kind: "schedule" };
    def.workGraph.workNodes[0].approval = { when: "start" };
    expect(fromDefinition(def, { publishedRevision: null }).steps[0]).not.toHaveProperty("approval");
    expect(toDefinition(fromDefinition(def, { publishedRevision: null })).workGraph.workNodes[0]).not.toHaveProperty("approval");
  });
  it("keeps unknown kernel references as task inputs", () => {
    const def = stored(toDefinition(multiFlow()));
    def.workGraph.workNodes[1].task = "看 {{{input.ghost_result}}}";
    expect(fromDefinition(def, { publishedRevision: 3 }).steps[1].task).toBe("看 {{ghost_result}}");
  });
});

/** 与服务端 Daily Brief 种子一致：单步，状态输出 state（object）带入可选参数 previous_state。 */
const briefDefinition = (): KernelDefinition => ({
  id: "brief", workspaceId: "ws-1", name: "每日简报", description: "", revision: 2, executionClass: "job", activation: "event",
  environmentId: "env-a", policy: { timeoutMinutes: 20, whenBusy: "queue" }, trigger: { kind: "schedule", cron: "30 8 * * *", timezone: "Asia/Shanghai" },
  workGraph: {
    workNodes: [{
      id: "brief", name: "简报", task: "跳过已报道：{{{input.previous_state}}}", model: "apigo::claude-sonnet-5", modelMode: "fixed", timeout: "20m", retries: "0", agentRef: { assetId: "hub-agent", releaseId: "hub-release", version: "1.0.0", digest: "a".repeat(64) },
      inputs: [{ name: "previous_state", type: "object", required: false, source: "task:previous_state" }],
      outputs: [{ name: "result", type: "string", required: true }, { name: "state", type: "object", required: false }],
    }],
    edges: [],
  },
  state: { from: "worknode:brief:state", input: "previous_state" },
  updatedAt: "2026-10-07T01:00:00Z", paused: false, publishedRevision: 2,
});

describe("flow state binding", () => {
  it("keeps the state binding, declared outputs and the optional typed input through load and save", () => {
    const loaded = stored(briefDefinition());
    const flow = fromDefinition(loaded, { publishedRevision: 2 });
    expect(flow.stateBinding).toEqual({ from: "worknode:brief:state", input: "previous_state" });
    expect(flow.steps[0].outputs).toEqual([{ name: "result", type: "string", required: true }, { name: "state", type: "object", required: false }]);
    const saved = toDefinition(flow);
    expect(saved.state).toEqual(loaded.state);
    expect(saved.workGraph.workNodes[0].outputs).toEqual(loaded.workGraph.workNodes[0].outputs);
    expect(saved.workGraph.workNodes[0].inputs).toEqual(loaded.workGraph.workNodes[0].inputs);
    expect(saved.workGraph.workNodes[0].task).toBe(loaded.workGraph.workNodes[0].task);
  });
  it("round-trips a second time without drift", () => {
    const once = fromDefinition(stored(briefDefinition()), { publishedRevision: 2 });
    const twice = fromDefinition(stored(toDefinition(once)), { publishedRevision: 2 });
    expect(toDefinition(twice)).toEqual(toDefinition(once));
  });
  it("omits the state field when the definition has none", () => {
    const def = briefDefinition();
    delete def.state;
    const flow = fromDefinition(def, { publishedRevision: 2 });
    expect(flow).not.toHaveProperty("stateBinding");
    expect(toDefinition(flow)).not.toHaveProperty("state");
  });
  it("types the state input like its output and falls back to object when the output is missing", () => {
    const flow = fromDefinition(briefDefinition(), { publishedRevision: 2 });
    flow.steps[0].outputs = [{ name: "state", type: "string" }];
    expect(toDefinition(flow).workGraph.workNodes[0].inputs).toEqual([{ name: "previous_state", type: "string", required: false, source: "task:previous_state" }]);
    flow.steps[0].outputs = undefined;
    expect(toDefinition(flow).workGraph.workNodes[0].inputs[0]).toMatchObject({ type: "object", required: false });
    flow.stateBinding = { from: "broken", input: "previous_state" };
    expect(toDefinition(flow).workGraph.workNodes[0].inputs[0]).toMatchObject({ type: "string", required: false });
  });
});

describe("Prompt-derived task inputs", () => {
  it("replaces manual definitions with text references across save and reload", () => {
    const flow = multiFlow({ steps: [step("s1", "分诊", { task: "处理 {{text}} 和 {{urgent}}", inputs: [
      { name: "urgent", type: "boolean", required: false, source: "task:urgent" },
      { name: "unused", type: "number", required: false, source: "task:unused" },
    ], timeout: "2m", retries: "3" })] });
    const original = stored(toDefinition(flow));
    const restored = fromDefinition(original);
    const expected = ["text", "urgent"].map((name) => ({ name, type: "string", required: false, source: `task:${name}` }));
    expect(original.workGraph.workNodes[0].inputs).toEqual(expected);
    expect(restored.steps[0].inputs).toEqual(expected);
    expect(toDefinition(restored).workGraph.workNodes[0]).toMatchObject({ task: original.workGraph.workNodes[0].task, inputs: expected, timeout: "2m", retries: "3", agentRef: flow.steps[0].agentRef });
  });
});

describe("fromOverview", () => {
  const overview = (patch: Partial<CoworkFlowOverview> = {}): CoworkFlowOverview => ({
    id: "flow-1", name: "巡检", description: "", paused: false, draftRevision: 4, updatedAt: "2026-10-07T01:00:00Z", trigger: null, publishedRevision: 3, publishedAt: "2026-10-06T01:00:00Z",
    lastRun: { id: "r1", status: "queued", createdAt: "2026-10-07T01:00:00Z" }, ...patch,
  });
  it("derives the state and the last run from the flow summary", () => {
    expect(fromOverview(overview())).toEqual({ id: "flow-1", name: "巡检", trigger: { kind: "manual" }, publishedRevision: 3, state: "active", changed: true, updatedAt: displayTime("2026-10-07T01:00:00Z"), lastRun: { id: "r1", status: "queued" } });
    expect(fromOverview(overview({ paused: true, draftRevision: 3 }))).toMatchObject({ state: "paused", changed: false });
    expect(fromOverview(overview({ publishedRevision: null, publishedAt: null, lastRun: null }))).toMatchObject({ state: "draft", changed: false, lastRun: null });
  });

  /** origin/main 的流程列表用 definition-get 的定义调用 fromDefinition。流程摘要带同一个 trigger，启动方式必须相同。 */
  const triggers: [CoworkTrigger | null, string][] = [
    [null, "手动"], [{ kind: "manual" }, "手动"], [{ kind: "webhook" }, "Webhook（已弃用）"],
    [{ kind: "schedule", cron: "0 * * * *", timezone: "Asia/Shanghai" }, "每小时"],
    [{ kind: "schedule", cron: "30 7 * * *", timezone: "UTC" }, "每天 07:30 (UTC)"],
    [{ kind: "schedule", cron: "30 7 * * 1" }, "每周一 07:30 (UTC)"],
    [{ kind: "schedule", cron: "0 18 * * 1-5", timezone: "Asia/Shanghai" }, "工作日 18:00 (Asia/Shanghai)"],
    [{ kind: "schedule", cron: "*/5 * * * *" }, "自定义：*/5 * * * * (UTC)"], [{ kind: "schedule" }, "自定义：— (UTC)"],
  ];
  it.each(triggers)("shows the same trigger as the definition: %j", (trigger, label) => {
    const def = stored({ ...toDefinition(multiFlow()), trigger: trigger ?? undefined });
    const row = fromOverview(overview({ trigger }));
    expect(row.trigger).toEqual(fromDefinition(def).trigger);
    expect(triggerLabel(row.trigger)).toBe(label);
  });
});

describe("fromDefinition with the published revision of the definition", () => {
  it("uses publishedRevision and paused from definition-get", () => {
    const def = stored(toDefinition(multiFlow()));
    expect(fromDefinition({ ...def, paused: true, publishedRevision: 1 })).toMatchObject({ state: "paused", publishedRevision: 1, changed: true });
    expect(fromDefinition({ ...def, publishedRevision: null })).toMatchObject({ state: "draft", publishedRevision: null });
    expect(fromDefinition(def).publishedRevision).toBeNull();
  });
});

it.each(["", "保留原指令：{{{input.text}}}"])("reads omitted draft tasks and preserves legacy instructions (%s)", (prompt) => {
  const raw = JSON.parse(JSON.stringify(stored(toDefinition(multiFlow()))));
  delete raw.workGraph.workNodes[0].task;
  delete raw.workGraph.workNodes[0].agentRef;
  raw.workGraph.workNodes[0].prompt = prompt;
  const flow = fromDefinition(raw);
  expect(flow.steps[0].agentRef).toBeUndefined();
  expect(flow.steps[0].task).toBe(prompt.replace("{{{input.text}}}", "{{text}}"));
  const saved = toDefinition(flow);
  expect(saved.workGraph.workNodes[0].task).toBe(prompt);
  expect(saved.workGraph.edges).toEqual(raw.workGraph.edges);
  expect(saved.workGraph.workNodes[0].inputs).toEqual(prompt ? [{ name: "text", type: "string", required: false, source: "task:text" }] : []);
});


it("按作者定义保留可核对的连接映射", () => {
  const original = toDefinition(multiFlow());
  original.workGraph.workNodes[0].larkConnectionId = "legacy-personal-connection";
  const flow = fromDefinition(original);
  expect(flow.steps[0].larkConnectionId).toBe("legacy-personal-connection");
  const saved = toDefinition(flow);
  expect(saved.workGraph.workNodes[0].larkConnectionId).toBe("legacy-personal-connection");
  expect(original.workGraph.workNodes[0].larkConnectionId).toBe("legacy-personal-connection");
});

it("preserves repositories when saving and reopening a flow", () => {
 const flow = multiFlow({ repositories: [{ url: "https://github.com/SkyMythos-ai/fusion-harness", baseBranch: "main", write: true }] });
 const reopened = fromDefinition(stored(toDefinition(flow)));
 expect(reopened.repositories).toEqual(flow.repositories);
});

it("round-trips concurrency and custom run limits without converting invalid inputs to unlimited", () => {
  const flow = multiFlow({ policy: { budgetUsd: 2.75, timeoutMinutes: 37, maxConcurrentRuns: 2, whenBusy: "queue" } });
  expect(fromDefinition(toDefinition(flow)).policy).toEqual(flow.policy);
  for (const policy of [{ ...flow.policy, budgetUsd: Number.NaN }, { ...flow.policy, timeoutMinutes: 1.5 }, { ...flow.policy, maxConcurrentRuns: -1 }]) {
    expect(() => toDefinition({ ...flow, policy })).toThrow("Invalid run limits");
  }
});

it("只保存作者的 runtime 覆盖，执行解析结果不会变成覆盖值", () => {
 const flow = multiFlow(); flow.steps[0].runtimeOverride = "pi"; flow.steps[0].runtime = "claude";
 const def = toDefinition(flow);
 expect(def.workGraph.workNodes[0].runtimeOverride).toBe("pi"); expect(def.workGraph.workNodes[0]).not.toHaveProperty("agentRuntime");
 expect(def.workGraph.workNodes[1]).not.toHaveProperty("runtimeOverride");
 const loaded = fromDefinition(def); expect(loaded.steps[0].runtimeOverride).toBe("pi");
 loaded.steps[0].runtimeOverride = undefined;
 expect(toDefinition(loaded).workGraph.workNodes[0]).not.toHaveProperty("runtimeOverride");
});

it("直配步骤保留 model 和 capabilities，雇佣员工步骤仅序列化 agentRef", () => {
  const flow = multiFlow();
  flow.steps[0] = { ...flow.steps[0], agentRef: undefined, agentName: undefined, model: "gw::sonnet", capabilities: ["skill/00000000-0000-0000-0000-000000000001@1.0.0"] };
  flow.steps[1] = { ...flow.steps[1], model: "should-be-omitted", capabilities: ["mcp/00000000-0000-0000-0000-000000000002@1.0.0"] };
  const def = toDefinition(flow);
  expect(def.workGraph.workNodes[0].agentRef).toBeUndefined();
  expect(def.workGraph.workNodes[0].model).toBe("gw::sonnet");
  expect(def.workGraph.workNodes[0].capabilities).toEqual(["skill/00000000-0000-0000-0000-000000000001@1.0.0"]);
  expect(def.workGraph.workNodes[1].agentRef).toEqual(flow.steps[1].agentRef);
  expect(def.workGraph.workNodes[1]).not.toHaveProperty("model");
  expect(def.workGraph.workNodes[1]).not.toHaveProperty("capabilities");
  const reopened = fromDefinition(def);
  expect(reopened.steps[0].agentRef).toBeUndefined();
  expect(reopened.steps[0].model).toBe("gw::sonnet");
  expect(reopened.steps[0].capabilities).toEqual(["skill/00000000-0000-0000-0000-000000000001@1.0.0"]);
});

it("keeps exact versions, typed bindings and author policy without writing executor fields", () => {
  const version = { agentId: "ma-review", version: 3 };
  const original = {
    ...toDefinition(multiFlow()),
    authoringVersion: 2 as const,
    policy: { maxWaitMinutes: 45, maxConcurrentRuns: 2, timeoutMinutes: 30, whenBusy: "skip" as const },
    workGraph: {
      workNodes: [
        { id: "review", name: "审查", managedAgentRef: version, task: "Generate report", inputs: [], outputs: [{ name: "report", type: "object" as const, required: true }], timeout: "5m", retries: "0" },
        {
          id: "reporter", name: "摘要", managedAgentRef: { agentId: "ma-summary", version: 1 },
          task: "Summarize {{{input.report}}}", inputs: [{ name: "report", type: "object" as const, required: true, source: "worknode:review:report" }],
          outputs: [], timeout: "8m", retries: "1", larkConnectionId: "test-connection",
          environment: [{ name: "BUILD_MODE", value: "read-only" }],
        },
      ],
      edges: [{ source: "review", target: "reporter" }],
    },
  };
  const draft = fromDefinition(original);
  draft.steps[1].model = "legacy::fixed";
  draft.steps[1].runtimeOverride = "old-runtime";
  draft.steps[1].capabilities = ["skill/legacy@1"];
  draft.steps[1].executionDigest = "sha256:internal";
  const serialized = toDefinition(draft);
  expect(serialized.authoringVersion).toBe(2);
  expect(serialized.policy?.maxWaitMinutes).toBe(45);
  expect(serialized.workGraph.edges).toEqual(original.workGraph.edges);
  expect(serialized.workGraph.workNodes[0]).toMatchObject({ managedAgentRef: version, outputs: original.workGraph.workNodes[0].outputs });
  expect(serialized.workGraph.workNodes[1]).toMatchObject(original.workGraph.workNodes[1]);
  for (const field of ["model", "runtimeOverride", "capabilities", "executionDigest", "agentRef"]) {
    expect(serialized.workGraph.workNodes[1]).not.toHaveProperty(field);
  }
});
