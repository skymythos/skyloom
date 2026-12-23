import { describe, expect, it } from "vitest";
import type { ScheduleTrigger } from "./contract";
import { browserTimeZone, compileCron, cronIssue, cronToSchedule, newSchedule, scheduleToCron } from "./schedule";

const zone = "Asia/Shanghai";
const preset = (patch: Partial<ScheduleTrigger>): ScheduleTrigger => ({ ...newSchedule(zone), ...patch });

/** 每种频率与它生成的 Cron。从 Cron 读回时得到同一个定时。 */
const presets: [ScheduleTrigger, string][] = [
  [preset({ frequency: "minute" }), "* * * * *"],
  [preset({ frequency: "hourly", minute: 0 }), "0 * * * *"],
  [preset({ frequency: "hourly", minute: 45 }), "45 * * * *"],
  [preset({ frequency: "daily", time: "09:00" }), "0 9 * * *"],
  [preset({ frequency: "weekdays", time: "07:30" }), "30 7 * * 1-5"],
  [preset({ frequency: "weekly", time: "18:05", days: [5] }), "5 18 * * 5"],
  [preset({ frequency: "weekly", time: "00:00", days: [0, 1, 3] }), "0 0 * * 0,1,3"],
];

describe("schedule and cron", () => {
  it.each(presets)("converts %j both ways", (trigger, cron) => {
    expect(scheduleToCron(trigger)).toBe(cron);
    const read = cronToSchedule(cron, zone);
    expect(read).toMatchObject({ frequency: trigger.frequency, timezone: zone, cron });
    expect(scheduleToCron(read)).toBe(cron);
    if (trigger.frequency === "hourly") expect(read.minute).toBe(trigger.minute);
    if (trigger.frequency !== "minute" && trigger.frequency !== "hourly") expect(read.time).toBe(trigger.time);
    if (trigger.frequency === "weekly") expect(read.days).toEqual(trigger.days);
  });

  it("sorts and removes duplicate weekdays", () => {
    expect(scheduleToCron(preset({ frequency: "weekly", time: "09:00", days: [5, 1, 5] }))).toBe("0 9 * * 1,5");
  });

  it("keeps a cron that no preset writes the same way as custom, with the original text", () => {
    for (const cron of ["*/5 * * * *", "0 9 1 * *", "0 9 * 2 *", "00 09 * * *", "0 9 * * 5,1", "0 9 * * 1,1", "0 9-17 * * 1-5", "0 0 30 2 *", "0 9 * * MON", "nonsense", ""]) {
      const read = cronToSchedule(cron, zone);
      expect(read).toMatchObject({ frequency: "custom", cron, timezone: zone });
      expect(scheduleToCron(read)).toBe(cron.trim());
    }
  });

  it("normalizes spaces of a preset cron", () => {
    expect(cronToSchedule("  0  9 * *   1-5 ", zone)).toMatchObject({ frequency: "weekdays", time: "09:00", cron: "0 9 * * 1-5" });
  });

  it("reads an empty timezone as UTC, like the CronJob", () => {
    expect(cronToSchedule("0 9 * * *", "").timezone).toBe("UTC");
  });

  it("starts a new schedule in the browser timezone", () => {
    expect(browserTimeZone()).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone);
    expect(newSchedule()).toMatchObject({ frequency: "daily", time: "09:00", timezone: browserTimeZone() });
  });
});

describe("cronIssue follows the control-plane parser", () => {
  it("accepts the numeric five-field syntax", () => {
    for (const cron of ["* * * * *", "0 9 * * 1-5", "*/5 * * * *", "0 0,12 1,15 * *", "30 9 * * ?", "0 8-18/2 * * *", "0 0 29 2 *", "5/20 * * * *", "+5 * * * *", "? ? ? ? ?"]) {
      expect(cronIssue(cron), cron).toBeNull();
    }
  });

  it("refuses what the parser refuses and names the field", () => {
    const fields = { kind: "fields" };
    const field = (name: string) => ({ kind: "field", field: name });
    const cases: [string, object][] = [
      ["", fields], ["* * * *", fields], ["* * * * * *", fields], ["@daily", fields], ["0 9 * *\t*", fields],
      ["0 9 * * MON", field("weekday")], ["0 9 * JAN *", field("month")], ["60 * * * *", field("minute")], ["* 24 * * *", field("hour")],
      ["0 0 0 * *", field("day")], ["0 0 * 13 *", field("month")], ["* * * * 7", field("weekday")], ["0 9 * * 1-0", field("weekday")],
      ["*/0 * * * *", field("minute")], ["0-/2 * * * *", field("minute")], ["a * * * *", field("minute")], ["0 9 * * L", field("weekday")],
      ["0 9 1W * *", field("day")], ["*/61 * * * *", field("minute")], ["-1 * * * *", field("minute")], ["1, * * * *", field("minute")],
    ];
    for (const [cron, issue] of cases) expect(cronIssue(cron), cron).toEqual(issue);
  });

  it("expands steps, ranges and lists like robfig/cron", () => {
    const spec = compileCron("5/20 8-12/2 */2 1,6 1-5");
    if ("kind" in spec) throw new Error("expected a valid cron");
    expect([...spec.values.minute]).toEqual([5, 25, 45]);
    expect([...spec.values.hour]).toEqual([8, 10, 12]);
    expect(spec.values.day.has(31)).toBe(true);
    expect([...spec.values.month]).toEqual([1, 6]);
    expect([...spec.values.weekday]).toEqual([1, 2, 3, 4, 5]);
    // 带大于 1 的步长时不算 *，两个日期段受限时任一匹配即可。
    expect(spec).toMatchObject({ dayStar: false, weekdayStar: false });
    expect(compileCron("0 9 */1 * ?")).toMatchObject({ dayStar: true, weekdayStar: true });
  });
});
