import { beforeEach, describe, expect, it, vi } from "vitest";
import { httpClient } from "../api/client";
import { colleagueApi } from "./colleague-api";
import { mapFormation } from "./formation-projection";

vi.mock("../api/client", () => ({ httpClient: vi.fn() }));
const scope = { ownerId: "alice", workspaceId: "ws1" };
const source = { employeeId: "root1", entryId: "entry1", employeeName: "SkyBot", title: "发布前检查", content: "检查构建与测试。", kind: "instruction", state: "active", revision: 3, workspaceId: "ws1", evidenceIds: ["work1"], available: true };
const formation = (extra = {}) => ({ id: "formation1", employeeId: "root1", revision: 4, request: { intent: "负责发布检查与回滚", name: "培养检查员", requireConfirmation: true }, state: "awaiting_confirmation", stage: "planning", confirmed: false, sourceDetails: [source], experienceRefs: [{ employeeId: "root1", entryId: "entry1", revision: 3 }], plan: { name: "发布检查员", responsibility: "检查发布条件", methodGroups: [["root1/entry1"]], experienceKeys: ["root1/entry1"], outputKind: "employee" }, artifacts: [], coverage: { sourcesScanned: 1, sourcesCaptured: 1, scanComplete: true }, ...extra });
const envelope = (data: unknown) => ({ code: "ok", info: "", data });
beforeEach(() => vi.resetAllMocks());

