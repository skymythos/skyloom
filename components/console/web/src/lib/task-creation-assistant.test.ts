import { beforeEach, describe, expect, it, vi } from "vitest";
import { loadTaskCreationInventory, parseTaskCreationSuggestion, publishedTaskCapabilities, validateTaskCreationSource, validateTaskEmployeeSuggestion } from "./task-creation-assistant";
import { colleagueApi } from "./colleague-api";
import { listCapabilities, listWorkNodeDefinitions } from "./http-api";
import type { Capability } from "./types";
import type { Employee } from "../store/colleague-store";

vi.mock("./http-api", () => ({ listCapabilities: vi.fn(), listWorkNodeDefinitions: vi.fn() }));
vi.mock("./colleague-api", () => ({ colleagueApi: { list: vi.fn() } }));
const skill = "---\nname: review-skill\ndescription: Review changes\n---\nCheck the requested changes.";
const source = (employeeId: string) => `apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: review\nspec:\n  title: Review\n  employee:\n    id: ${employeeId}\n`;
const employee: Employee = { id: "employee", ownerUserId: "owner", name: "Reviewer", kind: "specialist", status: "ready", lifecycle: "active", revision: 1, responsibility: "Review", reasons: [], configuration: { responsibility: "Review", instructions: "Review", capabilities: [], defaultModel: { gatewayId: "g", model: "m" }, roles: [] } };
const capability: Capability = { id: "skill-id", kind: "skill", name: "review-skill", displayName: "Review", owner: "Owner", scope: "workspace_private", tags: { latest: "1.0.0" }, tagRevision: 1, releases: [{ version: "1.0.0", sha256: "a".repeat(64), manifest: { apiVersion: "v1", kind: "skill", name: "review-skill", owner: "Owner", version: "1.0.0", raw: "" }, manifestSha256: "", size: 1, publishedAt: "now" }] };
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(colleagueApi.list).mockResolvedValue({ items: [employee], total: 1, page: 1, size: 100 });
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([]);
});

describe("受限创建候选与依赖事实", () => {
  it("解析各阶段并拒绝错误目标、可执行组件和畸形能力引用", () => {
    expect(parseTaskCreationSuggestion(JSON.stringify({ stage: "skill", source: skill }), "flow").stage).toBe("skill");
    expect(parseTaskCreationSuggestion(JSON.stringify({ stage: "worknode", source: source("employee") }), "worknode").stage).toBe("worknode");
    for (const value of [{ stage: "flow", source: source("employee") }, { stage: "execute", command: "write" }, { stage: "employee", employee: { displayName: "A", description: "A", instructions: "A", capabilityRefs: [{ kind: "skill", name: "invented" }] } }]) expect(() => parseTaskCreationSuggestion(JSON.stringify(value), "worknode")).toThrow();
  });
  it("只接受当前已发布版本及其精确摘要", () => {
    const references = publishedTaskCapabilities(capability);
    expect(references[0]).toEqual({ kind: "skill", assetId: "skill-id", name: "review-skill", version: "1.0.0", digest: `sha256:${"a".repeat(64)}` });
    expect(publishedTaskCapabilities({ ...capability, tags: {} })).toEqual([]);
    expect(publishedTaskCapabilities({ ...capability, releases: [{ ...capability.releases[0], yankedAt: "now" }] })).toEqual([]);
    const suggestion = { displayName: "A", description: "A", instructions: "A", capabilityRefs: references };
    expect(() => validateTaskEmployeeSuggestion(suggestion, { employees: [], capabilities: references, worknodes: [] })).not.toThrow();
    expect(() => validateTaskEmployeeSuggestion(suggestion, { employees: [], capabilities: [], worknodes: [] })).toThrow();
  });
  it("员工定义 ID 和未就绪实例均不能冒充可用 Employee", () => {
    const inventory = { employees: [employee], capabilities: [], worknodes: [] };
    expect(() => validateTaskCreationSource("worknode", source("employee"), inventory, "ws")).not.toThrow();
    expect(() => validateTaskCreationSource("worknode", source("asset-id"), inventory, "ws")).toThrow();
    expect(() => validateTaskCreationSource("worknode", source("employee"), { ...inventory, employees: [{ ...employee, status: "preparing" }] }, "ws")).toThrow();
    expect(() => validateTaskCreationSource("worknode", source("employee").replace("title: Review", "title: {}"), inventory, "ws")).toThrow();
    expect(() => validateTaskCreationSource("worknode", `${source("employee")}  unitGate: ""\n`, inventory, "ws")).toThrow();
  });
  it("库存查询失败保留失败语义，不返回空员工", async () => {
    vi.mocked(colleagueApi.list).mockRejectedValue(new Error("denied"));
    await expect(loadTaskCreationInventory("ws", "owner", new AbortController().signal)).rejects.toThrow("denied");
  });
  it("读取完整分页并剔除其他身份和已退役员工", async () => {
    const first = Array.from({ length: 100 }, (_, index) => ({ ...employee, id: `employee-${index}` }));
    vi.mocked(colleagueApi.list).mockResolvedValueOnce({ items: first, total: 102, page: 1, size: 100 }).mockResolvedValueOnce({ items: [{ ...employee, id: "other", ownerUserId: "other" }, { ...employee, id: "retired", lifecycle: "retired" }], total: 102, page: 2, size: 100 });
    const result = await loadTaskCreationInventory("ws", "owner", new AbortController().signal);
    expect(result.employees).toHaveLength(100);
    expect(colleagueApi.list).toHaveBeenCalledTimes(2);
  });
  it("拒绝不完整、重复或数量变化的分页结果", async () => {
    vi.mocked(colleagueApi.list).mockResolvedValue({ items: [employee], total: 2, page: 1, size: 100 });
    await expect(loadTaskCreationInventory("ws", "owner", new AbortController().signal)).rejects.toThrow();
  });
});
