// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { listChatProjects } from "../api/chat-projects";
import type { SkybotSchedule, SkybotScheduleRun } from "../api/generated/models";
import {
  skybotScheduleCancelRun,
  skybotScheduleCreate,
  skybotScheduleDelete,
  skybotScheduleList,
  skybotScheduleRunArchive,
  skybotScheduleRunMarkRead,
  skybotScheduleRunNow,
  skybotScheduleRuns,
  skybotScheduleTriageBatch,
  skybotScheduleTriageList,
  skybotScheduleUpdate,
} from "../api/generated/skybot-schedules/skybot-schedules";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { SkybotScheduleFormDialog } from "../components/skybot-schedule-dialogs";
import { Toaster, toast } from "../components/ui/sonner";
import { SkyBotSchedulesPage } from "./skybot-schedules-page";

vi.mock("../api/chat-projects", () => ({
  listChatProjects: vi.fn(),
}));

vi.mock("../api/generated/skybot-schedules/skybot-schedules", () => ({
  skybotScheduleList: vi.fn(),
  skybotScheduleCreate: vi.fn(),
  skybotScheduleUpdate: vi.fn(),
  skybotScheduleDelete: vi.fn(),
  skybotScheduleRunNow: vi.fn(),
  skybotScheduleCancelRun: vi.fn(),
  skybotScheduleRuns: vi.fn(),
  skybotScheduleTriageList: vi.fn(),
  skybotScheduleTriageBatch: vi.fn(),
  skybotScheduleRunMarkRead: vi.fn(),
  skybotScheduleRunArchive: vi.fn(),
}));

const sampleSchedules: SkybotSchedule[] = [
  {
    id: "sched-1",
    userId: "u1",
    workspaceId: "ws1",
    name: "每日晨报",
    scheduleKind: "recurring",
    status: "active",
    cronExpr: "0 9 * * 1-5",
    timezone: "Asia/Shanghai",
    prompt: "汇总待审 PR 与失败构建",
    sessionMode: "fresh",
    autoArchive: true,
    actionMode: "automatic",
    enabled: true,
    generation: 1,
    graceSeconds: 300,
    retentionKeepRuns: 3,
    captureMemory: false,
    nextRunAt: "2026-12-03T01:00:00Z",
    lastStatus: "completed",
    unreadCount: 2,
    latestRunTitle: "发现 2 个阻塞 PR",
    latestRunSummary: "PR #108 与 PR #112 存在失败单测，需要优先处理。",
    latestRunOutcome: "finding",
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-02T01:00:00Z",
  },
  {
    id: "sched-2",
    userId: "u1",
    workspaceId: "ws1",
    name: "发布巡检",
    scheduleKind: "recurring",
    status: "active",
    cronExpr: "0 */2 * * *",
    timezone: "Asia/Shanghai",
    prompt: "巡检生产状态",
    sessionMode: "thread",
    conversationId: "conv-2",
    autoArchive: false,
    actionMode: "automatic",
    enabled: true,
    generation: 2,
    graceSeconds: 300,
    retentionKeepRuns: 3,
    captureMemory: false,
    lastStatus: "failed",
    lastError: "个人沙箱超过 15 分钟未响应",
    unreadCount: 1,
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-02T02:00:00Z",
  },
];

const sampleRuns: SkybotScheduleRun[] = [
  {
    id: "run-1",
    scheduleId: "sched-1",
    userId: "u1",
    workspaceId: "ws1",
    generation: 1,
    idempotencyKey: "k1",
    scheduledFor: "2026-12-02T01:00:00Z",
    collapsedCount: 0,
    status: "completed",
    conversationId: "conv-run-1",
    outcome: "finding",
    triageState: "pending_review",
    inboxTitle: "发现 2 个阻塞 PR",
    inboxSummary: "PR #108 与 PR #112 存在失败单测，需要优先处理。",
    startedAt: "2026-12-02T01:00:02Z",
    finishedAt: "2026-12-02T01:01:20Z",
  },
];

