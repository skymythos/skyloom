import type { SkybotSchedule, SkybotScheduleInput, SkybotScheduleRun } from "../api/generated/models";
import type { Translator } from "./i18n";

type CadencePreset = "weekdays" | "daily" | "weekly" | "interval" | "monthly" | "once" | "custom";
export type IntervalUnit = "minute" | "hour";

export interface ScheduleCadenceDraft {
  preset: CadencePreset;
  time: string;
  weekdays: number[];
  intervalValue: number;
  intervalUnit: IntervalUnit;
  dayOfMonth: number;
  runAtLocal: string;
  untilAtDate: string;
  customCron: string;
  timezone: string;
}

export interface CompiledScheduleCadence {
  scheduleKind: "once" | "recurring";
  cronExpr?: string;
  runAt?: string;
  untilAt?: string;
  scheduleSpec: Record<string, unknown>;
}

export interface ScheduleSuggestionPreset {
  id: "daily" | "weekly" | "monitor" | "ci_triage" | "deps_audit" | "docs_drift";
  titleKey:
    | "skybot.schedules.suggestionDailyTitle"
    | "skybot.schedules.suggestionWeeklyTitle"
    | "skybot.schedules.suggestionMonitorTitle"
    | "skybot.schedules.suggestionCiTriageTitle"
    | "skybot.schedules.suggestionDepsAuditTitle"
    | "skybot.schedules.suggestionDocsDriftTitle";
  descKey:
    | "skybot.schedules.suggestionDailyDesc"
    | "skybot.schedules.suggestionWeeklyDesc"
    | "skybot.schedules.suggestionMonitorDesc"
    | "skybot.schedules.suggestionCiTriageDesc"
    | "skybot.schedules.suggestionDepsAuditDesc"
    | "skybot.schedules.suggestionDocsDriftDesc";
  promptKey:
    | "skybot.schedules.suggestionDailyPrompt"
    | "skybot.schedules.suggestionWeeklyPrompt"
    | "skybot.schedules.suggestionMonitorPrompt"
    | "skybot.schedules.suggestionCiTriagePrompt"
    | "skybot.schedules.suggestionDepsAuditPrompt"
    | "skybot.schedules.suggestionDocsDriftPrompt";
  cadence: Partial<ScheduleCadenceDraft>;
  sessionMode: "fresh" | "thread";
  autoArchive: boolean;
}

export const SCHEDULE_SUGGESTIONS: readonly ScheduleSuggestionPreset[] = [
  {
    id: "daily",
    titleKey: "skybot.schedules.suggestionDailyTitle",
    descKey: "skybot.schedules.suggestionDailyDesc",
    promptKey: "skybot.schedules.suggestionDailyPrompt",
    cadence: { preset: "weekdays", time: "09:00", weekdays: [1, 2, 3, 4, 5] },
    sessionMode: "fresh",
    autoArchive: true,
  },
  {
    id: "ci_triage",
    titleKey: "skybot.schedules.suggestionCiTriageTitle",
    descKey: "skybot.schedules.suggestionCiTriageDesc",
    promptKey: "skybot.schedules.suggestionCiTriagePrompt",
    cadence: { preset: "weekdays", time: "09:30", weekdays: [1, 2, 3, 4, 5] },
    sessionMode: "fresh",
    autoArchive: true,
  },
  {
    id: "monitor",
    titleKey: "skybot.schedules.suggestionMonitorTitle",
    descKey: "skybot.schedules.suggestionMonitorDesc",
    promptKey: "skybot.schedules.suggestionMonitorPrompt",
    cadence: { preset: "interval", intervalValue: 2, intervalUnit: "hour" },
    sessionMode: "thread",
    autoArchive: true,
  },
  {
    id: "deps_audit",
    titleKey: "skybot.schedules.suggestionDepsAuditTitle",
    descKey: "skybot.schedules.suggestionDepsAuditDesc",
    promptKey: "skybot.schedules.suggestionDepsAuditPrompt",
    cadence: { preset: "weekly", time: "10:00", weekdays: [1] },
    sessionMode: "fresh",
    autoArchive: true,
  },
  {
    id: "docs_drift",
    titleKey: "skybot.schedules.suggestionDocsDriftTitle",
    descKey: "skybot.schedules.suggestionDocsDriftDesc",
    promptKey: "skybot.schedules.suggestionDocsDriftPrompt",
    cadence: { preset: "weekly", time: "16:00", weekdays: [3] },
    sessionMode: "fresh",
    autoArchive: true,
  },
  {
    id: "weekly",
    titleKey: "skybot.schedules.suggestionWeeklyTitle",
    descKey: "skybot.schedules.suggestionWeeklyDesc",
    promptKey: "skybot.schedules.suggestionWeeklyPrompt",
    cadence: { preset: "weekly", time: "17:30", weekdays: [5] },
    sessionMode: "fresh",
    autoArchive: false,
  },
];

