// @vitest-environment jsdom

import { QueryClientProvider } from "@tanstack/react-query";
import { createQueryClient } from "../lib/query-feedback";
const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { systemSkillSettingsGet, systemSkillSettingsSave } from "../api/generated/capability/capability";
import { ApiClientError } from "../api/errors";
import type { Capability, SkillReleaseBundle } from "../lib/types";
import { getCurrentIdentity, getSkillReleaseBundle, listCapabilities, listSkillDrafts, listSkillSources } from "../lib/http-api";
import { MarketplaceSkillDetailPage } from "./marketplace-skill-detail-page";

vi.mock("../api/generated/capability/capability", async (importOriginal) => ({
  ...await importOriginal<typeof import("../api/generated/capability/capability")>(),
  systemSkillSettingsGet: vi.fn(),
  systemSkillSettingsSave: vi.fn(),
}));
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
vi.mock("../lib/http-api", async (importOriginal) => ({
  ...await importOriginal<typeof import("../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity,
  listCapabilities: vi.fn(),
  listSkillDrafts: vi.fn(),
  listSkillSources: vi.fn(),
  getSkillReleaseBundle: vi.fn(),
}));

const capabilityId = "public:skill:codegraph";
const release: Capability["releases"][number] = {
  version: "1.5.0", sha256: "a".repeat(64), manifestSha256: "b".repeat(64), size: 100,
  publishedAt: "2026-09-26T00:00:00Z",
  manifest: { apiVersion: "fusion.io/v1alpha1", kind: "skill", name: "codegraph", owner: "Platform", version: "1.5.0", raw: "name: codegraph" },
};
const publicSkill: Capability = {
  id: capabilityId, scope: "public", kind: "skill", name: "codegraph", displayName: "CodeGraph Navigator", owner: "Platform",
  releases: [release], tags: { latest: "1.5.0" }, tagRevision: 1,
};
const bundle: SkillReleaseBundle = {
  capabilityId, scope: "public", name: "codegraph", displayName: "CodeGraph Navigator", release,
  summary: { entryCount: 1, fileCount: 1, totalBytes: 100, sha256: "a".repeat(64), metadata: { name: "codegraph", description: "代码语义导航与调用关系分析", version: "1.5.0" } },
  files: [{ path: "SKILL.md", kind: "file", size: 100, mode: 420, text: true, content: "# CodeGraph" }],
};
const first = { capabilityId, system: false, enabled: false, revision: 1, updatedAt: "2026-09-26T00:00:00Z" };
let serverSetting = first;
let saveError: Error | null;

function renderDetail(id = capabilityId) {
  const client = createQueryClient({ notify });
  return render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/ws/marketplace/skills/${encodeURIComponent(id)}`]}><Routes><Route path="/w/:workspaceId/marketplace/skills/:capabilityId" element={<MarketplaceSkillDetailPage />} /></Routes></MemoryRouter></QueryClientProvider>);
}

beforeEach(() => {
  serverSetting = { ...first };
  saveError = null;
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "admin", displayName: "Admin", isAdmin: true, isSystemAdmin: true, platformRole: "admin" });
  vi.mocked(listCapabilities).mockResolvedValue([publicSkill]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.mocked(listSkillSources).mockResolvedValue([]);
  vi.mocked(getSkillReleaseBundle).mockResolvedValue(bundle);
  vi.mocked(systemSkillSettingsGet).mockImplementation(async () => ({ code: "ok", info: "", data: { ...serverSetting } }));
  vi.mocked(systemSkillSettingsSave).mockImplementation(async (input) => {
    if (saveError) { const error = saveError; saveError = null; throw error; }
    serverSetting = { ...serverSetting, system: input.system, enabled: input.enabled, revision: input.expectedRevision + 1 };
    return { code: "ok", info: "", data: { ...serverSetting } };
  });
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe("正式 Skill System 设置", () => {
  it("仅公开已发布 Skill 显示设置，管理员按当前 revision 保存实际 payload", async () => {
    const user = userEvent.setup();
    renderDetail();
    await user.click(await screen.findByRole("tab", { name: "System 设置" }));
    expect(await screen.findByText("代码语义导航与调用关系分析")).toBeTruthy();
    expect(screen.getByText("当前 Skill")).toBeTruthy();
    expect(screen.getByText(/协作成员和独立工作流暂不自动获得 System Skill/)).toBeTruthy();
    await user.click(screen.getByRole("switch", { name: "标记为 System Skill" }));
    await user.click(screen.getByRole("switch", { name: "启用自动加入" }));
    await user.click(screen.getByRole("button", { name: "保存 System 设置" }));
    await waitFor(() => expect(systemSkillSettingsSave).toHaveBeenCalledWith({ capabilityId, system: true, enabled: true, expectedRevision: 1 }, { cache: "no-store" }));
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
    expect(screen.queryByText("配置已保存为 r2，下一轮执行将使用新配置。")).toBeNull();
    await user.click(screen.getByRole("button", { name: "查看 SKILL.md" }));
    expect(screen.getByRole("tab", { name: "文件与指令" }).getAttribute("data-state")).toBe("active");
  });

  it("成员可以查看真实设置，但开关和保存均不可操作", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "member", displayName: "Member", isAdmin: false, isSystemAdmin: false, platformRole: "member" });
    const user = userEvent.setup();
    renderDetail();
    await user.click(await screen.findByRole("tab", { name: "System 设置" }));
    expect(await screen.findByText(/当前为只读视图/)).toBeTruthy();
    expect(screen.getByRole("switch", { name: "标记为 System Skill" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("switch", { name: "启用自动加入" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "保存 System 设置" }).hasAttribute("disabled")).toBe(true);
    expect(systemSkillSettingsSave).not.toHaveBeenCalled();
  });

  it("取消 System 标记时同步停用自动加入，提交有效配置", async () => {
    serverSetting = { ...first, system: true, enabled: true };
    const user = userEvent.setup();
    renderDetail();
    await user.click(await screen.findByRole("tab", { name: "System 设置" }));
    await user.click(await screen.findByRole("switch", { name: "标记为 System Skill" }));
    expect(screen.getByRole("switch", { name: "启用自动加入" }).getAttribute("data-state")).toBe("unchecked");
    await user.click(screen.getByRole("button", { name: "保存 System 设置" }));
    await waitFor(() => expect(systemSkillSettingsSave).toHaveBeenCalledWith({ capabilityId, system: false, enabled: false, expectedRevision: 1 }, { cache: "no-store" }));
  });

  it("409 冲突保留草稿，明确获取新版 revision 后再保存", async () => {
    saveError = new ApiClientError(409, "skill.system.conflict", "conflict", undefined);
    const user = userEvent.setup();
    renderDetail();
    await user.click(await screen.findByRole("tab", { name: "System 设置" }));
    await user.click(await screen.findByRole("switch", { name: "标记为 System Skill" }));
    await user.click(screen.getByRole("button", { name: "保存 System 设置" }));
    expect(await screen.findByText(/草稿仍在/)).toBeTruthy();
    expect(notify.success).not.toHaveBeenCalled();
    expect(notify.error).not.toHaveBeenCalled();
    expect(screen.getByRole("switch", { name: "标记为 System Skill" }).getAttribute("data-state")).toBe("checked");
    expect(screen.getByRole("button", { name: "保存 System 设置" }).hasAttribute("disabled")).toBe(true);
    serverSetting = { ...first, revision: 2 };
    await user.click(screen.getByRole("button", { name: "读取最新配置" }));
    expect(await screen.findByText("服务器最新配置 r2")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "保留草稿并使用最新版本号" }));
    await user.click(screen.getByRole("button", { name: "保存 System 设置" }));
    await waitFor(() => expect(systemSkillSettingsSave).toHaveBeenLastCalledWith({ capabilityId, system: true, enabled: false, expectedRevision: 2 }, { cache: "no-store" }));
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  });

  it("工作区 Skill 不显示 System 设置", async () => {
    const workspaceSkillId = "workspace:skill:codegraph";
    vi.mocked(listCapabilities).mockResolvedValue([{ ...publicSkill, id: workspaceSkillId, scope: "workspace_private" }]);
    renderDetail(workspaceSkillId);
    await screen.findByRole("tab", { name: "文件与指令" });
    expect(screen.queryByRole("tab", { name: "System 设置" })).toBeNull();
  });

  it("公开草稿尚未发布时不显示 System 设置", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([{ ...publicSkill, releases: [], tags: {} }]);
    renderDetail();
    await screen.findByRole("tab", { name: "文件与指令" });
    expect(screen.queryByRole("tab", { name: "System 设置" })).toBeNull();
  });

  it("latest 标签没有对应发布版本时不以历史版本展示 System 设置", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([{ ...publicSkill, tags: { latest: "2.0.0" } }]);
    renderDetail();
    await screen.findByRole("tab", { name: "文件与指令" });
    expect(screen.queryByRole("tab", { name: "System 设置" })).toBeNull();
  });
});
