// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { createElement } from "react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { listBuiltinMCPPolicies } from "../lib/builtin-mcp-policy-api";
import {
  getCurrentIdentity,
  listCapabilities,
  listMarketplaceAssets,
  listSkillDrafts,
} from "../lib/http-api";
import { getWorkspaceSettings } from "../lib/workspace-settings-api";
import { MarketplacePage } from "../pages/marketplace-page";
import { WorkspaceSettingsPage } from "../pages/workspace-settings-page";
import {
  expectValidPageComposition,
  inspectPageComposition,
} from "./page-composition-contract";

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
vi.mock("../lib/http-api", () => ({
  getCurrentIdentity: vi.fn(),
  listCapabilities: vi.fn(),
  listMarketplaceAssets: vi.fn(),
  listSkillDrafts: vi.fn(),
  deleteCapability: vi.fn(),
  deleteSkillDraft: vi.fn(),
  getSkillDraft: vi.fn(),
  restoreSkillDraft: vi.fn(),
  getChatActionModeSettings: vi.fn(),
  updateChatActionMode: vi.fn(),
  listAvailableModels: vi.fn(),
  listGitConnectors: vi.fn(),
  listSkillSources: vi.fn(),
  listWorkspaceModelPolicies: vi.fn(),
  saveWorkspaceModelPolicy: vi.fn(),
}));

vi.mock("../lib/workspace-settings-api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/workspace-settings-api")>()),
  getWorkspaceSettings: vi.fn(),
  updateWorkspaceSettings: vi.fn(),
}));

vi.mock("../lib/builtin-mcp-policy-api", () => ({
  listBuiltinMCPPolicies: vi.fn(),
  saveBuiltinMCPPolicy: vi.fn(),
}));

function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
}

