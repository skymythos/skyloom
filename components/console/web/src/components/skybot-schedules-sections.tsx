import {
  Activity,
  BookOpenCheck,
  Bug,
  CalendarClock,
  FileText,
  Folder,
  LoaderCircle,
  MoreHorizontal,
  Pause,
  Pencil,
  Play,
  Plus,
  ShieldCheck,
  Sparkles,
  Trash2,
} from "lucide-react";
import type { SkybotSchedule } from "../api/generated/models";
import { PageSection } from "./product/page";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { useI18n } from "./use-i18n";
import {
  compileCadenceDraft,
  createCadenceDraft,
  formatRelativeScheduleTime,
  formatScheduleCadence,
  SCHEDULE_SUGGESTIONS,
  type ScheduleSuggestionPreset,
} from "../lib/skybot-schedule-cadence";
import { cn } from "../lib/utils";

function suggestionIcon(id: ScheduleSuggestionPreset["id"]) {
  switch (id) {
    case "daily":
      return Sparkles;
    case "ci_triage":
      return Bug;
    case "monitor":
      return Activity;
    case "deps_audit":
      return ShieldCheck;
    case "docs_drift":
      return BookOpenCheck;
    case "weekly":
      return FileText;
  }
}

export function SkybotScheduleListRow({
  item,
  selected,
  projectLabel,
  now,
  togglePending,
  runNowPending,
  onSelect,
  onToggle,
  onRunNow,
  onEdit,
  onDelete,
}: {
  item: SkybotSchedule;
  selected: boolean;
  projectLabel: string;
  now: Date;
  togglePending: boolean;
  runNowPending: boolean;
  onSelect: () => void;
  onToggle: () => void;
  onRunNow: () => void;
  onEdit: () => void;
  onDelete: () => void;
}) {
  const { t, language } = useI18n();
  const active = Boolean(item.activeRunId);
  const failed = item.lastStatus === "failed";
  const cadenceText = formatScheduleCadence(item, t, language);
  const nextText =
    item.status === "completed"
      ? t("skybot.schedules.statusCompleted")
      : !item.enabled
        ? t("skybot.schedules.statusPaused")
        : formatRelativeScheduleTime(item.nextRunAt, now, t, language);
  const latestFinding =
    item.latestRunOutcome === "finding"
      ? [item.latestRunTitle, item.latestRunSummary].filter(Boolean).join(" · ")
      : "";
  const subtitle = failed && item.lastError ? item.lastError : latestFinding || item.prompt;

  return (
    <div
      role="listitem"
      data-slot="skybot-schedule-row"
      data-selected={selected ? "true" : undefined}
      className={cn(
        "group relative flex min-h-14 items-center gap-3 rounded-lg px-3 py-2.5 transition-colors hover:bg-surface-hover",
        selected && "bg-surface-selected hover:bg-surface-selected",
      )}
    >
      <div className="relative z-10 flex size-7 shrink-0 items-center justify-center">
        {active ? (
          <LoaderCircle className="size-4 animate-spin text-info" aria-hidden="true" />
        ) : item.status === "completed" ? (
          <CalendarClock className="size-4 text-muted-foreground" aria-hidden="true" />
        ) : (
          <>
            <CalendarClock
              className={cn(
                "size-4 text-muted-foreground transition-opacity group-hover:opacity-0 group-focus-within:opacity-0",
                !item.enabled && "opacity-50",
              )}
              aria-hidden="true"
            />
            <Button
              type="button"
              size="icon"
              variant="ghost"
              disabled={togglePending}
              aria-label={t(item.enabled ? "skybot.schedules.pauseNamed" : "skybot.schedules.resumeNamed", {
                name: item.name,
              })}
              className="absolute inset-0 size-7 opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100"
              onClick={onToggle}
            >
              {item.enabled ? <Pause className="size-3.5" aria-hidden="true" /> : <Play className="size-3.5" aria-hidden="true" />}
            </Button>
          </>
        )}
      </div>

      <Button
        type="button"
        variant="ghost"
        className="h-auto min-w-0 flex-1 flex-col items-stretch justify-start gap-0.5 rounded-none px-0 py-0 text-left font-normal whitespace-normal hover:bg-transparent after:absolute after:inset-0 after:rounded-lg focus-visible:ring-0 focus-visible:after:ring-2 focus-visible:after:ring-ring"
        onClick={onSelect}
      >
        <span className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span
            data-allow-truncate=""
            className={cn("truncate text-sm font-medium text-foreground", !item.enabled && "text-muted-foreground")}
          >
            {item.name}
          </span>
          {item.unreadCount > 0 && (
            <Badge tone="info" className="shrink-0 tabular-nums">
              {t("skybot.schedules.unreadCountShort", { count: item.unreadCount })}
            </Badge>
          )}
          {projectLabel ? (
            <Badge tone="muted" className="max-w-40 shrink-0 gap-1 truncate">
              <Folder className="size-3 shrink-0" aria-hidden="true" />
              <span className="truncate">{projectLabel}</span>
            </Badge>
          ) : item.sessionMode === "thread" ? (
            <Badge tone="muted" className="shrink-0">
              {t("skybot.schedules.sessionThread")}
            </Badge>
          ) : null}
          <span className="shrink-0 text-xs text-muted-foreground">{cadenceText}</span>
        </span>
        <span
          data-allow-truncate=""
          className={cn(
            "block truncate text-xs",
            failed
              ? "text-destructive"
              : latestFinding && item.unreadCount > 0
                ? "text-foreground/80"
                : "text-muted-foreground",
          )}
        >
          {subtitle}
        </span>
      </Button>

      <div className="relative z-10 grid shrink-0 place-items-center *:col-start-1 *:row-start-1">
        <span className="pointer-events-none text-xs tabular-nums text-muted-foreground transition-opacity group-hover:opacity-0 group-focus-within:opacity-0">
          {nextText}
        </span>
        <div className="flex items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100">
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="size-7"
            disabled={runNowPending || item.status === "completed"}
            aria-label={t("skybot.schedules.runNowNamed", { name: item.name })}
            onClick={onRunNow}
          >
            <Play className="size-3.5" aria-hidden="true" />
          </Button>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="size-7"
            aria-label={t("skybot.schedules.editNamed", { name: item.name })}
            onClick={onEdit}
          >
            <Pencil className="size-3.5" aria-hidden="true" />
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button
                type="button"
                size="icon"
                variant="ghost"
                className="size-7"
                aria-label={t("skybot.schedules.moreActions")}
              >
                <MoreHorizontal className="size-3.5" aria-hidden="true" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              {item.status !== "completed" && (
                <DropdownMenuItem disabled={togglePending} onSelect={onToggle}>
                  {item.enabled ? <Pause className="size-4" aria-hidden="true" /> : <Play className="size-4" aria-hidden="true" />}
                  {t(item.enabled ? "skybot.schedules.pauseAction" : "skybot.schedules.resumeAction")}
                </DropdownMenuItem>
              )}
              <DropdownMenuItem onSelect={onEdit}>
                <Pencil className="size-4" aria-hidden="true" />
                {t("skybot.schedules.editAction")}
              </DropdownMenuItem>
              <DropdownMenuItem variant="destructive" onSelect={onDelete}>
                <Trash2 className="size-4" aria-hidden="true" />
                {t("skybot.schedules.deleteAction")}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </div>
    </div>
  );
}

