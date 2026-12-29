// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { activeEdition } from "../../edition";
import { employeeReadinessReasons } from "../../components/employee/employee-presentation";
import { translate } from "../../lib/i18n";
import { EmployeeHeader } from "../../components/employee/employee-components";
import { EmployeeDetail } from "./employee-detail";
import { employeeCultivationPropose } from "../../api/generated/employee-cultivation/employee-cultivation";
import { SkyBotSettings } from "./skybot-settings-page";
import type { EmployeeSourceChat } from "../../components/employee/employee-source-chat-link";
import type { ColleagueApi, Employee, EmployeeWorkRecord } from "../../store/colleague-store";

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
vi.mock("../../lib/http-api", () => ({
  listChatConversations: vi.fn().mockResolvedValue([]),
  getChatConversation: vi.fn(),
  listChatQuestions: vi.fn().mockResolvedValue([]),
  listPersonalMemories: vi.fn().mockResolvedValue({items:[],nextCursor:""}),
  listPersonalMemoryRecalls: vi.fn().mockResolvedValue([]),
  getCurrentIdentity: vi
    .fn()
    .mockResolvedValue({
      userId: "alice",
      workspaceMemberships: [{ workspaceId: "ws" }],
    }),
  listManagedRoleModels: vi
    .fn()
    .mockResolvedValue({
      models: [
        {
          modelRef: { gatewayId: "gateway", model: "model-new" },
          displayName: "新模型",
          modelId: "model-new",
        },
      ],
      defaultModelRef: { gatewayId: "gateway", model: "model-new" },
    }),
  listCapabilities: vi.fn().mockResolvedValue([]),
  listSkillDrafts: vi.fn().mockResolvedValue([]),
  listMarketplaceAssets: vi
    .fn()
    .mockImplementation(async (query: { kind?: string; scope?: string }) =>
      query.kind === "mcp" && query.scope === "workspace"
        ? [
            {
              id: "deploy",
              kind: "mcp",
              name: "deploy",
              displayName: "部署工具",
              scope: "workspace",
              maintenanceWorkspaceId: "ws",
              status: "active",
              authorUserId: "alice",
              maintainerUserIds: [],
              revision: 1,
              tagRevision: 0,
              createdAt: "",
              updatedAt: "",
              latestVersion: "1.0.0",
              releases: [
                {
                  id: "deploy-1",
                  assetId: "deploy",
                  version: "1.0.0",
                  scope: "workspace",
                  content: {
                    mcpServers: {
                      deploy: {
                        type: "remote",
                        url: "https://mcp.example.com",
                      },
                    },
                  },
                  digest: "sha256:deploy",
                  notes: "",
                  publishedBy: "alice",
                  publishedAt: "",
                },
              ],
            },
          ]
        : query.kind === "skill" && query.scope === "workspace"
          ? [
              {
                id: "check",
                kind: "skill",
                name: "release-check",
                displayName: "发布检查",
                scope: "workspace",
                maintenanceWorkspaceId: "ws",
                status: "active",
                authorUserId: "alice",
                maintainerUserIds: [],
                revision: 1,
                tagRevision: 0,
                createdAt: "",
                updatedAt: "",
                latestVersion: "1.0.0",
                releases: [
                  {
                    id: "check-1",
                    assetId: "check",
                    version: "1.0.0",
                    scope: "workspace",
                    content: { description: "发布前检查清单" },
                    digest: "sha256:check",
                    notes: "",
                    publishedBy: "alice",
                    publishedAt: "",
                  },
                ],
              },
            ]
          : [],
    ),
}));
vi.mock("../../lib/mcp-assets-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/mcp-assets-api")>();
  return { ...actual, discoverMCPTools: vi.fn().mockResolvedValue({ tools: [{ name: "deploy_app", description: "Deploy application" }] }), getMCPAssetPolicy: vi.fn().mockResolvedValue({ assetId: "deploy", enabled: true, defaultPolicy: "ask", toolPolicies: {}, revision: 1 }) };
});
vi.mock("../../api/generated/employee-cultivation/employee-cultivation", { spy: true });
afterEach(() => { cleanup(); vi.clearAllMocks(); });
const scope = { ownerId: "alice", workspaceId: "ws" };
const employee: Employee = { id: "worker", name: "发布员工", kind: "specialist", responsibility: "检查发布", revision: 1, lifecycle: "active", status: "ready", reasons: [], canTrain: false,  configuration: {responsibility: "检查发布", instructions: "检查发布", capabilities: []}, templateId: "agent" };
function setup(
  patch: Partial<Employee> = {},
  href: string | undefined = "/w/ws/tasks/task-1",
  sourceChat?: EmployeeSourceChat,
  records?: EmployeeWorkRecord[],
  tab = "overview",
) {
  const value = { ...employee, ...patch };
  const api = {
    records: vi
      .fn()
      .mockResolvedValue({
        items: records ?? [
          {
            id: "work",
            goal: "发布检查",
            status: "success",
            contribution: "检查完成",
            details: [],
            href,
            sourceChat,
            taskHref: "/w/ws/tasks/task-1",
          },
        ],
        total: records?.length ?? 1,
      }),
    experience: vi
      .fn()
      .mockResolvedValue({ items: [
          {
            id: "exp",
            employeeId: value.id,
            title: "先检查回滚",
            content: "确认回滚路径",
            kind: "accumulated",
            scope: "personal",
            status: "effective",
            revision: 1,
            gaps: [],
            evidenceRefs: [],
          },
        ], nextCursor: "" }),
    history: vi.fn().mockResolvedValue({items:[{revision:1,title:"UPDATE",content:"历史正文",evidenceRefs:[]}],nextCursor:"",currentSources:[{id:"experience-source",goal:"来源工作",status: "success",contribution:"",details:[],sourceChat:{conversationId:"experience-chat",messageId:"experience-message"}}]}),
    setAvatar: vi.fn(),
    save: vi.fn(),
    copy: vi.fn(),
    cultivation: vi
      .fn()
      .mockResolvedValue({
        employeeId: value.id,
        revision: 3,
        baseEmployeeRevision: value.revision,
        materials: [],
        guidance: "",
        changes: [],
      }),
  } as unknown as ColleagueApi;
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter>
        <EmployeeHeader
          employee={value}
          scope={scope}
          api={api}
          workspaceId="ws"
          onStart={vi.fn()}
        />
        <EmployeeDetail
          employee={value}
          scope={scope}
          api={api}
          tab={tab}
          onTab={vi.fn()}
        />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return api;
}
it("长职责员工页头只有一组身份状态和操作，职责独占下方正文", async () => {
  const responsibility = "面向出行与活动安排，根据城市、日期与用途查询天气并核对数据来源。".repeat(5);
  setup({ canTrain: true, responsibility });
  await screen.findByRole("tab", { name: /定义/ });
  const header = screen.getByRole("heading", { level: 1, name: /发布员工/ }).closest("header")!;
  expect(within(header).getAllByText(responsibility)).toHaveLength(1);
  expect(within(header).getAllByText("已就绪")).toHaveLength(1);
  expect(within(header).getAllByRole("button", { name: "开始协作" })).toHaveLength(1);
  expect(within(header).getByText(responsibility).className).toContain("w-full");
  expect(within(header).getByText(responsibility).className).toContain("order-3");
  expect(within(header).getByRole("button", { name: "基本信息" }).closest('[data-slot="page-actions"]')?.className).toContain("order-2");
});

