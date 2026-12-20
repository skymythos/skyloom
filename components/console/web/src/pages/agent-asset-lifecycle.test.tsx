// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { deleteMarketplaceAssetDraft } from "../lib/http-api";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";
import { AgentAssetManagement, hasAgentDraftChanges } from "./agent-asset-management";

vi.mock("../lib/http-api", () => ({ deleteMarketplaceAssetDraft: vi.fn(), saveMarketplaceAssetDraft: vi.fn() }));
const owner: AuthIdentity = { userId: "owner", displayName: "维护者", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", workspaceName: "团队", role: "workspace_member" }] };
const content = { agentKind: "fusion_managed_role", schemaVersion: "v1", name: "开发工程师", description: "实现并验证", version: "1.0.0", instructions: "先核对需求", capabilityRefs: [] };
const base: MarketplaceAsset = { id: "agent-1", kind: "agent", name: "developer", displayName: "开发工程师", scope: "workspace", maintenanceWorkspaceId: "ws", status: "active", authorUserId: "owner", maintainerUserIds: [], draft: { content, revision: 3, updatedBy: "owner", updatedAt: "2026-09-13T00:00:00Z" }, releases: [], revision: 3, tagRevision: 0, createdAt: "2026-09-13T00:00:00Z", updatedAt: "2026-09-13T00:00:00Z" };
function published(changed = false): MarketplaceAsset {
  return { ...base, scope: "public", maintenanceWorkspaceId: "ws", latestVersion: "1.0.0", releases: [{ id: "release-1", assetId: base.id, version: "1.0.0", scope: "public", content, digest: "a".repeat(64), notes: "首版", publishedBy: "owner", publishedAt: base.createdAt }], draft: { ...base.draft!, content: changed ? { ...content, instructions: "新的未发布修改" } : { ...content } } };
}
function setup(asset = base, identity = owner) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const invalidate = vi.spyOn(client, "invalidateQueries");
  render(<QueryClientProvider client={client}><MemoryRouter><AgentAssetManagement compact asset={asset} identity={identity} workspaceId="ws" onSaved={() => {}} /></MemoryRouter></QueryClientProvider>);
  return { user: userEvent.setup(), invalidate };
}
beforeEach(() => vi.resetAllMocks());
afterEach(cleanup);
it("未发布资源删除确认携带作用域和原始 revision，刷新目录", async () => {
  vi.mocked(deleteMarketplaceAssetDraft).mockResolvedValue(undefined);
  const { user, invalidate } = setup();
  await user.click(screen.getByRole("button", { name: "更多 开发工程师 操作" }));
  await user.click(screen.getByRole("menuitem", { name: "删除" }));
  const dialog = screen.getByRole("dialog", { name: "删除 开发工程师" });
  expect(dialog.textContent).toContain("从能力市场移除");
  expect(deleteMarketplaceAssetDraft).not.toHaveBeenCalled();
  await user.click(within(dialog).getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(deleteMarketplaceAssetDraft).toHaveBeenCalledWith({ assetId: "agent-1", scope: "workspace", expectedRevision: 3 }));
  await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: ["marketplace-assets"] }));
});
it("已保存资源统一调用删除接口", async () => {
  vi.mocked(deleteMarketplaceAssetDraft).mockResolvedValue(undefined);
  const { user } = setup(published(true));
  expect(screen.getByRole("link", { name: "查看 开发工程师" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "更多 开发工程师 操作" }));
  await user.click(screen.getByRole("menuitem", { name: "删除" }));
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(deleteMarketplaceAssetDraft).toHaveBeenCalledWith({ assetId: "agent-1", scope: "public", expectedRevision: 3 }));
});
it("JSON 键顺序不构成草稿修改", () => {
  const asset = published();
  asset.draft!.content = Object.fromEntries(Object.entries(content).reverse());
  expect(hasAgentDraftChanges(asset)).toBe(false);
});
it("无维护权限只显示查看", () => {
  setup(published(true), { ...owner, userId: "reader", workspaceMemberships: [] });
  expect(screen.getByRole("link", { name: "查看 开发工程师" })).toBeTruthy();
  expect(screen.queryAllByRole("button")).toHaveLength(0);
});
it("取消回到入口；提交锁定关闭，冲突在弹窗展示并保留对象", async () => {
  let reject!: (error: Error) => void;
  vi.mocked(deleteMarketplaceAssetDraft).mockImplementation(() => new Promise((_, fail) => { reject = fail; }));
  const { user } = setup(published());
  const trigger = screen.getByRole("button", { name: "更多 开发工程师 操作" });
  await user.click(trigger);
  await user.click(screen.getByRole("menuitem", { name: "删除" }));
  await user.click(screen.getByRole("button", { name: "取消" }));
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  await user.click(trigger);
  await user.click(screen.getByRole("menuitem", { name: "删除" }));
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  expect((screen.getByRole("button", { name: "取消" }) as HTMLButtonElement).disabled).toBe(true);
  await user.keyboard("{Escape}");
  expect(screen.getByRole("dialog")).toBeTruthy();
  reject(Object.assign(new Error("private diagnostic"), { code: "asset.revision_conflict" }));
  await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("资源已更新"));
  expect(screen.getByRole("dialog")).toBeTruthy();
});
