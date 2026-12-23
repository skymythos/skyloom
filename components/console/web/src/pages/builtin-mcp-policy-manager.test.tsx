// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { createQueryClient } from "../lib/query-feedback";
import { translate } from "../lib/i18n";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { BuiltinMCPPolicyManager } from "./builtin-mcp-policy-manager";
import { listBuiltinMCPPolicies, saveBuiltinMCPPolicy, type BuiltinMCPPolicy } from "../lib/builtin-mcp-policy-api";
import type { AuthIdentity } from "../lib/types";
vi.mock("../lib/builtin-mcp-policy-api", () => ({ listBuiltinMCPPolicies: vi.fn(), saveBuiltinMCPPolicy: vi.fn() }));
const policy: BuiltinMCPPolicy = { assetId: "492a148e-c2e3-5405-a507-afee33d91581", name: "context7", displayName: "Context7", description: "检索开源库与框架的最新文档和代码示例。", enabled: false, allowedTools: null, tools: ["resolve-library-id", "query-docs"], revision: 0 };
const admin: AuthIdentity = { userId: "admin", displayName: "Admin", isAdmin: true, platformRole: "admin" };
function mount(identity = admin, notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() }) {
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  render(<QueryClientProvider client={client}><BuiltinMCPPolicyManager identity={identity} /></QueryClientProvider>);
  return client;
}
async function edit() {
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "官方远端 MCP 访问管理" }));
  await user.click(await screen.findByRole("button", { name: "配置 Context7" }));
  return user;
}
beforeEach(() => {
  vi.mocked(listBuiltinMCPPolicies).mockReset().mockResolvedValue([policy]);
  vi.mocked(saveBuiltinMCPPolicy).mockReset().mockImplementation(async input => ({ ...policy, ...input, revision: 1 }));
});
afterEach(() => { cleanup(); });
describe("企业官方远端 MCP 访问管理", () => {
  it("成员和 operations 不展示管理入口或读取策略", () => {
    mount({ ...admin, platformRole: "operations" });
    expect(screen.queryByRole("button")).toBeNull();
    expect(listBuiltinMCPPolicies).not.toHaveBeenCalled();
  });
  it("整组开放保留 null 范围，显式保存并刷新普通目录", async () => {
    const client = mount(); const invalidate = vi.spyOn(client, "invalidateQueries"); const user = await edit();
    expect(screen.getByRole("switch").getAttribute("aria-checked")).toBe("false");
    await user.click(screen.getByRole("switch"));
    await user.click(screen.getByRole("button", { name: "保存" }));
    await screen.findByRole("button", { name: "配置 Context7" });
    expect(saveBuiltinMCPPolicy).toHaveBeenCalledWith({ assetId: "492a148e-c2e3-5405-a507-afee33d91581", enabled: true, allowedTools: null, expectedRevision: 0 });
    expect(screen.getByText("已开放")).toBeTruthy();
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["marketplace-assets"] });
  });
  it("等待保存时显示加载状态并在成功后只通知一次", async () => {
    const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
    let resolveSave!: (value: BuiltinMCPPolicy) => void;
    vi.mocked(saveBuiltinMCPPolicy).mockImplementationOnce(() => new Promise(resolve => { resolveSave = resolve; }));
    mount(admin, notify); const user = await edit();
    await user.click(screen.getByRole("switch"));
    await user.click(screen.getByRole("button", { name: "保存" }));
    const pending = screen.getByRole("button", { name: "正在保存…" });
    expect(pending.getAttribute("aria-busy")).toBe("true");
    expect(pending.hasAttribute("disabled")).toBe(true);
    expect(pending.querySelector('svg[class*="animate-spin"]')).toBeTruthy();
    expect(notify.success).not.toHaveBeenCalled();
    await user.click(pending);
    expect(saveBuiltinMCPPolicy).toHaveBeenCalledTimes(1);
    resolveSave({ ...policy, enabled: true, revision: 1 });
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
    await screen.findByRole("button", { name: "配置 Context7" });
  });
  it("可收窄工具并明确表达全禁空数组", async () => {
    vi.mocked(listBuiltinMCPPolicies).mockResolvedValue([{ ...policy, enabled: true, allowedTools: [] }]);
    mount(); const user = await edit();
    expect(screen.getByText("未选择工具，所有工具调用均会被拒绝。")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "允许的工具" }));
    await user.click(screen.getByRole("checkbox", { name: "query-docs" }));
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(saveBuiltinMCPPolicy).toHaveBeenCalledWith({ assetId: "492a148e-c2e3-5405-a507-afee33d91581", enabled: true, allowedTools: ["query-docs"], expectedRevision: 0 }));
  });
  it("保存失败保留草稿，重试不静默覆盖 revision", async () => {
    vi.mocked(saveBuiltinMCPPolicy).mockRejectedValueOnce(new Error("revision conflict"));
    mount(); const user = await edit();
    await user.click(screen.getByRole("switch")); await user.click(screen.getByRole("button", { name: "保存" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.getByRole("switch").getAttribute("aria-checked")).toBe("true");
    await user.click(screen.getByRole("button", { name: "保存" })); await screen.findByRole("button", { name: "配置 Context7" });
    expect(saveBuiltinMCPPolicy).toHaveBeenCalledTimes(2);
    expect(vi.mocked(saveBuiltinMCPPolicy).mock.calls[1][0].expectedRevision).toBe(0);
  });
  it("读取失败有恢复入口，空目录有独立空态", async () => {
    vi.mocked(listBuiltinMCPPolicies).mockRejectedValueOnce(new Error("unavailable")).mockResolvedValue([]);
    mount(); const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "官方远端 MCP 访问管理" })); await screen.findByRole("alert");
    await user.click(screen.getByRole("button", { name: "重新读取策略" })); expect(await screen.findByText("暂无官方远端 MCP 预设")).toBeTruthy();
  });
  it("未冻结清单仅管理整组，不把空目录当作全禁", async () => {
    vi.mocked(listBuiltinMCPPolicies).mockResolvedValue([{ ...policy, tools: [], enabled: true }]);
    mount(); const user = await edit();
    expect(screen.getByRole("checkbox").hasAttribute("disabled")).toBe(true);
    expect(screen.queryByText("未选择工具，所有工具调用均会被拒绝。")).toBeNull();
    await user.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(saveBuiltinMCPPolicy).toHaveBeenCalledWith(expect.objectContaining({ allowedTools: null })));
  });
});