export function SkybotScheduleSuggestionsSection({
  onSelectSuggestion,
}: {
  onSelectSuggestion: (preset: ScheduleSuggestionPreset) => void;
}) {
  const { t, language } = useI18n();
  return (
    <PageSection
      title={t("skybot.schedules.suggestionsTitle")}
      description={t("skybot.schedules.suggestionsSubtitle")}
      className="mt-6"
    >
      <div className="grid grid-cols-1 gap-3 @lg:grid-cols-2 @4xl:grid-cols-3">
        {SCHEDULE_SUGGESTIONS.map((preset) => {
          const Icon = suggestionIcon(preset.id);
          const compiled = compileCadenceDraft(createCadenceDraft(undefined, preset.cadence));
          const cadenceLabel = formatScheduleCadence(
            {
              scheduleKind: compiled.scheduleKind,
              cronExpr: compiled.cronExpr,
              runAt: compiled.runAt,
              timezone: "UTC",
            },
            t,
            language,
          );
          return (
            <Button
              key={preset.id}
              type="button"
              variant="ghost"
              data-slot="skybot-schedule-suggestion"
              className="group flex h-auto flex-col items-stretch justify-between gap-3 rounded-lg border border-border bg-surface-raised p-4 text-left font-normal whitespace-normal transition-colors hover:border-border-strong hover:bg-surface-hover"
              onClick={() => onSelectSuggestion(preset)}
            >
              <div className="flex w-full items-center justify-between gap-2">
                <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-surface-subtle text-muted-foreground transition-colors group-hover:text-foreground">
                  <Icon className="size-4" aria-hidden="true" />
                </span>
                <div className="flex items-center gap-1.5">
                  <Badge tone="muted">{cadenceLabel}</Badge>
                  <Plus
                    className="size-3.5 shrink-0 text-muted-foreground/50 transition-colors group-hover:text-foreground group-focus-visible:text-foreground"
                    aria-hidden="true"
                  />
                </div>
              </div>
              <div className="min-w-0">
                <span data-allow-truncate="" className="block truncate text-sm font-medium text-foreground">
                  {t(preset.titleKey)}
                </span>
                <span className="mt-1 line-clamp-2 block text-xs leading-5 text-muted-foreground">
                  {t(preset.descKey)}
                </span>
              </div>
            </Button>
          );
        })}
      </div>
    </PageSection>
  );
}