it("专业员工进入配置工作面，工作记录与来源从页头按需打开", async () => {
  const api = setup({}, undefined, { conversationId: "session-1", messageId: "message-1" });
  expect(await screen.findByRole("tab", { name: /定义/ })).toBeTruthy();
  expect(screen.getAllByRole("tab")).toHaveLength(activeEdition().capabilities.employeeAutonomousTraining ? 3 : 2);
  expect(screen.queryByRole("link", { name: "管理员工定义" })).toBeNull();
  expect(screen.queryByRole("button", { name: "更换头像" })).toBeNull();
  expect(screen.queryByRole("button", { name: "训练员工" })).toBeNull();
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "工作与反馈" }));
  const dialog = await screen.findByRole("dialog", { name: "工作与反馈" });
  await within(dialog).findByText("发布检查");
  expect(within(dialog).getByRole("link", { name: "回到来源消息" }).getAttribute("href")).toBe("/w/ws/chat?mode=agent&conversation=session-1&message=message-1");
  expect(within(dialog).getByRole("link", { name: "查看工作" }).getAttribute("href")).toBe("/w/ws/tasks/task-1");
  expect(api.records).toHaveBeenCalledWith({ ...scope, employeeId: "worker", page: 1, size: 10 }, expect.any(AbortSignal));
});
it("作者员工可改头像，基本信息只改身份字段而不绕过训练改 Prompt", async () => {
  setup({ canTrain: true });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "基本信息" }));
  const dialog = await screen.findByRole("dialog", { name: "管理员工" });
  expect((within(dialog).getByLabelText("员工名称") as HTMLInputElement).value).toBe("发布员工");
  expect((within(dialog).getByLabelText("工作简介") as HTMLTextAreaElement).value).toBe("检查发布");
  expect(within(dialog).queryByLabelText("角色 Prompt")).toBeNull();
  expect(within(dialog).queryByRole("button", { name: "选择 Skills" })).toBeNull();
  await user.keyboard("{Escape}");
  await user.click(screen.getByRole("button", { name: "更多操作" }));
  expect(screen.getByRole("menuitem", { name: "更换头像" })).toBeTruthy();
  expect(screen.queryByRole("menuitem", { name: "管理员工定义" })).toBeNull();
});

