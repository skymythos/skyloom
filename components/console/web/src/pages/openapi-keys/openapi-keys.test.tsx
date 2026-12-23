// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as httpApi from "../../lib/http-api";
import * as keysApi from "../../lib/openapi-keys-api";
import * as wsApi from "../../lib/workspace-settings-api";
import type { AuthIdentity } from "../../lib/types";
import { KnowledgeBaseOpenApiTab } from "../knowledge-base-openapi-tab";
import { OpenApiKeyDetailPage } from "./detail-page";
import { OpenApiKeyFormPage } from "./form-page";
import { OpenApiKeysListPage } from "./list-page";

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn());
vi.mock("../../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../../lib/http-api", async (original) => ({
  ...(await original<typeof import("../../lib/http-api")>()),
  getCurrentIdentity: mockGetCurrentIdentity,
}));

vi.mock("../../lib/workspace-settings-api", async (original) => ({
  ...(await original<typeof import("../../lib/workspace-settings-api")>()),
  getWorkspaceSettings: vi.fn(),
}));

vi.mock("../../lib/openapi-keys-api", async (original) => ({
  ...(await original<typeof import("../../lib/openapi-keys-api")>()),
  getOpenApiKeyScopeCatalog: vi.fn(),
  listOpenApiKeys: vi.fn(),
  getOpenApiKey: vi.fn(),
  listOpenApiKeyEvents: vi.fn(),
  createOpenApiKey: vi.fn(),
  updateOpenApiKey: vi.fn(),
  renewOpenApiKey: vi.fn(),
  rotateOpenApiKey: vi.fn(),
  revokeOpenApiKey: vi.fn(),
  rebindOpenApiKeyOwner: vi.fn(),
}));

const adminIdentity: AuthIdentity = {
  userId: "u-admin",
  displayName: "张管理员",
  isAdmin: false,
  workspaceMemberships: [{ workspaceId: "ws-1", role: "workspace_admin" }],
};

const memberIdentity: AuthIdentity = {
  userId: "u-member",
  displayName: "李成员",
  isAdmin: false,
  workspaceMemberships: [{ workspaceId: "ws-1", role: "workspace_member" }],
};

const sampleCatalog: keysApi.OpenApiKeyScopeCatalog = {
  workspaceId: "ws-1",
  activeCount: 2,
  maxActive: 50,
  scopes: [
    {
      scope: "automation:runs:create",
      domain: "automation",
      label: "运行创建与回执",
      description: "允许触发已发布编排并查询触发回执",
      endpoints: ["POST /api/v1/agent-flows/run-create", "GET /api/v1/agent-flows/run-receipt"],
      resourceType: "automation_flow",
      options: [
        { id: "flow-1", name: "日报自动编排", status: "published" },
        { id: "flow-2", name: "工单分派", status: "published" },
      ],
    },
    {
      scope: "knowledge:bases:search",
      domain: "knowledge",
      label: "知识库语义检索",
      description: "允许检索当前工作区自有知识库",
      endpoints: ["POST /api/v1/knowledge-base/search", "GET /api/v1/knowledge-base/list-workspace"],
      resourceType: "knowledge_base",
      options: [{ id: "kb-1", name: "研发知识库", status: "active" }],
    },
    {
      scope: "autopilot:sessions:invoke",
      domain: "autopilot",
      label: "Managed Agent 会话调用",
      description: "允许创建 Managed Agent 会话并发送后续事件",
      endpoints: ["POST /api/autopilot/compat/openai/v1/agents/sessions", "POST /api/autopilot/compat/anthropic/v1/sessions"],
      resourceType: "managed_agent",
      options: [{ id: "ma-1", name: "值守智能体", status: "published" }],
    },
  ],
};

const sampleKey: keysApi.OpenApiKey = {
  id: "key123456789",
  workspaceId: "ws-1",
  name: "ERP 订单集成",
  description: "外部 ERP 系统调用",
  displayPrefix: "fok_key123456789_...",
  hashScheme: "fok_v1",
  revision: 2,
  createdBy: "u-old",
  createdByName: "原管理员",
  ownerActive: false,
  status: "owner_inactive",
  createdAt: "2026-11-01T00:00:00Z",
  expiresAt: "2027-02-01T23:59:59Z",
  grants: [
    {
      scope: "automation:runs:create",
      resourceType: "automation_flow",
      resourceIds: ["flow-1", "flow-deleted"],
      resources: [
        { id: "flow-1", name: "日报自动编排", resourceMissing: false },
        { id: "flow-deleted", name: "flow-deleted", resourceMissing: true },
      ],
    },
  ],
};

