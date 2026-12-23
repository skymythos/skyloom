// 定时触发与 Cron 表达式的双向转换和 Cron 检查。内核保存 5 段 Cron 和 IANA 时区。
// 检查规则与 Control Plane 的 flowschedule 解析器相同；触发时间由服务端计算，见 FusionAgentsApi.previewSchedule。
import type { ScheduleFrequency, ScheduleTrigger } from "./contract";

export type { ScheduleTrigger } from "./contract";

/** 5 段 Cron 的字段，按顺序。 */
const CRON_FIELDS = ["minute", "hour", "day", "month", "weekday"] as const;
export type CronField = (typeof CRON_FIELDS)[number];
/** Cron 的问题：段数不是 5（或有制表符、换行），或某一段无效。 */
export type CronIssue = { kind: "fields" } | { kind: "field"; field: CronField };

/** 每一段的取值范围，含两端。 */
const BOUNDS: Record<CronField, [number, number]> = { minute: [0, 59], hour: [0, 23], day: [1, 31], month: [1, 12], weekday: [0, 6] };
/** 与 Go 的 strconv.Atoi 相同：可以带正负号。 */
const INTEGER = /^[+-]?\d+$/;
const NUMBER = /^\d{1,2}$/;
const DEFAULT_TIME = "09:00";

/** 浏览器所在的时区。新的定时按这个时区解释时间。 */
export function browserTimeZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
}

/** 新的定时：每天 09:00，时区默认取浏览器时区。 */
export function newSchedule(timezone: string = browserTimeZone()): ScheduleTrigger {
  return { kind: "schedule", frequency: "daily", minute: 0, time: DEFAULT_TIME, days: [1], cron: "0 9 * * *", timezone };
}

function weekdayField(trigger: Pick<ScheduleTrigger, "frequency" | "days">): string {
  if (trigger.frequency === "daily") return "*";
  if (trigger.frequency === "weekdays") return "1-5";
  return [...new Set(trigger.days)].sort((a, b) => a - b).join(",");
}

/** 定时转换为 Cron。custom 返回 Cron 原文（去掉两端空白）。 */
export function scheduleToCron(trigger: Pick<ScheduleTrigger, "frequency" | "minute" | "time" | "days" | "cron">): string {
  if (trigger.frequency === "custom") return trigger.cron.trim();
  if (trigger.frequency === "minute") return "* * * * *";
  if (trigger.frequency === "hourly") return `${trigger.minute} * * * *`;
  const [hour, minute] = trigger.time.split(":").map(Number);
  return `${minute} ${hour} * * ${weekdayField(trigger)}`;
}

function clock(hour: string, minute: string): string | null {
  if (!NUMBER.test(hour) || !NUMBER.test(minute) || Number(hour) > 23 || Number(minute) > 59) return null;
  return `${hour.padStart(2, "0")}:${minute.padStart(2, "0")}`;
}

type Preset = Partial<Pick<ScheduleTrigger, "minute" | "time" | "days">> & { frequency: ScheduleFrequency };

function everyHour(minute: string): Preset | null {
  if (minute === "*") return { frequency: "minute" };
  return NUMBER.test(minute) && Number(minute) <= 59 ? { frequency: "hourly", minute: Number(minute) } : null;
}

/** 按 Cron 的字段猜测频率。结果还要再生成一次 Cron 比较，见 cronToSchedule。 */
function presetOf([minute, hour, day, month, weekday]: string[]): Preset | null {
  if (day !== "*" || month !== "*") return null;
  if (hour === "*") return weekday === "*" ? everyHour(minute) : null;
  const time = clock(hour, minute);
  if (!time) return null;
  if (weekday === "*") return { frequency: "daily", time };
  if (weekday === "1-5") return { frequency: "weekdays", time };
  return { frequency: "weekly", time, days: weekday.split(",").map(Number) };
}