it("外部员工配置仍全只读，不出现配置保存入口", async () => {
  setup({ canTrain: false });
  const prompt = await screen.findByLabelText("角色 Prompt");
  expect((prompt as HTMLTextAreaElement).disabled).toBe(true);
  expect(screen.queryByRole("button", { name: "保存配置" })).toBeNull();
});

it("归属成员修改 Prompt 与绑定/移除 Skill 后点击保存配置直接写回，不再强制提交到训练", async () => {
  const mcp = { kind: "mcp" as const, name: "deploy", version: "1.0.0", digest: "sha256:deploy", assetId: "deploy" };
  const mcpToolPolicies = { "mcp/deploy@1.0.0": { deploy_app: "deny" } } as const;
  const configuration = { responsibility: "检查发布", instructions: "检查发布", capabilities: [mcp], mcpToolPolicies, defaultModel: { gatewayId: "gateway", model: "model-old" }, roles: ["reviewer"] };
  const api = setup({ canTrain: true, configuration });
  vi.mocked(api.save).mockResolvedValue({
    ...employee,
    canTrain: true,
    revision: 2,
    configuration: {
      ...configuration,
      instructions: "先核对来源再交付",
      capabilities: [mcp, { kind: "skill", name: "release-check", version: "1.0.0", digest: "sha256:check", assetId: "check" }],
    },
  });
  const user = userEvent.setup();
  const prompt = await screen.findByLabelText("角色 Prompt");
  await user.clear(prompt);
  await user.type(prompt, "先核对来源再交付");
  await user.click(await screen.findByRole("button", { name: "选择 Skills" }));
  await user.click(await screen.findByRole("checkbox", { name: "发布检查" }));
  await user.click(screen.getByRole("button", { name: "取消" }));
  await user.click(screen.getByRole("button", { name: "选择 Skills" }));
  expect(screen.getByRole("checkbox", { name: "发布检查" }).getAttribute("aria-checked")).toBe("false");
  await user.click(screen.getByRole("checkbox", { name: "发布检查" }));
  await user.click(screen.getByRole("button", { name: "完成" }));
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.save).toHaveBeenCalledOnce());
  expect(employeeCultivationPropose).not.toHaveBeenCalled();
  expect(api.save).toHaveBeenCalledWith(expect.objectContaining({
    employeeId: "worker",
    expectedRevision: 1,
    configuration: expect.objectContaining({
      instructions: "先核对来源再交付",
      roles: ["reviewer"],
      mcpToolPolicies,
      capabilities: expect.arrayContaining([mcp, expect.objectContaining({ kind: "skill", name: "release-check", version: "1.0.0", digest: "sha256:check" })]),
    }),
  }));
});

