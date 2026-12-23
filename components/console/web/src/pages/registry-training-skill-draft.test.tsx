// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { getCurrentIdentity, getSkillDraft, getSkillReleaseBundle, listCapabilities, listSkillDrafts, listSkillSources, restoreSkillDraft } from "../lib/http-api";
import type { Capability } from "../lib/types";
import { MarketplaceSkillDetailPage } from "./marketplace-skill-detail-page";
const mockGetCurrentIdentity = vi.hoisted(() => vi.fn());
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", async original => ({ ...await original<typeof import("../lib/http-api")>(), getCurrentIdentity: mockGetCurrentIdentity, getSkillDraft: vi.fn(), getSkillReleaseBundle: vi.fn(), listCapabilities: vi.fn(), listSkillDrafts: vi.fn(), listSkillSources: vi.fn(), restoreSkillDraft: vi.fn() }));
const manifest = { apiVersion: "fusion.io/v1alpha1", kind: "skill" as const, name: "trained-method", owner: "alice", version: "0.0.0-saved." + "a".repeat(64), raw: "name: trained-method" };
const release = { version: manifest.version, sha256: "a".repeat(64), manifest, manifestSha256: "b".repeat(64), size: 123, publishedAt: "2026-10-23T00:00:00Z" };
let item: Capability;
function renderDetail(extra = "") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/viewer/marketplace/skills/skill-id${extra}`]}><Routes><Route path="/w/:workspaceId/marketplace/skills/:capabilityId" element={<MarketplaceSkillDetailPage />} /></Routes></MemoryRouter></QueryClientProvider>);
}
beforeEach(() => {
  vi.clearAllMocks();
  item = { id: "skill-id", kind: "skill", name: "trained-method", displayName: "训练方法", owner: "alice", ownerUserId: "alice", workspaceId: "origin", scope: "public", releases: [release], tags: { latest: release.version }, tagRevision: 3 };
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "alice", displayName: "Alice", isAdmin: false, workspaceMemberships: [{ workspaceId: "origin", role: "workspace_admin" }] });
  vi.mocked(listCapabilities).mockImplementation(async () => [item]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.mocked(listSkillSources).mockResolvedValue([]);
  vi.mocked(getSkillReleaseBundle).mockResolvedValue({ capabilityId: item.id, scope: "public", name: item.name, displayName: item.displayName, release, summary: { entryCount: 1, fileCount: 1, totalBytes: 100, sha256: release.sha256, metadata: { name: item.name, description: "训练方法" } }, files: [{ path: "SKILL.md", kind: "file", mode: 420, size: 10, content: "# 训练内容", text: true }] });
});
afterEach(async () => { cleanup(); await new Promise(resolve => setTimeout(resolve, 0)); });
it("旧训练链接忽略计划版本，显示当前快照的短版本与文件且没有发布动作", async () => {
  renderDetail("?plannedVersion=legacy-version&plannedDigest=sha256:legacy");
  expect(await screen.findByRole("heading", { name: "训练方法" })).toBeTruthy();
  await screen.findByRole("button", { name: "SKILL.md" });
  await act(async () => { await vi.dynamicImportSettled(); });
  expect(await screen.findByRole("heading", { name: "训练内容" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: /发布/ })).toBeNull();
  expect(getSkillReleaseBundle).toHaveBeenCalledWith({ workspaceId: "viewer", capabilityId: item.id, version: release.version });
  expect(screen.getByTitle(release.version).textContent).toBe("0.0.0-saved.aaaaaaaaaaaa");
  expect(screen.queryByText(release.version)).toBeNull();
  expect(screen.queryByText(/legacy-version|sha256:legacy/)).toBeNull();
});
it.each([
  ["来源工作区管理员", "origin-admin", false, "origin", "workspace_admin"],
  ["来源工作区的作者 Member", "alice", false, "origin", "workspace_member"],
  ["来源工作区的非作者 Member", "member", false, "origin", "workspace_member"],
  ["平台管理员", "platform-admin", true, "viewer", "workspace_viewer"],
] as const)("公开 Skill 的%s可编辑，恢复请求携带来源工作区", async (_label, userId, isAdmin, workspaceId, role) => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId, displayName: userId, isAdmin, platformRole: isAdmin ? "admin" : "member", workspaceMemberships: [{ workspaceId, role }] });
  const user = userEvent.setup();
  vi.mocked(restoreSkillDraft).mockResolvedValue({ capabilityId: "skill-id", workspaceId: "origin", name: item.name, displayName: item.displayName, scope: "public", revision: 7, source: { type: "platform" }, files: [{ path: "SKILL.md", kind: "text", content: "# 训练内容" }] });
  renderDetail();
  await user.click(await screen.findByRole("button", { name: "编辑" }));
  await waitFor(() => expect(restoreSkillDraft).toHaveBeenCalledWith({ workspaceId: "origin", scope: "public", name: item.name }));
  expect(await screen.findByLabelText("Skill 文件工作区")).toBeTruthy();
});
it.each([
  ["仅当前查看工作区的管理员", "admin", "viewer", "workspace_admin"],
  ["来源工作区的作者 Viewer", "alice", "origin", "workspace_viewer"],
] as const)("%s不能通过编辑深链修改公开 Skill", async (_label, userId, workspaceId, role) => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId, displayName: userId, isAdmin: false, isSystemAdmin: false, platformRole: "member", workspaceMemberships: [{ workspaceId, role }] });
  renderDetail("?edit=1");
  await screen.findByRole("heading", { name: "训练方法" });
  expect(screen.queryByRole("button", { name: "编辑" })).toBeNull();
  expect(screen.queryByLabelText("Skill 文件工作区")).toBeNull();
  expect(getSkillDraft).not.toHaveBeenCalled();
  expect(restoreSkillDraft).not.toHaveBeenCalled();
});
it("仅有可编辑内容的 Skill 也可浏览当前文件", async () => {
  item.releases = []; item.tags = {};
  vi.mocked(listSkillDrafts).mockResolvedValue([{ capabilityId: item.id, name: item.name, displayName: item.displayName, owner: "alice", scope: "public", workspaceId: "origin", revision: 7, updatedAt: "2026-11-05T00:00:00Z", source: { type: "platform" } }]);
  vi.mocked(getSkillDraft).mockResolvedValue({ capabilityId: item.id, name: item.name, displayName: item.displayName, scope: "public", revision: 7, files: [{ path: "SKILL.md", kind: "text", content: "# 当前保存内容" }] });
  renderDetail();
  await screen.findByRole("button", { name: "SKILL.md" });
  await act(async () => { await vi.dynamicImportSettled(); });
  expect(await screen.findByRole("heading", { name: "当前保存内容" })).toBeTruthy();
  expect(getSkillDraft).toHaveBeenCalledWith({ workspaceId: "origin", capabilityId: "skill-id" });
});
it("读取失败保留明确错误，不打开编辑器或发布", async () => {
  vi.mocked(listCapabilities).mockRejectedValue(new Error("offline"));
  renderDetail("?plannedVersion=legacy-version");
  expect(await screen.findByText(/Skill 目录当前不可用/)).toBeTruthy();
  expect(screen.queryByLabelText("Skill 文件工作区")).toBeNull();
});