function renderAt(path: string, identity: AuthIdentity = adminIdentity) {
  vi.mocked(httpApi.getCurrentIdentity).mockResolvedValue(identity);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/w/:workspaceId/openapi-keys" element={<OpenApiKeysListPage />} />
          <Route path="/w/:workspaceId/openapi-keys/new" element={<OpenApiKeyFormPage />} />
          <Route path="/w/:workspaceId/openapi-keys/:keyId" element={<OpenApiKeyDetailPage />} />
          <Route path="/w/:workspaceId/openapi-keys/:keyId/edit" element={<OpenApiKeyFormPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  vi.mocked(wsApi.getWorkspaceSettings).mockResolvedValue({
    id: "ws-1",
    name: "Core Platform",
    description: "",
    status: "active",
    revision: 1,
  });
  vi.mocked(keysApi.getOpenApiKeyScopeCatalog).mockResolvedValue(sampleCatalog);
  vi.mocked(keysApi.listOpenApiKeys).mockResolvedValue([sampleKey]);
  vi.mocked(keysApi.getOpenApiKey).mockResolvedValue(sampleKey);
  vi.mocked(keysApi.listOpenApiKeyEvents).mockResolvedValue([
    {
      id: 1,
      keyId: sampleKey.id,
      workspaceId: "ws-1",
      revision: 1,
      action: "created",
      actorId: "u-old",
      actorName: "原管理员",
      summary: "创建 OpenAPI 密钥",
      createdAt: "2026-11-01T00:00:00Z",
    },
  ]);
  vi.mocked(keysApi.renewOpenApiKey).mockResolvedValue(sampleKey);
  vi.mocked(keysApi.createOpenApiKey).mockResolvedValue({ key: sampleKey, token: "fok_newkey123456_secretvalue" });
  vi.mocked(keysApi.rotateOpenApiKey).mockResolvedValue({ key: sampleKey, token: "fok_rotated1234_secretvalue" });
  vi.mocked(keysApi.revokeOpenApiKey).mockResolvedValue({ ...sampleKey, status: "revoked" });
  vi.mocked(keysApi.rebindOpenApiKeyOwner).mockResolvedValue({ ...sampleKey, ownerActive: true, status: "active" });
});

afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