it("归属成员可改模型并 CAS 保存，保留 Prompt、Skills 与 roles", async () => {
  const savedConfiguration = { responsibility: "检查发布", instructions: "检查发布", capabilities: [{ kind: "skill", name: "release", version: "1.0.0", digest: "sha256:release" }], defaultModel: { gatewayId: "gateway", model: "model-new" }, roles: ["reviewer"] };
  const api = setup({ canTrain: true, configuration: { responsibility: "检查发布", instructions: "检查发布", capabilities: [{ kind: "skill", name: "release", version: "1.0.0", digest: "sha256:release" }], defaultModel: { gatewayId: "gateway", model: "model-old" }, roles: ["reviewer"] } });
  vi.mocked(api.save).mockResolvedValue({ ...employee, canTrain: true, revision: 2, configuration: savedConfiguration });
  const user = userEvent.setup();
  const prompt = await screen.findByLabelText("角色 Prompt");
  expect((prompt as HTMLTextAreaElement).disabled).toBe(false);
  await user.click(await screen.findByRole("combobox", { name: "使用模型" }));
  await user.click(await screen.findByRole("option", { name: "新模型" }));
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.save).toHaveBeenCalledOnce());
  expect(api.save).toHaveBeenCalledWith(expect.objectContaining({
    employeeId: "worker",
    expectedRevision: 1,
    displayName: "发布员工",
    configuration: expect.objectContaining({
      responsibility: "检查发布",
      instructions: "检查发布",
      defaultModel: { gatewayId: "gateway", model: "model-new" },
      roles: ["reviewer"],
      capabilities: [expect.objectContaining({ kind: "skill", name: "release", version: "1.0.0" })],
    }),
  }));
});

it("归属成员可改 MCP 并 CAS 保存，不清空既有 Skill 引用", async () => {
  const configuration = { responsibility: "检查发布", instructions: "检查发布", capabilities: [{ kind: "skill" as const, name: "release", version: "1.0.0", digest: "sha256:release" }], defaultModel: { gatewayId: "gateway", model: "model-old" }, roles: ["reviewer"] };
  const api = setup({ canTrain: true, configuration }, undefined, undefined, undefined, "mcp");
  vi.mocked(api.save).mockResolvedValue({ ...employee, canTrain: true, revision: 2, configuration: { ...configuration, capabilities: [...configuration.capabilities, { kind: "mcp", name: "deploy", version: "1.0.0", digest: "sha256:deploy", assetId: "deploy" }] } });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "选择 MCP" }));
  await user.click(await screen.findByRole("checkbox", { name: "部署工具" }));
  await user.click(screen.getByRole("button", { name: "配置工具" }));
  await user.click(await screen.findByRole("combobox", { name: "deploy_app" }));
  expect(screen.queryByRole("option", { name: "Allow（自动放行）" })).toBeNull();
  await user.click(screen.getByRole("option", { name: "Deny（明确禁止）" }));
  await user.click(screen.getByRole("button", { name: "完成" }));
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.save).toHaveBeenCalledOnce());
  const input = vi.mocked(api.save).mock.calls[0][0];
  expect(input.configuration.instructions).toBe("检查发布");
  expect(input.configuration.roles).toEqual(["reviewer"]);
  expect(input.configuration.mcpToolPolicies).toEqual({ "mcp/deploy@1.0.0": { deploy_app: "deny" } });
  expect(input.configuration.capabilities.every(ref => !("toolPolicies" in ref))).toBe(true);
  expect(input.configuration.capabilities).toEqual(expect.arrayContaining([
    expect.objectContaining({ kind: "skill", name: "release", version: "1.0.0" }),
    expect.objectContaining({ kind: "mcp", name: "deploy", assetId: "deploy" }),
  ]));
});

