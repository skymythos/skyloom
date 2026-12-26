import { flowEnvironments } from "./flow-rules";
import { describe, expect, it } from "vitest";
import { translate, type Translator } from "../i18n";
import type { Capability, EventTrigger, FlowDefinition, RunEnvironment, ScheduleTrigger } from "./contract";
import { newSchedule } from "./schedule";
import { apiRunCommand, bindStep, formatBytes, bindSteps, capabilityAvailable, capabilityState, crossEnvironmentSources, dependencyError, environmentGaps, environmentMissing, environmentOption, flowInputs, flowIssues, isUpstream, parseStateSource, promptReferences, referenceCandidates, renameStep, stepEnvironmentId, triggerLabel, webhookCommand } from "./flow-rules";
import { SEED_CAPABILITIES, SEED_ENVIRONMENTS, SEED_FLOWS, newStep } from "./test/mock-seed";

const zh: Translator = (key, values) => translate("zh-CN", key, values);
const en: Translator = (key, values) => translate("en", key, values);
const [dev, , prod] = SEED_ENVIRONMENTS;
const triage = SEED_FLOWS[1];
const single = SEED_FLOWS[0];

describe("environment gaps", () => {
  it("needs a connection for each MCP and each referenced value", () => {
    expect(capabilityState(dev, "mcp/github@1.4.0", SEED_CAPABILITIES)).toBe("ready");
    expect(capabilityState(prod, "mcp/github@1.4.0", SEED_CAPABILITIES)).toBe("unconfigured");
    expect(capabilityState(prod, "cli/go@1.24.3", SEED_CAPABILITIES)).toBe("ready");
    expect(environmentGaps(triage.steps[1], prod, SEED_CAPABILITIES, zh)).toEqual(["生产缺少变量 GITHUB_TOKEN"]);
    expect(environmentGaps(triage.steps[0], prod, SEED_CAPABILITIES, zh)).toEqual(["生产缺少变量 GITHUB_TOKEN（GitHub MCP 要用）"]);
    expect(environmentGaps(triage.steps[0], prod, SEED_CAPABILITIES, en)).toEqual(["生产 is missing GITHUB_TOKEN for GitHub MCP."]);
    expect(environmentGaps(single.steps[0], SEED_ENVIRONMENTS[1], SEED_CAPABILITIES, zh)).toEqual(["测试没给 release-check 设置 DEPLOY_NAMESPACE", "测试缺少变量 KUBECONFIG"]);
  });

  it("names missing official remote and custom MCPs when workspace capability list is empty", () => {
    const remoteRef = "mcp/30073965-48e4-4c74-ac60-66c792bade28@1.0.0";
    const unlistedRef = "mcp/44444444-4444-4444-8444-444444444444@1.0.0";
    const emptyEnv: RunEnvironment = {
      ...prod,
      name: "VIP-TEST",
      values: [],
      assetValues: [],
      capabilitiesConfigured: true,
      availableCapabilities: [],
    };
    const catalog: Capability[] = [
      { id: remoteRef, ref: remoteRef, kind: "mcp", version: "1.0.0", name: "GitHub MCP" },
    ];
    const step = newStep("s1", "查仓库", { agentRef: { employeeId: "emp-1", employeeRevision: 1 }, task: "检查仓库", capabilities: [remoteRef, unlistedRef] });
    expect(capabilityAvailable(emptyEnv, remoteRef, catalog)).toBe(false);
    expect(capabilityState(emptyEnv, remoteRef, catalog)).toBe("unconfigured");
    expect(environmentGaps(step, emptyEnv, catalog, en)).toEqual([
      "GitHub MCP is not available in VIP-TEST",
      `${unlistedRef} is not available in VIP-TEST`,
    ]);
    expect(environmentMissing([step], emptyEnv, catalog)).toEqual(["GitHub MCP", unlistedRef]);
  });

  it("distinguishes outdated bound capabilities from unattached capabilities", () => {
    const olderRef = "mcp/55555555-5555-4555-8555-555555555555@0.0.0-save.1";
    const newerRef = "mcp/55555555-5555-4555-8555-555555555555@0.0.0-save.2";
    const envWithOlder: RunEnvironment = {
      ...prod,
      name: "Staging",
      values: [],
      assetValues: [],
      capabilitiesConfigured: true,
      availableCapabilities: [{ kind: "mcp", ref: olderRef, name: "Custom MCP", digest: "a".repeat(64) }],
    };
    const catalog: Capability[] = [{ id: newerRef, ref: newerRef, kind: "mcp", version: "0.0.0-save.2", name: "Custom MCP" }];
    const step = newStep("s1", "调用工具", { agentRef: { employeeId: "emp-1", employeeRevision: 1 }, task: "运行", capabilities: [newerRef] });
    expect(environmentGaps(step, envWithOlder, catalog, zh)).toEqual(["Custom MCP 在环境「Staging」中版本待同步"]);
    expect(environmentGaps(step, envWithOlder, catalog, en)).toEqual(["Custom MCP has an older version in Staging and needs to be synced"]);
  });
});