describe("从经验创建的 OpenAPI 边界", () => {
  it("拒绝在其他 Workspace 读取的创建方案，兼容旧记录未提供范围", async () => {
    const otherWorkspace = formation({ request: { workspaceId: "ws2", requireConfirmation: true } });
    expect(() => mapFormation(otherWorkspace, "ws1")).toThrow();
    expect(mapFormation(formation(), "ws1").id).toBe("formation1");
    vi.mocked(httpClient).mockResolvedValue(envelope(otherWorkspace));
    await expect(colleagueApi.learning({ ...scope, employeeId: "root1", operationId: "formation1" }, new AbortController().signal)).rejects.toThrow();
    expect(vi.mocked(httpClient).mock.calls).toHaveLength(1);
    expect(vi.mocked(httpClient).mock.calls[0][0]).toContain("/api/v1/learning/get?");
  });
  it("发送用户原目标和带版本来源，仅申请分析预览", async () => {
    vi.mocked(httpClient).mockResolvedValue(envelope(formation({ state: "queued" })));
    await colleagueApi.form({ ...scope, employeeId: "root1", goal: "负责发布检查与回滚", requireConfirmation: true, experienceRefs: [{ employeeId: "root1", entryId: "entry1", revision: 3 }], idempotencyKey: "analysis-key" });
    const [url, options] = vi.mocked(httpClient).mock.calls[0];
    expect(url).toBe("/api/v1/learning/form");
    expect(JSON.parse(options.body as string)).toEqual({ employeeId: "root1", workspaceId: "ws1", name: "负责发布检查与回滚", intent: "负责发布检查与回滚", requireConfirmation: true, experienceRefs: [{ employeeId: "root1", entryId: "entry1", revision: 3 }] });
    expect(new Headers(options.headers).get("Idempotency-Key")).toBe("analysis-key");
  });
  it("方案技能只引用实际来源且预览不伪装成已创建", () => {
    const result = mapFormation(formation(), "ws1");
    expect(result).toMatchObject({ status: "awaiting_confirmation", phase: "analysis", goal: "负责发布检查与回滚", outputs: [], plan: { name: "发布检查员", skills: [{ name: "发布前检查", description: "检查构建与测试。", sourceKeys: ["root1/entry1"] }] } });
    expect(result.sources?.[0].label).toBe("SkyBot · 发布前检查 · 版本 3");
    expect(() => mapFormation(formation({ plan: { name: "invented", methodGroups: [["another/private"]] } }), "ws1")).toThrow();
    const sameMethod = mapFormation(formation({ sourceDetails: [source, { ...source, entryId: "entry2", title: "同一方法的另一表述" }], plan: { name: "发布检查员", responsibility: "检查发布条件", methodGroups: [["root1/entry1", "root1/entry2"]] } }), "ws1");
    expect(sameMethod.plan?.skills[0]).toMatchObject({ name: source.title, sourceKeys: ["root1/entry1", "root1/entry2"] });
  });
  it("来源分页来自服务器，保留不可用状态且不发送用户标识", async () => {
    vi.mocked(httpClient).mockResolvedValue(envelope({ items: [{ ...source, state: "candidate", available: false, unavailableReason: "needs_validation" }], page: 2, size: 10, total: 23 }));
    const signal = new AbortController().signal;
    const result = await colleagueApi.formationSources!({ ...scope, page: 2, size: 10 }, signal);
    const [url, options] = vi.mocked(httpClient).mock.calls[0];
    const params = new URL(url, "http://local").searchParams;
    expect(Object.fromEntries(params)).toEqual({ workspaceId: "ws1", page: "2", size: "10" });
    expect(options.signal).toBe(signal);
    expect(result).toMatchObject({ page: 2, size: 10, total: 23, items: [{ available: false, unavailableReason: "needs_validation", revision: 3 }] });
  });
  it("确认发送当前方案版本和稳定幂等键，随后展示创建阶段", async () => {
    vi.mocked(httpClient).mockResolvedValue(envelope(formation({ state: "queued", confirmed: true, stage: "skills", revision: 5 })));
    const result = await colleagueApi.confirmFormation!({ ...scope, employeeId: "root1", operationId: "formation1", expectedRevision: 4, idempotencyKey: "confirm-key" });
    const [url, options] = vi.mocked(httpClient).mock.calls[0];
    expect(url).toBe("/api/v1/learning/confirm");
    expect(JSON.parse(options.body as string)).toEqual({ employeeId: "root1", operationId: "formation1", expectedRevision: 4 });
    expect(new Headers(options.headers).get("Idempotency-Key")).toBe("confirm-key");
    expect(result.phase).toBe("creation");
    expect(result.outputs).toEqual([]);
  });
  it("持久记录保留后端分页和待确认方案，可在刷新后重新打开", async () => {
    vi.mocked(httpClient).mockResolvedValue(envelope({ items: [formation()], page: 1, size: 5, total: 8 }));
    const result = await colleagueApi.formations!({ ...scope, employeeId: "root1", page: 1, size: 5 }, new AbortController().signal);
    expect(result).toMatchObject({ total: 8, size: 5, items: [{ id: "formation1", status: "awaiting_confirmation" }] });
    expect(vi.mocked(httpClient).mock.calls[0][0]).toContain("/api/v1/learning/list?");
  });
  it("完成结果链接来自真实产物，终态覆盖先前阶段；部分失败仍保留结果", () => {
    const artifacts = [{ kind: "skill", id: "skill1", name: "检查", version: "1.0", digest: "hash" }, { kind: "role", id: "role1", name: "检查岗位", version: "2.0", digest: "hash" }];
    const result = mapFormation(formation({ state: "completed", stage: "employee", confirmed: true, artifacts, employeeConfigured: true, formedEmployeeId: "employee1" }), "ws1");
    expect(result.stage).toBe("形成已完成");
    expect(result.outputs.map(output => output.href)).toEqual(["/w/ws1/marketplace/skills/skill1", "/w/ws1/my-ai/agents/role1", "/w/ws1/my-ai?employee=employee1"]);
    const partial = mapFormation(formation({ state: "partial", artifacts: artifacts.slice(0, 1), failureCode: "learning.dependency_failed" }), "ws1");
    expect(partial.outputs).toHaveLength(1);
    expect(partial.retryable).toBe(true);
  });
});

it("历史未保存训练不误报已生效，产物链接不携带发布版本", () => {
  const result = mapFormation(formation({ request: { training: true, requireConfirmation: true }, state: "completed", stage: "awaiting_publication", confirmed: true, artifacts: [{ kind: "skill", id: "skill1", name: "检查草稿", version: "1.1.0", digest: "sha256:draft", isDraft: true }] }), "ws1");
  expect(result.stageCode).toBe("awaiting_publication");
  expect(result.stage).toBe("成果尚未保存");
  const link = new URL(result.outputs[0].href!, "http://localhost");
  expect(link.pathname).toBe("/w/ws1/marketplace/skills/skill1");
  expect(link.search).toBe("");
  expect(result.outputs[0].label).toBe("检查草稿");
  expect(link.searchParams.has("version")).toBe(false);
  expect(result.outputs.some(output => output.kind === "employee")).toBe(false);
});