it("外部员工复制必须改名，并提交来源员工身份", async () => {
  const api = setup({ canTrain: false });
  vi.mocked(api.copy!).mockResolvedValue({ ...employee, id: "copied", name: "发布员工副本", canTrain: true });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "复制为可培养员工" }));
  const dialog = await screen.findByRole("dialog", { name: "复制员工" });
  const input = within(dialog).getByLabelText("新员工名称");
  expect((input as HTMLInputElement).value).toBe("发布员工 副本");
  await user.clear(input);
  await user.type(input, "发布员工");
  expect(within(dialog).getByRole("button", { name: "复制" }).hasAttribute("disabled")).toBe(true);
  await user.clear(input);
  await user.type(input, "发布员工副本");
  await user.click(within(dialog).getByRole("button", { name: "复制" }));
  await waitFor(() => expect(api.copy).toHaveBeenCalledWith(expect.objectContaining({ sourceEmployeeId: "worker", displayName: "发布员工副本", workspaceId: "ws" })));
});

it("清空 Prompt 时禁用保存配置并展示校验提示，移除 Skill 可直接保存生效", async () => {
  const configuration = { responsibility: "检查发布", instructions: "检查发布", capabilities: [{ kind: "skill" as const, name: "release-check", version: "0.9.0", digest: "sha256:old", assetId: "check" }] };
  const api = setup({ canTrain: true, configuration });
  vi.mocked(api.save).mockResolvedValue({ ...employee, canTrain: true, revision: 2, configuration: { ...configuration, capabilities: [] } });
  const user = userEvent.setup();
  const prompt = await screen.findByLabelText("角色 Prompt");
  await user.clear(prompt);
  expect(await screen.findByText("角色 Prompt 不能为空。")).toBeTruthy();
  expect(screen.getByRole<HTMLButtonElement>("button", { name: "保存配置" }).disabled).toBe(true);
  await user.type(prompt, "检查发布");
  await user.click(await screen.findByRole("button", { name: "选择 Skills" }));
  await user.click(screen.getByRole("button", { name: "移除 Skills release-check" }));
  await user.click(screen.getByRole("button", { name: "完成" }));
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.save).toHaveBeenCalledOnce());
  expect(vi.mocked(api.save).mock.calls[0][0].configuration.capabilities).toEqual([]);
});

it("保存配置在途时锁定编辑器与互斥动作，成功后恢复", async () => {
  const configuration = { responsibility: "检查发布", instructions: "检查发布", capabilities: [], defaultModel: { gatewayId: "gateway", model: "model-old" }, roles: [] as string[] };
  const api = setup({ canTrain: true, configuration });
  let resolveSave!: (value: Employee) => void;
  vi.mocked(api.save).mockImplementation(() => new Promise(resolve => { resolveSave = resolve; }));
  const user = userEvent.setup();
  const prompt = await screen.findByLabelText("角色 Prompt");
  await user.click(await screen.findByRole("combobox", { name: "使用模型" }));
  await user.click(await screen.findByRole("option", { name: "新模型" }));
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.save).toHaveBeenCalledOnce());
  expect((prompt as HTMLTextAreaElement).disabled).toBe(true);
  expect(screen.getByRole("button", { name: "选择 Skills" }).hasAttribute("disabled")).toBe(true);
  resolveSave({ ...employee, canTrain: true, revision: 2, configuration: { ...configuration, defaultModel: { gatewayId: "gateway", model: "model-new" } } });
  await waitFor(() => expect((prompt as HTMLTextAreaElement).disabled).toBe(false));
});