/**
 * Cron 转换为定时。只有重新生成的 Cron 与原文相同时才使用频率，否则是 custom，保留原文。
 * 所以保存时不会改写界面不能表示的 Cron。timezone 为空时是 UTC，与 CronJob 相同。
 */
export function cronToSchedule(cron: string, timezone: string): ScheduleTrigger {
  const base = newSchedule(timezone || "UTC");
  const fields = cron.trim().split(/\s+/);
  const preset = fields.length === 5 ? presetOf(fields) : null;
  const candidate = preset && { ...base, ...preset };
  if (candidate && scheduleToCron(candidate) === fields.join(" ")) return { ...candidate, cron: fields.join(" ") };
  return { ...base, frequency: "custom", cron };
}

function integer(text: string): number | null {
  return INTEGER.test(text) ? Number(text) : null;
}

/** 不带步长的一项：*、?、a-b 或单个值。带步长的单个值 a/n 从 a 到最大值。第三项表示是否为 *。 */
function termSpan(body: string, [low, high]: [number, number], stepped: boolean): [number, number, boolean] | null {
  const inBounds = (value: number | null): value is number => value !== null && value >= low && value <= high;
  if (body === "*" || body === "?") return [low, high, true];
  const dash = body.indexOf("-");
  if (dash >= 0) {
    const start = integer(body.slice(0, dash));
    const end = integer(body.slice(dash + 1));
    return inBounds(start) && inBounds(end) && start <= end ? [start, end, false] : null;
  }
  const value = integer(body);
  if (!inBounds(value)) return null;
  return [value, stepped ? high : value, false];
}

/** 一项的取值，以及它是否为 *（以 * 或 ? 开头，没有大于 1 的步长）。无效时返回 null。 */
function termValues(term: string, bounds: [number, number]): { values: number[]; star: boolean } | null {
  const slash = term.indexOf("/");
  const step = slash >= 0 ? integer(term.slice(slash + 1)) : 1;
  if (step === null || step < 1 || step > bounds[1] - bounds[0] + 1) return null;
  const span = termSpan(slash >= 0 ? term.slice(0, slash) : term, bounds, slash >= 0);
  if (!span) return null;
  const values: number[] = [];
  for (let value = span[0]; value <= span[1]; value += step) values.push(value);
  return { values, star: span[2] && step === 1 };
}

/** 编译后的 Cron：每一段的取值，以及两个日期段是否为 *。 */
export interface CronSpec {
  values: Record<CronField, Set<number>>;
  dayStar: boolean;
  weekdayStar: boolean;
}

function fieldValues(text: string, field: CronField): { values: Set<number>; star: boolean } | null {
  const values = new Set<number>();
  let star = false;
  for (const term of text.split(",")) {
    const parsed = termValues(term, BOUNDS[field]);
    if (!parsed) return null;
    parsed.values.forEach((value) => values.add(value));
    star ||= parsed.star;
  }
  return { values, star };
}

/** 按服务端的规则编译 Cron：只接受数字的 5 段语法，不接受名称、@ 宏和 L、W、#。 */
export function compileCron(cron: string): CronSpec | CronIssue {
  const texts = cron.trim().split(/\s+/);
  if (texts.length !== 5 || /[\t\n\r]/.test(cron)) return { kind: "fields" };
  const values = {} as Record<CronField, Set<number>>;
  const stars = {} as Record<CronField, boolean>;
  for (const [index, field] of CRON_FIELDS.entries()) {
    const parsed = fieldValues(texts[index], field);
    if (!parsed) return { kind: "field", field };
    values[field] = parsed.values;
    stars[field] = parsed.star;
  }
  return { values, dayStar: stars.day, weekdayStar: stars.weekday };
}

/** Cron 的问题。没有问题返回 null。 */
export function cronIssue(cron: string): CronIssue | null {
  const compiled = compileCron(cron);
  return "kind" in compiled ? compiled : null;
}