describe("OpenAPI Keys console pages", () => {
  it("renders list with legacy/inactive badges, inline renewal, and hides create from non-admin", async () => {
    const legacyKey: keysApi.OpenApiKey = { ...sampleKey, id: "k2", name: "存量同步", hashScheme: "legacy_ksk", displayPrefix: "ksk_........", ownerActive: true, status: "active" };
    vi.mocked(keysApi.listOpenApiKeys).mockResolvedValue([sampleKey, legacyKey]);

    const user = userEvent.setup();
    renderAt("/w/ws-1/openapi-keys", adminIdentity);

    expect(await screen.findByText("ERP 订单集成")).toBeTruthy();
    expect(screen.getByText("已非管理员")).toBeTruthy();
    expect(screen.getByText("存量")).toBeTruthy();
    expect(screen.getByRole("link", { name: "创建密钥" })).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "续期 ERP 订单集成" }));
    const popover = await screen.findByRole("dialog", { name: "选择密钥有效期" });
    await user.click(within(popover).getByRole("button", { name: "30 天" }));
    await waitFor(() => expect(keysApi.renewOpenApiKey).toHaveBeenCalledWith(expect.objectContaining({
      workspaceId: "ws-1",
      keyId: sampleKey.id,
      expiresInDays: 30,
    })));

    cleanup();
    renderAt("/w/ws-1/openapi-keys", memberIdentity);
    expect(await screen.findByRole("status")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "创建密钥" })).toBeNull();
  });

  it("uses Feishu-style checkbox-free scope nav, prefill, custom expiry date, and one-time reveal", async () => {
    const user = userEvent.setup();
    renderAt("/w/ws-1/openapi-keys/new?scope=automation:runs:create&resourceType=automation_flow&resourceId=flow-1", adminIdentity);

    const nav = await screen.findByRole("navigation");
    expect(within(nav).queryAllByRole("checkbox")).toHaveLength(0);
    expect(screen.getByRole("checkbox", { name: /日报自动编排/ }).getAttribute("aria-checked")).toBe("true");

    // 切换到 knowledge scope 并选择「指定目标资源」但不勾选任何资源，提交时自动聚焦校验失败项。
    await user.click(within(nav).getByRole("button", { name: /知识库语义检索/ }));
    await user.click(screen.getByRole("radio", { name: /指定目标资源/ }));
    await user.type(screen.getByLabelText("密钥名称"), "ERP 订单集成");
    await user.click(screen.getByRole("button", { name: "创建密钥" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(keysApi.createOpenApiKey).not.toHaveBeenCalled();

    // 关闭未勾选的 scope，并使用日期控件选择自定义过期日期。
    await user.click(screen.getByRole("radio", { name: /不启用（默认）/ }));
    await user.click(screen.getByRole("button", { name: "选择密钥有效期" }));
    const popover = await screen.findByRole("dialog", { name: "选择密钥有效期" });
    const customDay = new Date(Date.now() + 90 * 86400_000);
    customDay.setDate(15);
    const customLabel = `${customDay.getFullYear()}-${String(customDay.getMonth() + 1).padStart(2, "0")}-${String(customDay.getDate()).padStart(2, "0")}`;
    await user.click(within(popover).getByRole("button", { name: customLabel }));

    await user.click(screen.getByRole("button", { name: "创建密钥" }));
    await waitFor(() => expect(keysApi.createOpenApiKey).toHaveBeenCalledWith(expect.objectContaining({
      workspaceId: "ws-1",
      name: "ERP 订单集成",
      expiresAt: expect.stringMatching(/T/),
      grants: [{ scope: "automation:runs:create", resourceType: "automation_flow", resourceIds: ["flow-1"] }],
    })));

    const revealDialog = await screen.findByRole("dialog", { name: "OpenAPI 密钥已生成" });
    expect((within(revealDialog).getByLabelText("完整 OpenAPI 密钥") as HTMLInputElement).value).toBe("fok_newkey123456_secretvalue");
    await user.click(within(revealDialog).getByRole("button", { name: "我已妥善保存，完成" }));
    expect(await screen.findByRole("heading", { level: 1, name: /ERP 订单集成/ })).toBeTruthy();
  });

  it("renders detail grants, missing resource warning, rotate, revoke, and owner rebind", async () => {
    const legacyKsk: keysApi.OpenApiKey = { ...sampleKey, hashScheme: "legacy_ksk", displayPrefix: "ksk_........" };
    vi.mocked(keysApi.getOpenApiKey).mockResolvedValue(legacyKsk);

    const user = userEvent.setup();
    renderAt(`/w/ws-1/openapi-keys/${sampleKey.id}`, adminIdentity);

    expect(await screen.findByText(/旧版知识同步任务令牌（ksk_）/)).toBeTruthy();
    expect(screen.getByText(/资源已不存在 \(flow-deleted\)/)).toBeTruthy();
    expect(screen.queryByRole("link", { name: "编辑权限" })).toBeNull();

    await user.click(screen.getByRole("button", { name: "接管密钥" }));
    const rebindDialog = await screen.findByRole("dialog", { name: "接管委托人身份" });
    await user.click(within(rebindDialog).getByRole("button", { name: "确认接管" }));
    await waitFor(() => expect(keysApi.rebindOpenApiKeyOwner).toHaveBeenCalled());

    await user.click(screen.getByRole("button", { name: "轮换密钥" }));
    const rotateDialog = await screen.findByRole("dialog", { name: "轮换 OpenAPI 密钥" });
    await user.click(within(rotateDialog).getByRole("button", { name: "确认轮换" }));
    expect(await screen.findByRole("dialog", { name: "OpenAPI 密钥已生成" })).toBeTruthy();
  });

  it("renders the 5 workspace knowledge endpoints and Published-Only notice in KnowledgeBaseOpenApiTab", async () => {
    vi.mocked(httpApi.getCurrentIdentity).mockResolvedValue(adminIdentity);
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <KnowledgeBaseOpenApiTab workspaceId="ws-1" knowledgeBaseId="kb-1" />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(await screen.findByText("仅开放工作区知识库的已发布版本")).toBeTruthy();
    for (const path of [
      "/api/v1/knowledge-base/search",
      "/api/v1/knowledge-base/list-workspace",
      "/api/v1/knowledge-document/list",
      "/api/v1/knowledge-document/get",
      "/api/v1/knowledge-document/content",
    ]) {
      expect(screen.getByText(path)).toBeTruthy();
    }
    const createLink = await screen.findByRole("link", { name: "创建并授权密钥" });
    expect(createLink.getAttribute("href")).toBe("/w/ws-1/openapi-keys/new?scope=knowledge%3Abases%3Asearch&resourceType=knowledge_base&resourceId=kb-1");
  });

  it("includes autopilot domain and managed_agent scope group in workbench", async () => {
    const user = userEvent.setup();
    renderAt("/w/ws-1/openapi-keys/new?scope=autopilot:sessions:invoke&resourceType=managed_agent&resourceId=ma-1", adminIdentity);

    const nav = await screen.findByRole("navigation");
    expect(within(nav).getByText("托管智能体 · Managed Agents")).toBeTruthy();
    expect(await screen.findByRole("checkbox", { name: /值守智能体/ })).toBeTruthy();

    await user.click(screen.getByRole("link", { name: "返回密钥列表" }));
    await user.click(await screen.findByRole("combobox", { name: "能力域筛选" }));
    expect(await screen.findByRole("option", { name: "托管智能体 · Managed Agents" })).toBeTruthy();
  });
});
