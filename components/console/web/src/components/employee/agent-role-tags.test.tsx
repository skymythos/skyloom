// @vitest-environment jsdom
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiClientError } from "../../api/errors";
import { httpClient } from "../../api/client";
import type { AgentRoleTag } from "../../lib/agent-role-tags-api";
import { colleagueApi } from "../../lib/colleague-api";
import { getCurrentIdentity, listMarketplaceAssets } from "../../lib/http-api";
import type { AuthIdentity, MarketplaceAsset } from "../../lib/types";
import { AgentRoleFields } from "../../pages/agent-role-fields";
import { EmployeeCatalog } from "../../pages/employee-catalog";
import { StaffNavigation } from "../my-ai-navigation";

vi.mock("../../api/client", () => ({ httpClient: vi.fn() }));
vi.mock("../../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  const { getCurrentIdentity } = await import("../../lib/http-api");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: getCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../../lib/http-api", () => ({ getCurrentIdentity: vi.fn(), listMarketplaceAssets: vi.fn() }));
vi.mock("../../lib/colleague-api", () => ({ colleagueApi: { list: vi.fn() } }));

const timestamp = "2026-11-22T00:00:00Z";

function makeAsset(id: string, displayName: string, roles: string[], scope: "workspace" | "public" = "workspace"): MarketplaceAsset {
  return {
    id,
    kind: "agent",
    name: id,
    displayName,
    scope,
    status: "active",
    authorUserId: "owner",
    maintainerUserIds: [],
    maintenanceWorkspaceId: scope === "workspace" ? "ws" : undefined,
    revision: 1,
    tagRevision: 0,
    createdAt: timestamp,
    updatedAt: timestamp,
    latestVersion: "1.0.0",
    draft: {
      revision: 1,
      updatedBy: "owner",
      updatedAt: timestamp,
      content: {
        agentKind: "fusion_managed_role",
        schemaVersion: "v1",
        name: id,
        displayName,
        description: `${displayName}职责`,
        version: "1.0.0",
        instructions: "按要求交付",
        capabilityRefs: [],
        roles,
      },
    },
    releases: [{
      id: `${id}-r1`,
      assetId: id,
      version: "1.0.0",
      scope,
      content: {
        agentKind: "fusion_managed_role",
        schemaVersion: "v1",
        name: id,
        displayName,
        description: `${displayName}职责`,
        version: "1.0.0",
        instructions: "按要求交付",
        capabilityRefs: [],
        roles,
      },
      digest: `sha256:${"a".repeat(64)}`,
      notes: "",
      publishedBy: "owner",
      publishedAt: timestamp,
    }],
  };
}

let tagsStore: AgentRoleTag[] = [];
let assetsStore: MarketplaceAsset[] = [];

function resetStores() {
  tagsStore = [
    { id: "architect", label: "架构师", builtin: true, customized: false, sortOrder: 10, revision: 1, updatedBy: "system", createdAt: timestamp, updatedAt: timestamp },
    { id: "developer", label: "开发工程师", builtin: true, customized: false, sortOrder: 20, revision: 1, updatedBy: "system", createdAt: timestamp, updatedAt: timestamp },
    { id: "reviewer", label: "代码审查员", builtin: true, customized: false, sortOrder: 30, revision: 1, updatedBy: "system", createdAt: timestamp, updatedAt: timestamp },
    { id: "tester", label: "测试工程师", builtin: true, customized: false, sortOrder: 40, revision: 1, updatedBy: "system", createdAt: timestamp, updatedAt: timestamp },
  ];
  assetsStore = [
    makeAsset("frontend-dev", "前端开发", ["developer"], "workspace"),
    makeAsset("arch-dev", "架构开发", ["developer", "architect"], "public"),
    makeAsset("qa-agent", "测试专家", ["tester"], "workspace"),
  ];
}

