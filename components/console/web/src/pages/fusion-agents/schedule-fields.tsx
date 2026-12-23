import { CircleHelp, Clock } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { DegradedHint } from "../../components/fusion-agents/degraded-hint";
import { PageFormField, PageFormGrid } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { ComboboxControl } from "../../components/ui/combobox";
import { Input } from "../../components/ui/input";
import { SelectControl } from "../../components/ui/select";
import { Skeleton } from "../../components/ui/skeleton";
import { TimeField } from "../../components/ui/time-field";
import { ToggleGroup, ToggleGroupItem } from "../../components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "../../components/ui/tooltip";
import { useI18n } from "../../components/use-i18n";
import type { MessageKey, Translator } from "../../lib/i18n";
import { useSchedulePreview } from "../../lib/fusion-agents/api-context";
import type { ScheduleFrequency, ScheduleTrigger } from "../../lib/fusion-agents/contract";
import { FREQUENCY_LABEL_KEY, WEEK_ORDER, WEEKDAY_LABEL_KEY } from "../../lib/fusion-agents/flow-rules";
import { cronIssue, scheduleToCron, type CronField, type CronIssue } from "../../lib/fusion-agents/schedule";
import { timezoneOptions } from "../../lib/fusion-agents/timezones";
import { classifyError } from "../../lib/query-feedback";

type Patch = (patch: Partial<ScheduleTrigger>) => void;

const FREQUENCIES: ScheduleFrequency[] = ["minute", "hourly", "daily", "weekdays", "weekly", "custom"];
/** 按时刻触发的频率显示“时间”。 */
const AT_FREQUENCIES = new Set<ScheduleFrequency>(["daily", "weekdays", "weekly"]);
/** 输入 Cron 时，停止输入这么久之后才计算触发时间。 */
const PREVIEW_DELAY_MS = 400;
const CRON_INPUT_ID = "schedule-cron";
const CRON_ISSUE_ID = "schedule-cron-issue";
const FIELD_KEY: Record<CronField, MessageKey> = {
  minute: "agents.flows.cronFieldMinute", hour: "agents.flows.cronFieldHour", day: "agents.flows.cronFieldDay",
  month: "agents.flows.cronFieldMonth", weekday: "agents.flows.cronFieldWeekday",
};

function useDebouncedValue<T>(value: T, delay: number): T {
  const [current, setCurrent] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setCurrent(value), delay);
    return () => clearTimeout(timer);
  }, [value, delay]);
  return current;
}

/** 改为自定义时，从当前频率生成的 Cron 开始编辑。 */
function frequencyPatch(trigger: ScheduleTrigger, frequency: ScheduleFrequency): Partial<ScheduleTrigger> {
  return frequency === "custom" ? { frequency, cron: scheduleToCron(trigger) } : { frequency };
}

function cronIssueText(issue: CronIssue, t: Translator): string {
  return issue.kind === "fields" ? t("agents.flows.cronFields") : t("agents.flows.cronField", { field: t(FIELD_KEY[issue.field]) });
}

function FrequencyField({ trigger, set }: { trigger: ScheduleTrigger; set: Patch }) {
  const { t } = useI18n();
  return (
    <PageFormField label={t("agents.flows.frequency")}>
      <SelectControl ariaLabel={t("agents.flows.frequency")} value={trigger.frequency} placeholder={t("agents.flows.frequency")}
        options={FREQUENCIES.map((value) => ({ value, label: t(FREQUENCY_LABEL_KEY[value]) }))} onChange={(v) => set(frequencyPatch(trigger, v as ScheduleFrequency))} />
    </PageFormField>
  );
}

