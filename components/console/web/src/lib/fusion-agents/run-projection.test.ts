import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import type { CoworkNodeResult, CoworkRun } from "../../api/generated/models";
import type { KernelDefinition, KernelNode } from "./kernel-mapping";
import { translate, type MessageKey } from "../i18n";
import { apiTokenIdFromSource, conclusionText, countCompletedSteps, deferredText, orderWorkNodes, projectRun, projectRunTrigger, runActiveMillis, runConclusion, runEnvironments, runModels, runSource, runStatus, runSummary, runText } from "./run-projection";

const zh = (text: string) => runText((key, values) => translate("zh-CN", key, values), text);
const en = (text: string) => runText((key, values) => translate("en", key, values), text);
const label = (key: MessageKey) => translate("zh-CN", key);

const node = (id: string, name: string): KernelNode => ({ id, name, task: "p", inputs: [], outputs: [], agentRef: { assetId: "hub-agent", releaseId: "hub-release", version: "1.0.0", digest: "a".repeat(64) }, model: "m", modelMode: "fixed", timeout: "60m", retries: "0" });

/** a → b → c，a → d。 */
const def: KernelDefinition = {
  id: "flow-1", workspaceId: "ws-1", name: "巡检", description: "", revision: 3, executionClass: "job", activation: "manual",
  environmentId: "env-a",
  workGraph: { workNodes: [node("a", "定位"), node("b", "审批后修复"), node("c", "回复"), node("d", "汇总")], edges: [{ source: "a", target: "b" }, { source: "b", target: "c" }, { source: "a", target: "d" }] },
};

const usage = (inputTokens: number, costMicros: number, costKnown = true) => ({ inputTokens, outputTokens: inputTokens / 2, costMicros, costKnown });
const file = (name: string) => ({ uri: `s3://fusion-artifacts/ws-1/runs/r1/a/${name}`, name, mediaType: "text/csv", sizeBytes: 12, sha256: "0".repeat(64) });

function run(patch: Partial<CoworkRun> = {}): CoworkRun {
  return { id: "r1", workspaceId: "ws-1", definitionId: "flow-1", revision: 3, digest: "d", status: "running", inputs: { text: "告警", count: 2 }, nodes: [], createdBy: "u", createdAt: "2026-10-07T01:00:00Z", updatedAt: "2026-10-07T01:00:00Z", ...patch };
}

const waitingRun = () => run({
  status: "waiting", usage: usage(100,400),
  nodes: [
    { id: "a", status: "succeeded", attempt: 1, output: { result: "根因是配置", files: [file("hello.csv"), { bad: true }] }, startedAt: "2026-10-07T01:00:01Z", finishedAt: "2026-10-07T01:00:05Z", usage: usage(100, 400) },
    { id: "b", status: "waiting", attempt: 0 },
    { id: "c", status: "blocked", attempt: 0 },
    { id: "d", status: "blocked", attempt: 0 },
  ],
});

describe("orderWorkNodes", () => {
  it("orders nodes by the work graph even when the definition list is shuffled", () => {
    const brief = {
      ...def,
      workGraph: {
        workNodes: [node("deliver", "投递简报"), node("collect", "收集素材"), node("summarize", "撰写摘要")],
        edges: [{ source: "collect", target: "summarize" }, { source: "summarize", target: "deliver" }],
      },
    };
    expect(orderWorkNodes(brief).map((n) => n.id)).toEqual(["collect", "summarize", "deliver"]);
  });
});

