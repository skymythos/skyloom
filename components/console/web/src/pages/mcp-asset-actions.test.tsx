// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { deleteMarketplaceAssetDraft } from "../lib/http-api";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";
import { MarketplaceAssetActions } from "./mcp-asset-actions";

vi.mock("../lib/http-api", () => ({ deleteMarketplaceAssetDraft: vi.fn() }));
afterEach(() => { cleanup(); vi.clearAllMocks(); });

const identity: AuthIdentity = { userId: "member", displayName: "Member", isAdmin: false, workspaceMemberships: [{ workspaceId: "source-ws", role: "workspace_member" }] };
const asset: MarketplaceAsset = { id: "mcp-docs", kind: "mcp", name: "docs", displayName: "Docs", scope: "workspace", originWorkspaceId: "source-ws", maintenanceWorkspaceId: "source-ws", status: "active", authorUserId: "owner", maintainerUserIds: [], draft: { content: {}, revision: 7, updatedBy: "owner", updatedAt: "now" }, releases: [], revision: 7, tagRevision: 0, createdAt: "now", updatedAt: "now" };

function renderActions(value: MarketplaceAsset = asset, compact = false, currentIdentity: AuthIdentity = identity) {
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter><MarketplaceAssetActions asset={value} identity={currentIdentity} workspaceId="ws" compact={compact} /></MemoryRouter></QueryClientProvider>);
  return userEvent.setup();
}

it("作者 Member 可删除自己保存的当前 MCP", async () => {
  vi.mocked(deleteMarketplaceAssetDraft).mockResolvedValue(undefined);
  const user = renderActions(asset, false, { ...identity, userId: "owner" });
  await user.click(screen.getByRole("button", { name: "Docs 更多操作" }));
  expect(screen.queryByRole("menuitem", { name: "发布" })).toBeNull();
  await user.click(screen.getByRole("menuitem", { name: "删除" }));
  const dialog = screen.getByRole("dialog", { name: "删除 Docs" });
  expect(dialog.textContent).toContain("从能力市场移除");
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(deleteMarketplaceAssetDraft).toHaveBeenCalledWith({ assetId: "mcp-docs", scope: "workspace", expectedRevision: 7 }));
});

it("有历史发布快照的公开 MCP 也使用统一删除接口", async () => {
  vi.mocked(deleteMarketplaceAssetDraft).mockResolvedValue(undefined);
  const user = renderActions({ ...asset, scope: "public", latestVersion: "1.0.0", releases: [{ id: "r1", assetId: "mcp-docs", version: "1.0.0", scope: "public", content: {}, digest: "a".repeat(64), notes: "", publishedBy: "owner", publishedAt: "now" }] }, false, { ...identity, userId: "owner" });
  await user.click(screen.getByRole("button", { name: "Docs 更多操作" }));
  expect(screen.queryByRole("menuitem", { name: "发布" })).toBeNull();
  expect(screen.queryByRole("menuitem", { name: "下架" })).toBeNull();
  await user.click(screen.getByRole("menuitem", { name: "删除" }));
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(deleteMarketplaceAssetDraft).toHaveBeenCalledWith({ assetId: "mcp-docs", scope: "public", expectedRevision: 7 }));
});

it.each(["viewer", "other-member", "foreign-member"] as const)("公开 MCP 对 %s 分别核对编辑与删除权限", kind => {
  const membership = kind === "foreign-member"
    ? { workspaceId: "ws", role: "workspace_member" as const }
    : { workspaceId: "source-ws", role: kind === "viewer" ? "workspace_viewer" as const : "workspace_member" as const };
  renderActions({ ...asset, scope: "public" }, true, { ...identity, workspaceMemberships: [membership] });
  expect(screen.getByRole("link", { name: "详情" })).toBeTruthy();
  expect(Boolean(screen.queryByRole("link", { name: "编辑 Docs" }))).toBe(kind === "other-member");
  expect(screen.queryByRole("button", { name: "Docs 更多操作" })).toBeNull();
  expect(deleteMarketplaceAssetDraft).not.toHaveBeenCalled();
});

it("内置 MCP 不展示编辑或管理操作", () => {
  renderActions({ ...asset, builtin: true }, true);
  expect(screen.getByRole("link", { name: "详情" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: /^编辑/ })).toBeNull();
  expect(screen.queryByRole("button", { name: "Docs 更多操作" })).toBeNull();
  expect(deleteMarketplaceAssetDraft).not.toHaveBeenCalled();
});