function installTagHttpMock() {
  vi.mocked(httpClient).mockImplementation(async (url, init) => {
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : {};
    if (url === "/api/v1/marketplace/agent-role-tag-list") {
      return { code: "ok", info: "", data: { items: tagsStore.map((item) => ({ ...item })) } };
    }
    if (url === "/api/v1/marketplace/agent-role-tag-create") {
      const label = String(body.label ?? "").trim();
      if (tagsStore.some((item) => item.label.toLowerCase() === label.toLowerCase())) {
        throw new ApiClientError(409, "marketplace.asset.name_exists", "duplicate", null);
      }
      const created: AgentRoleTag = {
        id: String(body.id ?? `role-${tagsStore.length + 1}`),
        label,
        builtin: false,
        customized: false,
        sortOrder: (tagsStore.length + 1) * 10,
        revision: 1,
        updatedBy: "admin",
        createdAt: timestamp,
        updatedAt: timestamp,
      };
      tagsStore.push(created);
      return { code: "ok", info: "", data: { ...created } };
    }
    if (url === "/api/v1/marketplace/agent-role-tag-save") {
      const target = tagsStore.find((item) => item.id === body.id);
      if (!target) throw new ApiClientError(404, "marketplace.asset.not_found", "not found", null);
      if (target.revision !== body.expectedRevision) {
        throw new ApiClientError(409, "marketplace.asset.revision_conflict", "conflict", null);
      }
      const label = String(body.label ?? "").trim();
      if (tagsStore.some((item) => item.id !== target.id && item.label.toLowerCase() === label.toLowerCase())) {
        throw new ApiClientError(409, "marketplace.asset.name_exists", "duplicate", null);
      }
      target.label = label;
      if (target.builtin) target.customized = true;
      target.revision += 1;
      return { code: "ok", info: "", data: { ...target } };
    }
    if (url === "/api/v1/marketplace/agent-role-tag-delete") {
      const idx = tagsStore.findIndex((item) => item.id === body.id);
      if (idx < 0) throw new ApiClientError(404, "marketplace.asset.not_found", "not found", null);
      tagsStore.splice(idx, 1);
      return { code: "ok", info: "", data: { deleted: true, id: String(body.id) } };
    }
    throw new Error(`unexpected url: ${url}`);
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  resetStores();
  installTagHttpMock();
  vi.mocked(colleagueApi.list).mockResolvedValue({ items: [], page: 1, size: 50, total: 0 });
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) =>
    assetsStore.filter((item) => item.scope === scope),
  );
  vi.mocked(getCurrentIdentity).mockResolvedValue({
    userId: "ws-admin",
    displayName: "工作区管理员",
    isAdmin: false,
    workspaceMemberships: [{ workspaceId: "ws", role: "workspace_admin" }],
  });
});

afterEach(() => {
  cleanup();
});

function MarketSurface() {
  const location = useLocation();
  return (
    <div className="flex">
      <StaffNavigation ownerId="ws-admin" workspaceId="ws" search={location.search} />
      <output aria-label="当前路径">{location.pathname}{location.search}</output>
      <Routes>
        <Route path="/w/:workspaceId/my-ai" element={<EmployeeCatalog view="market" />} />
      </Routes>
    </div>
  );
}

function renderMarket(entry = "/w/ws/my-ai?section=market") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[entry]}>
        <MarketSurface />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function RoleFieldsHarness({ initial = ["developer"] }: { initial?: string[] }) {
  const [roles, setRoles] = useState<string[]>(initial);
  const [client] = useState(() => new QueryClient({ defaultOptions: { queries: { retry: false } } }));
  return (
    <QueryClientProvider client={client}>
      <AgentRoleFields workspaceId="ws" value={roles} onChange={setRoles} />
      <output data-testid="selected-roles">{JSON.stringify(roles)}</output>
    </QueryClientProvider>
  );
}