describe("projectRun", () => {
  it("shows waiting runs and steps that wait for an upstream step", () => {
    const detail = projectRun(waitingRun(), def);
    expect(detail.status).toBe("waiting");
    expect(detail.steps.map((s) => [s.id, s.status, label(s.label)])).toEqual([["a", "succeeded", "已完成"], ["b", "waiting", "等待恢复"], ["c", "blocked", "等待上游步骤"], ["d", "blocked", "已跳过"]]);
    expect(detail).toMatchObject({ id: "r1", flowId: "flow-1", flowName: "巡检", revision: 3, environmentId: "env-a", trial: false, inputs: { text: "告警", count: 2 }, effects: [] });
    expect(zh(detail.source)).toBe("手动");
    expect(detail.conclusion).toBe("根因是配置");
    expect(runConclusion(run({ status: "succeeded", nodes: [{ id: "a", status: "succeeded", attempt: 1, output: { text: "Managed worker text output" } }] }))).toBe("Managed worker text output");
  });
  it("collects artifacts and uses canonical run usage", () => {
    const detail = projectRun(waitingRun(), def);
    expect(detail.artifacts).toEqual([{ stepId: "a", stepName: "定位", file: file("hello.csv") }]);
    expect(detail.usage).toEqual(usage(100, 400));
    expect(detail.steps[0].usage).toEqual(usage(100, 400));
    expect(projectRun(run({nodes:waitingRun().nodes}),def).usage).toBeNull();
  });
  it("records node events in time order", () => {
    const detail = projectRun(waitingRun(), def);
    expect(detail.events.map((e) => [zh(e.text), e.tone])).toEqual([["运行开始", undefined], ["“定位”开始", undefined], ["“定位”已完成", "ok"]]);
    expect(detail.events.map((e) => en(e.text))).toEqual(["Run started", "定位 started", "定位 finished"]);
  });
  it("ignores Go zero times on nodes that did not start or finish", () => {
    const zero = "0001-01-01T00:00:00Z";
    const nodes = waitingRun().nodes.map((n) => (n.id === "a" ? n : { ...n, startedAt: zero, finishedAt: zero }));
    const detail = projectRun(run({ status: "waiting", nodes }), def);
    expect(detail.events.map((e) => zh(e.text))).toEqual(["运行开始", "“定位”开始", "“定位”已完成"]);
    expect(detail.conclusion).toBe("根因是配置");
  });
  it("does not treat an earlier succeeded node as the conclusion when the run failed", () => {
    const failed = run({
      status: "failed", failure: "node_failed:b", usage:usage(200,800),activeMillis: 42_000,
      nodes: [
        { id: "a", status: "succeeded", attempt: 1, model: "gpt-4", output: { result: "共收集 12 条资讯。" }, startedAt: "2026-10-07T01:00:01Z", finishedAt: "2026-10-07T01:00:10Z", usage: usage(200, 800) },
        { id: "b", status: "failed", attempt: 2, model: "gpt-4", error: "timeout", finishedAt: "2026-10-07T01:00:42Z" },
        { id: "c", status: "waiting", attempt: 0 },
      ],
    });
    const detail = projectRun(failed, def);
    expect(zh(detail.conclusion)).toBe("步骤「审批后修复」失败：会话执行超时，请稍后重试或拆分任务复杂度。");
    expect(detail.steps).toHaveLength(4);
    expect(detail.steps[0]).toMatchObject({ id: "a", status: "succeeded", model: "gpt-4", attempt: 1, durationMillis: 9000, usage: usage(200, 800) });
    expect(detail.steps[1]).toMatchObject({ id: "b", status: "failed", error: "timeout", attempt: 2 });
    expect(detail.steps[2]).toMatchObject({ id: "c", status: "waiting", attempt: 0 });
    expect(detail.usage).toEqual(usage(200, 800));
    expect(detail.activeMillis).toBe(42_000);
    expect(runActiveMillis(run({ createdAt: "2026-10-07T01:00:00Z", updatedAt: "2026-10-07T01:01:30Z" }))).toBeNull();
  });

  it("explains a failed run", () => {
    const failed = run({ status: "failed", failure: "budget_exceeded", nodes: [{ id: "a", status: "failed", attempt: 1, error: "budget", finishedAt: "2026-10-07T01:00:03Z" }] });
    const detail = projectRun(failed, def);
    expect(detail.status).toBe("failed");
    expect(zh(detail.conclusion)).toBe("超过预算，已停止。调高预算再试");
    expect(en(detail.conclusion)).toBe("Went over budget. Raise the budget and try again.");
    expect(detail.steps[0]).toMatchObject({ status: "failed", label: "agents.runs.step.failed", error: "budget" });
    expect(detail.steps[1]).toMatchObject({ status: "pending", label: "agents.runs.step.pending" });
    expect(zh(detail.events.at(-1)!.text)).toBe("“定位”失败");
    expect(detail.events.at(-1)!.tone).toBe("error");
    expect(zh(runConclusion(run({ status: "failed", failure: "run_timeout" })))).toBe("等了太久，已停止。调高时间上限再试");
    expect(zh(runConclusion(run({ status: "failed" })))).toBe("运行失败，原因不明");
    expect(zh(runConclusion(run({ status: "failed", failure: "other_reason" })))).toBe("运行失败：other_reason");
  });

  it("explains sandbox failures in Chinese and labels an unknown step", () => {
    const lost = run({
      status: "failed", failure: "sandbox_lost",
      nodes: [{
        id: "a", status: "unknown", attempt: 1, error: "Sandbox lost",
        attempts: [{ runId: "r1", id: "x", nodeId: "a", number: 1, generation: 1, status: "unknown", error: "Sandbox lost" }],
      }],
    });
    const detail = projectRun(lost, def);
    expect(zh(detail.conclusion)).toBe("运行环境丢失，结果未知。不会自动重试");
    expect(en(detail.conclusion)).toBe("The sandbox disappeared. The outcome is unknown. Automatic retry is off.");
    expect(zh(detail.conclusion)).not.toContain("sandbox_lost");
    expect(detail.steps[0]).toMatchObject({ status: "unknown", label: "agents.runs.step.unknown" });
    expect(label(detail.steps[0]!.label)).toBe("状态未知");
    expect(zh(runConclusion(run({ status: "failed", failure: "sandbox_start_timeout" })))).toBe("运行环境没有按时就绪，已停止");
    expect(zh(runConclusion(run({ status: "failed", failure: "sandbox_deadline_exceeded" })))).toBe("运行环境超过时限，已停止");
    expect(zh(runConclusion(run({ status: "canceled", failure: "sandbox_lost" })))).toBe("运行环境丢失，结果未知。不会自动重试");
  });
  it("marks a trial run", () => {
    const trial = projectRun(run({ trial: true, trigger: { kind: "trial", eventId: "", source: "", type: "" }, environment: { environmentId: "env-x", revision: 1, capabilities: [] } }), def);
    expect(trial).toMatchObject({ trial: true, status: "running", environmentId: "env-x", deliverTo: null, delivery: null });
    expect([zh(trial.source), zh(trial.conclusion)]).toEqual(["试运行", "正在运行"]);
  });
  it("projects how the flow state was loaded", () => {
    expect(projectRun(run({ state: { fromRunId: "r0", status: "loaded" } }), def).state).toEqual({ fromRunId: "r0", status: "loaded" });
    expect(projectRun(run({ state: { status: "empty" } }), def).state).toEqual({ fromRunId: undefined, status: "empty" });
    expect(projectRun(run(), def)).not.toHaveProperty("state");
  });
  it("keeps the frozen deliver target", () => {
    expect(projectRun(run({ deliverTo: { externalChatId: "oc_1" } }), def).deliverTo).toBe("oc_1");
  });
  it("projects IM delivery from run-get", () => {
    const delivered = projectRun(run({
      status: "succeeded",
      deliverTo: { externalChatId: "oc_1" },
      delivery: { status: "sent", attempts: 1, updatedAt: "2026-10-07T02:00:00Z" },
    }), def);
    expect(delivered.delivery).toEqual({ status: "sent", attempts: 1, updatedAt: "2026-10-07T02:00:00Z" });
  });
  it("labels the trigger source", () => {
    const event = (source: string) => run({ trigger: { kind: "event", eventId: "e", source, type: "t" } });
    expect(zh(runSource(event("flow-schedule:ws-1/flow-1")))).toBe("定时");
    expect(en(runSource(event("flow-schedule:ws-1/flow-1")))).toBe("Scheduled");
    expect(zh(runSource(event("webhook:ws-1/flow-1")))).toBe("Webhook");
    expect(zh(runSource(event("routine:x")))).toBe("事件");
    expect(zh(runSource(run({ trigger: { kind: "manual", eventId: "e", source: "console", type: "t" } })))).toBe("手动");
    expect(zh(runSource(run({ trigger: { kind: "api" as "manual", eventId: "e", source: "api:tok-1", type: "cowork.run.requested" } })))).toBe("API");
  });
  it("projects API trigger source and fallback attempts", () => {
    const apiRun = run({
      trigger: { kind: "api" as "manual", eventId: "idem-1", source: "api:fsk_tok99", type: "cowork.run.requested" },
      nodes: [{
        id: "a", status: "failed", attempt: 2, model: "fb-model", error: "last",
        attempts: [
          { runId: "r1", id: "x1", nodeId: "a", number: 1, generation: 1, status: "failed", model: "main-model", error: "e1" },
          { runId: "r1", id: "x2", nodeId: "a", number: 2, generation: 1, status: "failed", model: "fb-model", error: "last" },
        ],
      }],
    });
    const withFallback = { ...def, workGraph: { ...def.workGraph, workNodes: [{ ...def.workGraph.workNodes[0], fallbackModel: "fb-model" }] } };
    const detail = projectRun(apiRun, withFallback);
    expect(projectRunTrigger(apiRun)).toEqual({ kind: "api", tokenId: "fsk_tok99", eventId: "idem-1" });
    expect(apiTokenIdFromSource("api:fsk_tok99")).toBe("fsk_tok99");
    expect(detail.triggerSource).toEqual({ kind: "api", tokenId: "fsk_tok99", eventId: "idem-1" });
    expect(detail.steps[0].attempts).toEqual([
      { id: "x1", generation: 1, number: 1, status: "failed", model: "main-model", error: "e1" },
      { id: "x2", generation: 1, number: 2, status: "failed", model: "fb-model", error: "last" },
    ]);
  });
  it("shows each failed attempt and the later retry on the timeline, sorted by number", () => {
    const failedAt = "2026-10-07T01:00:08Z";
    const retriedAt = "2026-10-07T01:00:20Z";
    const detail = projectRun(run({
      status: "succeeded",
      nodes: [{
        id: "a", status: "succeeded", attempt: 2, model: "main-model",
        startedAt: "2026-10-07T01:00:01Z", finishedAt: retriedAt,
        attempts: [
          { runId: "r1", id: "x2", nodeId: "a", number: 2, generation: 1, status: "succeeded", model: "main-model", finishedAt: retriedAt },
          { runId: "r1", id: "x1", nodeId: "a", number: 1, generation: 1, status: "failed", model: "main-model", error: "boom", finishedAt: failedAt, startedAt: "2026-10-07T01:00:02Z" },
        ],
      }],
    }), def);
    const clockOf = (iso: string) => {
      const date = new Date(iso);
      return [date.getHours(), date.getMinutes(), date.getSeconds()].map((n) => String(n).padStart(2, "0")).join(":");
    };
    expect(detail.steps[0].attempts).toEqual([
      { id: "x1", generation: 1, number: 1, status: "failed", model: "main-model", error: "boom", at: clockOf(failedAt), atIso: failedAt },
      { id: "x2", generation: 1, number: 2, status: "succeeded", model: "main-model", error: undefined, at: clockOf(retriedAt), atIso: retriedAt },
    ]);
    expect(detail.events.map((event) => [zh(event.text), event.tone, event.at])).toEqual([
      ["运行开始", undefined, clockOf("2026-10-07T01:00:00Z")],
      ["“定位”第 1 次尝试失败", "error", clockOf(failedAt)],
      ["“定位”第 2 次尝试已完成", "ok", clockOf(retriedAt)],
    ]);
    expect(zh(detail.events.map((event) => event.text).join("\n"))).not.toContain("“定位”已完成");
  });
  it("keeps the node result when attempts have no clock", () => {
    const detail = projectRun(run({
      status: "failed", failure: "node_failed:a",
      nodes: [{
        id: "a", status: "failed", attempt: 1, error: "e", finishedAt: "2026-10-07T01:00:03Z",
        attempts: [{ runId: "r1", id: "x", nodeId: "a", number: 1, generation: 1, status: "failed", error: "e", finishedAt: "0001-01-01T00:00:00Z" }],
      }],
    }), def);
    expect(detail.steps[0].attempts?.[0]).not.toHaveProperty("at");
    expect(zh(detail.events.at(-1)!.text)).toBe("“定位”失败");
  });
  it("maps kernel statuses for the page", () => {
    expect(["queued", "canceling", "running"].map(runStatus)).toEqual(["queued", "running", "running"]);
    expect(["waiting", "succeeded", "failed", "canceled"].map(runStatus)).toEqual(["waiting", "succeeded", "failed", "canceled"]);
    expect(zh(runConclusion(run({ status: "queued" })))).toBe("排队中，尚未开始");
    expect(runActiveMillis(run({ status: "queued" }))).toBeNull();
    expect(projectRun(run({ status: "queued" }), def)).toMatchObject({ status: "queued", activeMillis: null });
    expect(zh(runConclusion(run({ status: "canceled" })))).toBe("运行已取消");
    expect(zh(runConclusion(run({ status: "canceled", failure: "approval_rejected" })))).toBe("审批被拒绝，运行已停止");
    expect(zh(runConclusion(run({ status: "canceled", failure: "other_reason" })))).toBe("运行已取消：other_reason");
    expect(zh(runConclusion(run({ status: "succeeded" })))).toBe("运行完成");
    expect(zh(runConclusion(run({ status: "waiting" })))).toBe("等待恢复");
  });
});

