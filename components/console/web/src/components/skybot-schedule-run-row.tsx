import { ArrowUpRight } from "lucide-react";
import { Link } from "react-router-dom";
import type { SkybotScheduleRun } from "../api/generated/models";
import { formatRelativeScheduleTime } from "../lib/skybot-schedule-cadence";
import { cn } from "../lib/utils";
import { scheduleRunStatusKey, scheduleRunStatusTone } from "./skybot-schedule-dialogs";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

function scheduleConversationHref(workspaceId: string, conversationId?: string): string {
  const base = `/w/${encodeURIComponent(workspaceId)}/chat`;
  if (!conversationId) return base;
  return `${base}?conversation=${encodeURIComponent(conversationId)}&mode=agent`;
}

function scheduleRunStatusDotClass(status: string, outcome?: string): string {
  if (status === "failed" || outcome === "failed") return "bg-destructive";
  if (status === "running" || status === "waking" || status === "claimed") return "bg-info";
  if (outcome === "finding") return "bg-success";
  return "bg-muted-foreground/50";
}

export function SkybotScheduleRunRow({
  workspaceId,
  scheduleName,
  run,
  expanded,
  readPending,
  archivePending,
  onToggleExpand,
  onToggleRead,
  onArchive,
}: {
  workspaceId: string;
  scheduleName: string;
  run: SkybotScheduleRun;
  expanded: boolean;
  readPending: boolean;
  archivePending: boolean;
  onToggleExpand: () => void;
  onToggleRead: (read: boolean) => void;
  onArchive: () => void;
}) {
  const { t, language, formatDateTime } = useI18n();
  const unread = run.triageState === "pending_review";
  const rowLabel =
    run.status === "failed"
      ? run.errorMessage || t(scheduleRunStatusKey(run.status))
      : run.inboxTitle && run.inboxTitle !== scheduleName
        ? run.inboxTitle
        : run.inboxSummary || t(scheduleRunStatusKey(run.status));

  return (
    <div className="rounded-md transition-colors hover:bg-surface-hover">
      <Button
        type="button"
        variant="ghost"
        aria-expanded={expanded}
        className="h-auto w-full justify-start gap-2.5 px-2 py-2 text-left text-xs font-normal"
        onClick={onToggleExpand}
      >
        <span className={cn("size-2 shrink-0 rounded-full", scheduleRunStatusDotClass(run.status, run.outcome))} aria-hidden="true" />
        <span
          data-allow-truncate=""
          className={cn(
            "min-w-0 flex-1 truncate font-medium",
            run.status === "failed" ? "text-destructive" : "text-foreground",
          )}
        >
          {rowLabel}
        </span>
        {unread && <span className="size-1.5 shrink-0 rounded-full bg-info" aria-hidden="true" />}
        {run.collapsedCount > 0 && (
          <Badge tone="warning">{t("skybot.schedules.collapsedBadge", { count: run.collapsedCount })}</Badge>
        )}
        <span className="shrink-0 tabular-nums text-muted-foreground">
          {formatRelativeScheduleTime(run.startedAt || run.scheduledFor, new Date(), t, language)}
        </span>
      </Button>
      {expanded && (
        <div className="space-y-2 border-t border-border-soft px-3 py-2.5 text-xs">
          <div className="flex flex-wrap items-center gap-2 text-muted-foreground">
            <Badge tone={scheduleRunStatusTone(run.status)}>{t(scheduleRunStatusKey(run.status))}</Badge>
            <span>{formatDateTime(run.scheduledFor)}</span>
            {run.triageState === "archived" && <Badge tone="muted">{t("skybot.schedules.triageArchived")}</Badge>}
          </div>
          {(run.errorMessage || run.inboxSummary) && (
            <p className={cn("m-0 break-words leading-5", run.status === "failed" ? "text-destructive" : "text-muted-foreground")}>
              {run.errorMessage || run.inboxSummary}
            </p>
          )}
          <div className="flex flex-wrap items-center gap-1.5">
            {run.conversationId && (
              <Button asChild size="sm" variant="outline">
                <Link to={scheduleConversationHref(workspaceId, run.conversationId)}>
                  {t("skybot.schedules.openConversation")}
                  <ArrowUpRight className="size-3.5" aria-hidden="true" />
                </Link>
              </Button>
            )}
            {run.triageState !== "none" && (
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={readPending}
                onClick={() => onToggleRead(unread)}
              >
                {t(unread ? "skybot.schedules.markRead" : "skybot.schedules.markUnread")}
              </Button>
            )}
            {run.status !== "failed" && run.triageState !== "archived" && run.triageState !== "none" && (
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={archivePending}
                onClick={onArchive}
              >
                {t("skybot.schedules.archiveAction")}
              </Button>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