it.each<{ name: string; identity: AuthIdentity; canManage: boolean }>([
  {
    name: "Workspace Member",
    identity: { userId: "m1", displayName: "成员", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] },
    canManage: false,
  },
  {
    name: "Platform Operations",
    identity: { userId: "op1", displayName: "运维", isAdmin: false, platformRole: "operations", workspaceMemberships: [] },
    canManage: false,
  },
  {
    name: "其他工作区 Workspace Admin",
    identity: { userId: "other-admin", displayName: "他区管理员", isAdmin: false, workspaceMemberships: [{ workspaceId: "other-ws", role: "workspace_admin" }] },
    canManage: false,
  },
  {
    name: "当前工作区 Workspace Admin",
    identity: { userId: "ws-admin", displayName: "本区管理员", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_admin" }] },
    canManage: true,
  },
  {
    name: "Platform Admin",
    identity: { userId: "p-admin", displayName: "平台管理员", isAdmin: true, platformRole: "admin", workspaceMemberships: [] },
    canManage: true,
  },
])("权限边界：$name 是否具备管理入口 = $canManage", async ({ identity, canManage }) => {
  vi.mocked(getCurrentIdentity).mockResolvedValue(identity);
  renderMarket();
  await screen.findByRole("link", { name: "开发工程师" });
  if (canManage) {
    expect(screen.getByRole("button", { name: "管理" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "操作 开发工程师" })).toBeTruthy();
  } else {
    expect(screen.queryByRole("button", { name: "管理" })).toBeNull();
    expect(screen.queryByRole("button", { name: "操作 开发工程师" })).toBeNull();
  }
});

it("管理员新建、重命名内置标签与方案 A 删除已绑定标签后实时联动市场与未分类", async () => {
  const user = userEvent.setup();
  renderMarket("/w/ws/my-ai?section=market&role=developer");

  await screen.findByRole("article", { name: "前端开发" });
  expect(screen.getByRole("heading", { level: 1, name: "开发工程师" })).toBeTruthy();

  // 1. 打开管理弹窗并新建自定义角色标签
  await user.click(screen.getByRole("button", { name: "管理" }));
  const dialog = await screen.findByRole("dialog", { name: "管理角色标签" });
  await user.type(within(dialog).getByPlaceholderText("输入新角色标签名称，如：安全合规"), "安全合规");
  await user.click(within(dialog).getByRole("button", { name: "添加标签" }));
  await waitFor(() => expect(within(dialog).getByText("安全合规")).toBeTruthy());

  // 重名创建拦截并保留原位错误
  await user.type(within(dialog).getByPlaceholderText("输入新角色标签名称，如：安全合规"), "安全合规");
  await user.click(within(dialog).getByRole("button", { name: "添加标签" }));
  expect(await within(dialog).findByRole("alert")).toBeTruthy();

  // 2. 在弹窗中重命名内置标签「开发工程师」->「全栈研发」
  await user.click(within(dialog).getByRole("button", { name: "重命名 开发工程师" }));
  const renameInput = within(dialog).getByRole("textbox", { name: "重命名 开发工程师" });
  await user.clear(renameInput);
  await user.type(renameInput, "全栈研发");
  await user.click(within(dialog).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(within(dialog).queryByRole("textbox", { name: "重命名 开发工程师" })).toBeNull());

  await user.click(within(dialog).getByRole("button", { name: "关闭" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "管理角色标签" })).toBeNull());

  // 侧栏、页面标题和卡片徽章同步变为「全栈研发」
  expect(screen.getByRole("link", { name: "全栈研发" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "安全合规" })).toBeTruthy();
  expect(screen.getByRole("heading", { level: 1, name: "全栈研发" })).toBeTruthy();
  const frontendCard = screen.getByRole("article", { name: "前端开发" });
  expect(within(frontendCard).getByText("全栈研发")).toBeTruthy();

  // 3. 方案 A 删除当前选中的「全栈研发」：确认影响明细（2 个绑定，1 个将落入未分类）
  await user.click(screen.getByRole("button", { name: "管理" }));
  const manageDialog2 = await screen.findByRole("dialog", { name: "管理角色标签" });
  await user.click(within(manageDialog2).getByRole("button", { name: "删除 全栈研发" }));

  const deleteDialog = await screen.findByRole("dialog", { name: "删除角色标签「全栈研发」？" });
  expect(within(deleteDialog).getByText(/2 个员工绑定了「全栈研发」/)).toBeTruthy();
  expect(within(deleteDialog).getByText(/1 个仅含该标签的员工将自动归入「未分类」/)).toBeTruthy();
  await user.click(within(deleteDialog).getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "删除角色标签「全栈研发」？" })).toBeNull());
  await user.click(within(manageDialog2).getByRole("button", { name: "关闭" }));

  // 当前正处于被删角色筛选页，自动回退到全部员工
  await waitFor(() => {
    expect(screen.getByLabelText("当前路径").textContent).toBe("/w/ws/my-ai?section=market");
  });
  expect(screen.queryByRole("link", { name: "全栈研发" })).toBeNull();

  // 点击未分类：仅含「全栈研发」的单标签员工「前端开发」落入未分类且卡片徽章为未分类；多标签「架构开发」保留「架构师」
  await user.click(screen.getByRole("link", { name: "未分类" }));
  const uncategorizedCard = await screen.findByRole("article", { name: "前端开发" });
  expect(within(uncategorizedCard).getByText("未分类")).toBeTruthy();
  expect(screen.queryByRole("article", { name: "架构开发" })).toBeNull();

  await user.click(screen.getByRole("link", { name: "架构师" }));
  const archCard = await screen.findByRole("article", { name: "架构开发" });
  expect(within(archCard).getByText("架构师")).toBeTruthy();
  expect(within(archCard).queryByText("全栈研发")).toBeNull();
});

