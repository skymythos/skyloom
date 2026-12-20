import type { Dispatch, SetStateAction } from "react";
import type { SkybotSchedule, SkybotScheduleInput } from "../api/generated/models";
import {
  WEEKDAY_ORDER,
  type IntervalUnit,
  type ScheduleCadenceDraft,
} from "../lib/skybot-schedule-cadence";
import { PageFormField, PageFormGrid } from "./product/page";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { SelectControl } from "./ui/select";
import { ToggleGroup, ToggleGroupItem } from "./ui/toggle-group";
import { useI18n } from "./use-i18n";

export const SCHEDULE_WORKDAYS = [1, 2, 3, 4, 5];
export const SCHEDULE_ALL_DAYS = [1, 2, 3, 4, 5, 6, 0];

export type CadenceMode = "daily_weekly" | "interval" | "monthly" | "once" | "custom";

export function presetToMode(preset: ScheduleCadenceDraft["preset"]): CadenceMode {
  if (preset === "daily" || preset === "weekdays" || preset === "weekly") return "daily_weekly";
  return preset;
}

const WEEKDAY_KEYS = {
  1: "skybot.schedules.weekdayMon",
  2: "skybot.schedules.weekdayTue",
  3: "skybot.schedules.weekdayWed",
  4: "skybot.schedules.weekdayThu",
  5: "skybot.schedules.weekdayFri",
  6: "skybot.schedules.weekdaySat",
  0: "skybot.schedules.weekdaySun",
} as const;

export function scheduleRunStatusTone(status?: string) {
  switch (status) {
    case "completed":
      return "success" as const;
    case "claimed":
    case "waking":
    case "running":
      return "info" as const;
    case "failed":
      return "destructive" as const;
    case "skipped_running":
    case "skipped_stale":
      return "warning" as const;
    default:
      return "muted" as const;
  }
}

export function scheduleRunStatusKey(status?: string) {
  switch (status) {
    case "claimed":
      return "skybot.schedules.status.claimed" as const;
    case "waking":
      return "skybot.schedules.status.waking" as const;
    case "running":
      return "skybot.schedules.status.running" as const;
    case "completed":
      return "skybot.schedules.status.completed" as const;
    case "failed":
      return "skybot.schedules.status.failed" as const;
    case "skipped_running":
      return "skybot.schedules.status.skipped_running" as const;
    case "skipped_stale":
      return "skybot.schedules.status.skipped_stale" as const;
    default:
      return "skybot.schedules.status.never" as const;
  }
}

export interface SkybotScheduleFormSeed {
  operation?: "create" | "update";
  scheduleId?: string;
  name?: string;
  prompt?: string;
  cadence?: Partial<ScheduleCadenceDraft>;
  sessionMode?: "fresh" | "thread";
  conversationId?: string;
  projectId?: string;
  autoArchive?: boolean;
  captureMemory?: boolean;
  maxDurationSeconds?: number;
  enabled?: boolean;
  actionMode?: SkybotScheduleInput["actionMode"];
  runtimeId?: string;
  modelGatewayId?: string;
  modelId?: string;
  graceSeconds?: number;
  retentionKeepRuns?: number;
}

