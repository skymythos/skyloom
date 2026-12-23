import type { Dispatch, SetStateAction } from "react";
import type { ScheduleCadenceDraft } from "../lib/skybot-schedule-cadence";
import { PageDisclosureSection, PageFormField, PageFormGrid } from "./product/page";
import type { CadenceMode } from "./skybot-schedule-dialog-fields";
import { Input } from "./ui/input";
import { SelectControl } from "./ui/select";
import { Switch } from "./ui/switch";
import { ToggleGroup, ToggleGroupItem } from "./ui/toggle-group";
import { useI18n } from "./use-i18n";

export interface ScheduleOptionItem {
  value: string;
  label: string;
}

export function SkybotScheduleAdvancedSection({
  baseId,
  summary,
  busy,
  cadence,
  cadenceMode,
  runtimeValue,
  runtimeOptions,
  modelKey,
  modelOptions,
  sessionMode,
  maxDurationValue,
  maxDurationOptions,
  autoArchive,
  captureMemory,
  onRuntimeChange,
  onModelChange,
  onSessionModeChange,
  onMaxDurationChange,
  onAutoArchiveChange,
  onCaptureMemoryChange,
  setCadence,
}: {
  baseId: string;
  summary: string;
  busy: boolean;
  cadence: ScheduleCadenceDraft;
  cadenceMode: CadenceMode;
  runtimeValue: string;
  runtimeOptions: readonly ScheduleOptionItem[];
  modelKey: string;
  modelOptions: readonly ScheduleOptionItem[];
  sessionMode: "fresh" | "thread";
  maxDurationValue: string;
  maxDurationOptions: readonly ScheduleOptionItem[];
  autoArchive: boolean;
  captureMemory: boolean;
  onRuntimeChange: (value: string) => void;
  onModelChange: (value: string) => void;
  onSessionModeChange: (value: "fresh" | "thread") => void;
  onMaxDurationChange: (value: string) => void;
  onAutoArchiveChange: (checked: boolean) => void;
  onCaptureMemoryChange: (checked: boolean) => void;
  setCadence: Dispatch<SetStateAction<ScheduleCadenceDraft>>;
}) {
  const { t } = useI18n();
  return (
    <PageDisclosureSection title={t("skybot.schedules.advancedTitle")} summary={summary}>
      <div className="grid gap-4">
        <PageFormGrid columns={2}>
          <PageFormField label={t("skybot.schedules.fieldRuntime")}>
            <SelectControl
              ariaLabel={t("skybot.schedules.fieldRuntime")}
              value={runtimeValue}
              placeholder={t("skybot.schedules.followWorkspaceDefault")}
              options={[...runtimeOptions]}
              disabled={busy}
              onChange={onRuntimeChange}
            />
          </PageFormField>
          <PageFormField label={t("skybot.schedules.fieldModel")}>
            <SelectControl
              ariaLabel={t("skybot.schedules.fieldModel")}
              value={modelKey}
              placeholder={t("skybot.schedules.followWorkspaceDefault")}
              options={[...modelOptions]}
              disabled={busy}
              onChange={onModelChange}
            />
          </PageFormField>
        </PageFormGrid>

        <PageFormGrid columns={2}>
          <PageFormField label={t("skybot.schedules.fieldTimezone")} htmlFor={`${baseId}-tz`}>
            <Input
              id={`${baseId}-tz`}
              value={cadence.timezone}
              disabled={busy}
              maxLength={120}
              onChange={(event) => setCadence((prev) => ({ ...prev, timezone: event.target.value }))}
            />
          </PageFormField>
          {cadenceMode !== "once" && (
            <PageFormField label={t("skybot.schedules.fieldUntilAt")} htmlFor={`${baseId}-until`}>
              <Input
                id={`${baseId}-until`}
                type="date"
                value={cadence.untilAtDate}
                disabled={busy}
                onChange={(event) => setCadence((prev) => ({ ...prev, untilAtDate: event.target.value }))}
              />
            </PageFormField>
          )}
        </PageFormGrid>

        <PageFormGrid columns={2}>
          <PageFormField label={t("skybot.schedules.fieldSessionMode")}>
            <ToggleGroup
              type="single"
              value={sessionMode}
              onValueChange={(val) => {
                if (val === "fresh" || val === "thread") onSessionModeChange(val);
              }}
            >
              <ToggleGroupItem value="fresh">{t("skybot.schedules.sessionFresh")}</ToggleGroupItem>
              <ToggleGroupItem value="thread">{t("skybot.schedules.sessionThread")}</ToggleGroupItem>
            </ToggleGroup>
          </PageFormField>

          <PageFormField label={t("skybot.schedules.fieldMaxDuration")}>
            <SelectControl
              ariaLabel={t("skybot.schedules.fieldMaxDuration")}
              value={maxDurationValue}
              placeholder={t("skybot.schedules.maxDurationUnlimited")}
              options={[...maxDurationOptions]}
              disabled={busy}
              onChange={onMaxDurationChange}
            />
          </PageFormField>
        </PageFormGrid>

        <PageFormGrid columns={2}>
          <PageFormField
            label={t("skybot.schedules.fieldAutoArchive")}
            htmlFor={`${baseId}-archive`}
            hint={t("skybot.schedules.fieldAutoArchiveHint")}
          >
            <Switch
              id={`${baseId}-archive`}
              checked={autoArchive}
              disabled={busy}
              onCheckedChange={(checked) => onAutoArchiveChange(Boolean(checked))}
            />
          </PageFormField>
          <PageFormField
            label={t("skybot.schedules.fieldCaptureMemory")}
            htmlFor={`${baseId}-memory`}
            hint={t("skybot.schedules.fieldCaptureMemoryHint")}
          >
            <Switch
              id={`${baseId}-memory`}
              checked={captureMemory}
              disabled={busy}
              onCheckedChange={(checked) => onCaptureMemoryChange(Boolean(checked))}
            />
          </PageFormField>
        </PageFormGrid>
      </div>
    </PageDisclosureSection>
  );
}
