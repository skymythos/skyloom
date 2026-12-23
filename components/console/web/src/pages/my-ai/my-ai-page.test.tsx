import { listPersonalMemoryRecalls } from "../../lib/http-api";
// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { StaffNavigation } from "../../components/my-ai-navigation";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SkyBotSettingsPage } from "./skybot-settings-page";
import { MyAiPage } from "./my-ai-page";
import { listEmployeeRecalls } from "../../lib/employee-recalls";
vi.mock("../../components/monaco-file-viewer", () => ({}));
vi.mock("@monaco-editor/react", () => ({ default: ({ value }: { value: string }) => <textarea aria-label="AGENTS.md" value={value} readOnly />, loader: { config: vi.fn() } }));
vi.mock("../../api/generated/identity/identity", () => ({ personalInstructionsGet: vi.fn().mockResolvedValue({ code: "ok", info: "", data: { userId: "alice", text: "", enabled: false, revision: 0, updatedAt: "" } }), personalInstructionsSave: vi.fn() }));
vi.mock("../../lib/employee-recalls", () => ({ listEmployeeRecalls: vi.fn().mockResolvedValue({ items: [], hasMore: false }) }));
vi.mock("../../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../../lib/http-api", () => ({ getCurrentIdentity: vi.fn().mockResolvedValue({ userId: "alice", displayName: "Alice", isAdmin: false, workspaceMemberships: [] }), listChatConversations: vi.fn().mockResolvedValue([]), getChatConversation: vi.fn(), listChatQuestions: vi.fn().mockResolvedValue([]),
  listPersonalMemories: vi.fn().mockResolvedValue({items:[],nextCursor:""}),
  listPersonalMemoryRecalls: vi.fn().mockResolvedValue([]),
}));
vi.mock("../../lib/agent-role-tags-api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/agent-role-tags-api")>();
  const defaults = [
    { id: "architect", label: "架构师", builtin: true, customized: false, sortOrder: 10, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
    { id: "developer", label: "开发工程师", builtin: true, customized: false, sortOrder: 20, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
    { id: "reviewer", label: "代码审查员", builtin: true, customized: false, sortOrder: 30, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
    { id: "tester", label: "测试工程师", builtin: true, customized: false, sortOrder: 40, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
  ];
  return { ...actual, useAgentRoleTags: () => ({ data: defaults, isSuccess: true, isLoading: false, isError: false, refetch: vi.fn() }) };
});
import type {
  ColleagueApi,
  Employee,
  Experience,
  LearningOperation,
} from "../../store/colleague-store";

afterEach(cleanup);
const root: Employee = {
  id: "root",
  name: "FusionBot",
  kind: "root",
  responsibility: "理解目标、组织交付",
  revision: 1,
  lifecycle: "active",
  status: "ready",
  reasons: [],
};
const specialist: Employee = {
  ...root,
  id: "release",
  kind: "specialist",
  name: "发布检查员工",
  canTrain: true,
  configuration: {responsibility: "检查发布", instructions: "检查发布", capabilities: []}, templateId: "release-role",
};
const entry: Experience = {
  id: "entry1",
  employeeId: "release",
  title: "发布前核对回滚",
  content: "核对回滚路径",
  scope: "project",
  kind: "instruction",
  status: "effective",
  revision: 2,
  evidenceRefs: ["work:w1/turn:t1"],
  gaps: [],
};
const operation: LearningOperation = {
  id: "op1",
  revision: 1,
  goal: "整理发布检查",
  stage: "角色形成",
  status: "partial",
  coverage: "1/2 项来源可读",
  outputs: [
    {
      kind: "skill",
      label: "发布检查 Skill",
      href: "/w/ws1/marketplace?asset=skill1",
    },
  ],
  errors: ["角色依赖尚未授权"],
  retryable: true,
};
function createApi(): ColleagueApi {
  return {
    save: vi.fn(),

    retire: vi.fn().mockResolvedValue(undefined),
    restore: vi.fn().mockResolvedValue(undefined),
    list: vi
      .fn()
      .mockImplementation(async (input) => ({
        items: input.kind === "root" ? [root] : [specialist],
        total: 1,
        page: 1,
        size: input.size,
      })),
    get: vi.fn().mockResolvedValue(specialist),
    records: vi
      .fn()
      .mockResolvedValue({ items: [], total: 0, page: 1, size: 20 }),
    experience: vi
      .fn()
      .mockResolvedValue({ items: [entry], nextCursor: "" }),
    history: vi.fn().mockResolvedValue({items:[
      {
        revision: 2,
        title: entry.title,
        content: entry.content,
        evidenceRefs: entry.evidenceRefs,
      },
    ],nextCursor:"",currentSources:[]}),
    correct: vi.fn().mockResolvedValue(entry),
    exclude: vi.fn().mockResolvedValue({ ...entry, status: "excluded" }),
    form: vi.fn().mockResolvedValue(operation),
    learning: vi.fn().mockResolvedValue(operation),
    retry: vi.fn().mockResolvedValue(operation),
    hire: vi.fn().mockResolvedValue({ employee: specialist }),
  };
}
function renderPage(
  api: ColleagueApi,
  route = "/w/ws1/my-ai?section=employees&employee=release",
  onStartCollaboration = vi.fn(),
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[route]}>
        <MyAiTestSurface api={api} onStartCollaboration={onStartCollaboration} />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function MyAiTestSurface({ api, onStartCollaboration }: { api: ColleagueApi; onStartCollaboration: (employee: Employee) => void }) {
  const { search, pathname } = useLocation();
  if (pathname.endsWith("/skybot")) return <><output aria-label="当前地址">{pathname}{search}</output><SkyBotSettingsPage /></>;
  return (
    <>
      <output aria-label="当前地址">{pathname}{search}</output>
      <StaffNavigation ownerId="alice" workspaceId="ws1" search={search} api={api} />
      <MyAiPage
        ownerId="alice"
        workspaceId="ws1"
        api={api}
        onStartCollaboration={onStartCollaboration}
      />
    </>
  );
}

describe("我的 AI 正式工作面", () => {
  it("目录可直达选定员工的配置工作面，个人记忆区域仍仅 Root 可查看", async () => {
    const api = createApi();
    renderPage(api);
    expect(await screen.findByRole("tab", { name: /教它做事/ })).toBeTruthy();
    await waitFor(() =>
      expect(api.get).toHaveBeenCalledWith(
        expect.objectContaining({ employeeId: specialist.id }),
        expect.any(AbortSignal),
      ),
    );
    // 此夹具返回专业员工：不能以路由里的 Root ID 推断归属。
    expect(screen.queryByRole("tab", { name: "记忆召回" })).toBeNull();
    expect(screen.queryByRole("region", { name: "本人通用记忆" })).toBeNull();
  });
  it("Root 召回深链保留联合召回，专业员工旧召回深链进入配置工作面且不借个人旧日志", async () => {
    vi.mocked(listEmployeeRecalls).mockClear();
    const rootApi = createApi();
    vi.mocked(rootApi.get).mockResolvedValue(root);
    const result = renderPage(
      rootApi,
      "/w/ws1/my-ai?employee=root&tab=recalls",
    );
    expect(
      await screen.findByRole("region", { name: "记忆与经验召回" }),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "返回工作概览" })).toBeTruthy();
    await waitFor(() =>
      expect(listEmployeeRecalls).toHaveBeenCalledWith({ workspaceId: "ws1", employeeId: "root", size: 10 }, expect.any(AbortSignal)),
    );
    expect(listPersonalMemoryRecalls).not.toHaveBeenCalled();
    await userEvent.setup().click(screen.getByRole("tab", { name: "个人全局召回日志（跨工作区）" }));
    await waitFor(() => expect(listPersonalMemoryRecalls).toHaveBeenCalledWith(100));
    result.unmount();
    vi.mocked(listEmployeeRecalls).mockClear();
    renderPage(createApi(), "/w/ws1/my-ai?employee=release&tab=recalls");
    expect(await screen.findByRole("tab", { name: /教它做事/ })).toBeTruthy();
    expect(listEmployeeRecalls).not.toHaveBeenCalled();
    expect(screen.queryByRole("tab", { name: "个人全局召回日志（跨工作区）" })).toBeNull();
  });
  it.each(["/w/ws1/my-ai", "/w/ws1/my-ai?section=employees", "/w/ws1/my-ai?section=unknown"])("默认或旧目录地址 %s 进入SkyBot概览，不再建立重复目录", async route => {
    const api = createApi();
    renderPage(api, route);
    await screen.findByRole("heading", { name: "最近协调的工作" });
    const nav = screen.getByRole("navigation", { name: "员工导航" });
    expect(within(nav).queryByRole("link", { name: "员工目录" })).toBeNull();
    expect(within(nav).getByRole("link", { name: /^SkyBot/ }).getAttribute("aria-current")).toBe("page");
    expect(await within(nav).findByRole("link", { name: /发布检查员工/ })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "员工平台" })).toBeNull();
  });
  it("侧栏逐人直达配置工作面，当前员工显示真实状态与固定入口", async () => {
    const api = createApi();
    renderPage(api);
    const nav = screen.getByRole("navigation", { name: "员工导航" });
    const link = await within(nav).findByRole("link", { name: /发布检查员工/ });
    expect(link.getAttribute("href")).toBe("/w/ws1/my-ai?section=employees&employee=release&tab=overview");
    expect(link.getAttribute("aria-current")).toBe("page");
    expect(await screen.findByRole("tab", { name: /教它做事/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: "基本信息" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "管理员工定义" })).toBeNull();
  });
  it("侧栏分页按服务端继续加载，不把首批员工当全量", async () => {
    const api = createApi();
    vi.mocked(api.list).mockImplementation(async input => ({ items: input.page === 1 ? [specialist] : [{ ...specialist, id: "later", name: "下一页员工" }], total: 51, page: input.page, size: input.size }));
    renderPage(api);
    await userEvent.setup().click(await screen.findByRole("button", { name: "加载更多" }));
    await screen.findByRole("link", { name: /下一页员工/ });
    expect(api.list).toHaveBeenCalledWith(expect.objectContaining({ kind: "professional", page: 2, size: 50 }), expect.any(AbortSignal));
  });
  it("首批只有Root时保留继续加载，不误报全部员工为空", async () => {
    const api = createApi();
    vi.mocked(api.list).mockImplementation(async input => ({ items: input.page === 1 ? [root] : [specialist], total: 51, page: input.page, size: input.size }));
    renderPage(api);
    await userEvent.setup().click(await screen.findByRole("button", { name: "加载更多" }));
    expect(await screen.findByRole("link", { name: /发布检查员工/ })).toBeTruthy();
    expect(screen.queryByText("暂无协作员工")).toBeNull();
  });

  it("旧关于我入口定位独立关于我页签，旧记忆入口保留召回页签", async () => {
    const api = createApi();
    const result = renderPage(api, "/w/ws1/my-ai?section=about-me");
    expect(await screen.findByRole("heading", { level: 1, name: "关于我" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "SkyBot" })).toBeTruthy();
    expect(screen.queryByRole("region", { name: "本人通用记忆" })).toBeNull();
    expect(screen.getByLabelText("当前地址").textContent).toBe("/w/ws1/my-ai?section=skybot&tab=about");
    expect(api.list).not.toHaveBeenCalledWith(expect.objectContaining({ kind: "root" }), expect.any(AbortSignal));
    result.unmount();
    renderPage(api, "/w/ws1/my-ai?section=memory&tab=recalls");
    expect(await screen.findByRole("region", { name: "记忆与经验召回" })).toBeTruthy();
    expect(screen.getByLabelText("当前地址").textContent).toBe("/w/ws1/my-ai?section=skybot&tab=recalls");
  });

  it("旧记忆入口默认定位记住的事，不合并关于我正文", async () => {
    renderPage(createApi(), "/w/ws1/my-ai?section=memory");
    expect(await screen.findByRole("region", { name: "本人通用记忆" })).toBeTruthy();
    expect(
      screen
        .getByRole("tab", { name: "记忆" }).getAttribute("aria-selected") === "true"
        ? "true"
        : "false",
    ).toBe("true");
    expect(screen.queryByRole("heading", { name: "关于我" })).toBeNull();
    expect(screen.getByLabelText("当前地址").textContent).toBe("/w/ws1/my-ai?section=skybot&tab=memory");
  });

  it.each([
    ["", "overview"],
    ["&memoryId=m1", "memory"],
    ["&memorySource=experience", "memory"],
    ["&tab=unknown", "overview"],
  ])(
    "Root 旧深链无显式页签时按记忆定位选择入口 %s",
    async (selection, expectedTab) => {
      const api = createApi();
      vi.mocked(api.get).mockResolvedValue(root);
      renderPage(api, `/w/ws1/my-ai?employee=root${selection}`);
      await screen.findByRole("heading", { level: 1, name: /^SkyBot/ });
      if (expectedTab === "overview")
        expect(await screen.findByRole("heading", { name: "最近协调的工作" })).toBeTruthy();
      else
        expect(
          await screen.findByRole("tab", { name: "记忆" }),
        ).toBeTruthy();
      const target = new URL(screen.getByLabelText("当前地址").textContent!, "http://localhost");
      expect(target.searchParams.get("section")).toBe("skybot");
      expect(target.searchParams.get("tab")).toBe(expectedTab);
      expect(target.searchParams.has("employee")).toBe(false);
    },
  );

  it("Root 员工深链归并后保留记忆条目定位", async () => {
    const api = createApi();
    vi.mocked(api.get).mockResolvedValue(root);
    renderPage(api, "/w/ws1/my-ai?section=employees&employee=root&tab=memory&memoryId=m1");
    await screen.findByRole("heading", { level: 1, name: /^SkyBot/ });
    const target = new URL(screen.getByLabelText("当前地址").textContent!, "http://localhost");
    expect(target.searchParams.get("section")).toBe("skybot");
    expect(target.searchParams.get("memoryId")).toBe("m1");
    expect(target.searchParams.has("employee")).toBe(false);
  });

  it("只有Root投影时侧栏只有一个SkyBot，不冒充协作员工", async () => {
    const api = createApi();
    vi.mocked(api.list).mockResolvedValue({ items: [root], total: 1, page: 1, size: 50 });
    renderPage(api, "/w/ws1/my-ai");
    await screen.findByRole("heading", { name: "最近协调的工作" });
    const nav = screen.getByRole("navigation", { name: "员工导航" });
    expect(within(nav).getAllByRole("link", { name: /^SkyBot/ })).toHaveLength(1);
    expect(within(nav).queryByRole("link", { name: /FusionBot/ })).toBeNull();
    expect(within(nav).queryByRole("link", { name: /发布检查员工/ })).toBeNull();
  });

  it("员工深链使用正确员工，不以 Root 经验兜底，读取失败与空结果分开", async () => {
    const api = createApi();
    vi.mocked(api.get).mockRejectedValue(new Error("当前员工无读取权限"));
    renderPage(api, "/w/ws1/my-ai?employee=denied&tab=memory");
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "读取失败，请重试。",
    );
    expect(api.get).toHaveBeenCalledWith(
      expect.objectContaining({
        employeeId: "denied",
        ownerId: "alice",
        workspaceId: "ws1",
      }),
      expect.any(AbortSignal),
    );
    expect(api.experience).not.toHaveBeenCalled();
    expect(screen.queryByText("协作后经验会积累在这里。")).toBeNull();
  });
  it("Root 经验纠正使用固定条目/范围 CAS，409 保留输入，重读差异后用新版本提交", async () => {
    const api = createApi();
    vi.mocked(api.get).mockResolvedValue(root);
    vi.mocked(api.correct).mockRejectedValueOnce({ status: 409 });
    renderPage(api, "/w/ws1/my-ai?employee=root&tab=memory&memorySource=experience");
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: "修改 发布前核对回滚" }),
    );
    const content = screen.getByRole("textbox", { name: "记忆内容" });
    await user.clear(content);
    await user.type(content, "先核对回滚，再核对配置");
    await user.click(screen.getByRole("button", { name: "保存记忆" }));
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      expect.stringContaining("输入已保留"),
    );
    expect((content as HTMLTextAreaElement).value).toBe(
      "先核对回滚，再核对配置",
    );
    expect(api.correct).toHaveBeenCalledWith(
      expect.objectContaining({
        employeeId: "release",
        entryId: "entry1",
        expectedRevision: 2,
        scope: "project",
        content: "先核对回滚，再核对配置",
      }),
    );
    vi.mocked(api.experience).mockResolvedValue({ items: [{ ...entry, revision: 3, content: "其他页面新增检查" }], nextCursor: "" });
    await user.click(screen.getByRole("button", { name: "查看最新内容" }));
    expect(await screen.findByText("其他页面新增检查")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "保存记忆" }));
    await waitFor(() =>
      expect(api.correct).toHaveBeenLastCalledWith(
        expect.objectContaining({
          expectedRevision: 3,
          content: "先核对回滚，再核对配置",
        }),
      ),
    );
  });
  it("Root 来源 Drawer 使用同一条目/版本且 Escape 返回焦点", async () => {
    const api = createApi();
    vi.mocked(api.get).mockResolvedValue(root);
    renderPage(api, "/w/ws1/my-ai?employee=root&tab=memory&memorySource=experience");
    const user = userEvent.setup();
    const button = await screen.findByRole("button", {
      name: "更多 发布前核对回滚",
    });
    await user.click(button);
    await user.click(screen.getByRole("menuitem", { name: "来源与历史" }));
    expect(await screen.findByText("work:w1/turn:t1")).toBeTruthy();
    expect(api.history).toHaveBeenCalledWith(
      expect.objectContaining({ employeeId: "release", entryId: "entry1" }),
      expect.any(AbortSignal),
    );
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(button);
  });
  it("经验创建入口进入完整工作面，能力不可用时不发送创建请求", async () => {
    const api = createApi();
    renderPage(api, "/w/ws1/my-ai?section=employees&create=experience");
    expect(await screen.findByRole("heading", { level: 1, name: "从工作经验创建员工" })).toBeTruthy();
    expect(screen.getByText("当前服务尚未提供经验创建能力")).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.form).not.toHaveBeenCalled();
  });
  it("刷新深链可以继续查询持久培养 operation", async () => {
    const api = createApi();
    renderPage(api, "/w/ws1/my-ai?operation=op1");
    expect(
      await screen.findByRole("link", { name: "发布检查 Skill" }),
    ).toBeTruthy();
    expect(api.learning).toHaveBeenCalledWith(
      expect.objectContaining({ operationId: "op1" }),
      expect.any(AbortSignal),
    );
    expect(api.form).not.toHaveBeenCalled();
  });

  it("专业员工停用与恢复使用当前修订；停用后不能开始协作", async () => {
    const api = createApi();
    renderPage(api, "/w/ws1/my-ai?employee=release");
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: "更多操作" }),
    );
    await user.click(screen.getByRole("menuitem", { name: "停用员工" }));
    expect(screen.getByText(/已有工作与冻结快照仍保留/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "确认停用" }));
    await waitFor(() =>
      expect(api.retire).toHaveBeenCalledWith(
        expect.objectContaining({
          employeeId: "release",
          expectedRevision: 1,
          idempotencyKey: expect.any(String),
        }),
      ),
    );
    cleanup();
    const retired = {
      ...specialist,
      lifecycle: "retired" as const,
      status: "needs_capability" as const,
      revision: 2,
    };
    vi.mocked(api.get).mockResolvedValue(retired);
    renderPage(api, "/w/ws1/my-ai?employee=release");
    expect(
      (await screen.findByRole("button", { name: "开始协作" })).hasAttribute(
        "disabled",
      ),
    ).toBe(true);
    await user.click(screen.getByRole("button", { name: "更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "恢复员工" }));
    await user.click(screen.getByRole("button", { name: "确认恢复" }));
    await waitFor(() =>
      expect(api.restore).toHaveBeenCalledWith(
        expect.objectContaining({ employeeId: "release", expectedRevision: 2 }),
      ),
    );
  });
});