describe("conclusion", () => {
  it("takes the result of the latest succeeded node, and the larger id on a tie", () => {
    const at = "2026-10-07T01:00:05Z";
    expect(conclusionText([
      { id: "a", status: "succeeded", attempt: 1, output: { result: "早" }, finishedAt: "2026-10-07T01:00:01Z" },
      { id: "c", status: "succeeded", attempt: 1, output: { result: "c 晚" }, finishedAt: at },
      { id: "d", status: "succeeded", attempt: 1, output: { result: "d 晚" }, finishedAt: at },
      { id: "b", status: "succeeded", attempt: 1, output: { result: "b 晚" }, finishedAt: at },
      { id: "z", status: "failed", attempt: 1, output: { result: "失败的不算" }, finishedAt: "2026-10-07T02:00:00Z" },
      { id: "y", status: "succeeded", attempt: 1, output: { result: 42 }, finishedAt: "2026-10-07T02:00:00Z" },
    ])).toBe("d 晚");
    expect(conclusionText([{ id: "a", status: "succeeded", attempt: 1, output: { result: "" } }, { id: "b", status: "succeeded", attempt: 1, output: { result: "无时间" } }])).toBe("无时间");
    expect(conclusionText([])).toBeNull();
  });

  /** run-list 的 SQL 用同一组用例检查，两边的结论规则必须一致。 */
  const cases = JSON.parse(readFileSync(join(process.cwd(), "../../../contracts/automation/v1/testdata/run-conclusion.json"), "utf8")) as { name: string; nodes: CoworkNodeResult[]; conclusion: string | null }[];
  it.each(cases)("matches the run-list rule: $name", ({ nodes, conclusion }) => {
    expect(conclusionText(nodes)).toBe(conclusion);
  });

  /** origin/main 的运行列表用完整的运行调用 projectRun。现在 run-list 只返回 conclusion，列表行的结论文字必须相同。 */
  const states: Partial<CoworkRun>[] = [
    { status: "queued" }, { status: "running" }, { status: "canceling" }, { status: "waiting" }, { status: "succeeded" },
    { status: "failed" }, { status: "failed", failure: "run_timeout" }, { status: "failed", failure: "other_reason" },
    { status: "canceled" }, { status: "canceled", failure: "approval_rejected" },
  ];
  it.each(cases)("shows the same list conclusion as the full run: $name", ({ nodes, conclusion }) => {
    for (const state of states) {
      const merged = run({ ...state, nodes });
      const full = projectRun(merged, def).conclusion;
      const status = runStatus(merged.status);
      if (status !== "failed" && status !== "canceled") {
        expect(runSummary(run({ ...state, nodes: [], conclusion })).conclusion).toBe(full);
        expect(zh(runSummary(run({ ...state, nodes: [], conclusion })).conclusion)).toBe(zh(runConclusion(merged)));
      }
      expect(zh(runConclusion(merged))).toBe(zh(full));
    }
  });

  it("explains the status when the run-list item has no conclusion", () => {
    expect(zh(runSummary(run({ status: "succeeded", nodes: [] })).conclusion)).toBe("运行完成");
    expect(zh(runSummary(run({ status: "succeeded", nodes: [], conclusion: null })).conclusion)).toBe("运行完成");
    expect(runSummary(run({ status: "succeeded", nodes: [], conclusion: "" })).conclusion).toBe("");
    expect(zh(runSummary(run({ status: "waiting", nodes: [], conclusion: null })).conclusion)).toBe("等待恢复");
  });
});