it("旧记录没有已保存来源时不编造会话链接", async () => {
  setup({}, "");
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "工作与反馈" }));
  const dialog = await screen.findByRole("dialog", { name: "工作与反馈" });
  await within(dialog).findByText("发布检查");
  expect(within(dialog).queryByRole("link", { name: "回到来源消息" })).toBeNull();
  expect(within(dialog).queryByRole("link", { name: "查看原工作" })).toBeNull();
});

it("SkyBot复用真实记录查询，轮次深链保留来源并不另造会话", async () => {
  const api = setup({ id: "root", kind: "root" }, undefined, { conversationId: "conversation-root", turnId: "turn-1" });
  await screen.findByText("发布检查");
  const table = screen.getByRole("table", { name: "最近协调的工作" });
  expect(within(table).getByText("执行成功")).toBeTruthy();
  expect(within(table).getByText("检查完成")).toBeTruthy();
  expect(within(table).getByRole("link", { name: "查看工作" }).getAttribute("href")).toBe("/w/ws/tasks/task-1");
  expect(api.records).toHaveBeenCalledWith({ ...scope, employeeId: "root", page: 1, size: 3 }, expect.any(AbortSignal));
  expect(screen.getByRole("link", { name: "回到来源消息" }).getAttribute("href")).toBe("/w/ws/chat?mode=agent&conversation=conversation-root&turn=turn-1");
});

it.each(["overview", "records"])("SkyBot %s 展示不同工作内容与具名来源，跨工作区消息定位保持真实归属", async tab => {
  setup({ id: "root", kind: "root" }, undefined, undefined, [
    { id: "weather", goal: "查询北京明天的天气", status: "success", contribution: "", details: [], sourceChat: { workspaceId: "source-ws", conversationId: "trip-chat", turnId: "turn-1", messageId: "message-1", title: "周末出行安排", userName: "验收用户" } },
    { id: "route", goal: "根据天气调整出行时间", status: "failure", contribution: "", details: [], sourceChat: { workspaceId: "source-ws", conversationId: "trip-chat", turnId: "turn-2", messageId: "message-2", title: "周末出行安排", userName: "验收用户" } },
  ], tab);
  await screen.findByText("查询北京明天的天气");
  expect(screen.getByText("根据天气调整出行时间")).toBeTruthy();
  expect(screen.queryByText("未关联独立工作的执行")).toBeNull();
  expect(screen.getAllByText("发起用户 验收用户")).toHaveLength(2);
  const sources = screen.getAllByRole("link", { name: "周末出行安排 · 回到来源消息" });
  expect(sources.map(link => link.getAttribute("href"))).toEqual([
    "/w/source-ws/chat?mode=agent&conversation=trip-chat&message=message-1",
    "/w/source-ws/chat?mode=agent&conversation=trip-chat&message=message-2",
  ]);
});

it("经验来源通过真实证据抽屉回到产生经验的消息", async () => {
  const api = setup({ id: "root", kind: "root" });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "查看 先检查回滚 来源" }));
  const drawer = await screen.findByRole("dialog");
  const link = await within(drawer).findByRole("link", { name: "回到来源消息" });
  expect(link.getAttribute("href")).toBe("/w/ws/chat?mode=agent&conversation=experience-chat&message=experience-message");
  expect(api.history).toHaveBeenCalledWith({ ...scope, employeeId: "root", entryId: "exp", cursor:"", evidenceRefs:[] }, expect.any(AbortSignal));
});

it("只有会话的旧来源不声称定位消息", async () => {
  setup({}, undefined, { conversationId: "legacy-chat" });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "工作与反馈" }));
  const dialog = await screen.findByRole("dialog", { name: "工作与反馈" });
  await within(dialog).findByText("发布检查");
  expect(within(dialog).queryByRole("link", { name: "回到来源消息" })).toBeNull();
  expect(within(dialog).getByRole("link", { name: "来源会话" }).getAttribute("href")).toBe("/w/ws/chat?mode=agent&conversation=legacy-chat");
});
it("只读员工的更多菜单没有换绑入口，保留停用动作", async () => {
  setup();
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "更多操作" }));
  expect(screen.queryByRole("menuitem", { name: "查看新版本" })).toBeNull();
  expect(screen.getByRole("menuitem", { name: "停用员工" })).toBeTruthy();
});