describe("page-composition-contract", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.clear();
    vi.mocked(getCurrentIdentity).mockResolvedValue({
      userId: "user-1",
      email: "admin@example.com",
      displayName: "Admin",
      isAdmin: true,
      isSystemAdmin: true,
      workspaceMemberships: [
        { workspaceId: "ws-1", workspaceName: "Alpha Team", role: "workspace_admin" },
      ],
    } as Awaited<ReturnType<typeof getCurrentIdentity>>);
    vi.mocked(getWorkspaceSettings).mockResolvedValue({
      id: "ws-1",
      name: "Alpha Team",
      description: "Core engineering workspace",
      status: "active",
      revision: 1,
    });
    vi.mocked(listBuiltinMCPPolicies).mockResolvedValue([]);
    vi.mocked(listSkillDrafts).mockResolvedValue([]);
    vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
    vi.mocked(listCapabilities).mockResolvedValue([
      {
        id: "public:mcp:github",
        scope: "public",
        workspaceId: "ws-1",
        kind: "mcp",
        name: "github",
        displayName: "GitHub MCP",
        owner: "Fusion",
        releases: [
          {
            version: "1.0.0",
            sha256: "a".repeat(64),
            manifestSha256: "b".repeat(64),
            size: 1024,
            publishedAt: "2026-09-01T00:00:00Z",
            manifest: {
              apiVersion: "fusion.io/v1alpha1",
              kind: "mcp",
              name: "github",
              owner: "Fusion",
              version: "1.0.0",
              raw: "name: github\nversion: 1.0.0",
            },
          },
        ],
        tags: { latest: "1.0.0", description: "Repository tools" },
        tagRevision: 1,
      },
    ]);
  });

  afterEach(cleanup);

  it("passes on compliant PageFrame composition and ignores dialog/popover/hidden controls", () => {
    const { container } = render(
      <div data-slot="page-frame">
        <header data-slot="page-header">
          <h1>工作区设置</h1>
        </header>
        <section data-slot="page-section">
          <h2>基本信息</h2>
          <label htmlFor="ws-name">名称</label>
          <input id="ws-name" type="text" />
          <label>
            <span>描述</span>
            <textarea />
          </label>
          {createElement("select", { "aria-label": "默认区域" }, createElement("option", { value: "cn" }, "CN"))}
          <button type="button" role="combobox" aria-label="模型选择">
            GPT
          </button>
          <span id="switch-lbl">自动同步</span>
          <button type="button" role="switch" aria-labelledby="switch-lbl" aria-checked="false" />
          <input type="hidden" name="rev" value="1" />
          <input type="text" disabled />
          <input type="text" hidden />
        </section>
        <button type="submit">保存设置</button>
        <div role="dialog">
          <button type="submit">保存</button>
        </div>
        <div data-slot="popover-content">
          <button type="button">保存</button>
        </div>
      </div>,
    );

    const report = expectValidPageComposition(container);
    expect(report.h1Count).toBe(1);
    expect(report.primarySaveButtonCount).toBe(1);
    expect(report.checkedControlCount).toBe(5);
  });

  it("detects multiple visible <h1> headings and empty headings", () => {
    const { container } = render(
      <div data-slot="page-frame">
        <h1>第一个标题</h1>
        <h1>第二个标题</h1>
        <h2>   </h2>
      </div>,
    );

    const report = inspectPageComposition(container);
    expect(report.issues.map((issue) => issue.rule)).toEqual([
      "empty-heading",
      "multiple-h1",
    ]);
    expect(() => expectValidPageComposition(container)).toThrow(/multiple-h1/);
  });

  it("detects <h2> and <h3> subheadings that duplicate <h1> text", () => {
    const { container } = render(
      <div data-slot="page-frame">
        <h1>模型网关</h1>
        <h2>模型网关</h2>
        <h3>  模型网关  </h3>
      </div>,
    );

    const report = inspectPageComposition(container);
    expect(report.issues.map((issue) => issue.rule)).toEqual([
      "duplicate-h1-subheading",
      "duplicate-h1-subheading",
    ]);
  });

  it("detects single-field PageSection <h2> duplicating its sole <label>", () => {
    const { container } = render(
      <div data-slot="page-frame">
        <h1>通用配置</h1>
        <section data-slot="page-section">
          <h2>默认模型</h2>
          <label htmlFor="default-model">默认模型</label>
          <input id="default-model" type="text" />
        </section>
        <section data-slot="page-section">
          <h2>网络设置</h2>
          <label htmlFor="proxy-url">网络设置</label>
          <input id="proxy-url" type="text" />
          <label htmlFor="timeout-ms">超时时间</label>
          <input id="timeout-ms" type="text" />
        </section>
      </div>,
    );

    const report = inspectPageComposition(container);
    expect(report.issues).toHaveLength(1);
    expect(report.issues[0]?.rule).toBe("duplicate-single-field-section-title");
  });

  it("detects multiple primary save buttons in the same PageFrame and honors maxPrimarySaveButtons", () => {
    const { container } = render(
      <div data-slot="page-frame">
        <h1>配置页面</h1>
        <form>
          <label htmlFor="a">字段 A</label>
          <input id="a" type="text" />
          <button type="submit">保存设置</button>
        </form>
        <button type="button">Save changes</button>
      </div>,
    );

    const report = inspectPageComposition(container);
    expect(report.primarySaveButtonCount).toBe(2);
    expect(report.issues.map((issue) => issue.rule)).toEqual([
      "multiple-primary-save-buttons",
    ]);

    const relaxed = expectValidPageComposition(container, { maxPrimarySaveButtons: 2 });
    expect(relaxed.primarySaveButtonCount).toBe(2);
  });

  it("detects form controls missing an accessible name", () => {
    const { container } = render(
      <div data-slot="page-frame">
        <h1>表单页</h1>
        <input type="text" placeholder="未关联标签的输入框" />
        <textarea />
        {createElement("select", null, createElement("option", { value: "a" }, "A"))}
        <button type="button" role="combobox">
          未命名下拉
        </button>
        <button type="button" role="switch" aria-checked="false" />
      </div>,
    );

    const report = inspectPageComposition(container);
    expect(report.checkedControlCount).toBe(5);
    expect(report.issues.map((issue) => issue.rule)).toEqual([
      "missing-control-accessible-name",
      "missing-control-accessible-name",
      "missing-control-accessible-name",
      "missing-control-accessible-name",
      "missing-control-accessible-name",
    ]);
  });

  it("validates real WorkspaceSettingsPage passes composition contract", async () => {
    const client = createTestQueryClient();
    const { container } = render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={["/w/ws-1/workspace-settings?section=basic"]}>
          <Routes>
            <Route
              path="/w/:workspaceId/workspace-settings"
              element={<WorkspaceSettingsPage />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    await screen.findByLabelText("工作区名称");
    const report = expectValidPageComposition(container);
    expect(report.h1Count).toBe(1);
    expect(report.primarySaveButtonCount).toBe(1);
    expect(report.checkedControlCount).toBeGreaterThanOrEqual(2);
  });

  it("validates real MarketplacePage passes composition contract", async () => {
    const client = createTestQueryClient();
    const { container } = render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={["/w/ws-1/marketplace?type=mcp"]}>
          <Routes>
            <Route
              path="/w/:workspaceId/marketplace"
              element={<MarketplacePage />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    await screen.findByRole("heading", { name: "能力市场", level: 1 });
    await waitFor(() => expect(screen.getByText("GitHub MCP")).toBeTruthy());
    const report = expectValidPageComposition(container);
    expect(report.h1Count).toBe(1);
    expect(report.primarySaveButtonCount).toBe(0);
    expect(report.checkedControlCount).toBeGreaterThanOrEqual(5);
  });
});
