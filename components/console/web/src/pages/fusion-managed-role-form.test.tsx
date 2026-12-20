import { translate as catalogTranslate } from "../lib/i18n";
const catalogT = catalogTranslate.bind(null, "zh-CN");
// @vitest-environment jsdom
import { useState } from "react";
import { act, cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { getCurrentIdentity, listCapabilities, listChatModels, listAgentRuntimeCatalog, listManagedRoleModels } from "../lib/http-api";
import type { Capability } from "../lib/types";
import { FusionManagedRoleForm } from "./fusion-managed-role-form";
import { emptyFusionManagedRole, readFusionManagedRole, validateFusionManagedRole } from "./fusion-managed-role";
import { parseAgentDefinition, stringifyAgentDefinition } from "../lib/agent-definition-format";
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", () => ({ getCurrentIdentity: vi.fn(), listCapabilities: vi.fn(), listManagedRoleModels: vi.fn(), listChatModels: vi.fn().mockResolvedValue({ models: [] }), listAgentRuntimeCatalog: vi.fn().mockResolvedValue([]) }));
vi.mock("../lib/agent-role-tags-api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/agent-role-tags-api")>();
  const defaults = [
    { id: "architect", label: "架构师", builtin: true, customized: false, sortOrder: 10, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
    { id: "developer", label: "开发工程师", builtin: true, customized: false, sortOrder: 20, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
    { id: "reviewer", label: "代码审查员", builtin: true, customized: false, sortOrder: 30, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
    { id: "tester", label: "测试工程师", builtin: true, customized: false, sortOrder: 40, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
  ];
  return { ...actual, useAgentRoleTags: () => ({ data: defaults, isSuccess: true, isLoading: false, isError: false, refetch: vi.fn() }) };
});
afterEach(async () => {
  cleanup();
  // Radix 在卸载后异步回焦，须在 jsdom 切换环境前完成。
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 0)); });
  vi.resetAllMocks();
});
beforeEach(() => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "owner", displayName: "Owner", isAdmin: false, workspaceMemberships: [] });
  vi.mocked(listManagedRoleModels).mockResolvedValue({ models: [{ modelRef: { gatewayId: "general", model: "reasoning" }, displayName: "通用推理模型" }] });
  vi.mocked(listChatModels).mockImplementation(async (_w, type) => ({ models: [{ modelRef: { gatewayId: type === "assistant_chat" ? "general" : "coding", model: type === "assistant_chat" ? "reasoning" : "code" }, displayName: type === "assistant_chat" ? "通用推理模型" : "编程模型" }] }));
  vi.mocked(listAgentRuntimeCatalog).mockResolvedValue([{ runtimeId: "pi", requiresTokenCapacities: true, displayName: "Pi", adapterPackage: "pi-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Pi", agentVersion: "1", modelProtocols: ["openai-responses"] }]);
});
const catalog = ["review", "testing", "docs", "search"].map((name, index) => {
  const kind = index < 2 ? "skill" : "mcp";
  return { id: `${kind}-${name}`, kind, name, displayName: name, scope: "public", owner: "Platform", tagRevision: 1, tags: { latest: "1.0.0" }, releases: [{ version: "1.0.0", sha256: `sha256:${String(index+1).repeat(64)}`, manifestSha256: "sha256:manifest", size: 1, publishedAt: "2026-09-09T00:00:00Z", manifest: { apiVersion: "fusion.io/v1alpha1", kind, name, owner: "Platform", version: "1.0.0", raw: kind === "mcp" ? `spec:\n  type: remote\n  url: https://${name}.example.com/mcp` : "" } }] } satisfies Capability;
});
function Fixture({ initial, section }: { initial?: Record<string, unknown>; section?: "models" } = {}) {
  const [value, setValue] = useState(stringifyAgentDefinition({ ...emptyFusionManagedRole(), name: "reviewer", description: "审查", instructions: "验证当前变更", ...initial }));
  const [client] = useState(() => new QueryClient());
  return <QueryClientProvider client={client}><FusionManagedRoleForm section={section} workspaceId="workspace" value={value} onChange={setValue} /><output data-testid="saved-content">{value}</output></QueryClientProvider>;
}
it("连续关联两个 Skill 和两个 MCP，保存数组完整且移除单项不影响其余引用", async () => {
  vi.mocked(listCapabilities).mockImplementation(async ({kind}) => catalog.filter((item) => item.kind === kind));
  const user = userEvent.setup();
  render(<Fixture />);
  expect(screen.getByRole("heading", { name: "模型配置" })).toBeTruthy();
  expect(screen.getByRole("heading", { name: "可选能力" })).toBeTruthy();
  await screen.findByRole("button", { name: "关联 Skill review" });
  await user.click(await screen.findByRole("button", { name: "全选 Skill 搜索结果" }));
  await user.click(screen.getByRole("button", { name: "全选 MCP 搜索结果" }));
  expect(screen.getByRole("button", { name: /Skill\s*已关联 2/ })).toBeTruthy();
  expect(screen.getByRole("button", { name: /MCP\s*已关联 2/ })).toBeTruthy();
  const toggle = screen.getByRole("button", { name: /Skill\s*已关联 2/ });
  await user.click(toggle);
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  await user.keyboard("{Enter}");
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  const content = screen.getByTestId("saved-content").textContent!;
  expect(validateFusionManagedRole(catalogT, content)).toBeUndefined();
  const refs = readFusionManagedRole(parseAgentDefinition(content))!.capabilityRefs;
  expect(refs).toEqual(catalog.map((item) => ({kind: item.kind, name: item.name, version: "1.0.0", digest: item.releases[0].sha256})));
  await user.click(screen.getByRole("button", { name: "移除 Skill testing" }));
  expect(readFusionManagedRole(parseAgentDefinition(screen.getByTestId("saved-content").textContent!))!.capabilityRefs).toEqual(refs.filter((ref) => ref.name !== "testing"));
});