describe("countCompletedSteps", () => {
  it("counts succeeded steps and leaves failed, canceled, blocked, and waiting steps out", () => {
    expect(countCompletedSteps([
      { status: "succeeded" },
      { status: "failed" },
      { status: "canceled" },
      { status: "blocked" },
      { status: "waiting" },
      { status: "pending" },
      { status: "running" },
    ])).toBe(1);
    expect(countCompletedSteps([])).toBe(0);
  });
});

describe("deferred text", () => {
  it("translates marked text and keeps user text as is", () => {
    expect(zh(deferredText("agents.runs.event.stepStarted", { name: "汇总" }))).toBe("“汇总”开始");
    expect(zh("根因是配置")).toBe("根因是配置");
    expect(zh("\u0000not json")).toBe("not json");
  });
});

describe("frozen snapshots", () => {
  const capability = { kind: "skill" as const, name: "报告", ref: "skill/report@1.0.0", digest: "sha256:aaa", workspaceId: "ws-1" };
  const snapshot = (environmentId: string) => ({ environmentId, revision: 2, capabilities: [capability] });

  it("prefers the per-environment map and keeps kind, name, ref and digest only", () => {
    const frozen = projectRun(run({ environment: snapshot("env-a"), environments: { "env-a": snapshot("env-a"), "env-b": snapshot("env-b") } }), def);
    expect(frozen.environments.map((e) => e.environmentId)).toEqual(["env-a", "env-b"]);
    expect(frozen.environments[0]).toEqual({ environmentId: "env-a", revision: 2, capabilities: [{ kind: "skill", name: "报告", ref: "skill/report@1.0.0", digest: "sha256:aaa" }] });
  });

  it("falls back to the single default environment of an older run and returns nothing without one", () => {
    expect(runEnvironments(run({ environment: snapshot("env-a") })).map((e) => e.environmentId)).toEqual(["env-a"]);
    expect(runEnvironments(run())).toEqual([]);
  });

  it("projects model bindings without pricing, gateway ids or secrets", () => {
    const binding = { ref: "gw::m", gatewayId: "gw", model: "m", modelId: "m-1", protocol: "anthropic", pricing: { in: 1 }, gatewayRevision: 4, credentialRevision: 7, credentialSource: "workspace" as const };
    expect(runModels(run({ models: [binding] }))).toEqual([{ ref: "gw::m", model: "m", protocol: "anthropic", gatewayRevision: 4, credentialRevision: 7, credentialSource: "workspace" }]);
    expect(runModels(run())).toEqual([]);
  });
});


describe("recorded run metrics", () => {
  it.each([0, 42000, undefined])("uses only recorded execution time (%s), including while waiting", (activeMillis) => {
    const source = run({ status: "waiting", activeMillis, updatedAt: "2026-10-08T01:00:00Z" });
    expect(runActiveMillis(source)).toBe(activeMillis ?? null);
    expect(runSummary(source).activeMillis).toBe(activeMillis ?? null);
    expect(runActiveMillis({ ...source, status: "queued" })).toBeNull();
  });

  it("uses the same server total in detail and list", () => {
    const source = run({ nodes: [{ id: "a", status: "succeeded", attempt: 1, usage: usage(10, 500000) }] });
    const total = { inputTokens: 10, outputTokens: 5, costMicros: 500000, costKnown: true };
    expect(projectRun({ ...source, usage: total }, def).usage).toEqual(total);
    expect(runSummary({ ...source, nodes: [], usage: total }).usage).toEqual(total);
    expect(projectRun({ ...source, nodes: [] }, def).usage).toBeNull();
    expect(runSummary(run({ nodes: [] })).usage).toBeNull();
  });
});