function TimezoneField({ trigger, set }: { trigger: ScheduleTrigger; set: Patch }) {
  const { t } = useI18n();
  const zones = useMemo(() => timezoneOptions(trigger.timezone), [trigger.timezone]);
  return (
    <PageFormField label={t("agents.flows.timezone")}>
      <ComboboxControl ariaLabel={t("agents.flows.timezone")} value={trigger.timezone} placeholder={t("agents.flows.timezone")} searchPlaceholder={t("agents.flows.searchTimezone")}
        emptyText={t("agents.flows.noTimezone")} options={zones} onChange={(timezone) => set({ timezone })} />
    </PageFormField>
  );
}

/** 频率下面的细节：每小时选分钟，按时刻的频率选时间。每分钟和自定义没有这一格。 */
function MomentField({ trigger, set }: { trigger: ScheduleTrigger; set: Patch }) {
  const { t } = useI18n();
  const minutes = useMemo(() => Array.from({ length: 60 }, (_, m) => ({ value: String(m), label: t("agents.flows.minuteOfHour", { minute: String(m).padStart(2, "0") }) })), [t]);
  if (trigger.frequency === "hourly") return (
    <PageFormField label={t("agents.flows.atMinute")}>
      <SelectControl ariaLabel={t("agents.flows.atMinute")} value={String(trigger.minute)} placeholder={t("agents.flows.atMinute")} options={minutes} onChange={(v) => set({ minute: Number(v) })} />
    </PageFormField>
  );
  if (AT_FREQUENCIES.has(trigger.frequency)) return (
    <PageFormField label={t("agents.flows.at")}><TimeField ariaLabel={t("agents.flows.at")} value={trigger.time} onChange={(time) => set({ time })} /></PageFormField>
  );
  return null;
}

function DaysField({ trigger, set }: { trigger: ScheduleTrigger; set: Patch }) {
  const { t } = useI18n();
  return (
    <PageFormField label={t("agents.flows.onDays")}>
      {/* 至少保留一天：取消最后一天时不改变。 */}
      <ToggleGroup type="multiple" variant="outline" className="w-fit" aria-label={t("agents.flows.onDays")} value={trigger.days.map(String)}
        onValueChange={(days) => { if (days.length) set({ days: days.map(Number).sort((a, b) => a - b) }); }}>
        {WEEK_ORDER.map((day) => <ToggleGroupItem key={day} value={String(day)}>{t(WEEKDAY_LABEL_KEY[day])}</ToggleGroupItem>)}
      </ToggleGroup>
    </PageFormField>
  );
}

/** 自定义 Cron 的输入框和检查结果。从“编辑 Cron”进来时，焦点移到输入框。 */
function CronInput({ trigger, set, focus }: { trigger: ScheduleTrigger; set: Patch; focus: boolean }) {
  const { t } = useI18n();
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (focus) input.current?.focus();
  }, [focus]);
  const issue = cronIssue(trigger.cron);
  return (
    <PageFormField label={t("agents.flows.cron")} htmlFor={CRON_INPUT_ID}>
      <Input ref={input} id={CRON_INPUT_ID} className="font-mono" spellCheck={false} value={trigger.cron} aria-invalid={issue ? true : undefined}
        aria-describedby={issue ? CRON_ISSUE_ID : undefined} onChange={(e) => set({ cron: e.target.value })} />
      {issue
        ? <p id={CRON_ISSUE_ID} role="alert" className="text-xs text-destructive">{cronIssueText(issue, t)}</p>
        : <p className="text-xs text-muted-foreground">{t("agents.flows.cronSyntax")}</p>}
    </PageFormField>
  );
}

