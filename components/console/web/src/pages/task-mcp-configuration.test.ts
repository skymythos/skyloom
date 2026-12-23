import { beforeEach, describe, expect, it, vi } from "vitest";
import { getEmployeeWorkNodeDefinition, listWorkNodeDefinitions, listCapabilities, resolveCapabilities, getCustomConnectorAuthorizations, type FlowDefinitionSpec } from "../lib/http-api";
import { taskFlowMCPConfiguration } from "./task-mcp-configuration";

vi.mock("../lib/http-api", () => ({ getEmployeeWorkNodeDefinition: vi.fn(), listWorkNodeDefinitions: vi.fn(), listCapabilities: vi.fn(), resolveCapabilities: vi.fn(), getCustomConnectorAuthorizations: vi.fn() }));
const id = "2c4e3cbe-727a-5ffc-8b5f-405d74abaf14";
const flow = (nodes: FlowDefinitionSpec["worknodes"]): FlowDefinitionSpec => ({ title: "Official tools", worknodes: nodes });
const node = { id: "read", title: "Read" };
const templateSpec = { title: "Read", model: "task-default", agentRuntime: "codex", skills: [], mcp: [`${id}@1.0.0`], allowSubagents: false, subagents: [], unitGate: "flow-defined", timeout: "1m", prompt: "Read tasks" };
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(resolveCapabilities).mockResolvedValue({ locks: [] });
});

describe("taskFlowMCPConfiguration", () => {
  it("从节点收集精确引用，去重且不改变旧 registry MCP", async () => {
    const result = await taskFlowMCPConfiguration("ws", flow([{ ...node, mcp: ["github", `${id}@1.0.0`] }, { ...node, id: "again", mcp: [`${id}@1.0.0`] }]));
    expect(result.artifactConfiguration).toEqual({ environmentId: "default", artifacts: [{ kind: "mcp", id, version: "1.0.0", templateVersion: "1.0.0" }] });
    expect(listWorkNodeDefinitions).not.toHaveBeenCalled();
  });

  it("精确模板使用同版本与摘要，忽略草稿和 latest 的其他版本", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([{ name: "read", tagRevision: 1, tags: { latest: "2.0.0" }, releases: [
      { version: "1.0.0", digest: "fixed", publishedAt: "", notes: "", spec: templateSpec },
      { version: "2.0.0", digest: "new", publishedAt: "", notes: "", spec: { ...templateSpec, mcp: [`${id}@2.0.0`] } },
    ] }]);
    const exact = await taskFlowMCPConfiguration("ws", flow([{ ...node, template: { name: "read", version: "1.0.0", digest: "fixed" }, mcp: ["ignored"] }]));
    expect(exact.artifactConfiguration.artifacts[0].version).toBe("1.0.0");
    const latest = await taskFlowMCPConfiguration("ws", flow([{ ...node, template: { name: "read", digest: "old" } }]));
    expect(latest.artifactConfiguration.artifacts[0].version).toBe("2.0.0");
    await expect(taskFlowMCPConfiguration("ws", flow([{ ...node, template: { name: "read", version: "1.0.0", digest: "changed" } }]))).rejects.toThrow("unavailable");
  });

  it("员工能力替换节点执行配置，同一个员工只读取一次", async () => {
    vi.mocked(getEmployeeWorkNodeDefinition).mockResolvedValue({ employeeId: "employee", displayName: "Reader",  spec: templateSpec });
    const result = await taskFlowMCPConfiguration("ws", flow([{ ...node, employee: { id: "employee" }, mcp: ["ignored"] }, { ...node, id: "second", employee: { id: "employee" } }]));
    expect(getEmployeeWorkNodeDefinition).toHaveBeenCalledExactlyOnceWith("ws", "employee");
    expect(result.artifactConfiguration.artifacts).toEqual([{ kind: "mcp", id, version: "1.0.0", templateVersion: "1.0.0" }]);
  });

  it.each([{ refs: [`${id}@latest`] }, { refs: [`${id}@1.0.0`, `${id}@2.0.0`] }])("MCP 缺少固定版本或跨节点版本冲突时阻止创建", async ({ refs }) => {
    await expect(taskFlowMCPConfiguration("ws", flow([{ ...node, mcp: refs }]))).rejects.toThrow("exact and unique");
  });

  it("模板目录不可读时传播失败，不提交空绑定", async () => {
    vi.mocked(listWorkNodeDefinitions).mockRejectedValue(new Error("forbidden"));
    await expect(taskFlowMCPConfiguration("ws", flow([{ ...node, template: { name: "read" } }]))).rejects.toThrow("forbidden");
  });
});

describe("explicit task Connector requirements", () => {
  it("uses the selected MCP release and workspace shadowing, with authorized options only", async () => {
    const registry = (scope: "public" | "workspace_private", slot: string) => ({ id: scope, kind: "mcp" as const, scope, workspaceId: "ws", name: "issues", displayName: "Issues", owner: "owner", tags: { latest: "2.0.0" }, tagRevision: 1, releases: [
      { version: "1.0.0", sha256: "", manifestSha256: "", size: 1, publishedAt: "", manifest: { apiVersion: "v1", kind: "mcp" as const, name: "issues", owner: "owner", version: "1.0.0", raw: `spec: {type: remote, connectorSlots: [${slot}], credentialHeaders: {Authorization: ISSUE_TOKEN}}` } },
    ] });
    vi.mocked(resolveCapabilities).mockResolvedValue({ locks: [{ kind: "mcp", name: "issues", scope: "workspace_private", workspaceId: "ws", version: "1.0.0" }] });
    vi.mocked(listCapabilities).mockResolvedValue([registry("public", "wrong"), registry("workspace_private", "work")]);
    const authorization = { connectorId: "chosen", workspaceId: "ws", name: "Work account", environmentName: "ISSUE_TOKEN", configured: true, grantedScopes: [], revision: 1 };
    vi.mocked(getCustomConnectorAuthorizations).mockResolvedValue([authorization, { ...authorization, connectorId: "revoked", configured: false }]);
    const result = await taskFlowMCPConfiguration("ws", flow([{ ...node, mcp: ["issues@1.0.0"] }]));
    expect(result.requirements).toEqual([{ capabilityId: "workspace/ws/issues", name: "Issues", slot: "work", environments: ["ISSUE_TOKEN"] }]);
    expect(result.connections).toEqual([authorization]);
    expect(result.artifactConfiguration.artifacts).toEqual([]);
  });

  it("does not list custom authorizations for tasks without declared Connector slots", async () => {
    const result = await taskFlowMCPConfiguration("ws", flow([{ ...node, mcp: [`${id}@1.0.0`] }]));
    expect(result.requirements).toEqual([]);
    expect(getCustomConnectorAuthorizations).not.toHaveBeenCalled();
    expect(listCapabilities).not.toHaveBeenCalled();
  });

  it("rejects unavailable releases before loading authorizations", async () => {
    vi.mocked(resolveCapabilities).mockRejectedValue(new Error("unavailable"));
    vi.mocked(listCapabilities).mockResolvedValue([]);
    await expect(taskFlowMCPConfiguration("ws", flow([{ ...node, mcp: ["missing@1.0.0"] }]))).rejects.toThrow("unavailable");
    expect(getCustomConnectorAuthorizations).not.toHaveBeenCalled();
  });
});