it("真实员工概览把就绪原因投影为操作提示，保留raw原因和禁止协作状态", async () => {
  const reasons = ["execution_environment_unavailable", "future_internal_reason", "__proto__"];
  setup({ status: "unavailable", reasons });
  await screen.findByRole("tab", { name: /定义/ });
  expect(screen.getByText("请先准备可用云电脑，再开始协作。；员工暂不可用，请稍后重试或联系管理员。")).toBeTruthy();
  expect(screen.queryByText(/execution_environment_unavailable|future_internal_reason|__proto__/)).toBeNull();
  expect(screen.getByRole("button", { name: "开始协作" }).hasAttribute("disabled")).toBe(true);
  expect(screen.getByRole("button", { name: "开始协作" }).getAttribute("title")).toBe("请先准备可用云电脑，再开始协作。；员工暂不可用，请稍后重试或联系管理员。");
  expect(reasons).toEqual(["execution_environment_unavailable", "future_internal_reason", "__proto__"]);
});

it("已雇佣员工详情页的禁用按钮提供原因提示，并在接入系统页签带 returnTo 跳转连接与授权", async () => {
  setup({ canTrain: true });
  await screen.findByRole("tab", { name: /定义/ });
  expect(screen.getByRole("button", { name: "保存配置" }).getAttribute("title")).toBe("修改角色 Prompt、Skills、MCP 或默认模型后可保存");
  cleanup();
  setup({ canTrain: true }, undefined, undefined, undefined, "mcp");
  const connectionsLink = await screen.findByRole("link", { name: "前往连接器" });
  expect(connectionsLink.getAttribute("href")).toContain("/w/ws/connectors?scope=shared&employeeId=worker&returnTo=");
});
it("就绪原因英文投影覆盖模型、连接器、工作区和未知原因", () => {
  const labels = employeeReadinessReasons(["model_unavailable", "connector_unauthorized", "workspace_required", "unrecognized_code"], (key, values) => translate("en", key, values));
  expect(labels).toEqual([
    "The model is unavailable. Check your personal model credentials and configuration.",
    "Authorize the required connectors first.",
    "Select a workspace you can access first.",
    "The employee is unavailable. Try again later or contact an administrator.",
  ]);
});

it("SkyBot 工作状态和缺失来源如实呈现，长文本保留", async () => {
  const longGoal = "长工作内容".repeat(30);
  setup({ id: "root", kind: "root" }, undefined, undefined, [
    { id: "failed", goal: longGoal, status: "failed", contribution: "未完成发布", details: [] },
    { id: "running", goal: "正在发布", status: "running", contribution: "", details: [], sourceChat: { conversationId: "legacy" } },
    { id: "unknown", goal: "待核实工作", status: "future_status", contribution: "", details: [] },
    { id: "empty", goal: "无状态工作", status: "", contribution: "", details: [] },
  ]);
  const table = await screen.findByRole("table", { name: "最近协调的工作" });
  const failed = within(table).getByText(longGoal).closest("tr")!;
  expect(within(failed).getByText("未完成发布")).toBeTruthy();
  expect(failed.textContent).toMatch(/失败/);
  expect(failed.textContent).not.toContain("执行成功");
  const unknown = within(table).getByText("待核实工作").closest("tr")!;
  expect(unknown.textContent).toContain("状态未知");
  expect(unknown.textContent).toContain("future_status");
  expect(unknown.textContent).not.toContain("执行成功");
  const empty = within(table).getByText("无状态工作").closest("tr")!;
  expect(empty.textContent).toContain("状态未知");
  expect(empty.textContent).not.toContain("future_status");
  expect(within(table).getByRole("link", { name: "来源会话" }).getAttribute("href")).toBe("/w/ws/chat?mode=agent&conversation=legacy");
});