function NextRunsList({ cron, timezone }: { cron: string; timezone: string }) {
  const { t, formatDateTime } = useI18n();
  const valid = cronIssue(cron) === null;
  const preview = useSchedulePreview(cron, timezone, valid);
  if (!valid) return <p className="text-xs text-muted-foreground">—</p>;
  if (preview.isError) {
    if (classifyError(preview.error) === "invalid") return <p role="alert" className="text-xs text-destructive">{t("agents.flows.scheduleRejected")}</p>;
    return <DegradedHint active message={t("agents.degraded.nextRuns")} onRetry={() => void preview.refetch()} />;
  }
  if (!preview.data) return <div className="grid gap-1.5"><Skeleton className="h-4 w-56" /><Skeleton className="h-4 w-56" /></div>;
  if (!preview.data.length) return <p className="text-xs text-muted-foreground">{t("agents.flows.nextRunsNone")}</p>;
  const options: Intl.DateTimeFormatOptions = { timeZone: timezone || "UTC", year: "numeric", month: "short", day: "numeric", weekday: "short", hour: "2-digit", minute: "2-digit" };
  return (
    <ol aria-label={t("agents.flows.nextRuns")} className="grid gap-1.5 text-xs tabular-nums">
      {preview.data.map((run) => <li key={run} className="flex items-center gap-2"><Clock className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" /><time dateTime={run}>{formatDateTime(run, options)}</time></li>)}
    </ol>
  );
}

/** 预设频率对应的 Cron 单独一行：Cron 在左，“编辑 Cron”在右。 */
function CronRow({ trigger, onEdit }: { trigger: ScheduleTrigger; onEdit: (cron: string) => void }) {
  const { t } = useI18n();
  const cron = scheduleToCron(trigger);
  return (
    <div className="flex items-center justify-between gap-3 text-xs">
      <code className="font-mono text-muted-foreground">{cron}</code>
      <Button variant="link" size="inline" className="text-xs" onClick={() => onEdit(cron)}>{t("agents.flows.editCron")}</Button>
    </div>
  );
}

/** 接下来 5 次触发时间。标签旁的问号说明时区和忙时规则。 */
function NextRunsField({ trigger }: { trigger: ScheduleTrigger }) {
  const { t } = useI18n();
  const cron = useDebouncedValue(scheduleToCron(trigger), PREVIEW_DELAY_MS);
  const label = (
    <span className="flex items-center gap-1">
      {t("agents.flows.nextRuns")}
      <TooltipProvider delayDuration={250}>
        <Tooltip>
          <TooltipTrigger asChild>
            <Button type="button" variant="ghost" size="icon" className="size-5 min-h-5 text-muted-foreground" aria-label={t("agents.flows.nextRunsHelp")}><CircleHelp className="size-3" aria-hidden="true" /></Button>
          </TooltipTrigger>
          <TooltipContent className="max-w-72 text-xs leading-5">{t("agents.flows.nextRunsHelp")}</TooltipContent>
        </Tooltip>
      </TooltipProvider>
    </span>
  );
  return (
    <PageFormField label={label}>
      <NextRunsList cron={cron} timezone={trigger.timezone} />
    </PageFormField>
  );
}

/**
 * 定时的设置，按做决定的顺序排列：先选频率和时区；再补这个频率需要的细节（星期、时间、分钟），
 * 自定义时输入 Cron；然后是对应的 Cron 和“编辑 Cron”；最后用接下来 5 次核对结果。
 */
export function ScheduleFields({ trigger, onChange }: { trigger: ScheduleTrigger; onChange: (trigger: ScheduleTrigger) => void }) {
  const [focusCron, setFocusCron] = useState(false);
  const set: Patch = (patch) => onChange({ ...trigger, ...patch });
  const editCron = (cron: string) => { setFocusCron(true); set({ frequency: "custom", cron }); };
  const custom = trigger.frequency === "custom";
  return (
    <PageFormGrid>
      <PageFormGrid columns={2}>
        <FrequencyField trigger={trigger} set={set} />
        <TimezoneField trigger={trigger} set={set} />
      </PageFormGrid>
      {trigger.frequency === "weekly" && <DaysField trigger={trigger} set={set} />}
      {custom
        ? <CronInput trigger={trigger} set={set} focus={focusCron} />
        : <PageFormGrid columns={2}><MomentField trigger={trigger} set={set} /></PageFormGrid>}
      {!custom && <CronRow trigger={trigger} onEdit={editCron} />}
      <NextRunsField trigger={trigger} />
    </PageFormGrid>
  );
}