describe("references between steps", () => {
  it("reads run inputs and step results once", () => {
    expect(promptReferences("{{ a }} {{分诊}} {{a}} {{分诊}}", ["分诊"])).toEqual([{ kind: "task", name: "a" }, { kind: "step", step: "分诊" }]);
    expect(promptReferences("{{{input.triage_result}}} {{text}}", ["分诊"], [{ id: "triage", name: "分诊" }])).toEqual([
      { kind: "step", step: "分诊" },
      { kind: "task", name: "text" },
    ]);
  });
  it("binds inputs to their sources", () => {
    expect(bindStep(triage.steps[2], triage.steps)).toEqual([
      { name: "triage", type: "string", required: true, source: "worknode:triage:result" },
      { name: "fix", type: "string", required: true, source: "worknode:fix:result" },
    ]);
    const mixed = { ...triage.steps[2], task: "{{text}} {{修复}}" };
    expect(bindStep(mixed, triage.steps).map((f) => [f.name, f.source])).toEqual([["text", "task:text"], ["fix", "worknode:fix:result"]]);
  });
  it("formats sizes", () => {
    expect([512, 18432, 3 * 1024 * 1024].map(formatBytes)).toEqual(["512 B", "18.0 KB", "3.0 MB"]);
  });
  it("renames references with the step", () => {
    const steps = renameStep(triage.steps, "triage", "初筛");
    expect(steps[0].name).toBe("初筛");
    expect(steps[1].task).toContain("{{初筛}}");
    expect(renameStep(triage.steps, "triage", "分诊")).toBe(triage.steps);
    expect(renameStep(triage.steps, "triage", " ")[1].task).toContain("{{分诊}}");
  });
  it("offers only steps that do not create a cycle", () => {
    expect(isUpstream(triage.steps, "triage", "note")).toBe(true);
    expect(isUpstream(triage.steps, "note", "triage")).toBe(false);
    expect(referenceCandidates(triage.steps, "fix").map((s) => s.id)).toEqual(["triage"]);
  });
});

describe("flow environment ownership", () => {
  it("preserves the directory while excluding missing, foreign and platform owners", () => {
    const owned = { ...dev, workspaceId: "workspace", scope: "workspace" as const };
    const directory = [
      { ...dev, id: "default", workspaceId: undefined },
      { ...owned, id: "foreign", workspaceId: "other" },
      { ...owned, id: "platform", scope: "platform" as const },
      owned,
    ];
    const before = structuredClone(directory);
    expect(flowEnvironments(directory, "workspace")).toEqual([owned]);
    expect(flowEnvironments(directory, "")).toEqual([]);
    expect(directory).toEqual(before);
  });
});