function LocationProbe() {
  const location = useLocation();
  return <output aria-label="当前地址">{location.search}</output>;
}
it("SkyBot 设置中的记忆入口切换真实路由，返回后均可再次访问", { timeout: 20_000 }, async () => {
  await import("./global-agents-page");
  const root = { ...employee, id: "root", kind: "root" as const };
  const api = { list: vi.fn().mockResolvedValue({ items: [root], total: 1 }), records: vi.fn().mockResolvedValue({ items: [], total: 0 }), experience: vi.fn().mockResolvedValue({ items: [], nextCursor: "" }) } as unknown as ColleagueApi;
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/ws/my-ai?section=skybot&origin=chat"]}><SkyBotSettings {...scope} api={api} recallPanel={<div>召回内容</div>} /><LocationProbe /></MemoryRouter></QueryClientProvider>);
  const user = userEvent.setup();
  const entries = [["关于我", "about"], ["记住的事", "memory"], ["记忆召回", "recalls"]] as const;
  for (const [label, tab] of entries) {
    const aside = await screen.findByRole("complementary", { name: "记忆与了解" });
    await user.click(within(aside).getByRole("button", { name: label }));
    const params = new URLSearchParams(screen.getByLabelText("当前地址").textContent ?? "");
    expect(params.get("tab")).toBe(tab);
    expect(params.get("origin")).toBe("chat");
    if (tab === "about") {
      await act(() => vi.dynamicImportSettled());
      expect(await screen.findByRole("heading", { level: 1, name: "关于我" })).toBeTruthy();
    }
    if (tab === "memory") expect(await screen.findByRole("region", { name: "本人通用记忆" })).toBeTruthy();
    if (tab === "recalls") expect(await screen.findByText("召回内容")).toBeTruthy();
    await user.click(await screen.findByRole("button", { name: tab === "about" ? "SkyBot" : "返回工作概览" }));
    expect(new URLSearchParams(screen.getByLabelText("当前地址").textContent ?? "").get("tab")).toBe("overview");
  }
});

it("概览的个人记忆入口清除旧经验来源，全部经验仍进入经验", async () => {
  const root = { ...employee, id: "root", kind: "root" as const };
  const api = {
    list: vi.fn().mockResolvedValue({ items: [root], total: 1 }),
    records: vi.fn().mockResolvedValue({ items: [], total: 0 }),
    experience: vi.fn().mockResolvedValue({ items: [], nextCursor: "" }),
  } as unknown as ColleagueApi;
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/ws/my-ai?section=skybot&tab=overview&memorySource=experience&origin=chat"]}><SkyBotSettings {...scope} api={api} /><LocationProbe /></MemoryRouter></QueryClientProvider>);
  const user = userEvent.setup();
  const aside = await screen.findByRole("complementary", { name: "记忆与了解" });
  await user.click(within(aside).getByRole("button", { name: "记住的事" }));
  expect(await screen.findByRole("region", { name: "本人通用记忆" })).toBeTruthy();
  expect(screen.queryByRole("tabpanel", { name: "经验" })).toBeNull();
  let params = new URLSearchParams(screen.getByLabelText("当前地址").textContent ?? "");
  expect(params.has("memorySource")).toBe(false);
  expect(params.get("origin")).toBe("chat");
  await user.click(screen.getByRole("button", { name: "返回工作概览" }));
  await user.click(await screen.findByRole("button", { name: "全部经验" }));
  expect(await screen.findByText(/^暂无工作经验/)).toBeTruthy();
  params = new URLSearchParams(screen.getByLabelText("当前地址").textContent ?? "");
  expect(params.get("memorySource")).toBe("experience");
  expect(params.get("origin")).toBe("chat");
});