it("管理员可在角色多选器中原位新建标签并自动清理失效角色 ID，非管理员不可新建", async () => {
  const user = userEvent.setup();
  const { unmount } = render(<RoleFieldsHarness initial={["deleted-role-id", "developer"]} />);

  await user.click(screen.getByRole("button", { name: "协作角色" }));
  await user.type(screen.getByRole("textbox", { name: "搜索协作角色" }), "安全运维");
  const createBtn = await screen.findByRole("button", { name: "新建角色标签「安全运维」" });
  await user.click(createBtn);

  await waitFor(() => {
    expect(JSON.parse(screen.getByTestId("selected-roles").textContent!)).toEqual(["developer", "role-5"]);
  });

  unmount();
  vi.mocked(getCurrentIdentity).mockResolvedValue({
    userId: "member",
    displayName: "普通成员",
    isAdmin: false,
    workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }],
  });
  render(<RoleFieldsHarness initial={["developer"]} />);
  await user.click(screen.getByRole("button", { name: "协作角色" }));
  await user.type(screen.getByRole("textbox", { name: "搜索协作角色" }), "不存在的标签");
  expect(screen.queryByRole("button", { name: /新建角色标签/ })).toBeNull();
});

it("角色标签目录加载失败时显示重试且不把有标签员工误归为未分类", async () => {
  const originalImpl = vi.mocked(httpClient).getMockImplementation()!;
  let shouldFail = true;
  vi.mocked(httpClient).mockImplementation(async (url, init) => {
    if (url === "/api/v1/marketplace/agent-role-tag-list" && shouldFail) {
      throw new ApiClientError(503, "marketplace.asset.unavailable", "unavailable", null);
    }
    return originalImpl(url, init);
  });

  const user = userEvent.setup();
  renderMarket("/w/ws/my-ai?section=market&role=uncategorized");

  expect(await screen.findAllByText("角色标签目录暂不可用，请重试。")).toHaveLength(2);
  // 目录尚未加载成功时，「前端开发」（带 developer 标签）不能被误显在未分类里
  expect(screen.queryByRole("article", { name: "前端开发" })).toBeNull();

  shouldFail = false;
  await user.click(screen.getAllByRole("button", { name: "重试" })[0]);
  await screen.findByRole("link", { name: "开发工程师" });
});
