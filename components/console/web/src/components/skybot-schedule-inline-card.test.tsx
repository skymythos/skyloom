// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { SkybotSchedule } from "../api/generated/models";
import { skybotScheduleUpdate } from "../api/generated/skybot-schedules/skybot-schedules";
import { stripScheduledPromptEnvelope } from "../lib/skybot-schedule-cadence";
import type { ChatConversationEvent } from "../lib/types";
import { ConsolePreferencesProvider } from "./console-preferences";
import { extractSkybotScheduleEvents, SkybotScheduleInlineCard, SkybotScheduleTurnCards } from "./skybot-schedule-inline-card";

vi.mock("../api/generated/skybot-schedules/skybot-schedules", () => ({
  skybotScheduleUpdate: vi.fn(),
}));

const scheduleFixture: SkybotSchedule = {
  id: "sched-card-1",
  userId: "u1",
  workspaceId: "ws1",
  name: "每日巡检",
  scheduleKind: "recurring",
  status: "active",
  cronExpr: "0 9 * * 1-5",
  timezone: "Asia/Shanghai",
  prompt: "检查仓库状态",
  sessionMode: "thread",
  conversationId: "conv-1",
  autoArchive: false,
  actionMode: "automatic",
  enabled: true,
  generation: 1,
  graceSeconds: 300,
  retentionKeepRuns: 3,
  captureMemory: false,
  unreadCount: 0,
  createdAt: "2026-12-01T00:00:00Z",
  updatedAt: "2026-12-01T00:00:00Z",
};

describe("SkybotScheduleInlineCard", () => {
  afterEach(cleanup);

  beforeEach(() => {
    vi.mocked(skybotScheduleUpdate).mockReset().mockResolvedValue({
      code: "ok",
      info: "",
      data: { ...scheduleFixture, enabled: false },
    });
  });

  it("extracts cards strictly from durable skybot.schedule.updated platform events and ignores ACP/message JSON", () => {
    const events: ChatConversationEvent[] = [
      {
        cursor: 1,
        turnId: "t1",
        sequence: 1,
        type: "agent.acp",
        occurredAt: "2026-12-01T00:00:00Z",
        data: { kind: "tool_call_update", content: JSON.stringify({ action: "create", schedule: scheduleFixture }) },
      },
      {
        cursor: 2,
        turnId: "t1",
        sequence: 2,
        type: "message.updated",
        occurredAt: "2026-12-01T00:00:01Z",
        data: { text: JSON.stringify({ action: "create", schedule: scheduleFixture }) },
      },
      {
        cursor: 3,
        turnId: "t1",
        sequence: 3,
        type: "skybot.schedule.updated",
        occurredAt: "2026-12-01T00:00:02Z",
        data: { action: "create", schedule: scheduleFixture },
      },
      {
        cursor: 4,
        turnId: "t1",
        sequence: 4,
        type: "skybot.schedule.updated",
        occurredAt: "2026-12-01T00:00:03Z",
        data: { action: "pause", schedule: { ...scheduleFixture, enabled: false } },
      },
      {
        cursor: 5,
        turnId: "t2",
        sequence: 1,
        type: "skybot.schedule.updated",
        occurredAt: "2026-12-01T00:00:04Z",
        data: { action: "create", schedule: { ...scheduleFixture, id: "sched-other" } },
      },
    ];
    const cards = extractSkybotScheduleEvents(events, "t1");
    expect(cards).toHaveLength(1);
    expect(cards[0]?.payload.action).toBe("pause");
    expect(cards[0]?.payload.schedule?.enabled).toBe(false);
  });

  it("renders durable turn cards and updates cached schedule list immediately on pause/resume", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData(["skybot-schedules", "ws1"], [scheduleFixture]);
    const events: ChatConversationEvent[] = [
      {
        cursor: 1,
        turnId: "t1",
        sequence: 1,
        type: "skybot.schedule.updated",
        occurredAt: "2026-12-01T00:00:02Z",
        data: { action: "create", schedule: scheduleFixture },
      },
    ];
    render(
      <ConsolePreferencesProvider>
        <QueryClientProvider client={client}>
          <MemoryRouter>
            <SkybotScheduleTurnCards events={events} turnId="t1" workspaceId="ws1" />
          </MemoryRouter>
        </QueryClientProvider>
      </ConsolePreferencesProvider>,
    );

    const user = userEvent.setup();
    expect(screen.getByText("每日巡检")).toBeTruthy();
    expect(screen.getByText(/工作日 09:00/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "查看" }).getAttribute("href")).toBe("/w/ws1/skybot/schedules?schedule=sched-card-1");

    await user.click(screen.getByRole("button", { name: "暂停" }));
    await waitFor(() => expect(skybotScheduleUpdate).toHaveBeenCalledWith("ws1", "sched-card-1", expect.objectContaining({ enabled: false })));
    expect(await screen.findByRole("button", { name: "恢复" })).toBeTruthy();
  });

  it("exports standalone SkybotScheduleInlineCard for direct reuse and renders report summary cards", () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <ConsolePreferencesProvider>
        <QueryClientProvider client={client}>
          <MemoryRouter>
            <SkybotScheduleInlineCard workspaceId="ws1" payload={{ action: "create", schedule: scheduleFixture }} />
            <SkybotScheduleInlineCard
              workspaceId="ws1"
              payload={{
                action: "report",
                schedule: scheduleFixture,
                run: {
                  id: "run-r1",
                  scheduleId: scheduleFixture.id,
                  userId: "u1",
                  workspaceId: "ws1",
                  generation: 1,
                  idempotencyKey: "k-r1",
                  scheduledFor: "2026-12-02T01:00:00Z",
                  collapsedCount: 0,
                  status: "completed",
                  outcome: "finding",
                  triageState: "pending_review",
                  startedAt: "2026-12-02T01:00:02Z",
                  inboxTitle: "发现 1 个失败流水线",
                  inboxSummary: "release-main 构建失败，请查看日志。",
                },
              }}
            />
          </MemoryRouter>
        </QueryClientProvider>
      </ConsolePreferencesProvider>,
    );
    expect(screen.getByText("已创建")).toBeTruthy();
    expect(screen.getByText("有新结果")).toBeTruthy();
    expect(screen.getByText("发现 1 个失败流水线")).toBeTruthy();
    expect(screen.getByText("release-main 构建失败，请查看日志。")).toBeTruthy();
  });

  it("strips both trailing and legacy leading schedule envelope tags for clean thread display", () => {
    const trailing = stripScheduledPromptEnvelope(
      "定时任务「每日巡检」自动触发。完成后可调用 skybot_schedule_report__v1 上报结果。\n\n巡检服务健康状态。\n\n<schedule_id>skybot-sched-1</schedule_id>\n<schedule_run_id>skybot-srun-1</schedule_run_id>",
    );
    expect(trailing).toEqual({
      isScheduled: true,
      scheduleId: "skybot-sched-1",
      runId: "skybot-srun-1",
      body: "巡检服务健康状态。",
    });
    const legacy = stripScheduledPromptEnvelope(
      "<schedule_id>skybot-sched-2</schedule_id>\n<schedule_run_id>skybot-srun-2</schedule_run_id>\n定时任务自动触发。完成后请调用 skybot_schedule_report__v1。\n\n旧版任务正文。",
    );
    expect(legacy).toEqual({
      isScheduled: true,
      scheduleId: "skybot-sched-2",
      runId: "skybot-srun-2",
      body: "旧版任务正文。",
    });
  });
});