function renderPage(initialEntry = "/w/ws1/skybot/schedules", client = new QueryClient({ defaultOptions: { queries: { retry: false } } })) {
  const result = render(
    <ConsolePreferencesProvider>
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[initialEntry]}>
          <Routes>
            <Route path="/w/:workspaceId/skybot/schedules" element={<SkyBotSchedulesPage />} />
            <Route path="/w/:workspaceId/inbox" element={<div data-testid="global-inbox-route">Global Inbox</div>} />
            <Route path="/w/:workspaceId/chat" element={<div data-testid="chat-route">Chat</div>} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>
      <Toaster />
    </ConsolePreferencesProvider>,
  );
  return { ...result, client };
}

describe("SkyBotSchedulesPage", () => {
  afterEach(() => {
    cleanup();
    toast.dismiss();
  });

  beforeEach(() => {
    vi.mocked(listChatProjects).mockReset().mockResolvedValue({
      items: [
        {
          id: "proj-core",
          userId: "u1",
          workspaceId: "ws1",
          name: "核心控制面",
          rootPath: "/workspace/core",
          revision: 1,
          archived: false,
          createdAt: "2026-12-01T00:00:00Z",
          updatedAt: "2026-12-01T00:00:00Z",
        },
      ],
      total: 1,
    });
    vi.mocked(skybotScheduleList).mockReset().mockResolvedValue({ code: "ok", info: "", data: { items: sampleSchedules } });
    vi.mocked(skybotScheduleRuns).mockReset().mockResolvedValue({ code: "ok", info: "", data: { items: sampleRuns } });
    vi.mocked(skybotScheduleTriageList).mockReset().mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        unreadCount: 1,
        items: [
          {
            run: sampleRuns[0]!,
            scheduleName: "每日晨报",
            sessionMode: "fresh",
          },
        ],
      },
    });
    vi.mocked(skybotScheduleCreate).mockReset().mockResolvedValue({ code: "ok", info: "", data: sampleSchedules[0] });
    vi.mocked(skybotScheduleUpdate).mockReset().mockResolvedValue({ code: "ok", info: "", data: { ...sampleSchedules[0]!, enabled: false } });
    vi.mocked(skybotScheduleDelete).mockReset().mockResolvedValue({ code: "ok", info: "", data: { id: "sched-1", deleted: true } });
    vi.mocked(skybotScheduleRunNow).mockReset().mockResolvedValue({ code: "ok", info: "", data: sampleRuns[0] });
    vi.mocked(skybotScheduleCancelRun).mockReset().mockResolvedValue({ code: "ok", info: "", data: { runId: "run-active", canceled: true } });
    vi.mocked(skybotScheduleTriageBatch).mockReset().mockResolvedValue({ code: "ok", info: "", data: { updated: 1 } });
    vi.mocked(skybotScheduleRunMarkRead).mockReset().mockResolvedValue({ code: "ok", info: "", data: { ...sampleRuns[0]!, triageState: "read" } });
    vi.mocked(skybotScheduleRunArchive).mockReset().mockResolvedValue({ code: "ok", info: "", data: { ...sampleRuns[0]!, triageState: "archived" } });
  });

  it("renders editorial list with latest finding summary, suggestions, and opens right detail panel with triage actions", async () => {
    renderPage("/w/ws1/skybot/schedules?view=schedules");
    const user = userEvent.setup();

    expect(await screen.findByRole("heading", { level: 1, name: "定时任务" })).toBeTruthy();
    expect(await screen.findByText("发布巡检")).toBeTruthy();
    const list = screen.getByRole("list", { name: "SkyBot 个人云端定时任务列表" });
    expect(within(list).getByText("每日晨报")).toBeTruthy();
    expect(within(list).getByText("发现 2 个阻塞 PR · PR #108 与 PR #112 存在失败单测，需要优先处理。")).toBeTruthy();
    expect(screen.getByText("推荐")).toBeTruthy();

    await user.click(within(list).getByText("每日晨报"));
    const detail = await screen.findByRole("complementary", { name: "每日晨报" });
    expect(within(detail).getByText("PR #108 与 PR #112 存在失败单测，需要优先处理。")).toBeTruthy();

    await user.click(within(detail).getByRole("button", { name: "标为已读" }));
    await waitFor(() => expect(skybotScheduleRunMarkRead).toHaveBeenCalledWith("ws1", "run-1", { read: true }));

    await user.click(within(detail).getByRole("button", { name: "归档" }));
    await waitFor(() => expect(skybotScheduleRunArchive).toHaveBeenCalledWith("ws1", "run-1"));
  });

  it("prefills create modal from a suggestion row and submits compiled cadence", async () => {
    renderPage("/w/ws1/skybot/schedules?view=schedules");
    const user = userEvent.setup();

    await screen.findByText("推荐");
    await user.click(screen.getByRole("button", { name: /每周总结/ }));

    const dialog = await screen.findByRole("dialog", { name: "新建定时任务" });
    expect(within(dialog).getByLabelText<HTMLInputElement>("名称").value).toBe("每周总结");
    await user.click(within(dialog).getByRole("button", { name: "创建" }));

    await waitFor(() =>
      expect(skybotScheduleCreate).toHaveBeenCalledWith(
        "ws1",
        expect.objectContaining({
          name: "每周总结",
          scheduleKind: "recurring",
          cronExpr: "30 17 * * 5",
          sessionMode: "fresh",
        }),
      ),
    );
  });

  it("cancels active run when schedule has activeRunId and supports pause/delete", async () => {
    vi.mocked(skybotScheduleList).mockResolvedValue({
      code: "ok",
      info: "",
      data: { items: [{ ...sampleSchedules[0]!, activeRunId: "run-active" }] },
    });
    vi.mocked(skybotScheduleRuns).mockResolvedValue({
      code: "ok",
      info: "",
      data: { items: [{ ...sampleRuns[0]!, id: "run-active", status: "running", triageState: "none" }] },
    });

    renderPage("/w/ws1/skybot/schedules?schedule=sched-1");
    const user = userEvent.setup();

    const detail = await screen.findByRole("complementary", { name: "每日晨报" });
    await user.click(within(detail).getByRole("button", { name: "停止运行" }));
    await waitFor(() => expect(skybotScheduleCancelRun).toHaveBeenCalledWith("ws1", "sched-1"));
    expect(await screen.findByText("本次定时运行已确认停止")).toBeTruthy();
  });

  it("reports a stop request as pending until the run confirms it", async () => {
    const running: SkybotScheduleRun = { ...sampleRuns[0]!, id: "run-active", status: "running", triageState: "none" };
    vi.mocked(skybotScheduleList).mockResolvedValue({
      code: "ok",
      info: "",
      data: { items: [{ ...sampleSchedules[0]!, activeRunId: running.id }] },
    });
    vi.mocked(skybotScheduleRuns).mockResolvedValue({ code: "ok", info: "", data: { items: [running] } });
    vi.mocked(skybotScheduleCancelRun).mockImplementation(async () => {
      vi.mocked(skybotScheduleRuns).mockResolvedValue({
        code: "ok",
        info: "",
        data: { items: [{ ...running, errorCode: "schedule.cancel_pending" }] },
      });
      return { code: "ok", info: "", data: { runId: running.id, canceled: false } };
    });

    renderPage("/w/ws1/skybot/schedules?schedule=sched-1");
    const detail = await screen.findByRole("complementary", { name: "每日晨报" });
    const button = within(detail).getByRole<HTMLButtonElement>("button", { name: "停止运行" });
    await userEvent.setup().click(button);

    expect(await screen.findByText("停止请求已提交，等待确认")).toBeTruthy();
    expect(await within(detail).findByText("正在核对本次运行是否已停止…")).toBeTruthy();
    expect(button.disabled).toBe(true);
  });

  it("syncs sidebar unread badge cache and renders failed run error summary cleanly", async () => {
    vi.mocked(skybotScheduleRuns).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        items: [
          {
            ...sampleRuns[0]!,
            id: "run-failed-1",
            scheduleId: "sched-2",
            status: "failed",
            outcome: "failed",
            triageState: "pending_review",
            inboxTitle: "发布巡检",
            inboxSummary: undefined,
            errorMessage: "personal model credential unavailable",
          },
        ],
      },
    });

    const { client } = renderPage("/w/ws1/skybot/schedules?schedule=sched-2");
    const detail = await screen.findByRole("complementary", { name: "发布巡检" });
    await waitFor(() => expect(client.getQueryData(["skybot-schedule-triage", "ws1", "unread"])).toBe(3));

    const historyRegion = within(detail).getByRole("region", { name: "历史运行" });
    const runRowButton = await within(historyRegion).findByRole("button", {
      name: /personal model credential unavailable/,
    });
    expect(runRowButton.textContent).not.toContain("发布巡检");
    expect(runRowButton.getAttribute("aria-label") ?? runRowButton.textContent).not.toContain("标为已读");
  });

  it("renders schedule list directly without duplicate inbox tab and filters unread schedules", async () => {
    const schedulesWithQuiet = [
      ...sampleSchedules,
      { ...sampleSchedules[0]!, id: "sched-quiet", name: "静默归档巡检", unreadCount: 0 },
    ];
    vi.mocked(skybotScheduleList).mockResolvedValue({ code: "ok", info: "", data: { items: schedulesWithQuiet } });
    renderPage();
    const user = userEvent.setup();

    const list = await screen.findByRole("list", { name: "SkyBot 个人云端定时任务列表" });
    expect(screen.queryByRole("tablist")).toBeNull();
    expect(screen.queryByRole("tab", { name: /收件箱/ })).toBeNull();
    expect(within(list).getByText("每日晨报")).toBeTruthy();
    expect(within(list).getByText("静默归档巡检")).toBeTruthy();

    await user.click(screen.getByRole("radio", { name: "未读 3" }));
    expect(within(list).getByText("每日晨报")).toBeTruthy();
    expect(within(list).queryByText("静默归档巡检")).toBeNull();
  });

  it("redirects legacy ?view=triage URLs seamlessly to the global inbox triage view", async () => {
    renderPage("/w/ws1/skybot/schedules?view=triage");
    expect(await screen.findByTestId("global-inbox-route")).toBeTruthy();
    expect(skybotScheduleList).not.toHaveBeenCalled();
  });

  it("renders real workspace project badge on rows and supports Codex weekday quick toggles in create modal", async () => {
    vi.mocked(skybotScheduleList).mockResolvedValue({
      code: "ok",
      info: "",
      data: { items: [{ ...sampleSchedules[0]!, projectId: "proj-core" }] },
    });
    renderPage("/w/ws1/skybot/schedules?view=schedules");
    const user = userEvent.setup();

    const list = await screen.findByRole("list", { name: "SkyBot 个人云端定时任务列表" });
    expect(await within(list).findByText("核心控制面")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "新建" }));
    const dialog = await screen.findByRole("dialog", { name: "新建定时任务" });
    await user.type(within(dialog).getByLabelText("名称"), "全周巡检");
    await user.type(within(dialog).getByLabelText("执行指令"), "每天巡检核心服务");
    await user.click(within(dialog).getByRole("button", { name: "每天" }));
    await user.click(within(dialog).getByRole("button", { name: "创建" }));

    await waitFor(() =>
      expect(skybotScheduleCreate).toHaveBeenCalledWith(
        "ws1",
        expect.objectContaining({
          name: "全周巡检",
          scheduleKind: "recurring",
          cronExpr: "0 9 * * *",
        }),
      ),
    );
  });

  it("keeps canonical { items, total } shape in shared chat-projects cache across schedules page, standalone dialog, and error fallback", async () => {
    const activeProject = {
      id: "proj-core",
      userId: "u1",
      workspaceId: "ws1",
      name: "核心控制面",
      rootPath: "/workspace/core",
      revision: 1,
      archived: false,
      createdAt: "2026-12-01T00:00:00Z",
      updatedAt: "2026-12-01T00:00:00Z",
    };
    const archivedProject = {
      ...activeProject,
      id: "proj-old",
      name: "已归档项目",
      archived: true,
    };
    vi.mocked(listChatProjects).mockResolvedValue({
      items: [activeProject, archivedProject],
      total: 2,
    });
    vi.mocked(skybotScheduleList).mockResolvedValue({
      code: "ok",
      info: "",
      data: { items: [{ ...sampleSchedules[0]!, projectId: "proj-core" }] },
    });

    const { client, unmount } = renderPage("/w/ws1/skybot/schedules?view=schedules");
    const list = await screen.findByRole("list", { name: "SkyBot 个人云端定时任务列表" });
    expect(await within(list).findByText("核心控制面")).toBeTruthy();

    // Schedules page must store the canonical listChatProjects response so WorkspaceChatPage's
    // projects.data?.items.find(...) never crashes when navigating back to chat.
    const cachedAfterPage = client.getQueryData<{ items: typeof activeProject[]; total: number }>(["chat-projects", "ws1", "cloud"]);
    expect(Array.isArray(cachedAfterPage)).toBe(false);
    expect(cachedAfterPage?.total).toBe(2);
    expect(cachedAfterPage?.items.find((item) => item.id === "proj-core")?.name).toBe("核心控制面");
    unmount();

    // Reverse path: rendering SkyBotSchedulesPage and standalone SkybotScheduleFormDialog
    // (as opened from chat proposal cards) with warm canonical cache must not crash or clobber it.
    vi.mocked(listChatProjects).mockClear();
    const warmClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    warmClient.setQueryData(["chat-projects", "ws1", "cloud"], { items: [activeProject, archivedProject], total: 2 });
    const page2 = renderPage("/w/ws1/skybot/schedules?view=schedules", warmClient);
    const list2 = await screen.findByRole("list", { name: "SkyBot 个人云端定时任务列表" });
    expect(await within(list2).findByText("核心控制面")).toBeTruthy();
    page2.unmount();

    const dialogClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const dialogView = render(
      <ConsolePreferencesProvider>
        <QueryClientProvider client={dialogClient}>
          <SkybotScheduleFormDialog
            workspaceId="ws1"
            busy={false}
            error={undefined}
            onClose={() => {}}
            onSubmit={async () => {}}
          />
        </QueryClientProvider>
      </ConsolePreferencesProvider>,
    );
    await waitFor(() => {
      const cachedAfterDialog = dialogClient.getQueryData<{ items: typeof activeProject[]; total: number }>(["chat-projects", "ws1", "cloud"]);
      expect(Array.isArray(cachedAfterDialog)).toBe(false);
      expect(cachedAfterDialog?.items.find((item) => item.id === "proj-core")?.name).toBe("核心控制面");
    });
    dialogView.unmount();

    // Error path: listChatProjects failure must not overwrite existing cached projects with empty data.
    vi.mocked(listChatProjects).mockRejectedValueOnce(new Error("sandbox sleeping"));
    const staleClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    staleClient.setQueryData(["chat-projects", "ws1", "cloud"], { items: [activeProject], total: 1 }, { updatedAt: 0 });
    renderPage("/w/ws1/skybot/schedules?view=schedules", staleClient);
    const list3 = await screen.findByRole("list", { name: "SkyBot 个人云端定时任务列表" });
    expect(await within(list3).findByText("核心控制面")).toBeTruthy();
    await waitFor(() => expect(listChatProjects).toHaveBeenCalled());
    const cachedAfterError = staleClient.getQueryData<{ items: typeof activeProject[]; total: number }>(["chat-projects", "ws1", "cloud"]);
    expect(cachedAfterError?.items.map((item) => item.id)).toEqual(["proj-core"]);
  });

  it("centers page in MyAiPageFrame, hides toolbar on empty schedules, and provides chat-create action with PageSection suggestions", async () => {
    vi.mocked(skybotScheduleList).mockResolvedValue({ code: "ok", info: "", data: { items: [] } });
    const { container } = renderPage("/w/ws1/skybot/schedules?view=schedules");
    const user = userEvent.setup();

    await screen.findByText("还没有定时任务");
    const frame = container.querySelector('[data-slot="page-frame"]');
    expect(frame?.className).toContain("mx-auto");
    expect(frame?.className).toContain("px-7");
    expect(container.querySelectorAll("h1")).toHaveLength(1);
    expect(container.querySelector('[data-slot="page-toolbar"]')).toBeNull();
    expect(screen.queryByRole("textbox", { name: "搜索定时任务" })).toBeNull();

    const suggestionsSection = container.querySelector('[data-slot="page-section"]');
    expect(suggestionsSection).toBeTruthy();
    expect(within(suggestionsSection as HTMLElement).getByRole("heading", { level: 2, name: "推荐" })).toBeTruthy();
    expect(
      screen.getAllByRole("button").filter((btn) => btn.getAttribute("data-slot") === "skybot-schedule-suggestion"),
    ).toHaveLength(6);

    await user.click(screen.getByRole("button", { name: "和 SkyBot 对话创建" }));
    expect(await screen.findByTestId("chat-route")).toBeTruthy();
  });
});
