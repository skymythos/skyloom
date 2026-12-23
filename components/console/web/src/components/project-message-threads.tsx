import {
  AlertTriangle, Archive, ArrowUpRight, CheckCircle, ClipboardCheck,
  Clock3, GitBranch, LoaderCircle, MessageCircleQuestion,
} from "lucide-react";
import type { ChatProjectThread } from "../api/chat-projects";
import type { MessageKey } from "../lib/i18n";
import { meaningfulThreadProgressSummary } from "../lib/i18n/project-thread-progress-summary";
import { threadOverview } from "../lib/project-thread-overview";
import type { ChatMessageThreadReference } from "../lib/types";
import { cn } from "../lib/utils";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

type ThreadLinkStatus = {
  icon: typeof GitBranch;
  iconTone: string;
  labelKey?: MessageKey;
  badgeTone?: "default" | "destructive" | "success" | "warning" | "review" | "info" | "muted";
};

function resolveThreadLinkStatus(thread?: ChatProjectThread): ThreadLinkStatus {
  if (!thread) return { icon: GitBranch, iconTone: "text-muted-foreground" };
  if (thread.archived) return { icon: Archive, iconTone: "text-muted-foreground", labelKey: "chat.threads.closed", badgeTone: "muted" };
  if (thread.kind === "discussion") return { icon: GitBranch, iconTone: "text-muted-foreground" };
  const overview = threadOverview(thread);
  const exec = overview?.executionState;
  const reviewState = overview?.reviewState ?? thread.reviewStatus;
  const boardColumn = overview?.boardColumn;
  if (exec === "waiting_input") return { icon: MessageCircleQuestion, iconTone: "text-warning", labelKey: "chat.sidebar.waiting_input", badgeTone: "warning" };
  if (exec === "failed" || thread.state === "failed" || thread.lastTurnStatus === "failed") return { icon: AlertTriangle, iconTone: "text-destructive", labelKey: "chat.sidebar.failed", badgeTone: "destructive" };
  if (thread.state === "preparing") return { icon: LoaderCircle, iconTone: "animate-spin text-info", labelKey: "chat.sidebar.preparing", badgeTone: "info" };
  if (exec === "running" || thread.activeTurnCount > 0 || thread.lastTurnStatus === "running") return { icon: LoaderCircle, iconTone: "animate-spin text-info", labelKey: "chat.sidebar.running", badgeTone: "info" };
  if (exec === "queued" || thread.lastTurnStatus === "queued") return { icon: Clock3, iconTone: "text-muted-foreground", labelKey: "chat.sidebar.queued", badgeTone: "muted" };
  if (reviewState === "accepted" || boardColumn === "done") return { icon: CheckCircle, iconTone: "text-success", labelKey: "chat.threads.column.done", badgeTone: "success" };
  if (reviewState === "pending" || boardColumn === "review") return { icon: ClipboardCheck, iconTone: "text-review", labelKey: "chat.threads.column.review", badgeTone: "review" };
  return { icon: GitBranch, iconTone: "text-muted-foreground" };
}

export function ProjectMessageThreads({ references, projectId, threads, compactThreadIds, onOpen }: {
  references: ChatMessageThreadReference[];
  projectId: string;
  threads?: readonly ChatProjectThread[];
  compactThreadIds?: ReadonlySet<string>;
  onOpen: (conversationId: string) => void;
}) {
  const { t } = useI18n();
  const targets = new Map<string, ChatMessageThreadReference>();
  for (const reference of references) {
    if (reference.projectId === projectId && reference.conversationId && (reference.relation === "dispatch" || reference.relation === "receipt")) targets.set(reference.conversationId, reference);
  }
  if (!targets.size) return null;
  const threadById = new Map(threads?.map(thread => [thread.id, thread]));
  return <div className="mt-3 flex min-w-0 flex-col gap-1.5" data-slot="message-thread-links">
    {[...targets.values()].map(reference => {
      const matchedThread = threadById.get(reference.conversationId);
      const matchedOverview = matchedThread ? threadOverview(matchedThread) : undefined;
      const displayTitle = reference.title || matchedThread?.title || reference.conversationId;
      const compact = Boolean(compactThreadIds?.has(reference.conversationId));
      const isActive = matchedThread?.state === "preparing"
        || matchedOverview?.executionState === "running"
        || matchedOverview?.executionState === "queued"
        || (matchedThread?.activeTurnCount ?? 0) > 0
        || matchedThread?.lastTurnStatus === "running"
        || matchedThread?.lastTurnStatus === "queued";
      const progressSummary = meaningfulThreadProgressSummary(matchedOverview?.progress?.summary);
      const deliverySummary = matchedOverview?.latestDelivery?.summary?.trim() || undefined;
      const summary = compact ? undefined : isActive ? (progressSummary || deliverySummary) : (deliverySummary || progressSummary);
      const status = compact
        ? { icon: GitBranch, iconTone: "text-muted-foreground" }
        : resolveThreadLinkStatus(matchedThread);
      const Icon = status.icon;
      return <Button
        key={reference.conversationId}
        type="button"
        variant="outline"
        title={displayTitle}
        data-thread-link-compact={compact ? "true" : undefined}
        aria-label={t("chat.sidebar.viewThread", { title: reference.title || reference.conversationId })}
        onClick={() => onOpen(reference.conversationId)}
        className={cn(
          "group flex h-auto min-w-0 items-center justify-start rounded-lg border-border bg-surface-subtle text-left font-normal whitespace-normal hover:bg-surface-hover",
          compact ? "w-fit max-w-full gap-2 px-3 py-1.5" : "w-full max-w-xl gap-2.5 px-3 py-2",
        )}
      >
        <Icon className={cn(compact ? "size-3.5" : "size-4", "shrink-0", status.iconTone)} aria-hidden="true" />
        <span className="min-w-0 flex-1">
          <span className="block truncate text-xs font-medium text-foreground">{displayTitle}</span>
          {summary && <span className="mt-0.5 block truncate text-2xs text-muted-foreground">{summary}</span>}
        </span>
        <span className="flex shrink-0 items-center gap-1.5">
          {status.labelKey && <Badge tone={status.badgeTone} className="text-3xs font-normal">{t(status.labelKey)}</Badge>}
          <ArrowUpRight className="size-3.5 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:-translate-y-0.5" aria-hidden="true" />
        </span>
      </Button>;
    })}
  </div>;
}
