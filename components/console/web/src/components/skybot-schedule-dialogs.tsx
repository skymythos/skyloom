import { useQuery } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { useId, useMemo, useState, type FormEvent } from "react";
import { listChatProjects } from "../api/chat-projects";
import type { SkybotSchedule, SkybotScheduleInput } from "../api/generated/models";
import { readNativeConfiguration } from "../lib/http-api";
import {
  compileCadenceDraft,
  createCadenceDraft,
  formatScheduleCadence,
  type ScheduleCadenceDraft,
} from "../lib/skybot-schedule-cadence";
import { PageFormField, PageFormGrid } from "./product/page";
import { SkybotScheduleAdvancedSection } from "./skybot-schedule-dialog-advanced";
import {
  presetToMode,
  SCHEDULE_ALL_DAYS as ALL_DAYS,
  SCHEDULE_WORKDAYS as WORKDAYS,
  SkybotScheduleCadenceSection,
  type CadenceMode,
  type SkybotScheduleFormSeed,
} from "./skybot-schedule-dialog-fields";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { SaveButton } from "./ui/save-button";
import { SelectControl } from "./ui/select";
import { Textarea } from "./ui/textarea";
import { useI18n } from "./use-i18n";

export {
  scheduleRunStatusKey,
  scheduleRunStatusTone,
  SkybotScheduleDeleteDialog,
  type SkybotScheduleFormSeed,
} from "./skybot-schedule-dialog-fields";

const PROJECT_NONE_VALUE = "__none__";
const DEFAULT_OVERRIDE_VALUE = "__default__";
const MODEL_SEP = "::";
const RUNTIME_LABELS: Record<string, string> = { pi: "Pi", codex: "Codex", claude: "Claude" };

function encodeModelKey(gatewayId?: string, modelId?: string): string {
  const g = (gatewayId ?? "").trim();
  const m = (modelId ?? "").trim();
  return g && m ? `${g}${MODEL_SEP}${m}` : DEFAULT_OVERRIDE_VALUE;
}

function decodeModelKey(value: string): { gatewayId?: string; modelId?: string } {
  if (!value || value === DEFAULT_OVERRIDE_VALUE) return {};
  const idx = value.indexOf(MODEL_SEP);
  if (idx <= 0) return {};
  return { gatewayId: value.slice(0, idx), modelId: value.slice(idx + MODEL_SEP.length) };
}

