import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { adaptivePollInterval } from "../lib/query-feedback";
import {
  Archive,
  ArrowUpRight,
  Check,
  CheckCheck,
  CircleAlert,
  LoaderCircle,
  MoreHorizontal,
  Pause,
  Pencil,
  Play,
  RefreshCw,
  Square,
  Trash2,
  X,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import type { SkybotSchedule, SkybotScheduleRun } from "../api/generated/models";
import {
  skybotScheduleCancelRun,
  skybotScheduleRunArchive,
  skybotScheduleRunMarkRead,
  skybotScheduleRuns,
} from "../api/generated/skybot-schedules/skybot-schedules";
import {
  formatRelativeScheduleTime,
  formatScheduleCadence,
  groupRunsByDay,
  type RunDayGroupKey,
} from "../lib/skybot-schedule-cadence";
import { cn } from "../lib/utils";
import { PageState } from "./product/page";
import { scheduleRunStatusKey, scheduleRunStatusTone } from "./skybot-schedule-dialogs";
import { SkybotScheduleRunRow } from "./skybot-schedule-run-row";
import { Alert, AlertDescription, AlertTitle } from "./ui/alert";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { toast } from "./ui/sonner";
import { useI18n } from "./use-i18n";

const GROUP_LABEL_KEY: Record<RunDayGroupKey, "skybot.schedules.groupToday" | "skybot.schedules.groupYesterday" | "skybot.schedules.groupWeek" | "skybot.schedules.groupEarlier"> = {
  today: "skybot.schedules.groupToday",
  yesterday: "skybot.schedules.groupYesterday",
  week: "skybot.schedules.groupWeek",
  earlier: "skybot.schedules.groupEarlier",
};

function isInFlightStatus(status?: string): boolean {
  return status === "claimed" || status === "waking" || status === "running";
}

function conversationHref(workspaceId: string, conversationId?: string): string {
  const params = new URLSearchParams({ mode: "agent" });
  if (conversationId) params.set("conversation", conversationId);
  return `/w/${encodeURIComponent(workspaceId)}/chat?${params.toString()}`;
}

export function SkybotScheduleDetailPanel({
  workspaceId,
  schedule,
  runBusy,
  toggleBusy,
  onRunNow,
  onEdit,
  onToggleEnabled,
  onDelete,
  onClose,
}: {
  workspaceId: string;
  schedule: SkybotSchedule;
  runBusy: boolean;
  toggleBusy: boolean;
  onRunNow: () => void;
  onEdit: () => void;
  onToggleEnabled: () => void;
  onDelete: () => void;
  onClose: () => void;
}) {
  const { t, language, formatDateTime, formatError } = useI18n();
  const queryClient = useQueryClient();
  const [expandedRunId, setExpandedRunId] = useState<string | null>(null);

  const runsQuery = useQuery<SkybotScheduleRun[]>({
    queryKey: ["skybot-schedule-runs", workspaceId, schedule.id],
    enabled: Boolean(workspaceId && schedule.id),
    retry: false,
    refetchIntervalInBackground: false,
    refetchInterval: adaptivePollInterval({ baseMs: 3_000, maxMs: 30_000, when: (query) => Boolean(query.state.data?.some((run: { status?: string }) => isInFlightStatus(run.status)) || schedule.activeRunId) }),
    queryFn: async ({ signal }) => {
      const response = await skybotScheduleRuns(
        encodeURIComponent(workspaceId),
        encodeURIComponent(schedule.id),
        { limit: 30 },
        { signal },
      );
      return response.data?.items ?? [];
    },
  });

  const invalidateAll = () => {
    void queryClient.invalidateQueries({ queryKey: ["skybot-schedules", workspaceId] });
    void queryClient.invalidateQueries({ queryKey: ["skybot-schedule-triage", workspaceId] });
    void queryClient.invalidateQueries({ queryKey: ["shell-inbox-summary", workspaceId] });
    void queryClient.invalidateQueries({ queryKey: ["coordination-inbox"] });
    void queryClient.invalidateQueries({ queryKey: ["skybot-schedule-runs", workspaceId, schedule.id] });
  };

  const cancelMutation = useMutation({
    mutationFn: () => skybotScheduleCancelRun(encodeURIComponent(workspaceId), encodeURIComponent(schedule.id)),
    onSuccess: ({ data }) => {
      if (data?.canceled) {
        toast.success(t("skybot.schedules.runCancelled"));
      } else {
        toast.info(t("skybot.schedules.runCancelRequested"));
      }
      invalidateAll();
    },
    onError: (err) => toast.error(formatError(err, "skybot.schedules.operationFailed")),
  });

  const readMutation = useMutation({
    mutationFn: ({ runId, read }: { runId: string; read: boolean }) =>
      skybotScheduleRunMarkRead(encodeURIComponent(workspaceId), encodeURIComponent(runId), { read }),
    onSuccess: invalidateAll,
    onError: (err) => toast.error(formatError(err, "skybot.schedules.operationFailed")),
  });

  const archiveMutation = useMutation({
    mutationFn: (runId: string) => skybotScheduleRunArchive(encodeURIComponent(workspaceId), encodeURIComponent(runId)),
    onSuccess: () => {
      toast.success(t("skybot.schedules.archivedToast"));
      invalidateAll();
    },
    onError: (err) => toast.error(formatError(err, "skybot.schedules.operationFailed")),
  });

  const markAllReadMutation = useMutation({
    mutationFn: async (runIds: string[]) => {
      await Promise.all(
        runIds.map((runId) =>
          skybotScheduleRunMarkRead(encodeURIComponent(workspaceId), encodeURIComponent(runId), { read: true }),
        ),
      );
    },
    onSuccess: invalidateAll,
    onError: (err) => toast.error(formatError(err, "skybot.schedules.operationFailed")),
  });

  const runs = runsQuery.data ?? [];
  const latestRun = runs[0];
  const activeRun = runs.find((run) => isInFlightStatus(run.status));
  const hadActiveRunRef = useRef(false);
  const hasActive = Boolean(activeRun || schedule.activeRunId);

  useEffect(() => {
    const runningNow = Boolean(activeRun);
    if (hadActiveRunRef.current && !runningNow) {
      void queryClient.invalidateQueries({ queryKey: ["skybot-schedules", workspaceId] });
      void queryClient.invalidateQueries({ queryKey: ["skybot-schedule-triage", workspaceId] });
    }
    hadActiveRunRef.current = runningNow;
  }, [activeRun, queryClient, workspaceId]);
  const cancelPending = activeRun?.errorCode === "schedule.cancel_pending";
  const activeRunLabel = cancelPending
    ? t("skybot.schedules.detailCancelPending")
    : activeRun?.errorCode
      ? t("skybot.schedules.detailReconciliationPending")
      : t(activeRun?.status === "waking" ? "skybot.schedules.detailWaking" : "skybot.schedules.detailRunning");
  const unreadRuns = runs.filter((run) => run.triageState === "pending_review");
  const groups = groupRunsByDay(runs, new Date());
  const cadenceLabel = formatScheduleCadence(schedule, t, language);
  const statusTone = schedule.status === "completed" ? "muted" : schedule.enabled ? "success" : "muted";
  const statusText =
    schedule.status === "completed"
      ? t("skybot.schedules.statusCompleted")
      : schedule.enabled
        ? t("skybot.schedules.statusActive")
        : t("skybot.schedules.statusPaused");

  return (
    <aside
      aria-label={schedule.name}
      data-slot="skybot-schedule-detail"
      className="flex h-full min-h-0 w-80 shrink-0 flex-col border-l border-border bg-background @4xl/split:w-96"
    >
      <header className="shrink-0 space-y-2.5 border-b border-border px-5 py-4">
        <div className="flex items-start justify-between gap-2">
          <div className="flex min-w-0 flex-1 items-center gap-2 pt-0.5">
            <h2 className="m-0 min-w-0 truncate text-sm font-semibold text-foreground">{schedule.name}</h2>
            <Badge tone={statusTone} className="shrink-0 whitespace-nowrap">{statusText}</Badge>
          </div>
          <Button type="button" size="icon" variant="ghost" aria-label={t("skybot.schedules.closeDetail")} onClick={onClose}>
            <X className="size-4" aria-hidden="true" />
          </Button>
        </div>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="m-0 min-w-0 flex-1 truncate text-xs text-muted-foreground">
            {cadenceLabel} · {schedule.timezone}
          </p>
          <div className="flex shrink-0 items-center gap-1">
            {hasActive ? (
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={cancelMutation.isPending || cancelPending}
                onClick={() => cancelMutation.mutate()}
              >
                <Square className="size-3.5" aria-hidden="true" />
                {t("skybot.schedules.stopRun")}
              </Button>
            ) : (
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={runBusy || schedule.status === "completed"}
                onClick={onRunNow}
              >
                <Play className="size-3.5" aria-hidden="true" />
                {t("skybot.schedules.runNow")}
              </Button>
            )}
            <Button type="button" size="icon" variant="ghost" aria-label={t("skybot.schedules.editAction")} onClick={onEdit}>
              <Pencil className="size-4" aria-hidden="true" />
            </Button>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button type="button" size="icon" variant="ghost" aria-label={t("skybot.schedules.moreActions")}>
                  <MoreHorizontal className="size-4" aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                {schedule.status !== "completed" && (
                  <DropdownMenuItem disabled={toggleBusy} onSelect={onToggleEnabled}>
                    {schedule.enabled ? <Pause className="size-4" aria-hidden="true" /> : <Play className="size-4" aria-hidden="true" />}
                    {t(schedule.enabled ? "skybot.schedules.pauseAction" : "skybot.schedules.resumeAction")}
                  </DropdownMenuItem>
                )}
                <DropdownMenuItem variant="destructive" onSelect={onDelete}>
                  <Trash2 className="size-4" aria-hidden="true" />
                  {t("skybot.schedules.deleteAction")}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </div>
      </header>

      <div className="min-h-0 flex-1 space-y-6 overflow-y-auto px-5 py-4">
        {schedule.status === "completed" && schedule.completedReason && (
          <Alert>
            <Check className="size-4" aria-hidden="true" />
            <AlertDescription className="text-xs">
              {t("skybot.schedules.detailCompletedBanner", { reason: schedule.completedReason })}
            </AlertDescription>
          </Alert>
        )}

        <section className="space-y-2.5" aria-label={t("skybot.schedules.detailLatestUpdate")}>
          <h3 className="m-0 text-xs font-medium text-muted-foreground">{t("skybot.schedules.detailLatestUpdate")}</h3>
          {activeRun ? (
            <div className="rounded-lg border border-border bg-surface-subtle px-3.5 py-3 text-xs text-foreground">
              <div className="flex items-center gap-2 font-medium">
                <LoaderCircle className="size-3.5 shrink-0 animate-spin text-info" aria-hidden="true" />
                <span>{activeRunLabel}</span>
              </div>
              {activeRun.conversationId && (
                <div className="mt-2.5">
                  <Button asChild size="sm" variant="outline">
                    <Link to={conversationHref(workspaceId, activeRun.conversationId)}>
                      {t("skybot.schedules.openConversation")}
                      <ArrowUpRight className="size-3.5" aria-hidden="true" />
                    </Link>
                  </Button>
                </div>
              )}
            </div>
          ) : latestRun?.status === "failed" ? (
            <Alert variant="destructive">
              <CircleAlert className="size-4" aria-hidden="true" />
              <AlertTitle className="text-xs">{t("skybot.schedules.detailFailedTitle")}</AlertTitle>
              <AlertDescription className="mt-1 space-y-2.5 text-xs">
                <p className="m-0 break-words text-destructive">{latestRun.errorMessage || latestRun.errorCode}</p>
                <div className="flex flex-wrap items-center gap-2">
                  <Button type="button" size="sm" variant="outline" disabled={runBusy} onClick={onRunNow}>
                    {t("skybot.schedules.retryNow")}
                  </Button>
                  {latestRun.conversationId && (
                    <Button asChild size="sm" variant="ghost">
                      <Link to={conversationHref(workspaceId, latestRun.conversationId)}>
                        {t("skybot.schedules.openConversation")}
                        <ArrowUpRight className="size-3.5" aria-hidden="true" />
                      </Link>
                    </Button>
                  )}
                  {latestRun.triageState === "pending_review" && (
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      disabled={readMutation.isPending}
                      onClick={() => readMutation.mutate({ runId: latestRun.id, read: true })}
                    >
                      {t("skybot.schedules.markRead")}
                    </Button>
                  )}
                </div>
              </AlertDescription>
            </Alert>
          ) : latestRun ? (
            <div className="space-y-2.5 rounded-lg border border-border bg-surface-raised px-3.5 py-3">
              <div className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 items-center gap-1.5">
                  {latestRun.triageState === "pending_review" && (
                    <span className="size-2 shrink-0 rounded-full bg-info" aria-hidden="true" />
                  )}
                  <span className="truncate text-xs font-medium text-foreground">
                    {latestRun.inboxTitle || schedule.name}
                  </span>
                </div>
                <Badge tone={latestRun.outcome === "no_update" ? "muted" : "info"}>
                  {t(latestRun.outcome === "no_update" ? "skybot.schedules.outcomeNoUpdate" : "skybot.schedules.outcomeFinding")}
                </Badge>
              </div>
              <p className="m-0 break-words text-xs leading-5 text-muted-foreground">
                {latestRun.inboxSummary || t("skybot.schedules.detailNoSummary")}
              </p>
              <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                {latestRun.conversationId && (
                  <Button asChild size="sm" variant="outline">
                    <Link to={conversationHref(workspaceId, latestRun.conversationId)}>
                      {t("skybot.schedules.openConversation")}
                      <ArrowUpRight className="size-3.5" aria-hidden="true" />
                    </Link>
                  </Button>
                )}
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  disabled={readMutation.isPending}
                  onClick={() =>
                    readMutation.mutate({
                      runId: latestRun.id,
                      read: latestRun.triageState === "pending_review",
                    })
                  }
                >
                  {t(latestRun.triageState === "pending_review" ? "skybot.schedules.markRead" : "skybot.schedules.markUnread")}
                </Button>
                {latestRun.triageState !== "archived" && (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    disabled={archiveMutation.isPending}
                    onClick={() => archiveMutation.mutate(latestRun.id)}
                  >
                    <Archive className="size-3.5" aria-hidden="true" />
                    {t("skybot.schedules.archiveAction")}
                  </Button>
                )}
              </div>
            </div>
          ) : (
            <p className="m-0 text-xs text-muted-foreground">{t("skybot.schedules.detailNeverRun")}</p>
          )}
        </section>

        <section className="space-y-3 border-t border-border pt-4" aria-label={t("skybot.schedules.detailHistory")}>
          <div className="flex items-center justify-between gap-2">
            <h3 className="m-0 text-xs font-medium text-muted-foreground">{t("skybot.schedules.detailHistory")}</h3>
            <div className="flex items-center gap-1">
              {unreadRuns.length > 0 && (
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  disabled={markAllReadMutation.isPending}
                  onClick={() => markAllReadMutation.mutate(unreadRuns.map((run) => run.id))}
                >
                  <CheckCheck className="size-3.5" aria-hidden="true" />
                  {t("skybot.schedules.markAllRead")}
                </Button>
              )}
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t("skybot.schedules.runsRefresh")}
                disabled={runsQuery.isFetching}
                onClick={invalidateAll}
              >
                <RefreshCw className={cn("size-3.5", runsQuery.isFetching && "animate-spin")} aria-hidden="true" />
              </Button>
            </div>
          </div>

          {runsQuery.isPending ? (
            <PageState kind="loading" size="compact" title={t("common.loading")} />
          ) : runsQuery.isError ? (
            <PageState
              kind="error"
              size="compact"
              title={formatError(runsQuery.error, "skybot.schedules.runsLoadError")}
              action={
                <Button type="button" size="sm" variant="outline" onClick={() => void runsQuery.refetch()}>
                  {t("common.retry")}
                </Button>
              }
            />
          ) : groups.length === 0 ? (
            <p className="m-0 py-3 text-xs text-muted-foreground">{t("skybot.schedules.runsEmpty")}</p>
          ) : (
            <div className="space-y-4">
              {groups.map((group) => (
                <div key={group.key} className="space-y-1">
                  <p className="m-0 px-1 text-2xs font-medium text-muted-foreground">{t(GROUP_LABEL_KEY[group.key])}</p>
                  {group.items.map((run) => (
                    <SkybotScheduleRunRow
                      key={run.id}
                      workspaceId={workspaceId}
                      scheduleName={schedule.name}
                      run={run}
                      expanded={expandedRunId === run.id}
                      readPending={readMutation.isPending}
                      archivePending={archiveMutation.isPending}
                      onToggleExpand={() => setExpandedRunId((prev) => (prev === run.id ? null : run.id))}
                      onToggleRead={(read) => readMutation.mutate({ runId: run.id, read })}
                      onArchive={() => archiveMutation.mutate(run.id)}
                    />
                  ))}
                </div>
              ))}
            </div>
          )}
        </section>

        <section className="space-y-2 border-t border-border pt-4" aria-label={t("skybot.schedules.detailConfig")}>
          <h3 className="m-0 text-xs font-medium text-muted-foreground">{t("skybot.schedules.detailConfig")}</h3>
          <p className="m-0 whitespace-pre-wrap break-words text-xs leading-5 text-foreground">{schedule.prompt}</p>
          <div className="flex flex-wrap items-center gap-2 pt-1 text-xs text-muted-foreground">
            <span>{t(schedule.sessionMode === "thread" ? "skybot.schedules.sessionThread" : "skybot.schedules.sessionFresh")}</span>
            {schedule.autoArchive && <span>· {t("skybot.schedules.fieldAutoArchive")}</span>}
            {schedule.captureMemory && <span>· {t("skybot.schedules.fieldCaptureMemory")}</span>}
          </div>
        </section>
      </div>
    </aside>
  );
}
