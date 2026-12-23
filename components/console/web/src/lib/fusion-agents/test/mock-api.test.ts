import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MockFusionAgentsApi } from "./mock-api";

describe("MockFusionAgentsApi", () => {
  beforeEach(() => { vi.useFakeTimers(); });
  afterEach(() => { vi.useRealTimers(); });

  it("lists flows with the latest non-trial run", async () => {
    const api = new MockFusionAgentsApi();
    const flows = await api.listFlows();
    expect(flows.find((f) => f.id === "daily-release")?.lastRun?.status).toBe("waiting");
    expect(flows.find((f) => f.id === "weekly")?.lastRun).toBeNull();
    expect(flows.find((f) => f.id === "alert-fix")).not.toHaveProperty("environmentIds");
    const envs = await api.listEnvironments();
    expect(envs.map((e) => e.name)).toEqual(["开发", "测试", "生产"]);
    expect(envs.find((e) => e.id === "prod")?.usedBy).toEqual([
      { flowId: "daily-release", flowName: "每日发布巡检", valueKeys: ["KUBECONFIG"], capabilities: ["skill/release-check@1.2.0", "mcp/monitor@2.3.0", "cli/kubectl@1.31.2"] },
      { flowId: "nightly-cost", flowName: "夜间成本巡检", valueKeys: [], capabilities: ["mcp/monitor@2.3.0", "skill/summarize@0.3.0"] },
      { flowId: "alert-fix", flowName: "告警定位与修复", valueKeys: [], capabilities: ["mcp/monitor@2.3.0"] },
    ]);
    expect(await api.listCapabilities([])).toEqual([]);
    expect((await api.listGroups()).map((g) => g.name)).toEqual(["发布群", "研发群"]);
  });

  it("creates, saves and publishes a development flow after its checks pass", async () => {
    const api = new MockFusionAgentsApi();
    const listener = vi.fn();
    const stop = api.subscribe(listener);
    const flow = await api.createFlow();
    await expect(api.transitionFlow(flow.id, "publish")).rejects.toMatchObject({ code: "cowork.invalid", reason: "填写 Prompt" });
    const assigned = await api.assignAgent(flow.id, flow.steps[0].id, { agentId: "ma-engineer", version: 2 });
    await expect(api.transitionFlow(flow.id, "publish")).rejects.toMatchObject({ reason: "填写 Prompt" });
    const configured = await api.saveFlow({ ...assigned, name: "日报", steps: [{ ...assigned.steps[0], task: "写日报" }] }, { draftOnly: true });
    expect(configured).toMatchObject({ state: "draft", publishedRevision: null, changed: true });
    await api.saveFlow(configured, { draftOnly: false });
    await api.saveFlow({ ...(await api.getFlow(flow.id)), deliverTo: "oc_gone" }, { draftOnly: true });
    await expect(api.transitionFlow(flow.id, "publish")).rejects.toMatchObject({ code: "cowork.invalid", reason: expect.stringContaining("deliver_target_invalid") });
    await api.saveFlow({ ...(await api.getFlow(flow.id)), deliverTo: "oc_release" });
    const saved = await api.getFlow(flow.id);
    expect(saved).toMatchObject({ state: "active", publishedRevision: saved.draftRevision, changed: false });
    expect(await api.getFlow(flow.id, saved.publishedRevision!)).toMatchObject({ name: "日报", deliverTo: "oc_release" });
    expect(listener).toHaveBeenCalled();
    stop();
  });

  it("pauses, resumes and versions edits of a published flow", async () => {
    const api = new MockFusionAgentsApi();
    expect((await api.transitionFlow("issue-triage", "pause")).state).toBe("paused");
    await expect(api.transitionFlow("issue-triage", "pause")).rejects.toThrow("当前状态不能暂停");
    const flow = await api.getFlow("issue-triage");
    const saved = await api.saveFlow({ ...flow, name: "分诊", state: "active" });
    expect(saved).toMatchObject({ state: "paused", changed: false, draftRevision: 6, publishedRevision: 6 });
    expect(await api.getFlow("issue-triage", 6)).toMatchObject({ state: "paused", name: "分诊" });
    expect((await api.transitionFlow("issue-triage", "resume")).state).toBe("active");
  });

  it("publishes edits directly, even to production", async () => {
    const api = new MockFusionAgentsApi();
    const flow = await api.getFlow("daily-release");
    expect(flow).toMatchObject({ state: "active", changed: true, draftRevision: 4, publishedRevision: 3 });
    expect(await api.transitionFlow("daily-release", "publish")).toMatchObject({ state: "active", changed: false, publishedRevision: 4 });
    expect(await api.listWaits()).toHaveLength(1);
  });

  it("creates, edits and deletes environments without returning values", async () => {
    const api = new MockFusionAgentsApi();
    const input = { name: "预发", description: " 预发集群 ", values: [{ key: "TOKEN", value: "secret" }], assetValues: [{ capabilityId: "mcp/monitor@2.3.0", key: "URL", value: "https://m" }] };
    const env = await api.createEnvironment(input);
    expect(env).toMatchObject({ description: "预发集群", values: [{ key: "TOKEN", updatedAt: "刚刚" }], assetValues: [{ capabilityId: "mcp/monitor@2.3.0", key: "URL", updatedAt: "刚刚" }], revision: 1 });
    expect(JSON.stringify(env)).not.toContain("https://m");
    expect(JSON.stringify(env)).not.toContain("secret");
    await expect(api.createEnvironment({ ...input, values: [{ key: "bad" }] })).rejects.toThrow("这个名称已经有了");
    const saved = await api.saveEnvironment("prod", { name: "生产", description: "", values: [{ key: "KUBECONFIG" }, { key: "NEW", value: "v" }], assetValues: [{ capabilityId: "mcp/monitor@2.3.0", key: "URL" }, { capabilityId: "mcp/monitor@2.3.0", key: "TOKEN", value: "t" }] });
    expect(saved.values).toEqual([{ key: "KUBECONFIG", updatedAt: "10-02" }, { key: "NEW", updatedAt: "刚刚" }]);
    expect(saved.assetValues).toEqual([{ capabilityId: "mcp/monitor@2.3.0", key: "URL", updatedAt: "10-02" }, { capabilityId: "mcp/monitor@2.3.0", key: "TOKEN", updatedAt: "刚刚" }]);
    expect(saved.revision).toBe(4);
    await expect(api.deleteEnvironment("prod")).rejects.toThrow("3 个编排在用这个环境");
    await api.deleteEnvironment(env.id);
    expect((await api.listEnvironments()).some((e) => e.id === env.id)).toBe(false);
    await expect(api.saveEnvironment(env.id, input)).rejects.toThrow("不存在");
  });

  it("deduplicates runs and completes without approval", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 5 });
    const first = await api.requestRun({ flowId: "daily-release", inputs: { text: "x" }, trial: false, idempotencyKey: "k1" });
    const again = await api.requestRun({ flowId: "daily-release", inputs: { text: "x" }, trial: false, idempotencyKey: "k1" });
    expect(again.runId).toBe(first.runId);
    await vi.advanceTimersByTimeAsync(5);
    expect((await api.listWaits()).some((w) => w.runId === first.runId)).toBe(false);
    const done = await api.getRun(first.runId);
    expect(done.status).toBe("succeeded");
    expect(done.artifacts).toHaveLength(1);
    expect(done.artifacts[0]).toMatchObject({ stepId: "inspect", stepName: "巡检" });
    expect(done.artifacts[0].file.uri).toMatch(new RegExp(`^s3://fusion-artifacts/core-platform/runs/${first.runId}/inspect/report-`));
    expect(done.effects[0]).toMatchObject({ target: "oc_release", status: "delivered", attachments: [done.artifacts[0].file.name] });
    expect(await api.artifactDownloadUrl(first.runId, done.artifacts[0].file.uri)).toMatch(/^data:text\/markdown/);
    await expect(api.artifactDownloadUrl(first.runId, "s3://other")).rejects.toThrow("产物不存在");
  });

  it("ignores removed approval decisions and finishes a trial without sending", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 5 });
    await api.resolveWait("w-1", { kind: "reject" });
    expect((await api.getRun("r-1006a")).status).toBe("waiting");
    await api.resolveWait("missing", { kind: "approve" });
    const { runId } = await api.requestRun({ flowId: "weekly", inputs: {}, trial: true, idempotencyKey: "k2" });
    await vi.advanceTimersByTimeAsync(5);
    const trial = await api.getRun(runId);
    expect(trial.status).toBe("succeeded");
    expect(trial.effects).toEqual([]);
    expect(trial.conclusion).toContain("试运行完成");
    await expect(api.getRun("nope")).rejects.toThrow("不存在");
    await expect(api.getFlow("nope")).rejects.toThrow("不存在");
  });

  it("duplicates and deletes flows", async () => {
    const api = new MockFusionAgentsApi();
    const copy = await api.duplicateFlow("daily-release");
    expect(copy).toMatchObject({ name: "每日发布巡检副本", state: "draft", publishedRevision: null, trigger: { kind: "manual" } });
    await api.deleteFlow(copy.id);
    expect((await api.listFlows()).some((f) => f.id === copy.id)).toBe(false);
    await expect(api.deleteFlow(copy.id)).rejects.toThrow("不存在");
  });

  it("runs every step without an approval gate", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 5 });
    const { runId } = await api.requestRun({ flowId: "alert-fix", inputs: { alert: "ALT-1" }, trial: true, idempotencyKey: "k4" });
    await vi.advanceTimersByTimeAsync(5);
    expect((await api.getRun(runId)).status).toBe("succeeded");
    expect((await api.listWaits()).some((w) => w.runId === runId)).toBe(false);
  });

  it("cancels a waiting run and closes its wait", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 5 });
    await api.cancelRun("r-1006a");
    expect((await api.getRun("r-1006a")).status).toBe("canceled");
    expect((await api.listWaits()).some((w) => w.runId === "r-1006a")).toBe(false);
    await api.cancelRun("r-1005a");
    expect((await api.getRun("r-1005a")).status).toBe("succeeded");
    const { runId } = await api.requestRun({ flowId: "weekly", inputs: {}, trial: true, idempotencyKey: "k3" });
    await api.cancelRun(runId);
    await vi.advanceTimersByTimeAsync(5);
    expect((await api.getRun(runId)).status).toBe("canceled");
  });

  it("keeps the published definition separate from later draft edits", async () => {
    const api = new MockFusionAgentsApi();
    const flow = await api.getFlow("daily-release");
    const before = await api.getFlow(flow.id, flow.publishedRevision!);
    await api.saveFlow({ ...flow, name: "下一个草稿" });
    expect((await api.getFlow(flow.id, flow.publishedRevision!)).name).toBe(before.name);
    await expect(api.getFlow(flow.id, 999)).rejects.toMatchObject({ status: 404 });
    const request = { flowId: flow.id, inputs: { count: 0, urgent: false }, trial: false, idempotencyKey: "once" };
    const [first, second] = await Promise.all([api.requestRun(request), api.requestRun(request)]);
    expect(first).toEqual(second);
    expect((await api.getRun(first.runId)).inputs).toEqual(request.inputs);
  });

  it("lists models and members and reads flow triggers", async () => {
    const api = new MockFusionAgentsApi();
    expect((await api.listMembers())[0]).toEqual({ id: "林舟", name: "林舟" });
  });

  it("resolves Agent capabilities independently of the environment", async () => {
    const api = new MockFusionAgentsApi();
    const refs = ["cli/rg@14.1.0", "mcp/github@1.4.0"];
    const before = await api.listCapabilities(refs);
    await api.createEnvironment({ name: "空环境", description: "", values: [], assetValues: [] });
    expect((await api.listCapabilities(refs)).map((c) => c.id).sort()).toEqual(refs.sort());
    expect(await api.listCapabilities(refs)).toEqual(before);
    expect((await api.listEnvironments()).every((e) => !("capabilities" in e))).toBe(true);
  });

});
