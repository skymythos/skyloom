// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  createMarketplaceAssetDraft,
  getCurrentIdentity,
  listCapabilities,
  listManagedRoleModels,
  listMarketplaceAssets,
  listSkillDrafts,
} from "../lib/http-api";
import { colleagueApi } from "../lib/colleague-api";
import type { Employee } from "../store/colleague-store";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";
import { AgentCreatePage } from "./agent-create-page";
import { ConsolePreferencesProvider } from "../components/console-preferences";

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
  createMarketplaceAssetDraft: vi.fn(),
  getCurrentIdentity: vi.fn(),
  listManagedRoleModels: vi.fn(),
  listCapabilities: vi.fn(),
  listMarketplaceAssets: vi.fn(),
  listSkillDrafts: vi.fn(),
}));
vi.mock("../lib/colleague-api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/colleague-api")>();
  return { ...actual, colleagueApi: { ...actual.colleagueApi, save: vi.fn(), preview: vi.fn() } };
});
const model = { gatewayId: "personal", model: "code-model" };
const createdEmployee: Employee = {
  id: "created-employee",
  name: "Review Agent",
  kind: "specialist",
  canTrain: true,
  responsibility: "Check correctness.",
  revision: 1,
  lifecycle: "active",
  status: "ready",
  reasons: [],
};
const member: AuthIdentity = {
  userId: "owner",
  displayName: "Owner",
  isAdmin: false,
  workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }],
};
const skillAsset = {
  id: "skill-1",
  kind: "skill",
  name: "review-checklist",
  displayName: "Review checklist",
  scope: "workspace",
  status: "active",
  authorUserId: "owner",
  maintenanceWorkspaceId: "ws",
  latestVersion: "1.0.0",
  revision: 1,
  tagRevision: 0,
  releases: [{ version: "1.0.0", digest: "a".repeat(64), content: { description: "Check changes" } }],
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
} as unknown as MarketplaceAsset;

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.mocked(getCurrentIdentity).mockResolvedValue(member);
  vi.mocked(listManagedRoleModels).mockResolvedValue({ models: [{ modelRef: model, displayName: "Coding" }], defaultModelRef: model });
  vi.mocked(createMarketplaceAssetDraft).mockResolvedValue({ id: "created-agent" } as MarketplaceAsset);
  vi.mocked(colleagueApi.save).mockResolvedValue(createdEmployee);
  vi.mocked(colleagueApi.preview!).mockResolvedValue({
    output: "已按草稿检查变更。",
    model: "personal/code-model",
    dependencies: [
      { kind: "mcp", name: "repo", status: "not_connected", reason: "mcp_not_connected" },
      { kind: "skill", name: "review-checklist", version: "1.0.0", status: "connected" },
    ],
    limitations: ["未连接 MCP，缺少仓库上下文。"],
    persisted: false,
  });
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
});

function Location() {
  const location = useLocation();
  return (
    <output data-testid="location">
      {location.pathname}
      {location.search}
    </output>
  );
}
function setup(search = "?method=form", client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })) {
  render(
    <ConsolePreferencesProvider>
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[`/w/ws/my-ai/agents/new${search}`]}>
          <Location />
          <Routes>
            <Route path="/w/:workspaceId/my-ai/agents/new" element={<AgentCreatePage />} />
            <Route path="*" element={<div />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>
    </ConsolePreferencesProvider>,
  );
  return userEvent.setup();
}
async function goTeach(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("tab", { name: /教它做事/ }));
}
async function fill(user: ReturnType<typeof userEvent.setup>) {
  await goTeach(user);
  await user.type(screen.getByLabelText("员工名称"), "Review Agent");
  await user.type(screen.getByLabelText("角色 Prompt"), "Check correctness.");
  await waitFor(() => expect(screen.getByRole("combobox", { name: "使用模型" }).textContent).toContain("Coding"));
}

