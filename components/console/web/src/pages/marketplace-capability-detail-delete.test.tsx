// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  deleteCapability,
  deleteSkillDraft,
  getCurrentIdentity,
  getSkillDraft,
  getSkillReleaseBundle,
  listCapabilities,
  listMarketplaceAssets,
  listSkillDrafts,
  listSkillSources,
  saveSkillDraft,
} from "../lib/http-api";
import type { AuthIdentity, Capability, SkillDraftSummaryView, SkillDraftView } from "../lib/types";
import { MarketplaceMCPDetailPage } from "./marketplace-mcp-detail-page";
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
vi.mock("../lib/http-api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/http-api")>()),
  deleteCapability: vi.fn(),
  deleteSkillDraft: vi.fn(),
  getCurrentIdentity: mockGetCurrentIdentity,
  getSkillDraft: vi.fn(),
  getSkillReleaseBundle: vi.fn(),
  listCapabilities: vi.fn(),
  listMarketplaceAssets: vi.fn(),
  listSkillDrafts: vi.fn(),
  listSkillSources: vi.fn(),
  saveSkillDraft: vi.fn(),
}));

const ownerMember: AuthIdentity = {
  userId: "alice",
  displayName: "Alice",
  isAdmin: false,
  platformRole: "member",
  workspaceMemberships: [{ workspaceId: "origin", role: "workspace_member" }],
};

const otherMember: AuthIdentity = {
  userId: "bob",
  displayName: "Bob",
  isAdmin: false,
  platformRole: "member",
  workspaceMemberships: [{ workspaceId: "origin", role: "workspace_member" }],
};

const viewerMember: AuthIdentity = {
  userId: "viewer",
  displayName: "Viewer",
  isAdmin: false,
  platformRole: "member",
  workspaceMemberships: [{ workspaceId: "origin", role: "workspace_viewer" }],
};

const platformAdmin: AuthIdentity = {
  userId: "platform-admin",
  displayName: "Platform Admin",
  isAdmin: true,
  isSystemAdmin: true,
  platformRole: "admin",
  workspaceMemberships: [],
};

const draftSummary: SkillDraftSummaryView = {
  capabilityId: "workspace_private:origin:skill:review",
  name: "review",
  displayName: "Code Review",
  owner: "Alice",
  scope: "workspace_private",
  workspaceId: "origin",
  ownerUserId: "alice",
  revision: 4,
  updatedAt: "2026-11-26T00:00:00Z",
  source: { type: "platform" },
};

const draftView: SkillDraftView = {
  capabilityId: draftSummary.capabilityId,
  workspaceId: "origin",
  name: "review",
  displayName: "Code Review",
  scope: "workspace_private",
  revision: 4,
  files: [{ path: "SKILL.md", kind: "text", content: "# Review" }],
  source: { type: "platform" },
};

const publishedSkill: Capability = {
  id: "public:skill:review",
  scope: "public",
  workspaceId: "origin",
  ownerUserId: "alice",
  kind: "skill",
  name: "review",
  displayName: "Code Review",
  owner: "Alice",
  releases: [{
    version: "1.0.0",
    sha256: "a".repeat(64),
    manifestSha256: "b".repeat(64),
    size: 120,
    publishedAt: "2026-11-26T00:00:00Z",
    manifest: { apiVersion: "fusion.io/v1alpha1", kind: "skill", name: "review", owner: "Alice", version: "1.0.0", raw: "name: review" },
  }],
  tags: { latest: "1.0.0" },
  tagRevision: 3,
};

const privateRegistryMCP: Capability = {
  id: "workspace_private:origin:mcp:docs",
  scope: "workspace_private",
  workspaceId: "origin",
  ownerUserId: "alice",
  kind: "mcp",
  name: "docs",
  displayName: "Docs MCP",
  owner: "Alice",
  releases: [{
    version: "1.0.0",
    sha256: "c".repeat(64),
    manifestSha256: "c".repeat(64),
    size: 0,
    publishedAt: "2026-11-26T00:00:00Z",
    manifest: {
      apiVersion: "fusion.io/v1alpha1",
      kind: "mcp",
      name: "docs",
      owner: "Alice",
      version: "1.0.0",
      raw: "apiVersion: fusion.io/v1alpha1\nkind: MCP\nspec:\n  type: remote\n  url: https://docs.example.test/mcp",
    },
  }],
  tags: { latest: "1.0.0" },
  tagRevision: 2,
};

