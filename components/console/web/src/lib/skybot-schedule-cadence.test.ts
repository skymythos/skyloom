import { describe, expect, it } from "vitest";
import { translate } from "./i18n";
import {
  compileCadenceDraft,
  createCadenceDraft,
  formatScheduleCadence,
  groupRunsByDay,
  stripScheduledPromptEnvelope,
} from "./skybot-schedule-cadence";
import type { SkybotSchedule, SkybotScheduleRun } from "../api/generated/models";

const t = (key: Parameters<typeof translate>[1], values?: Parameters<typeof translate>[2]) => translate("zh-CN", key, values);

describe("skybot-schedule-cadence", () => {
  it("compiles visual presets into valid Cron or one-time inputs and round-trips", () => {
    const weekdays = compileCadenceDraft(createCadenceDraft(undefined, { preset: "weekdays", time: "09:30" }));
    expect(weekdays.scheduleKind).toBe("recurring");
    expect(weekdays.cronExpr).toBe("30 9 * * 1-5");

    const weekly = compileCadenceDraft(createCadenceDraft(undefined, { preset: "weekly", time: "17:00", weekdays: [5, 1] }));
    expect(weekly.cronExpr).toBe("0 17 * * 1,5");

    const interval = compileCadenceDraft(createCadenceDraft(undefined, { preset: "interval", intervalValue: 4, intervalUnit: "hour" }));
    expect(interval.cronExpr).toBe("0 */4 * * *");

    const once = compileCadenceDraft(createCadenceDraft(undefined, { preset: "once", runAtLocal: "2026-12-10T09:00" }));
    expect(once.scheduleKind).toBe("once");
    expect(once.runAt).toBeTruthy();

    const parsed = createCadenceDraft({
      scheduleKind: "recurring",
      cronExpr: "0 17 * * 1,5",
      timezone: "Asia/Shanghai",
    } as SkybotSchedule);
    expect(parsed.preset).toBe("weekly");
    expect(parsed.weekdays).toEqual([1, 5]);
    expect(parsed.time).toBe("17:00");
  });

  it("formats human-readable cadence labels", () => {
    expect(formatScheduleCadence({ scheduleKind: "recurring", cronExpr: "0 9 * * 1-5", timezone: "Asia/Shanghai" }, t, "zh-CN")).toBe("工作日 09:00");
    expect(formatScheduleCadence({ scheduleKind: "recurring", cronExpr: "0 */2 * * *", timezone: "Asia/Shanghai" }, t, "zh-CN")).toBe("每 2 小时");
  });

  it("groups runs into today, yesterday, week, and earlier buckets", () => {
    const now = new Date("2026-12-02T12:00:00Z");
    const mk = (id: string, iso: string): SkybotScheduleRun => ({
      id,
      scheduleId: "s1",
      userId: "u1",
      workspaceId: "ws1",
      generation: 1,
      idempotencyKey: id,
      scheduledFor: iso,
      collapsedCount: 0,
      status: "completed",
      outcome: "finding",
      triageState: "pending_review",
      startedAt: iso,
    });
    const groups = groupRunsByDay([
      mk("r1", "2026-12-02T09:00:00Z"),
      mk("r2", "2026-12-01T09:00:00Z"),
      mk("r3", "2026-11-28T09:00:00Z"),
      mk("r4", "2026-11-10T09:00:00Z"),
    ], now);
    expect(groups.map((g) => g.key)).toEqual(["today", "yesterday", "week", "earlier"]);
  });

  it("strips internal XML schedule envelope from scheduled prompts", () => {
    const raw = "<schedule_id>sched-1</schedule_id>\n<schedule_run_id>run-9</schedule_run_id>\n本轮由定时任务「晨报」自动触发。完成后可调用 skybot_schedule_report__v1 上报结果。\n\n汇总今日待审 PR";
    const parsed = stripScheduledPromptEnvelope(raw);
    expect(parsed.isScheduled).toBe(true);
    expect(parsed.scheduleId).toBe("sched-1");
    expect(parsed.runId).toBe("run-9");
    expect(parsed.body).toBe("汇总今日待审 PR");

    const plain = stripScheduledPromptEnvelope("普通用户提问");
    expect(plain.isScheduled).toBe(false);
    expect(plain.body).toBe("普通用户提问");
  });
});