describe("flowIssues", () => {
  it("returns nothing for valid flows", () => {
    expect(flowIssues(single, SEED_ENVIRONMENTS, SEED_CAPABILITIES)).toEqual([]);
    expect(flowIssues(triage, SEED_ENVIRONMENTS, SEED_CAPABILITIES)).toEqual([]);
  });
  it("reports broken references, missing environment values without checking removed approval", () => {
    const steps = bindSteps([
      { ...triage.steps[0], name: "修复" },
      { ...triage.steps[1], task: "{{分诊}} {{修复}} {{回复}} {{坏-名字}}" },
      triage.steps[2],
    ]);
    const flow: FlowDefinition = { ...triage, environmentId: "prod", steps, };
    const wide = SEED_ENVIRONMENTS.map((e) => ({ ...e, capabilities: SEED_CAPABILITIES }));
    expect(flowIssues(flow, wide, SEED_CAPABILITIES).map((i) => i.message)).toEqual([
      "步骤重名：修复",
      "“修复”：生产缺少变量 GITHUB_TOKEN（GitHub MCP 要用）",
      "“修复”：“分诊”不是步骤名。输入名只能用字母、数字和下划线",
      "“修复”：“回复”不在这一步前面，先连线",
      "“修复”：“坏-名字”不是步骤名。输入名只能用字母、数字和下划线",
      "“修复”：生产缺少变量 GITHUB_TOKEN",
      "“回复”：“分诊”不是步骤名。输入名只能用字母、数字和下划线",
      "“回复”：生产缺少变量 GITHUB_TOKEN（GitHub MCP 要用）",
    ]);
  });
  it("checks required variables without requiring an environment capability list", () => {
    const prod = SEED_ENVIRONMENTS.find((e) => e.id === "prod")!;
    const step = newStep("a", "巡检", { task: "做事", capabilities: ["mcp/github@1.4.0", "skill/summarize@0.3.0"] });
    const flow: FlowDefinition = { ...single, environmentId: prod.id, steps: [step] };
    expect(flowIssues(flow, [prod], SEED_CAPABILITIES).map((i) => i.message)).toEqual(["生产缺少变量 GITHUB_TOKEN（GitHub MCP 要用）"]);
    expect(flowIssues(flow, [{ ...prod, values: [{ key: "GITHUB_TOKEN", updatedAt: "" }] }], SEED_CAPABILITIES)).toEqual([]);
  });
  it("reports a missing name and prompt", () => {
    const flow: FlowDefinition = { ...single, name: " ", steps: [newStep("a", "A", { task: "{{text}}" })], trigger: { kind: "manual" as const } };
    expect(flowIssues(flow, SEED_ENVIRONMENTS, SEED_CAPABILITIES).map((i) => i.message)).toEqual(["填写流程名称"]);
    expect(flowIssues(flow, SEED_ENVIRONMENTS, SEED_CAPABILITIES, en).map((i) => i.message)).toEqual(["Name the flow."]);
    const empty = { ...flow, name: "x", steps: [newStep("a", "A")], trigger: { kind: "webhook" as const } };
    expect(flowIssues(empty, SEED_ENVIRONMENTS, SEED_CAPABILITIES).map((i) => i.message)).toEqual(["填写 Prompt"]);
  });
});