function renderSkillRoute(initialEntry: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[initialEntry]}>
        <Routes>
          <Route path="/w/:workspaceId/marketplace/skills/:capabilityId" element={<MarketplaceSkillDetailPage />} />
          <Route path="/w/:workspaceId/marketplace" element={<div data-testid="marketplace-back">Marketplace</div>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return userEvent.setup();
}

function renderMCPRoute(initialEntry: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[initialEntry]}>
        <Routes>
          <Route path="/w/:workspaceId/marketplace/mcps/:capabilityId" element={<MarketplaceMCPDetailPage />} />
          <Route path="/w/:workspaceId/marketplace" element={<div data-testid="marketplace-back">Marketplace</div>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return userEvent.setup();
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(getCurrentIdentity).mockResolvedValue(ownerMember);
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.mocked(listSkillSources).mockResolvedValue([]);
  vi.mocked(getSkillDraft).mockResolvedValue(draftView);
  vi.mocked(getSkillReleaseBundle).mockResolvedValue({
    capabilityId: publishedSkill.id,
    scope: "public",
    name: publishedSkill.name,
    displayName: publishedSkill.displayName,
    release: publishedSkill.releases[0],
    summary: { entryCount: 1, fileCount: 1, totalBytes: 20, sha256: "a".repeat(64), metadata: { name: "review", description: "Review" } },
    files: [{ path: "SKILL.md", kind: "file", mode: 420, size: 20, content: "# Review", text: true }],
  });
});

afterEach(async () => {
  cleanup();
  await new Promise((resolve) => setTimeout(resolve, 0));
});

