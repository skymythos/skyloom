// 示例数据的定时预览：逐分钟查找，只查 8 天。正式实现由服务端计算，见 HttpFusionAgentsApi.previewSchedule。
import { compileCron, type CronSpec } from "../schedule";

const MINUTE_MS = 60_000;
const SEARCH_MINUTES = 8 * 24 * 60;
const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

/** 某一时刻在时区中的分、时、日、月和星期。 */
function wallClock(format: Intl.DateTimeFormat, at: Date) {
  const parts = Object.fromEntries(format.formatToParts(at).map((p) => [p.type, p.value]));
  return { minute: Number(parts.minute), hour: Number(parts.hour) % 24, day: Number(parts.day), month: Number(parts.month), weekday: WEEKDAYS.indexOf(parts.weekday) };
}

function matches(spec: CronSpec, clock: ReturnType<typeof wallClock>): boolean {
  const { values } = spec;
  const day = values.day.has(clock.day);
  const weekday = values.weekday.has(clock.weekday);
  const dayMatches = spec.dayStar || spec.weekdayStar ? day && weekday : day || weekday;
  return dayMatches && values.minute.has(clock.minute) && values.hour.has(clock.hour) && values.month.has(clock.month);
}

/** 晚于 now 的前 count 次触发时间。Cron 无效或 8 天内不触发时结果较短。 */
export function mockScheduleRuns(cron: string, timezone: string, now: Date, count = 5): string[] {
  const spec = compileCron(cron);
  if ("kind" in spec) return [];
  const format = new Intl.DateTimeFormat("en-US", { timeZone: timezone || "UTC", hourCycle: "h23", minute: "numeric", hour: "numeric", day: "numeric", month: "numeric", weekday: "short" });
  const runs: string[] = [];
  let at = Math.floor(now.getTime() / MINUTE_MS) * MINUTE_MS;
  for (let i = 0; i < SEARCH_MINUTES && runs.length < count; i += 1) {
    at += MINUTE_MS;
    if (matches(spec, wallClock(format, new Date(at)))) runs.push(new Date(at).toISOString());
  }
  return runs;
}
