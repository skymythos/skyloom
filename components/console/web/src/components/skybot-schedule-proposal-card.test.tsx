// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { SkybotSchedule } from "../api/generated/models";
import {
  skybotScheduleCreate,
  skybotScheduleList,
  skybotScheduleRunNow,
  skybotScheduleUpdate,
} from "../api/generated/skybot-schedules/skybot-schedules";
import { completeChatActionForm } from "../lib/http-api";
import type { ChatActionProposal } from "../lib/types";
import { ConsolePreferencesProvider } from "./console-preferences";
import {
  SkybotScheduleProposalCard,
  SkybotScheduleProposalDialogHost,
  useSkybotScheduleProposalController,
} from "./skybot-schedule-proposal-card";

vi.mock("../api/generated/skybot-schedules/skybot-schedules", () => ({
  skybotScheduleCreate: vi.fn(),
  skybotScheduleUpdate: vi.fn(),
  skybotScheduleRunNow: vi.fn(),
  skybotScheduleList: vi.fn(),
}));

vi.mock("../lib/http-api", () => ({
  completeChatActionForm: vi.fn(),
}));

function makeProposal(overrides: Partial<ChatActionProposal> = {}): ChatActionProposal {
  return {
    id: "agent-proposal-sched-1",
    conversationId: "conv-1",
    turnId: "turn-1",
    workspaceId: "ws1",
    userId: "u1",
    kind: "skybot_schedule.upsert",
    summary: "创建定时任务「发布巡检」",
    payload: {
      workspaceId: "ws1",
      operation: "create",
      conversationId: "conv-1",
      name: "发布巡检",
      prompt: "检查昨晚失败的构建和待审 PR",
      scheduleKind: "recurring",
      cronExpr: "0 10 * * 1-5",
      timezone: "Asia/Singapore",
      sessionMode: "thread",
      autoArchive: false,
      captureMemory: false,
      enabled: true,
    },
    status: "pending",
    revision: 1,
    createdAt: "2026-12-02T00:00:00Z",
    updatedAt: "2026-12-02T00:00:00Z",
    ...overrides,
  };
}

const savedSchedule: SkybotSchedule = {
  id: "skybot-sched-created-1",
  userId: "u1",
  workspaceId: "ws1",
  conversationId: "conv-1",
  name: "发布巡检",
  scheduleKind: "recurring",
  status: "active",
  cronExpr: "0 10 * * 1-5",
  timezone: "Asia/Singapore",
  prompt: "检查昨晚失败的构建和待审 PR",
  sessionMode: "thread",
  autoArchive: false,
  actionMode: "automatic",
  enabled: true,
  generation: 1,
  graceSeconds: 300,
  retentionKeepRuns: 3,
  captureMemory: false,
  unreadCount: 0,
  createdAt: "2026-12-02T00:00:00Z",
  updatedAt: "2026-12-02T00:00:00Z",
};

function Harness({
  proposals,
  conversationId = "conv-1",
  conversationLoaded = true,
  liveProposalIds = new Set<string>(),
  onReject = vi.fn(),
  onCompleted = vi.fn(),
}: {
  proposals: ChatActionProposal[];
  conversationId?: string;
  conversationLoaded?: boolean;
  liveProposalIds?: ReadonlySet<string>;
  onReject?: (proposal: ChatActionProposal) => void;
  onCompleted?: () => void;
}) {
  const controller = useSkybotScheduleProposalController({
    workspaceId: "ws1",
    conversationId,
    proposals,
    conversationLoaded,
    liveProposalIds,
    viewingPast: false,
    onCompleted,
  });
  return (
    <div>
      {proposals.map((proposal) => (
        <SkybotScheduleProposalCard
          key={proposal.id}
          proposal={proposal}
          workspaceId="ws1"
          savedPendingReceipt={controller.savedPendingReceiptById[proposal.id]}
          receiptError={controller.receiptFailedId === proposal.id}
          receiptPending={controller.busy}
          onReview={controller.openProposal}
          onReject={onReject}
          onRetryReceipt={controller.retryReceipt}
        />
      ))}
      <SkybotScheduleProposalDialogHost controller={controller} />
    </div>
  );
}

function renderHarness(ui: React.ReactElement) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return {
    client,
    ...render(
      <ConsolePreferencesProvider>
        <QueryClientProvider client={client}>
          <MemoryRouter>{ui}</MemoryRouter>
        </QueryClientProvider>
      </ConsolePreferencesProvider>,
    ),
  };
}