describe("per-step environments", () => {
  const alertFix = SEED_FLOWS.find((f) => f.id === "alert-fix")!;
  it("checks each step against its own environment", () => {
    const [locate, repair] = alertFix.steps;
    expect(stepEnvironmentId(alertFix, locate)).toBe("prod");
    expect(stepEnvironmentId(alertFix, repair)).toBe("dev");
    expect(stepEnvironmentId({ ...alertFix, mode: "single" }, locate)).toBe("dev");
    expect(flowIssues(alertFix, SEED_ENVIRONMENTS, SEED_CAPABILITIES)).toEqual([]);
    const moved = { ...alertFix, steps: [locate, { ...repair, environmentId: "prod" }] };
    expect(flowIssues(moved, SEED_ENVIRONMENTS, SEED_CAPABILITIES).map((i) => i.message)).toEqual(["“修复”：生产缺少变量 GITHUB_TOKEN"]);
    const gone = { ...alertFix, steps: [{ ...locate, environmentId: "gone" }, repair] };
    expect(flowIssues(gone, SEED_ENVIRONMENTS, SEED_CAPABILITIES).map((i) => i.message)).toEqual(["“定位”：所选环境不可用，请选择本工作区的环境"]);
  });
  it("names what each environment lacks for the selected steps", () => {
    const [locate, repair] = alertFix.steps;
    expect(environmentMissing([repair], prod, SEED_CAPABILITIES)).toEqual(["GITHUB_TOKEN"]);
    expect(environmentMissing([locate, repair, triage.steps[0]], SEED_ENVIRONMENTS[1], SEED_CAPABILITIES)).toEqual([]);
    expect(environmentMissing([single.steps[0]], SEED_ENVIRONMENTS[1], SEED_CAPABILITIES)).toEqual(["release-check.DEPLOY_NAMESPACE", "KUBECONFIG"]);
    expect(environmentMissing([repair, triage.steps[0]], prod, SEED_CAPABILITIES)).toEqual(["GITHUB_TOKEN"]);
    expect(environmentOption("dev", "开发", [], zh)).toEqual({ value: "dev", label: "开发" });
    expect(environmentOption("prod", "生产", ["A", "B"], zh)).toEqual({ value: "prod", label: "生产", description: "缺少 A、B" });
    expect(environmentOption("prod", "生产", ["A", "B", "C"], zh).description).toBe("缺少 A、B 等 3 项");
    expect(environmentOption("prod", "Prod", ["A", "B", "C"], en).description).toBe("Missing 3 items, including A, B");
  });
  it("lists upstream steps in another environment", () => {
    expect(crossEnvironmentSources(alertFix, alertFix.steps[1]).map((s) => s.id)).toEqual(["locate"]);
    expect(crossEnvironmentSources(alertFix, alertFix.steps[0])).toEqual([]);
    expect(crossEnvironmentSources(triage, triage.steps[2])).toEqual([]);
  });
});