describe("Skill 与 Registry MCP 详情及工作台删除入口", () => {
  it("Skill 详情页创建者可通过更多菜单删除草稿并回到能力市场，失败保留弹窗可重试", async () => {
    vi.mocked(listSkillDrafts).mockResolvedValue([draftSummary]);
    vi.mocked(deleteSkillDraft).mockRejectedValueOnce(new Error("conflict")).mockResolvedValueOnce({ deleted: true });
    const user = renderSkillRoute(`/w/origin/marketplace/skills/${encodeURIComponent(draftSummary.capabilityId)}`);

    await screen.findByRole("heading", { name: "Code Review" });
    await user.click(screen.getByRole("button", { name: "Code Review 更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "删除" }));
    const dialog = screen.getByRole("dialog", { name: "删除 Code Review" });
    await user.click(within(dialog).getByRole("button", { name: "确认删除" }));
    expect(await within(dialog).findByRole("alert")).toBeTruthy();

    await user.click(within(dialog).getByRole("button", { name: "确认删除" }));
    await waitFor(() => expect(deleteSkillDraft).toHaveBeenLastCalledWith({
      workspaceId: "origin",
      capabilityId: draftSummary.capabilityId,
      expectedRevision: 4,
    }));
    expect(await screen.findByTestId("marketplace-back")).toBeTruthy();
  });

  it("仅有已发布或 Git 同步的 Skill 详情页通过 deleteCapability 删除", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([publishedSkill]);
    vi.mocked(deleteCapability).mockResolvedValue({ deleted: true });
    const user = renderSkillRoute(`/w/origin/marketplace/skills/${encodeURIComponent(publishedSkill.id)}`);

    await screen.findByRole("heading", { name: "Code Review" });
    await user.click(screen.getByRole("button", { name: "Code Review 更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "删除" }));
    await user.click(screen.getByRole("button", { name: "确认删除" }));
    await waitFor(() => expect(deleteCapability).toHaveBeenCalledWith({
      scope: "public",
      workspaceId: "origin",
      kind: "skill",
      name: "review",
      expectedDraftRevision: 0,
      expectedTagRevision: 3,
    }));
    expect(await screen.findByTestId("marketplace-back")).toBeTruthy();
  });

  it("同工作区非作者 Member 可编辑 Skill 但不可删除，Viewer 均不可见", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([publishedSkill]);
    vi.mocked(getCurrentIdentity).mockResolvedValue(otherMember);
    renderSkillRoute(`/w/origin/marketplace/skills/${encodeURIComponent(publishedSkill.id)}`);

    await screen.findByRole("heading", { name: "Code Review" });
    expect(screen.getByRole("button", { name: "编辑" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Code Review 更多操作" })).toBeNull();

    cleanup();
    vi.mocked(getCurrentIdentity).mockResolvedValue(viewerMember);
    renderSkillRoute(`/w/origin/marketplace/skills/${encodeURIComponent(publishedSkill.id)}`);
    await screen.findByRole("heading", { name: "Code Review" });
    expect(screen.queryByRole("button", { name: "编辑" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Code Review 更多操作" })).toBeNull();
  });

  it("Skill 编辑工作台内保存后删除使用最新 revision，非作者 Member 在工作台内无删除入口", async () => {
    vi.mocked(listSkillDrafts).mockResolvedValue([draftSummary]);
    vi.mocked(saveSkillDraft).mockResolvedValue({ ...draftView, scope: "public", revision: 5 });
    vi.mocked(deleteSkillDraft).mockResolvedValue({ deleted: true });
    const user = renderSkillRoute(`/w/origin/marketplace/skills/${encodeURIComponent(draftSummary.capabilityId)}?edit=1`);

    const editor = await screen.findByLabelText("Skill 文件工作区");
    await user.click(within(editor).getByRole("combobox", { name: "可见性" }));
    await user.click(screen.getByRole("option", { name: "公开" }));
    await user.click(within(editor).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(saveSkillDraft).toHaveBeenCalledWith({
      workspaceId: "origin",
      capabilityId: draftSummary.capabilityId,
      expectedRevision: 4,
      scope: "public",
    }));

    await user.click(within(editor).getByRole("button", { name: "Code Review 更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "删除" }));
    await user.click(screen.getByRole("button", { name: "确认删除" }));
    await waitFor(() => expect(deleteSkillDraft).toHaveBeenCalledWith({
      workspaceId: "origin",
      capabilityId: draftSummary.capabilityId,
      expectedRevision: 5,
    }));
    expect(await screen.findByTestId("marketplace-back")).toBeTruthy();

    cleanup();
    vi.mocked(getCurrentIdentity).mockResolvedValue(otherMember);
    renderSkillRoute(`/w/origin/marketplace/skills/${encodeURIComponent(draftSummary.capabilityId)}?edit=1`);
    const otherEditor = await screen.findByLabelText("Skill 文件工作区");
    expect(within(otherEditor).getAllByRole("button", { name: "保存" })).toHaveLength(1);
    expect(within(otherEditor).queryByRole("button", { name: "Code Review 更多操作" })).toBeNull();
  });

  it("Registry MCP 详情页按作用域构造删除参数并校验权限", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([privateRegistryMCP]);
    vi.mocked(deleteCapability).mockResolvedValue({ deleted: true });
    const user = renderMCPRoute(`/w/origin/marketplace/mcps/${encodeURIComponent(privateRegistryMCP.id)}`);

    await screen.findByRole("heading", { name: "Docs MCP" });
    expect(screen.getByRole("link", { name: "配置连接" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Docs MCP 更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "删除" }));
    await user.click(screen.getByRole("button", { name: "确认删除" }));
    await waitFor(() => expect(deleteCapability).toHaveBeenCalledWith({
      scope: "workspace_private",
      workspaceId: "origin",
      kind: "mcp",
      name: "docs",
      expectedDraftRevision: 0,
      expectedTagRevision: 2,
    }));
    expect(await screen.findByTestId("marketplace-back")).toBeTruthy();

    cleanup();
    const publicRegistryMCP: Capability = {
      ...privateRegistryMCP,
      id: "public:mcp:docs",
      scope: "public",
      workspaceId: "origin",
    };
    vi.mocked(getCurrentIdentity).mockResolvedValue(platformAdmin);
    vi.mocked(listCapabilities).mockResolvedValue([publicRegistryMCP]);
    const adminUser = renderMCPRoute(`/w/viewer/marketplace/mcps/${encodeURIComponent(publicRegistryMCP.id)}`);
    await screen.findByRole("heading", { name: "Docs MCP" });
    await adminUser.click(screen.getByRole("button", { name: "Docs MCP 更多操作" }));
    await adminUser.click(screen.getByRole("menuitem", { name: "删除" }));
    await adminUser.click(screen.getByRole("button", { name: "确认删除" }));
    await waitFor(() => expect(deleteCapability).toHaveBeenLastCalledWith({
      scope: "public",
      kind: "mcp",
      name: "docs",
      expectedDraftRevision: 0,
      expectedTagRevision: 2,
    }));

    cleanup();
    vi.mocked(getCurrentIdentity).mockResolvedValue(otherMember);
    vi.mocked(listCapabilities).mockResolvedValue([privateRegistryMCP]);
    renderMCPRoute(`/w/origin/marketplace/mcps/${encodeURIComponent(privateRegistryMCP.id)}`);
    await screen.findByRole("heading", { name: "Docs MCP" });
    expect(screen.queryByRole("button", { name: "Docs MCP 更多操作" })).toBeNull();
  });
});
