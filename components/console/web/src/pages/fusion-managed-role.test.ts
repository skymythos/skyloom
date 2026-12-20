import { translate as catalogTranslate } from "../lib/i18n";
const catalogT = catalogTranslate.bind(null, "zh-CN");
import { expect, it } from "vitest";
import { emptyFusionManagedRole, readFusionManagedRole, validateFusionManagedRole } from "./fusion-managed-role";
import { managedReleaseSupported } from "./fusion-managed-role-form";
import { stringifyAgentDefinition } from "../lib/agent-definition-format";

it("允许没有能力引用的纯文本托管角色", () => {
  const role = { ...emptyFusionManagedRole(), name: "reviewer", description: "审查变更", instructions: "审查当前请求并给出结论。" };
  expect(validateFusionManagedRole(catalogT, stringifyAgentDefinition(role))).toBeUndefined();
});

it("拒绝未冻结或重复的能力引用", () => {
  const role = { ...emptyFusionManagedRole(), name: "reviewer", description: "审查变更", instructions: "审查当前请求", capabilityRefs: [{ kind: "skill" as const, name: "lint", version: "1.0.0", digest: "sha256:bad" }] };
  expect(validateFusionManagedRole(catalogT, stringifyAgentDefinition(role))).toContain("sha256");
});

it("托管角色接受无需额外凭据的远程 MCP，地址规则由服务端决定", () => {
  const mcp = { kind: "mcp" } as never;
  expect(managedReleaseSupported(mcp, "spec:\n  type: remote\n  url: https://mcp.example.com/mcp")).toBe(true);
  expect(managedReleaseSupported(mcp, "spec:\n  type: local\n  url: https://mcp.example.com/mcp")).toBe(false);
  expect(managedReleaseSupported(mcp, "spec:\n  type: remote\n  url: http://mcp.example.com/mcp")).toBe(true);
  expect(managedReleaseSupported(mcp, "spec:\n  type: remote\n  url: https://localhost:3000/mcp")).toBe(true);
  expect(managedReleaseSupported(mcp, "spec:\n  type: remote\n  url: https://10.0.0.4/mcp")).toBe(true);
  expect(managedReleaseSupported(mcp, "spec:\n  type: remote\n  url: https://mcp.default.svc/mcp")).toBe(true);
  expect(managedReleaseSupported(mcp, "spec:\n  type: remote\n  url: https://mcp.default.cluster.local/mcp")).toBe(true);
  expect(managedReleaseSupported(mcp, "spec:\n  type: remote\n  url: https://mcp.example.com/mcp\n  connectorSlots: [github]")).toBe(false);
  expect(managedReleaseSupported(mcp, "spec:\n  type: remote\n  url: https://mcp.example.com/mcp\n  credentialHeaders: [Authorization]")).toBe(false);
});

it("接受后端 canonical 内容省略的空 capabilityRefs", () => {
  const { capabilityRefs: _, ...canonical } = { ...emptyFusionManagedRole(), name: "reviewer", description: "审查", instructions: "输出结论" };
  expect(readFusionManagedRole(canonical)?.capabilityRefs).toEqual([]);
  expect(validateFusionManagedRole(catalogT, stringifyAgentDefinition(canonical))).toBeUndefined();
});


it("模型选择独立往返，拒绝已退役的 CLI 配置字段", () => {
 const role = { ...emptyFusionManagedRole(), name: "reviewer", instructions: "输出结论", defaultModel: { gatewayId: "general", model: "reasoning" } };
 expect(readFusionManagedRole(role)).toEqual(role);
 expect(validateFusionManagedRole(catalogT, stringifyAgentDefinition(role))).toBeUndefined();
 for (const legacy of [{ agentBot: { runtimeId: "pi", gatewayId: "coding", model: "code" } }, { agentBotOptions: [] }]) {
   expect(readFusionManagedRole({ ...role, ...legacy })).toBeUndefined();
 }
 expect(readFusionManagedRole({ ...role, defaultModel: { gatewayId: "general", model: " " } })).toBeUndefined();
});

it("旧内容可省略 roles，新内容接受有效自定义角色并拒绝重复、保留词与非法格式", () => {
  const role = { ...emptyFusionManagedRole(), name: "reviewer", description: "审查", instructions: "输出结论" };
  const { roles: _, ...legacy } = role;
  expect(readFusionManagedRole(legacy)?.roles).toBeUndefined();
  expect(validateFusionManagedRole(catalogT, stringifyAgentDefinition({ ...role, roles: ["architect", "reviewer", "custom-role-1"] }))).toBeUndefined();
  expect(readFusionManagedRole({ ...role, roles: ["architect", "architect"] })).toBeUndefined();
  for (const invalid of ["all", "uncategorized", "mine", "Invalid_ID", ""]) {
    expect(readFusionManagedRole({ ...role, roles: [invalid] })).toBeUndefined();
  }
  expect(readFusionManagedRole({ ...role, roles: null })).toBeUndefined();
});

it("角色头像只接受六种版本化预设，兼容缺省的历史定义", () => {
  const role = { ...emptyFusionManagedRole(), name: "reviewer", instructions: "审查" };
  expect(readFusionManagedRole(role)).toBeTruthy();
  expect(readFusionManagedRole({ ...role, avatarPreset: "cloud-rose" })?.avatarPreset).toBe("cloud-rose");
  expect(readFusionManagedRole({ ...role, avatarPreset: "root" })).toBeUndefined();
  expect(readFusionManagedRole({ ...role, avatarPreset: 1 })).toBeUndefined();
});

it("友好显示名称与协议name独立，空输入只在提交校验失败", () => {
  const role = { ...emptyFusionManagedRole(), name: "reviewer-slug", displayName: "审查专家", instructions: "审查" };
  expect(readFusionManagedRole(role)?.name).toBe("reviewer-slug");
  expect(readFusionManagedRole(role)?.displayName).toBe("审查专家");
  expect(readFusionManagedRole({ ...role, displayName: "" })).toBeTruthy();
  expect(validateFusionManagedRole(catalogT, stringifyAgentDefinition({ ...role, displayName: "" }))).toBeTruthy();
});