export function SkybotScheduleFormDialog({
  workspaceId,
  projects,
  initial,
  seed,
  busy,
  error,
  onClose,
  onDelete,
  onSubmit,
}: {
  workspaceId?: string;
  projects?: readonly { id: string; name: string }[];
  initial?: SkybotSchedule;
  seed?: SkybotScheduleFormSeed;
  busy: boolean;
  error: unknown;
  onClose: () => void;
  onDelete?: () => void;
  onSubmit: (input: SkybotScheduleInput, runImmediately: boolean) => void;
}) {
  const { t, language, formatError } = useI18n();
  const baseId = useId();
  const formId = `${baseId}-form`;
  const isEdit = Boolean(initial || seed?.operation === "update");
  const [name, setName] = useState(initial?.name ?? seed?.name ?? "");
  const [prompt, setPrompt] = useState(initial?.prompt ?? seed?.prompt ?? "");
  const [cadence, setCadence] = useState<ScheduleCadenceDraft>(() => {
    const draft = createCadenceDraft(initial, seed?.cadence);
    if (draft.preset === "daily") {
      return { ...draft, weekdays: [...ALL_DAYS] };
    }
    return draft;
  });
  const [sessionMode, setSessionMode] = useState<"fresh" | "thread">(
    initial?.sessionMode ?? seed?.sessionMode ?? (seed?.conversationId ? "thread" : "fresh"),
  );
  const [autoArchive, setAutoArchive] = useState(initial?.autoArchive ?? seed?.autoArchive ?? false);
  const [maxDurationValue, setMaxDurationValue] = useState(() => {
    const initialMax = initial?.maxDurationSeconds ?? seed?.maxDurationSeconds;
    return initialMax ? String(initialMax) : "0";
  });
  const [captureMemory, setCaptureMemory] = useState(initial?.captureMemory ?? seed?.captureMemory ?? false);
  const [projectId, setProjectId] = useState(initial?.projectId ?? seed?.projectId ?? "");
  const [runtimeId, setRuntimeId] = useState(initial?.runtimeId ?? seed?.runtimeId ?? "");
  const [modelKey, setModelKey] = useState(() =>
    encodeModelKey(initial?.modelGatewayId ?? seed?.modelGatewayId, initial?.modelId ?? seed?.modelId),
  );
  const [localError, setLocalError] = useState<string>();

  const chatConfigQuery = useQuery({
    queryKey: ["skybot-schedule-chat-config", workspaceId],
    enabled: Boolean(workspaceId),
    staleTime: 60_000,
    retry: false,
    queryFn: async () => {
      if (!workspaceId) return null;
      try {
        return await readNativeConfiguration({ workspaceId, snapshot: true, purpose: "personal_skybot" }, { kind: "cloud" });
      } catch {
        return null;
      }
    },
  });

  const runtimeOptions = useMemo(() => {
    const runtimes = chatConfigQuery.data?.runtimes ?? [];
    const options = [
      { value: DEFAULT_OVERRIDE_VALUE, label: t("skybot.schedules.followWorkspaceDefault") },
      ...runtimes.map((item) => ({
        value: item.runtimeId,
        label: RUNTIME_LABELS[item.runtimeId] ?? item.displayName,
      })),
    ];
    const trimmed = runtimeId.trim();
    if (trimmed && !runtimes.some((item) => item.runtimeId === trimmed)) {
      options.push({ value: trimmed, label: RUNTIME_LABELS[trimmed] ?? trimmed });
    }
    return options;
  }, [chatConfigQuery.data?.runtimes, runtimeId, t]);

  const modelOptions = useMemo(() => {
    const snapshot = chatConfigQuery.data;
    const runtimeMatched = runtimeId.trim()
      ? snapshot?.runtimeConfigurations?.find((item) => item.runtimeId === runtimeId.trim())?.availableModels
      : undefined;
    const models = runtimeMatched?.models ?? snapshot?.availableModels?.models ?? [];
    const options = [{ value: DEFAULT_OVERRIDE_VALUE, label: t("skybot.schedules.followWorkspaceDefault") }];
    const seen = new Set<string>();
    for (const item of models) {
      const key = encodeModelKey(item.modelRef.gatewayId, item.modelRef.model);
      if (key === DEFAULT_OVERRIDE_VALUE || seen.has(key)) continue;
      seen.add(key);
      options.push({ value: key, label: item.displayName || item.modelRef.model });
    }
    if (modelKey !== DEFAULT_OVERRIDE_VALUE && !seen.has(modelKey)) {
      const parsed = decodeModelKey(modelKey);
      options.push({ value: modelKey, label: parsed.modelId || modelKey });
    }
    return options;
  }, [chatConfigQuery.data, modelKey, runtimeId, t]);

  const projectsQuery = useQuery({
    queryKey: ["chat-projects", workspaceId, "cloud"],
    enabled: Boolean(workspaceId && !projects),
    staleTime: 30_000,
    retry: false,
    queryFn: () => listChatProjects(workspaceId!, { kind: "cloud" }),
  });

  const projectOptions = useMemo(() => {
    const source =
      projects ??
      (Array.isArray(projectsQuery.data?.items) ? projectsQuery.data.items : [])
        .filter((item) => !item.archived)
        .map((item) => ({ id: item.id, name: item.name }));
    const options = [
      { value: PROJECT_NONE_VALUE, label: t("skybot.schedules.fieldProjectNone") },
      ...source.map((item) => ({ value: item.id, label: item.name })),
    ];
    const trimmed = projectId.trim();
    if (trimmed && !source.some((item) => item.id === trimmed)) {
      options.push({ value: trimmed, label: trimmed });
    }
    return options;
  }, [projectId, projects, projectsQuery.data, t]);

  const cadenceMode = presetToMode(cadence.preset);
  const compiledPreview = compileCadenceDraft(cadence);
  const previewText = formatScheduleCadence(
    {
      scheduleKind: compiledPreview.scheduleKind,
      cronExpr: compiledPreview.cronExpr,
      runAt: compiledPreview.runAt,
      timezone: cadence.timezone,
    },
    t,
    language,
  );

  function setCadenceMode(nextMode: CadenceMode) {
    if (nextMode === "daily_weekly") {
      setCadence((prev) => {
        const days = prev.weekdays.length ? prev.weekdays : [...WORKDAYS];
        const preset =
          days.length === 7
            ? "daily"
            : days.length === 5 && WORKDAYS.every((d) => days.includes(d))
              ? "weekdays"
              : "weekly";
        return { ...prev, preset, weekdays: days };
      });
    } else {
      setCadence((prev) => ({ ...prev, preset: nextMode }));
    }
    if (localError) setLocalError(undefined);
  }

  function updateWeekdays(days: number[]) {
    const preset =
      days.length === 7
        ? "daily"
        : days.length === 5 && WORKDAYS.every((d) => days.includes(d))
          ? "weekdays"
          : "weekly";
    setCadence((prev) => ({ ...prev, preset, weekdays: days }));
    if (localError) setLocalError(undefined);
  }

  function buildPayload(): SkybotScheduleInput | null {
    const trimmedName = name.trim();
    const trimmedPrompt = prompt.trim();
    const trimmedTz = cadence.timezone.trim();
    const compiled = compileCadenceDraft(cadence);
    if (cadenceMode === "daily_weekly" && cadence.weekdays.length === 0) {
      setLocalError(t("skybot.schedules.validationWeekdays"));
      return null;
    }
    const missingTiming =
      (compiled.scheduleKind === "once" && !compiled.runAt) ||
      (compiled.scheduleKind === "recurring" && !compiled.cronExpr);
    if (!trimmedName || !trimmedPrompt || !trimmedTz || missingTiming) {
      setLocalError(t("skybot.schedules.validationRequired"));
      return null;
    }
    setLocalError(undefined);
    const maxSec = Number.parseInt(maxDurationValue, 10);
    const convId = sessionMode === "thread" ? (initial?.conversationId ?? seed?.conversationId) : undefined;
    const selectedModel = decodeModelKey(modelKey);
    const trimmedRuntime = runtimeId.trim();
    return {
      name: trimmedName,
      prompt: trimmedPrompt,
      scheduleKind: compiled.scheduleKind,
      ...(compiled.cronExpr ? { cronExpr: compiled.cronExpr } : {}),
      ...(compiled.runAt ? { runAt: compiled.runAt } : {}),
      ...(compiled.untilAt ? { untilAt: compiled.untilAt } : {}),
      scheduleSpec: compiled.scheduleSpec,
      timezone: trimmedTz,
      sessionMode,
      autoArchive,
      actionMode: initial?.actionMode ?? seed?.actionMode ?? "automatic",
      ...(Number.isFinite(maxSec) && maxSec >= 60 ? { maxDurationSeconds: maxSec } : {}),
      ...(projectId.trim() ? { projectId: projectId.trim() } : {}),
      ...(convId ? { conversationId: convId } : {}),
      ...(trimmedRuntime ? { runtimeId: trimmedRuntime } : {}),
      ...(selectedModel.gatewayId ? { modelGatewayId: selectedModel.gatewayId } : {}),
      ...(selectedModel.modelId ? { modelId: selectedModel.modelId } : {}),
      enabled: initial ? initial.enabled : (seed?.enabled ?? true),
      graceSeconds: initial?.graceSeconds ?? seed?.graceSeconds ?? 300,
      retentionKeepRuns: initial?.retentionKeepRuns ?? seed?.retentionKeepRuns ?? 3,
      captureMemory,
    };
  }

  function submitForm(runImmediately: boolean) {
    const payload = buildPayload();
    if (!payload) return;
    onSubmit(payload, runImmediately);
  }

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    submitForm(false);
  }

  const maxDurationOptions = [
    { value: "0", label: t("skybot.schedules.maxDurationUnlimited") },
    { value: "3600", label: t("skybot.schedules.maxDuration1h") },
    { value: "14400", label: t("skybot.schedules.maxDuration4h") },
    { value: "43200", label: t("skybot.schedules.maxDuration12h") },
    { value: "86400", label: t("skybot.schedules.maxDuration24h") },
  ];

  const displayError = localError ?? (error ? formatError(error, "skybot.schedules.operationFailed") : undefined);
  const selectedRuntimeLabel = runtimeId.trim()
    ? (runtimeOptions.find((item) => item.value === runtimeId.trim())?.label ?? runtimeId.trim())
    : "";
  const advancedSummary = [
    cadence.timezone.trim(),
    t(sessionMode === "fresh" ? "skybot.schedules.sessionFresh" : "skybot.schedules.sessionThread"),
    ...(selectedRuntimeLabel ? [selectedRuntimeLabel] : []),
    ...(captureMemory ? [t("skybot.schedules.proposalMemoryTag")] : []),
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <Dialog
      open
      title={t(isEdit ? "skybot.schedules.dialogEditTitle" : "skybot.schedules.dialogCreateTitle")}
      eyebrow={t("product.skybot")}
      busy={busy}
      closeDisabled={busy}
      onClose={onClose}
      className="w-full max-w-2xl"
      bodyClassName="text-sm leading-5 @container"
      footer={
        <div className="flex w-full items-center justify-between gap-2">
          <div>
            {isEdit && onDelete && (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="text-destructive hover:text-destructive"
                disabled={busy}
                onClick={onDelete}
              >
                <Trash2 className="size-3.5" aria-hidden="true" />
                {t("skybot.schedules.deleteAction")}
              </Button>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Button type="button" variant="outline" size="sm" disabled={busy} onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => submitForm(true)}>
              {t("skybot.schedules.saveAndRun")}
            </Button>
            <SaveButton form={formId} type="submit" size="sm" pending={busy} disabled={busy}>
              {t(isEdit ? "common.save" : "skybot.schedules.createSubmit")}
            </SaveButton>
          </div>
        </div>
      }
    >
      <form id={formId} className="grid gap-4" noValidate onSubmit={handleSubmit}>
        <PageFormGrid columns={2}>
          <PageFormField label={t("skybot.schedules.fieldName")} htmlFor={`${baseId}-name`}>
            <Input
              id={`${baseId}-name`}
              value={name}
              disabled={busy}
              maxLength={120}
              placeholder={t("skybot.schedules.fieldNamePlaceholder")}
              onChange={(event) => {
                setName(event.target.value);
                if (localError) setLocalError(undefined);
              }}
            />
          </PageFormField>

          <PageFormField label={t("skybot.schedules.fieldProject")}>
            <SelectControl
              ariaLabel={t("skybot.schedules.fieldProject")}
              value={projectId.trim() || PROJECT_NONE_VALUE}
              placeholder={t("skybot.schedules.fieldProjectNone")}
              options={projectOptions}
              disabled={busy}
              onChange={(val) => setProjectId(val === PROJECT_NONE_VALUE ? "" : val)}
            />
          </PageFormField>
        </PageFormGrid>

        <PageFormField label={t("skybot.schedules.fieldPrompt")} htmlFor={`${baseId}-prompt`}>
          <Textarea
            id={`${baseId}-prompt`}
            rows={4}
            value={prompt}
            disabled={busy}
            placeholder={t("skybot.schedules.fieldPromptPlaceholder")}
            onChange={(event) => {
              setPrompt(event.target.value);
              if (localError) setLocalError(undefined);
            }}
          />
        </PageFormField>

        <SkybotScheduleCadenceSection
          baseId={baseId}
          cadence={cadence}
          cadenceMode={cadenceMode}
          previewText={previewText}
          busy={busy}
          onSelectMode={setCadenceMode}
          onUpdateWeekdays={updateWeekdays}
          setCadence={setCadence}
        />

        <SkybotScheduleAdvancedSection
          baseId={baseId}
          summary={advancedSummary}
          busy={busy}
          cadence={cadence}
          cadenceMode={cadenceMode}
          runtimeValue={runtimeId.trim() || DEFAULT_OVERRIDE_VALUE}
          runtimeOptions={runtimeOptions}
          modelKey={modelKey}
          modelOptions={modelOptions}
          sessionMode={sessionMode}
          maxDurationValue={maxDurationValue}
          maxDurationOptions={maxDurationOptions}
          autoArchive={autoArchive}
          captureMemory={captureMemory}
          onRuntimeChange={(val) => {
            const nextRuntime = val === DEFAULT_OVERRIDE_VALUE ? "" : val;
            setRuntimeId(nextRuntime);
            if (modelKey !== DEFAULT_OVERRIDE_VALUE) {
              const targetModels = nextRuntime
                ? chatConfigQuery.data?.runtimeConfigurations?.find((item) => item.runtimeId === nextRuntime)
                    ?.availableModels?.models
                : chatConfigQuery.data?.availableModels?.models;
              if (
                targetModels &&
                !targetModels.some(
                  (item) => encodeModelKey(item.modelRef.gatewayId, item.modelRef.model) === modelKey,
                )
              ) {
                setModelKey(DEFAULT_OVERRIDE_VALUE);
              }
            }
          }}
          onModelChange={setModelKey}
          onSessionModeChange={setSessionMode}
          onMaxDurationChange={setMaxDurationValue}
          onAutoArchiveChange={setAutoArchive}
          onCaptureMemoryChange={setCaptureMemory}
          setCadence={setCadence}
        />

        {captureMemory && (
          <p className="m-0 rounded-lg bg-warning-soft px-3 py-2 text-xs text-warning">
            {t("skybot.schedules.proposalMemoryEnabledNotice")}
          </p>
        )}

        <p className="m-0 text-xs text-muted-foreground">{t("skybot.schedules.unattendedNote")}</p>

        {displayError && (
          <p role="alert" className="m-0 text-xs text-destructive">
            {displayError}
          </p>
        )}
      </form>
    </Dialog>
  );
}