export function SkybotScheduleCadenceSection({
  baseId,
  cadence,
  cadenceMode,
  previewText,
  busy,
  onSelectMode,
  onUpdateWeekdays,
  setCadence,
}: {
  baseId: string;
  cadence: ScheduleCadenceDraft;
  cadenceMode: CadenceMode;
  previewText: string;
  busy: boolean;
  onSelectMode: (mode: CadenceMode) => void;
  onUpdateWeekdays: (days: number[]) => void;
  setCadence: Dispatch<SetStateAction<ScheduleCadenceDraft>>;
}) {
  const { t } = useI18n();
  return (
    <div className="grid gap-3">
      <PageFormField
        label={t("skybot.schedules.fieldFrequency")}
        aside={
          previewText ? (
            <span className="text-xs text-muted-foreground">
              {previewText}
              {cadence.timezone.trim() ? ` · ${cadence.timezone.trim()}` : ""}
            </span>
          ) : undefined
        }
      >
        <ToggleGroup
          type="single"
          value={cadenceMode}
          onValueChange={(val) => {
            if (val) onSelectMode(val as CadenceMode);
          }}
        >
          <ToggleGroupItem value="daily_weekly">{t("skybot.schedules.cadenceModeDailyWeekly")}</ToggleGroupItem>
          <ToggleGroupItem value="interval">{t("skybot.schedules.cadenceModeInterval")}</ToggleGroupItem>
          <ToggleGroupItem value="monthly">{t("skybot.schedules.cadenceModeMonthly")}</ToggleGroupItem>
          <ToggleGroupItem value="once">{t("skybot.schedules.cadenceModeOnce")}</ToggleGroupItem>
          <ToggleGroupItem value="custom">{t("skybot.schedules.cadenceModeCustom")}</ToggleGroupItem>
        </ToggleGroup>
      </PageFormField>

      {cadenceMode === "daily_weekly" && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface-subtle px-3 py-2">
          <div className="flex flex-wrap items-center gap-1.5">
            <ToggleGroup
              type="multiple"
              variant="outline"
              aria-label={t("skybot.schedules.fieldWeekdays")}
              value={cadence.weekdays.map(String)}
              onValueChange={(values) => onUpdateWeekdays(values.map(Number))}
            >
              {WEEKDAY_ORDER.map((day) => (
                <ToggleGroupItem key={day} value={String(day)} className="size-7 min-w-7 rounded-full px-0 text-xs">
                  {t(WEEKDAY_KEYS[day])}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
            <div className="flex items-center gap-0.5">
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={busy}
                onClick={() => onUpdateWeekdays([...SCHEDULE_WORKDAYS])}
              >
                {t("skybot.schedules.quickWeekdays")}
              </Button>
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={busy}
                onClick={() => onUpdateWeekdays([...SCHEDULE_ALL_DAYS])}
              >
                {t("skybot.schedules.quickEveryDay")}
              </Button>
            </div>
          </div>
          <Input
            id={`${baseId}-time`}
            aria-label={t("skybot.schedules.fieldTime")}
            type="time"
            value={cadence.time}
            disabled={busy}
            className="w-28 shrink-0"
            onChange={(event) => setCadence((prev) => ({ ...prev, time: event.target.value }))}
          />
        </div>
      )}

      {cadenceMode === "interval" && (
        <div className="flex items-center gap-2">
          <Input
            id={`${baseId}-interval`}
            aria-label={t("skybot.schedules.fieldInterval")}
            type="number"
            min={1}
            max={cadence.intervalUnit === "hour" ? 23 : 59}
            value={String(cadence.intervalValue)}
            disabled={busy}
            className="w-24"
            onChange={(event) =>
              setCadence((prev) => ({ ...prev, intervalValue: Math.max(1, Number.parseInt(event.target.value, 10) || 1) }))
            }
          />
          <SelectControl
            ariaLabel={t("skybot.schedules.fieldInterval")}
            value={cadence.intervalUnit}
            placeholder={t("skybot.schedules.unitHour")}
            width="auto"
            disabled={busy}
            options={[
              { value: "minute", label: t("skybot.schedules.unitMinute") },
              { value: "hour", label: t("skybot.schedules.unitHour") },
            ]}
            onChange={(value) => setCadence((prev) => ({ ...prev, intervalUnit: value as IntervalUnit }))}
          />
        </div>
      )}

      {cadenceMode === "monthly" && (
        <PageFormGrid columns={2}>
          <PageFormField label={t("skybot.schedules.fieldMonthDay")} htmlFor={`${baseId}-dom`}>
            <Input
              id={`${baseId}-dom`}
              type="number"
              min={1}
              max={28}
              value={String(cadence.dayOfMonth)}
              disabled={busy}
              onChange={(event) =>
                setCadence((prev) => ({
                  ...prev,
                  dayOfMonth: Math.min(28, Math.max(1, Number.parseInt(event.target.value, 10) || 1)),
                }))
              }
            />
          </PageFormField>
          <PageFormField label={t("skybot.schedules.fieldTime")} htmlFor={`${baseId}-monthly-time`}>
            <Input
              id={`${baseId}-monthly-time`}
              type="time"
              value={cadence.time}
              disabled={busy}
              onChange={(event) => setCadence((prev) => ({ ...prev, time: event.target.value }))}
            />
          </PageFormField>
        </PageFormGrid>
      )}

      {cadenceMode === "once" && (
        <PageFormField label={t("skybot.schedules.fieldRunAt")} htmlFor={`${baseId}-run-at`}>
          <Input
            id={`${baseId}-run-at`}
            type="datetime-local"
            value={cadence.runAtLocal}
            disabled={busy}
            onChange={(event) => setCadence((prev) => ({ ...prev, runAtLocal: event.target.value }))}
          />
        </PageFormField>
      )}

      {cadenceMode === "custom" && (
        <PageFormField
          label={t("skybot.schedules.fieldCron")}
          htmlFor={`${baseId}-cron`}
          hint={t("skybot.schedules.fieldCronHint")}
        >
          <Input
            id={`${baseId}-cron`}
            value={cadence.customCron}
            disabled={busy}
            maxLength={120}
            className="font-mono"
            onChange={(event) => setCadence((prev) => ({ ...prev, customCron: event.target.value }))}
          />
        </PageFormField>
      )}
    </div>
  );
}

export function SkybotScheduleDeleteDialog({
  schedule,
  busy,
  onClose,
  onConfirm,
}: {
  schedule: SkybotSchedule;
  busy: boolean;
  onClose: () => void;
  onConfirm: () => void;
}) {
  const { t } = useI18n();
  return (
    <Dialog
      open
      title={t("skybot.schedules.deleteTitle")}
      busy={busy}
      closeDisabled={busy}
      onClose={onClose}
      className="w-full max-w-md"
      footer={
        <>
          <Button type="button" variant="outline" size="sm" disabled={busy} onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="button" variant="destructive" size="sm" disabled={busy} onClick={onConfirm}>
            {t("skybot.schedules.deleteAction")}
          </Button>
        </>
      }
    >
      <p className="m-0 text-sm text-muted-foreground">
        {t("skybot.schedules.deleteDesc", { name: schedule.name })}
      </p>
    </Dialog>
  );
}