export const WEEKDAY_ORDER = [1, 2, 3, 4, 5, 6, 0] as const;

const WEEKDAY_LABEL_KEY = {
  1: "skybot.schedules.weekdayMon",
  2: "skybot.schedules.weekdayTue",
  3: "skybot.schedules.weekdayWed",
  4: "skybot.schedules.weekdayThu",
  5: "skybot.schedules.weekdayFri",
  6: "skybot.schedules.weekdaySat",
  0: "skybot.schedules.weekdaySun",
} as const;

function defaultBrowserTimezone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

function pad2(value: number): string {
  return String(Math.max(0, Math.floor(value))).padStart(2, "0");
}

function parseTimeHHMM(raw: string): { hour: number; minute: number } {
  const [hStr = "9", mStr = "0"] = raw.split(":");
  const hour = Math.min(23, Math.max(0, Number.parseInt(hStr, 10) || 0));
  const minute = Math.min(59, Math.max(0, Number.parseInt(mStr, 10) || 0));
  return { hour, minute };
}

function toLocalDateTimeInput(iso?: string): string {
  const date = iso ? new Date(iso) : new Date(Date.now() + 3_600_000);
  if (Number.isNaN(date.getTime())) return "";
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}T${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
}

function toLocalDateInput(iso?: string): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}`;
}

function parseCronToVisual(cron?: string): Partial<ScheduleCadenceDraft> {
  const trimmed = (cron ?? "").trim();
  const parts = trimmed.split(/\s+/);
  if (parts.length !== 5) return { preset: "custom", customCron: trimmed };
  const [minPart = "", hourPart = "", domPart = "", monPart = "", dowPart = ""] = parts;
  if (monPart !== "*") return { preset: "custom", customCron: trimmed };

  const everyMin = /^\*\/(\d+)$/.exec(minPart);
  if (everyMin && hourPart === "*" && domPart === "*" && dowPart === "*") {
    return { preset: "interval", intervalValue: Number(everyMin[1]), intervalUnit: "minute" };
  }
  const everyHour = /^\*\/(\d+)$/.exec(hourPart);
  if (minPart === "0" && everyHour && domPart === "*" && dowPart === "*") {
    return { preset: "interval", intervalValue: Number(everyHour[1]), intervalUnit: "hour" };
  }
  if (/^\d+$/.test(minPart) && /^\d+$/.test(hourPart)) {
    const time = `${pad2(Number(hourPart))}:${pad2(Number(minPart))}`;
    if (domPart === "*" && dowPart === "*") return { preset: "daily", time, weekdays: [1, 2, 3, 4, 5, 6, 0] };
    if (domPart === "*" && dowPart === "1-5") return { preset: "weekdays", time, weekdays: [1, 2, 3, 4, 5] };
    if (domPart === "*" && /^[0-7](,[0-7])*$/.test(dowPart)) {
      const days = Array.from(new Set(dowPart.split(",").map((d) => Number(d) % 7)));
      return { preset: "weekly", time, weekdays: days };
    }
    if (/^\d+$/.test(domPart) && dowPart === "*") {
      return { preset: "monthly", time, dayOfMonth: Math.min(28, Math.max(1, Number(domPart))) };
    }
  }
  return { preset: "custom", customCron: trimmed };
}

export function createCadenceDraft(
  initial?: Pick<SkybotSchedule, "scheduleKind" | "cronExpr" | "runAt" | "untilAt" | "timezone">,
  override?: Partial<ScheduleCadenceDraft>,
): ScheduleCadenceDraft {
  const base: ScheduleCadenceDraft = {
    preset: "weekdays",
    time: "09:00",
    weekdays: [1, 2, 3, 4, 5],
    intervalValue: 30,
    intervalUnit: "minute",
    dayOfMonth: 1,
    runAtLocal: toLocalDateTimeInput(),
    untilAtDate: "",
    customCron: "0 9 * * 1-5",
    timezone: defaultBrowserTimezone(),
  };
  if (initial) {
    base.timezone = initial.timezone || base.timezone;
    base.untilAtDate = toLocalDateInput(initial.untilAt);
    if (initial.scheduleKind === "once") {
      base.preset = "once";
      base.runAtLocal = toLocalDateTimeInput(initial.runAt);
    } else {
      Object.assign(base, parseCronToVisual(initial.cronExpr));
      base.customCron = initial.cronExpr ?? base.customCron;
    }
  }
  return { ...base, ...override };
}

export function compileCadenceDraft(draft: ScheduleCadenceDraft): CompiledScheduleCadence {
  const untilAt = draft.untilAtDate
    ? new Date(`${draft.untilAtDate}T23:59:59`).toISOString()
    : undefined;

  if (draft.preset === "once") {
    const parsed = new Date(draft.runAtLocal);
    return {
      scheduleKind: "once",
      runAt: Number.isNaN(parsed.getTime()) ? undefined : parsed.toISOString(),
      scheduleSpec: { preset: "once", runAtLocal: draft.runAtLocal },
    };
  }

  const { hour, minute } = parseTimeHHMM(draft.time);
  let cronExpr = draft.customCron.trim();
  if (draft.preset === "weekdays") {
    cronExpr = `${minute} ${hour} * * 1-5`;
  } else if (draft.preset === "daily") {
    cronExpr = `${minute} ${hour} * * *`;
  } else if (draft.preset === "weekly") {
    const sorted = WEEKDAY_ORDER.filter((d) => draft.weekdays.includes(d));
    const unique = sorted.length ? sorted : [1];
    if (unique.length === 7) {
      cronExpr = `${minute} ${hour} * * *`;
    } else if (unique.length === 5 && unique.every((d, i) => d === [1, 2, 3, 4, 5][i])) {
      cronExpr = `${minute} ${hour} * * 1-5`;
    } else {
      cronExpr = `${minute} ${hour} * * ${unique.join(",")}`;
    }
  } else if (draft.preset === "interval") {
    const step = Math.max(1, Math.floor(draft.intervalValue || 1));
    cronExpr = draft.intervalUnit === "hour" ? `0 */${Math.min(23, step)} * * *` : `*/${Math.min(59, step)} * * * *`;
  } else if (draft.preset === "monthly") {
    const day = Math.min(28, Math.max(1, Math.floor(draft.dayOfMonth || 1)));
    cronExpr = `${minute} ${hour} ${day} * *`;
  }

  return {
    scheduleKind: "recurring",
    cronExpr,
    ...(untilAt ? { untilAt } : {}),
    scheduleSpec: {
      preset: draft.preset,
      time: draft.time,
      weekdays: draft.weekdays,
      intervalValue: draft.intervalValue,
      intervalUnit: draft.intervalUnit,
      dayOfMonth: draft.dayOfMonth,
    },
  };
}

export function formatScheduleCadence(
  schedule: Pick<SkybotSchedule, "scheduleKind" | "cronExpr" | "runAt" | "timezone">,
  t: Translator,
  locale: string,
): string {
  if (schedule.scheduleKind === "once") {
    const formatted = schedule.runAt ? formatRelativeScheduleTime(schedule.runAt, new Date(), t, locale) : "";
    return t("skybot.schedules.cadenceOnce", { time: formatted });
  }
  const parsed = parseCronToVisual(schedule.cronExpr);
  switch (parsed.preset) {
    case "weekdays":
      return t("skybot.schedules.cadenceWeekdays", { time: parsed.time ?? "09:00" });
    case "daily":
      return t("skybot.schedules.cadenceDaily", { time: parsed.time ?? "09:00" });
    case "weekly": {
      const sep = locale.startsWith("zh") ? "、" : ", ";
      const days = (parsed.weekdays ?? [1])
        .map((day) => t(WEEKDAY_LABEL_KEY[day as keyof typeof WEEKDAY_LABEL_KEY] ?? "skybot.schedules.weekdayMon"))
        .join(sep);
      return t("skybot.schedules.cadenceWeekly", { days, time: parsed.time ?? "09:00" });
    }
    case "interval":
      return parsed.intervalUnit === "hour"
        ? t("skybot.schedules.cadenceEveryHours", { value: parsed.intervalValue ?? 1 })
        : t("skybot.schedules.cadenceEveryMinutes", { value: parsed.intervalValue ?? 15 });
    case "monthly":
      return t("skybot.schedules.cadenceMonthly", { day: parsed.dayOfMonth ?? 1, time: parsed.time ?? "09:00" });
    default:
      return schedule.cronExpr ?? "";
  }
}

export function formatRelativeScheduleTime(iso: string | undefined, now: Date, t: Translator, locale: string): string {
  if (!iso) return "";
  const target = new Date(iso);
  if (Number.isNaN(target.getTime())) return "";
  const timeText = `${pad2(target.getHours())}:${pad2(target.getMinutes())}`;
  const startToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const startTarget = new Date(target.getFullYear(), target.getMonth(), target.getDate()).getTime();
  const diffDays = Math.round((startTarget - startToday) / 86_400_000);
  if (diffDays === 0) return t("skybot.schedules.relativeToday", { time: timeText });
  if (diffDays === 1) return t("skybot.schedules.relativeTomorrow", { time: timeText });
  return new Intl.DateTimeFormat(locale, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false }).format(target);
}

export type RunDayGroupKey = "today" | "yesterday" | "week" | "earlier";

export function groupRunsByDay(runs: readonly SkybotScheduleRun[], now: Date): { key: RunDayGroupKey; items: SkybotScheduleRun[] }[] {
  const startToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const startYesterday = startToday - 86_400_000;
  const startWeek = startToday - 6 * 86_400_000;
  const buckets: Record<RunDayGroupKey, SkybotScheduleRun[]> = { today: [], yesterday: [], week: [], earlier: [] };
  for (const run of runs) {
    const ts = Date.parse(run.startedAt || run.scheduledFor);
    if (!Number.isFinite(ts) || ts < startWeek) buckets.earlier.push(run);
    else if (ts >= startToday) buckets.today.push(run);
    else if (ts >= startYesterday) buckets.yesterday.push(run);
    else buckets.week.push(run);
  }
  return (["today", "yesterday", "week", "earlier"] as const)
    .filter((key) => buckets[key].length > 0)
    .map((key) => ({ key, items: buckets[key] }));
}

export function scheduleToInput(schedule: SkybotSchedule, overrides?: Partial<SkybotScheduleInput>): SkybotScheduleInput {
  return {
    name: schedule.name,
    scheduleKind: schedule.scheduleKind,
    ...(schedule.cronExpr ? { cronExpr: schedule.cronExpr } : {}),
    ...(schedule.runAt ? { runAt: schedule.runAt } : {}),
    ...(schedule.untilAt ? { untilAt: schedule.untilAt } : {}),
    ...(schedule.scheduleSpec ? { scheduleSpec: schedule.scheduleSpec } : {}),
    timezone: schedule.timezone,
    prompt: schedule.prompt,
    sessionMode: schedule.sessionMode,
    autoArchive: schedule.autoArchive,
    actionMode: schedule.actionMode,
    ...(schedule.maxDurationSeconds ? { maxDurationSeconds: schedule.maxDurationSeconds } : {}),
    ...(schedule.projectId ? { projectId: schedule.projectId } : {}),
    ...(schedule.conversationId ? { conversationId: schedule.conversationId } : {}),
    ...(schedule.runtimeId ? { runtimeId: schedule.runtimeId } : {}),
    ...(schedule.modelGatewayId ? { modelGatewayId: schedule.modelGatewayId } : {}),
    ...(schedule.modelId ? { modelId: schedule.modelId } : {}),
    enabled: schedule.enabled,
    graceSeconds: schedule.graceSeconds,
    retentionKeepRuns: schedule.retentionKeepRuns,
    captureMemory: schedule.captureMemory,
    ...overrides,
  };
}

export function stripScheduledPromptEnvelope(text: string): { isScheduled: boolean; scheduleId?: string; runId?: string; body: string } {
  const idMatch = /<schedule_id>([^<]+)<\/schedule_id>/.exec(text);
  if (!idMatch) return { isScheduled: false, body: text };
  const runMatch = /<schedule_run_id>([^<]+)<\/schedule_run_id>/.exec(text);
  let cleaned = text
    .replace(/\s*<schedule_id>[^<]+<\/schedule_id>\s*/g, "\n")
    .replace(/\s*<schedule_run_id>[^<]+<\/schedule_run_id>\s*/g, "\n")
    .trim();
  const splitIdx = cleaned.indexOf("\n\n");
  if (splitIdx >= 0 && cleaned.slice(0, splitIdx).includes("skybot_schedule_report__v1")) {
    cleaned = cleaned.slice(splitIdx + 2).trim();
  }
  return {
    isScheduled: true,
    scheduleId: idMatch[1]?.trim(),
    runId: runMatch?.[1]?.trim(),
    body: cleaned || text,
  };
}