it("搜索只筛选候选，全选追加其他 Skill 且保留已关联的当前版本", async () => {
  const latestDigest = `sha256:${"a".repeat(64)}`;
  const review = { ...catalog[0], tags: { latest: "2.0.0" }, releases: [...catalog[0].releases, { ...catalog[0].releases[0], version: "2.0.0", sha256: latestDigest }] };
  vi.mocked(listCapabilities).mockImplementation(async ({ kind }) => [review, ...catalog.slice(1)].filter((item) => item.kind === kind));
  const user = userEvent.setup(); render(<Fixture />);
  await user.click(await screen.findByRole("button", { name: "关联 Skill review" }));
  expect(screen.queryByRole("combobox", { name: /固定版本/ })).toBeNull();
  await user.type(screen.getByRole("textbox", { name: "搜索 Skill" }), "testing");
  await user.click(screen.getByRole("button", { name: "全选 Skill 搜索结果" }));
  const refs = readFusionManagedRole(parseAgentDefinition(screen.getByTestId("saved-content").textContent!))!.capabilityRefs;
  expect(refs).toHaveLength(2);
  expect(refs.find(ref => ref.name === "review")).toMatchObject({ name: "review", version: "2.0.0", digest: latestDigest });
  expect(refs.find(ref => ref.name === "testing")).toMatchObject({ name: "testing", version: "1.0.0" });
  expect(screen.getByRole("button", { name: /Skill\s*已关联 2/ })).toBeTruthy();
});


it("只选择模型，不请求 CLI 目录或保存 CLI 绑定", async () => {
  vi.mocked(listCapabilities).mockResolvedValue([]);
  const user = userEvent.setup(); render(<Fixture section="models" />);
  await user.click(await screen.findByRole("combobox", { name: "模型" }));
  await user.keyboard("{ArrowDown}{Enter}");
  const saved = parseAgentDefinition(screen.getByTestId("saved-content").textContent!) as Record<string, unknown>;
  expect(saved.defaultModel).toEqual({ gatewayId: "general", model: "reasoning" });
  expect(saved).not.toHaveProperty("agentBot");
  expect(saved).not.toHaveProperty("agentBotOptions");
  expect(screen.getAllByRole("combobox")).toHaveLength(1);
  expect(screen.queryByText("助手运行建议")).toBeNull();
  expect(listAgentRuntimeCatalog).not.toHaveBeenCalled();
  expect(listChatModels).not.toHaveBeenCalled();
});

it("模型目录读取失败保留已有模型并可重试", async () => {
  vi.mocked(listManagedRoleModels).mockRejectedValueOnce(new Error("offline"));
  const user = userEvent.setup(); render(<Fixture section="models" initial={{ defaultModel: { gatewayId: "general", model: "reasoning" } }} />);
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.getByRole("combobox", { name: "模型" }).textContent).toContain("reasoning");
  await user.click(screen.getByRole("button", { name: "重试模型" }));
  expect(await screen.findByRole("combobox", { name: "模型" })).toBeTruthy();
  expect(parseAgentDefinition(screen.getByTestId("saved-content").textContent!)).toMatchObject({ defaultModel: { gatewayId: "general", model: "reasoning" } });
});

it("以 YAML 保存多选协作角色，取消仅移除目标角色", async () => {
  vi.mocked(listCapabilities).mockResolvedValue([]);
  const user = userEvent.setup();
  render(<Fixture />);
  await user.click(screen.getByRole("button", { name: "协作角色" }));
  await user.click(await screen.findByRole("checkbox", { name: "架构师" }));
  await user.click(screen.getByRole("checkbox", { name: "代码审查员" }));
  expect(screen.getByTestId("saved-content").textContent).toContain("roles:");
  expect((parseAgentDefinition(screen.getByTestId("saved-content").textContent!) as Record<string, unknown>).roles).toEqual(["architect", "reviewer"]);
  await user.click(screen.getByRole("checkbox", { name: "架构师" }));
  expect((parseAgentDefinition(screen.getByTestId("saved-content").textContent!) as Record<string, unknown>).roles).toEqual(["reviewer"]);
});