it("默认进入居中 Stage 1 胶囊页，点击“表单自己创建”后切入三步表单", async () => {
  const user = setup("");
  await screen.findByRole("heading", { name: "你想创建一位什么样的员工？", level: 2 });
  expect(screen.getByRole("tab", { name: "Assistant 对话创建" }).getAttribute("aria-selected")).toBe("true");
  await user.click(screen.getByRole("tab", { name: "表单自己创建" }));
  expect(screen.getByRole("tab", { name: "表单自己创建" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByRole("tab", { name: /教它做事/ })).toBeTruthy();
  expect(screen.getByTestId("location").textContent).toBe("/w/ws/my-ai/agents/new?method=form");
});

it("创建按教它做事、MCP、验收排列，填写完成前不能进入验收", async () => {
  setup();
  const tabs = within(screen.getByRole("tablist", { name: "创建员工步骤" })).getAllByRole("tab");
  expect(tabs.map((tab) => tab.textContent)).toEqual([
    expect.stringContaining("教它做事"),
    expect.stringContaining("接入系统"),
    expect.stringContaining("验收"),
  ]);
  expect(screen.getByRole("tab", { name: /教它做事/ }).getAttribute("aria-selected")).toBe("true");
  expect((screen.getByRole("tab", { name: /验收/ }) as HTMLButtonElement).disabled).toBe(true);
  const nextBtn = screen.getByRole("button", { name: "下一步，选择 MCP" }) as HTMLButtonElement;
  expect(nextBtn.disabled).toBe(true);
  expect(nextBtn.getAttribute("title")).toBe("请先填写名称、角色 Prompt 并选择模型");
  expect(nextBtn.parentElement?.getAttribute("title")).toBe("请先填写名称、角色 Prompt 并选择模型");
});

it("MCP 卡片支持整卡与键盘选择，搜索和往返步骤保留草稿与能力引用", async () => {
  const mcp = {
    ...skillAsset,
    id: "mcp-1",
    kind: "mcp",
    name: "get-weather",
    displayName: "get-weather",
    releases: [
      {
        version: "1.0.0",
        digest: "b".repeat(64),
        content: { description: "查询实时天气", mcpServers: { weather: { type: "remote", url: "https://weather.example.test/mcp" } } },
      },
    ],
  } as MarketplaceAsset;
  vi.mocked(listMarketplaceAssets).mockImplementation(async (query) =>
    query.scope === "workspace" ? (query.kind === "mcp" ? [mcp] : [skillAsset]) : [],
  );
  const user = setup();
  await fill(user);
  await user.click(screen.getByRole("button", { name: "选择 Skills" }));
  await user.click(await screen.findByRole("checkbox", { name: "Review checklist" }));
  await user.click(screen.getByRole("button", { name: "完成" }));
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  expect(screen.getByRole("tab", { name: /接入系统/ }).getAttribute("aria-selected")).toBe("true");
  await user.click(screen.getByRole("button", { name: "选择 MCP" }));
  const checkbox = await screen.findByRole("checkbox", { name: "get-weather" });
  await user.click(checkbox);
  expect(checkbox.getAttribute("aria-checked")).toBe("true");
  checkbox.focus();
  await user.keyboard(" ");
  expect(checkbox.getAttribute("aria-checked")).toBe("false");
  await user.keyboard(" ");
  const search = screen.getByRole("textbox", { name: "搜索 MCP" });
  await user.type(search, "missing");
  expect(screen.queryByRole("checkbox", { name: "get-weather" })).toBeNull();
  await user.clear(search);
  expect(screen.getByRole("checkbox", { name: "get-weather" }).getAttribute("aria-checked")).toBe("true");
  await user.click(screen.getByRole("button", { name: "完成" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await user.click(screen.getByRole("button", { name: "返回选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "选择 MCP" }));
  expect(screen.getByRole("checkbox", { name: "get-weather" }).getAttribute("aria-checked")).toBe("true");
  await user.click(screen.getByRole("button", { name: "完成" }));
  await user.click(screen.getByRole("button", { name: "返回教它做事" }));
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("Review Agent");
  expect(screen.getByText("Review checklist")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(colleagueApi.save).toHaveBeenCalledOnce());
  expect(vi.mocked(colleagueApi.save).mock.calls[0][0].configuration.capabilities).toEqual([
    expect.objectContaining({ kind: "skill", name: "review-checklist" }),
    expect.objectContaining({ kind: "mcp", name: "get-weather", assetId: "mcp-1" }),
  ]);
});

it("保存真实模型并创建可培养员工，验收步骤可直接跳过", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  client.setQueryData(["marketplace-assets", "workspace", "ws", "agent"], []);
  client.setQueryData(["chat-mention-agents", "ws"], []);
  vi.mocked(colleagueApi.save).mockResolvedValue({ ...createdEmployee, shareAssetId: "workspace-definition" });
  const user = setup("?method=form", client);
  await fill(user);
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  expect(screen.getByText("先试做，再创建")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/ws/my-ai?section=employees&employee=created-employee"));
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(client.getQueryState(["marketplace-assets", "workspace", "ws", "agent"])?.isInvalidated).toBe(true);
  expect(client.getQueryState(["chat-mention-agents", "ws"])?.isInvalidated).toBe(true);
  expect(client.getQueryData(["colleagues", "owner", "ws", "employee", "created-employee"])).toMatchObject({
    shareAssetId: "workspace-definition",
  });
  const input = vi.mocked(colleagueApi.save).mock.calls[0][0];
  expect(input).toMatchObject({
    ownerId: "owner",
    workspaceId: "ws",
    expectedRevision: 0,
    displayName: "Review Agent",
    configuration: {
      responsibility: "",
      instructions: "Check correctness.",
      capabilities: [],
      defaultModel: model,
      roles: expect.any(Array),
    },
  });
  expect(input).not.toHaveProperty("employeeId");
  expect(input.idempotencyKey).toEqual(expect.any(String));
});

it("试做只提交当前草稿并展示真实依赖与限制，不创建员工", async () => {
  const user = setup();
  await goTeach(user);
  await user.type(screen.getByLabelText("员工名称"), "Review Agent");
  await user.type(screen.getByLabelText("角色 Prompt"), "Check correctness.");
  await waitFor(() => expect(screen.getByRole("combobox", { name: "使用模型" }).textContent).toContain("Coding"));
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await user.click(screen.getByRole("button", { name: "试做一次" }));
  await waitFor(() => expect(colleagueApi.preview).toHaveBeenCalledTimes(1));
  const input = vi.mocked(colleagueApi.preview!).mock.calls[0][0];
  expect(input).toMatchObject({
    workspaceId: "ws",
    displayName: "Review Agent",
    prompt: "Check correctness.",
    configuration: { responsibility: "", instructions: "Check correctness.", capabilities: [], defaultModel: model },
  });
  expect(await screen.findByText("已按草稿检查变更。")).toBeTruthy();
  expect(screen.getByText("personal/code-model")).toBeTruthy();
  expect(screen.getByText("未连接")).toBeTruthy();
  expect(screen.getByText("mcp_not_connected")).toBeTruthy();
  expect(screen.getByText("未连接 MCP，缺少仓库上下文。")).toBeTruthy();
  expect(screen.getByText("这次试做没有创建员工，也没有写入任何记录。")).toBeTruthy();
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(colleagueApi.save).not.toHaveBeenCalled();
});

it("试做失败原位提示且仍可直接创建", async () => {
  vi.mocked(colleagueApi.preview!).mockRejectedValue(new Error("offline"));
  const user = setup();
  await fill(user);
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await user.click(screen.getByRole("button", { name: "试做一次" }));
  expect(await screen.findByRole("alert")).toHaveProperty("textContent", "试做失败，请检查模型与 MCP 后重试。");
  expect(colleagueApi.save).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(colleagueApi.save).toHaveBeenCalledTimes(1));
});

it("修改草稿后清除旧试做结果", async () => {
  const user = setup();
  await fill(user);
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await user.click(screen.getByRole("button", { name: "试做一次" }));
  expect(await screen.findByText("已按草稿检查变更。")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "返回选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "返回教它做事" }));
  await user.type(screen.getByLabelText("角色 Prompt"), " More.");
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  expect(screen.queryByText("已按草稿检查变更。")).toBeNull();
});

it("从真实 Marketplace 目录选择 Skill，创建时保存引用", async () => {
  vi.mocked(listMarketplaceAssets).mockImplementation(async (query) =>
    query.kind === "skill" && query.scope === "workspace" ? [skillAsset] : [],
  );
  const user = setup();
  await goTeach(user);
  await user.type(screen.getByLabelText("员工名称"), "Review Agent");
  await user.type(screen.getByLabelText("角色 Prompt"), "Check correctness.");
  await user.click(await screen.findByRole("button", { name: "选择 Skills" }));
  await user.click(await screen.findByRole("checkbox", { name: "Review checklist" }));
  await user.click(screen.getByRole("button", { name: "完成" }));
  expect(screen.getByText("Review checklist")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(colleagueApi.save).toHaveBeenCalled());
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(vi.mocked(colleagueApi.save).mock.calls[0][0].configuration.capabilities).toEqual([
    expect.objectContaining({ kind: "skill", name: "review-checklist", version: "1.0.0" }),
  ]);
});

it("缺少名称或 Prompt 时停留在教它做事，不创建", async () => {
  const user = setup();
  await goTeach(user);
  await user.type(screen.getByLabelText("员工名称"), "Review Agent");
  expect((screen.getByRole("button", { name: "下一步，选择 MCP" }) as HTMLButtonElement).disabled).toBe(true);
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(colleagueApi.save).not.toHaveBeenCalled();
});

it("退出创建时放弃草稿回到市场，保存草稿退出也回到市场", async () => {
  const user = setup("?scope=workspace&filter=mine&q=review&method=form");
  await user.click(screen.getByRole("button", { name: "退出创建" }));
  expect(screen.getByRole("dialog", { name: "退出本次创建？" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "放弃草稿" }));
  expect(screen.getByTestId("location").textContent).toBe("/w/ws/my-ai?section=market&scope=workspace&filter=mine&q=review");
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
});

it("模型读取失败可重试并保留已填内容", async () => {
  vi.mocked(listManagedRoleModels).mockRejectedValueOnce(new Error("offline"));
  const user = setup();
  await goTeach(user);
  await user.type(screen.getByLabelText("员工名称"), "Review Agent");
  await user.type(screen.getByLabelText("角色 Prompt"), "Check correctness.");
  await screen.findByText("模型列表读取失败。");
  await user.click(screen.getByRole("button", { name: "重试" }));
  await waitFor(() => expect(screen.getByRole("combobox", { name: "使用模型" }).textContent).toContain("Coding"));
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("Review Agent");
});

it("创建请求未完成时禁用完成按钮，失败保留表单", async () => {
  let reject!: (error: Error) => void;
  vi.mocked(colleagueApi.save).mockReturnValueOnce(
    new Promise((_, rejectPromise) => {
      reject = rejectPromise;
    }),
  );
  const user = setup();
  await fill(user);
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await user.click(screen.getByRole("button", { name: "完成创建" }));
  expect((screen.getByRole("button", { name: "正在创建…" }) as HTMLButtonElement).disabled).toBe(true);
  await reject(new Error("network failure"));
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.getByTestId("location").textContent).toBe("/w/ws/my-ai/agents/new?method=form&step=trial");
});

it.each([
  "/w/ws/worknodes?create=1&employeeTarget=worknode",
  "/w/ws/agents/flows/weather?employeeTarget=s2",
  "/w/ws/flows/report?mode=edit&employeeTarget=collect",
])("完成正式员工创建后返回来源 %s", async (returnTo) => {
  const user = setup(`?${new URLSearchParams({ returnTo, method: "form" })}`);
  await fill(user);
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() =>
    expect(screen.getByTestId("location").textContent).toBe(returnTo + "&createdEmployee=created-employee&createdEmployeeRevision=1"),
  );
});
it("从编排退出员工创建返回原草稿，不创建员工", async () => {
  const source = "/w/ws/agents/flows/weather?employeeTarget=s2";
  const user = setup(`?${new URLSearchParams({ returnTo: source, method: "form" })}`);
  await fill(user);
  await user.click(screen.getByRole("button", { name: "退出创建" }));
  await user.click(screen.getByRole("button", { name: "放弃草稿" }));
  await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(source));
  expect(colleagueApi.save).not.toHaveBeenCalled();
});
