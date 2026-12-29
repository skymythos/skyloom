import { beforeEach, describe, expect, it, vi } from "vitest";
import { employeeAgent, getEmployeeAgent, listEmployeeAgents } from "./employee-agents";
import { colleagueApi } from "../colleague-api";
import { getCurrentIdentity } from "../http-api";
import type { Employee } from "../../store/colleague-store";
vi.mock("../http-api", () => ({ getCurrentIdentity: vi.fn() }));
vi.mock("../colleague-api", () => ({ colleagueApi: { list: vi.fn(), get: vi.fn() } }));
const employee: Employee = {
  id: "e",
  ownerUserId: "owner",
  name: "工程师",
  kind: "specialist",
  responsibility: "检查发布",
  revision: 3,
  lifecycle: "active",
  status: "needs_capability",
  reasons: [],
  configuration: {
    responsibility: "检查发布",
    instructions: "检查真实结果",
    capabilities: [{ kind: "skill", assetId: "skill", name: "review", version: "1", digest: "sha256:" + "a".repeat(64) }],
    defaultModel: { gatewayId: "workspace", model: "m" },
  },
};
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "owner" } as Awaited<ReturnType<typeof getCurrentIdentity>>);
});
describe("编排Employee引用", () => {
  it("以无版本员工ID引用最新定义，不复制个人运行就绪状态和凭据", () => {
    expect(employeeAgent(employee)).toMatchObject({
      agentRef: { employeeId: "e" },
      model: "workspace::m",
      capabilities: ["skill/skill@1"],
    });
    expect(employeeAgent(employee)?.agentRef.employeeRevision).toBeUndefined();
    expect(employeeAgent({ ...employee, lifecycle: "retired" })).toBeNull();
    expect(employeeAgent({ ...employee, kind: "root" })).toBeNull();
  });
  it("只列本人当前Employee，跨页完成目录读取", async () => {
    vi.mocked(colleagueApi.list)
      .mockResolvedValueOnce({ items: [employee, { ...employee, id: "other", ownerUserId: "other" }], page: 1, size: 100, total: 101 })
      .mockResolvedValueOnce({ items: [{ ...employee, id: "last" }], page: 2, size: 100, total: 101 });
    expect((await listEmployeeAgents("ws")).map((row) => row.agentRef.employeeId)).toEqual(["e", "last"]);
    expect(colleagueApi.list).toHaveBeenCalledTimes(2);
  });
  it("员工保存更新后立即解析最新定义，兼容存量带修订引用", async () => {
    vi.mocked(colleagueApi.get).mockResolvedValue(employee);
    expect((await getEmployeeAgent("ws", { employeeId: "e" }))?.instructions).toBe("检查真实结果");
    expect((await getEmployeeAgent("ws", { employeeId: "e", employeeRevision: 2 }))?.instructions).toBe("检查真实结果");
  });
});