describe("helpers", () => {
  it("collects run inputs from every step", () => {
    expect(flowInputs(triage).map((f) => f.name)).toEqual(["text"]);
    const later = { ...triage, steps: triage.steps.map((s) => (s.id === "note" ? { ...s, task: `${s.task} {{ticket}}` } : s)) };
    expect(flowInputs(later).map((f) => f.name)).toEqual(["text", "ticket"]);
  });
  it("derives text parameters only from Prompt and drops stale declarations", () => {
    const flow: FlowDefinition = { ...triage, steps: triage.steps.slice(0, 2).map((step) => ({ ...step, task: "{{ value }} {{value}}", inputs: [{ name: "value", type: "number", required: false, source: "task:value" }, { name: "unused", type: "boolean" }] })) };
    expect(flowInputs(flow)).toEqual([{ name: "value", type: "string", required: false, source: "task:value" }]);
    expect(bindSteps(flow.steps).every((step) => step.inputs.length === 1 && !step.inputs[0].required)).toBe(true);
    const renamed = bindSteps(flow.steps.map((step) => ({ ...step, task: "{{renamed}}" })));
    expect(flowInputs({ ...flow, steps: renamed }).map((field) => field.name)).toEqual(["renamed"]);
    expect(bindSteps(renamed.map((step) => ({ ...step, task: "fixed" }))).every((step) => step.inputs.length === 0)).toBe(true);
  });
  it("labels each trigger", () => {
    expect(triggerLabel({ kind: "manual" })).toBe("手动");
    expect(triggerLabel({ kind: "webhook" })).toBe("Webhook（已弃用）");
    expect(triggerLabel({ kind: "event", connectorId: "github-com", eventTypes: ["github.push"] })).toBe("Connector 事件");
    expect(triggerLabel({ kind: "event", connectorId: "github-com", eventTypes: ["github.push"] }, en)).toBe("Connector event");
    expect(triggerLabel({ kind: "unsupported", raw: { kind: "api" } })).toBe("不支持的触发方式（api）");
  });
  it.each<[Partial<ScheduleTrigger>, string, string]>([
    [{ frequency: "minute" }, "每分钟", "Every minute"],
    [{ frequency: "hourly", minute: 0 }, "每小时", "Every hour"],
    [{ frequency: "hourly", minute: 5 }, "每小时第 05 分", "Every hour at :05"],
    [{ frequency: "daily", time: "09:00" }, "每天 09:00 (Asia/Shanghai)", "Every day at 09:00 (Asia/Shanghai)"],
    [{ frequency: "weekdays", time: "09:00" }, "工作日 09:00 (Asia/Shanghai)", "Weekdays at 09:00 (Asia/Shanghai)"],
    [{ frequency: "weekly", time: "18:30", days: [0, 1, 3] }, "每周一、周三、周日 18:30 (Asia/Shanghai)", "Every Mon, Wed, Sun at 18:30 (Asia/Shanghai)"],
    [{ frequency: "custom", cron: " 0 9 * * 1-5 " }, "自定义：0 9 * * 1-5 (Asia/Shanghai)", "Custom: 0 9 * * 1-5 (Asia/Shanghai)"],
  ])("labels the schedule %j", (patch, chinese, english) => {
    const trigger = { ...newSchedule("Asia/Shanghai"), ...patch };
    expect(triggerLabel(trigger)).toBe(chinese);
    expect(triggerLabel(trigger, en)).toBe(english);
  });
  it("blocks publishing a schedule with an invalid cron", () => {
    const flow = { ...triage, trigger: { ...newSchedule("UTC"), frequency: "custom" as const, cron: "0 9 * * MON" } };
    expect(flowIssues(flow, SEED_ENVIRONMENTS, SEED_CAPABILITIES).map((i) => i.message)).toContain("改正定时的 Cron");
    expect(flowIssues({ ...flow, trigger: { ...flow.trigger, cron: "0 9 * * 1" } }, SEED_ENVIRONMENTS, SEED_CAPABILITIES).map((i) => i.message)).not.toContain("改正定时的 Cron");
  });
  it("rejects self links, duplicates and cycles", () => {
    expect(dependencyError(triage.steps, "fix", "fix")).toBe("agents.flows.linkSelf");
    expect(dependencyError(triage.steps, "triage", "fix")).toBe("agents.flows.linkExists");
    expect(dependencyError(triage.steps, "fix", "triage")).toBe("agents.flows.linkCycle");
    expect(dependencyError([...triage.steps, newStep("x", "X")], "x", "note")).toBeNull();
  });
  it("builds the run and webhook commands", () => {
    const run = apiRunCommand(single, { text: "today" });
    expect(run).toContain('"$SKYMYTHOS_URL/api/v1/agent-flows/run-create"');
    expect(run).toContain("Authorization: Bearer $SKYMYTHOS_FLOW_TOKEN");
    expect(run).toContain("Idempotency-Key: $(uuidgen)");
    expect(run).toContain('"definitionId":"daily-release","inputs":{"text":"today"}');
    const hook = webhookCommand(single);
    expect(hook).toContain('"$SKYMYTHOS_WEBHOOK_URL"');
    expect(hook).toContain("$SKYMYTHOS_HOOK_SECRET");
  });
});