describe("SkybotScheduleProposalCard & live modal trigger", () => {
  afterEach(cleanup);

  beforeEach(() => {
    vi.mocked(skybotScheduleCreate).mockReset().mockResolvedValue({ code: "ok", info: "", data: savedSchedule });
    vi.mocked(skybotScheduleUpdate).mockReset().mockResolvedValue({ code: "ok", info: "", data: savedSchedule });
    vi.mocked(skybotScheduleRunNow).mockReset().mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        id: "run-1",
        scheduleId: savedSchedule.id,
        userId: "u1",
        workspaceId: "ws1",
        generation: 1,
        idempotencyKey: "k",
        scheduledFor: "2026-12-02T00:00:00Z",
        collapsedCount: 0,
        status: "running",
        startedAt: "2026-12-02T00:00:01Z",
        outcome: "none",
        triageState: "none",
      },
    });
    vi.mocked(skybotScheduleList).mockReset().mockResolvedValue({ code: "ok", info: "", data: { items: [savedSchedule] } });
    vi.mocked(completeChatActionForm).mockReset().mockResolvedValue(
      makeProposal({
        status: "applied",
        revision: 2,
        result: { resourceKind: "skybot_schedule", resourceId: savedSchedule.id, link: `/w/ws1/skybot/schedules?schedule=${savedSchedule.id}` },
      }),
    );
  });

  it("does NOT auto-open modal on initial page reload, but opens prefilled Codex dialog on review and completes receipt", async () => {
    const user = userEvent.setup();
    const onCompleted = vi.fn();
    renderHarness(<Harness proposals={[makeProposal()]} onCompleted={onCompleted} />);

    expect(screen.getByText("发布巡检")).toBeTruthy();
    expect(screen.getByText("待确认创建")).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();

    await user.click(screen.getByRole("button", { name: "核对并保存" }));
    const dialog = await screen.findByRole("dialog", { name: "新建定时任务" });
    expect(within(dialog).getByLabelText<HTMLInputElement>("名称").value).toBe("发布巡检");
    expect(within(dialog).getByLabelText<HTMLTextAreaElement>("执行指令").value).toBe("检查昨晚失败的构建和待审 PR");
    // 时区等高级字段默认折叠在高级设置中
    expect(within(dialog).queryByLabelText("时区")).toBeNull();

    await user.click(within(dialog).getByRole("button", { name: "创建" }));

    await waitFor(() =>
      expect(skybotScheduleCreate).toHaveBeenCalledWith(
        "ws1",
        expect.objectContaining({
          name: "发布巡检",
          cronExpr: "0 10 * * 1-5",
          timezone: "Asia/Singapore",
          sessionMode: "thread",
          conversationId: "conv-1",
        }),
      ),
    );
    await waitFor(() =>
      expect(completeChatActionForm).toHaveBeenCalledWith(
        "ws1",
        "agent-proposal-sched-1",
        1,
        "skybot-schedule-proposal:agent-proposal-sched-1:v1",
        expect.objectContaining({ resourceKind: "skybot_schedule", resourceId: savedSchedule.id }),
        undefined,
      ),
    );
    expect(onCompleted).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("auto-opens prefilled dialog once when a brand-new live pending proposal arrives, and closing preserves pending card", async () => {
    const user = userEvent.setup();
    const proposal = makeProposal();
    const view = renderHarness(<Harness proposals={[]} />);
    expect(screen.queryByRole("dialog")).toBeNull();

    view.rerender(
      <ConsolePreferencesProvider>
        <QueryClientProvider client={view.client}>
          <MemoryRouter>
            <Harness proposals={[proposal]} liveProposalIds={new Set([proposal.id])} />
          </MemoryRouter>
        </QueryClientProvider>
      </ConsolePreferencesProvider>,
    );

    const dialog = await screen.findByRole("dialog", { name: "新建定时任务" });
    expect(within(dialog).getByLabelText<HTMLInputElement>("名称").value).toBe("发布巡检");

    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    // 关闭弹窗后草稿卡片保持待确认，且不会再次自动弹出
    expect(screen.getByText("待确认创建")).toBeTruthy();
  });

  it("updates existing schedule on update proposal and retries receipt without duplicating save if receipt fails", async () => {
    const user = userEvent.setup();
    const updateProposal = makeProposal({
      id: "agent-proposal-upd-1",
      summary: "更新定时任务「发布巡检」",
      payload: {
        workspaceId: "ws1",
        operation: "update",
        scheduleId: savedSchedule.id,
        name: "发布巡检 v2",
        prompt: "检查失败构建",
        scheduleKind: "recurring",
        cronExpr: "0 11 * * 1-5",
        timezone: "Asia/Singapore",
        sessionMode: "fresh",
      },
    });
    vi.mocked(completeChatActionForm)
      .mockRejectedValueOnce(new Error("transient network error"))
      .mockResolvedValueOnce({ ...updateProposal, status: "applied", revision: 2 });

    renderHarness(<Harness proposals={[updateProposal]} liveProposalIds={new Set([updateProposal.id])} />);
    const dialog = await screen.findByRole("dialog", { name: "编辑定时任务" });
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));

    await waitFor(() => expect(skybotScheduleUpdate).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledTimes(1));

    // 关闭失败的弹窗后，卡片展示「重试确认回执」，点击重试只重发回执、绝不重复调用 update
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    await user.click(await screen.findByRole("button", { name: "重试确认回执" }));
    await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledTimes(2));
    expect(skybotScheduleUpdate).toHaveBeenCalledTimes(1);
  });
});