describe("event trigger issues", () => {
  const event = (patch: Partial<EventTrigger> = {}): EventTrigger => ({ kind: "event", connectorId: "github-com", eventTypes: ["github.push"], subject: "acme/widgets", ...patch });
  const messages = (trigger: EventTrigger) => flowIssues({ ...single, repositories: [{ connectorId: "github-com", url: "https://github.com/acme/widgets.git" }], trigger }, SEED_ENVIRONMENTS, SEED_CAPABILITIES).map((issue) => issue.message);
  it("accepts a complete event trigger", () => {
    expect(messages(event({ subject: "acme/widgets", mapping: { text: "title" } }))).toEqual([]);
    expect(messages(event())).not.toContain("选择 Git Connector");
  });
  it("requires a bound GitHub repository from the selected connector", () => {
    expect(messages(event({ subject: "" }))).toContain("仓库不在当前连接器的工作资料中，请重新选择。");
    expect(messages(event({ subject: "acme/other" }))).toContain("仓库不在当前连接器的工作资料中，请重新选择。");
    expect(messages(event({ connectorId: "other" }))).toContain("仓库不在当前连接器的工作资料中，请重新选择。");
    expect(messages(event({ eventTypes: ["linear.issue.create"], subject: "ENG" }))).toEqual([]);
  });
  it("requires a connector and at least one event type", () => {
    expect(messages(event({ connectorId: " " }))).toContain("选择 Git Connector");
    expect(messages(event({ eventTypes: [] }))).toContain("选择事件类型");
    expect(messages(event({ eventTypes: [" ", ""] }))).toContain("选择事件类型");
  });
  it("rejects duplicate, too many and too long values", () => {
    expect(messages(event({ eventTypes: ["github.push", "github.push"] }))).toContain("事件类型有重复");
    expect(messages(event({ eventTypes: Array.from({ length: 65 }, (_, index) => `github.type-${index}`) }))).toContain("事件类型最多选 64 个");
    expect(messages(event({ subject: "a".repeat(201) }))).toContain("仓库过滤最多 200 个字符");
    expect(messages(event({ subject: "a".repeat(200) }))).not.toContain("仓库过滤最多 200 个字符");
  });
  it("rejects a mapping key that is not a flow parameter", () => {
    expect(messages(event({ mapping: { text: "title" } }))).toEqual([]);
    expect(messages(event({ mapping: { ghost: "title" } }))).toContain("参数映射里的 ghost 不是流程参数");
  });
});

describe("flow state binding rules", () => {
  const withState = (patch: Partial<FlowDefinition> = {}): FlowDefinition => ({
    ...single,
    steps: [{ ...single.steps[0], task: "范围：{{text}}\n已报道：{{previous_state}}", outputs: [{ name: "state", type: "object" }] }],
    stateBinding: { from: "worknode:inspect:state", input: "previous_state" }, ...patch,
  });
  it("parses worknode:<step>:<output>", () => {
    expect(parseStateSource("worknode:brief:state")).toEqual({ stepId: "brief", output: "state" });
    for (const bad of ["", "task:a", "worknode:a", "worknode:a:b:c", "worknode::b"]) expect(parseStateSource(bad)).toBeNull();
  });
  it("hides the state input from run inputs", () => {
    expect(flowInputs(withState()).map((f) => f.name)).toEqual(["text"]);
    expect(flowInputs({ ...withState(), stateBinding: undefined }).map((f) => f.name)).toEqual(["text", "previous_state"]);
    expect(apiRunCommand(withState(), Object.fromEntries(flowInputs(withState()).map((f) => [f.name, ""])))).not.toContain("previous_state");
  });
  it("reports a binding the server would reject", () => {
    const messages = (flow: FlowDefinition) => flowIssues(flow, SEED_ENVIRONMENTS, SEED_CAPABILITIES).map((i) => i.message).filter((m) => m.includes("跨运行状态"));
    expect(messages(withState())).toEqual([]);
    expect(messages({ ...withState(), stateBinding: undefined })).toEqual([]);
    const unreferenced = withState({ steps: [{ ...withState().steps[0], task: "范围：{{text}}" }] });
    expect(messages(unreferenced)).toEqual(["跨运行状态的来源 worknode:inspect:state 或目标参数 previous_state 已不存在"]);
    const noOutput = withState({ steps: [{ ...withState().steps[0], outputs: [] }] });
    expect(messages(noOutput)).toHaveLength(1);
    expect(messages(withState({ stateBinding: { from: "bad", input: "previous_state" } }))).toHaveLength(1);
  });
});
