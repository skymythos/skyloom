import {
  AlertTriangle,
  Archive,
  CheckCircle,
  CirclePause,
  ClipboardCheck,
  LoaderCircle,
  MessageCircleQuestion,
  MessageSquare,
  ShieldAlert,
} from "lucide-react";
import type { ChatProjectThread } from "../api/chat-projects";
import type { MessageKey } from "../lib/i18n";
import { threadBoardColumn, threadOverview } from "../lib/project-thread-overview";
import {
  formatRelativeThreadTime,
  isFailedTriageThread,
  isRunningOrQueuedThread,
  isWaitingInputThread,
  triageGroupOf,
} from "../lib/project-thread-triage";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";
import { threadStatus } from "./project-thread-list";
import { useI18n } from "./use-i18n";

const KANBAN_COLUMNS = ["todo", "progress", "blocked", "review", "done"] as const;

export type TriageRowVisual = {
  Icon: typeof AlertTriangle;
  tone: string;
  tagKey?: MessageKey;
  tagClass?: string;
  spin?: boolean;
};

export function resolveTriageRowVisual(thread: ChatProjectThread, pendingApproval: boolean): TriageRowVisual {
  const group = triageGroupOf(thread, pendingApproval ? new Set([thread.id]) : new Set());
  if (group === "attention") {
    if (isWaitingInputThread(thread)) {
      return { Icon: MessageCircleQuestion, tone: "text-warning", tagKey: "chat.sidebar.tag.waiting_input", tagClass: "bg-warning-soft text-warning" };
    }
    if (pendingApproval && !isFailedTriageThread(thread)) {
      return { Icon: ShieldAlert, tone: "text-approval", tagKey: "chat.sidebar.tag.awaiting_approval", tagClass: "bg-approval-soft text-approval" };
    }
    if (isFailedTriageThread(thread)) {
      return { Icon: AlertTriangle, tone: "text-destructive", tagKey: "chat.sidebar.tag.failed", tagClass: "bg-destructive-soft text-destructive" };
    }
    return { Icon: AlertTriangle, tone: "text-warning", tagKey: "chat.sidebar.tag.blocked", tagClass: "bg-warning-soft text-warning" };
  }
  if (group === "review") return { Icon: ClipboardCheck, tone: "text-review", tagKey: "chat.sidebar.tag.review", tagClass: "bg-review-soft text-review" };
  if (group === "resolved") return { Icon: CheckCircle, tone: "text-success" };
  if (group === "discussion") return { Icon: MessageSquare, tone: "text-muted-foreground" };
  if (group === "archived") return { Icon: Archive, tone: "text-muted-foreground" };
  if (group === "cancelled") return { Icon: CirclePause, tone: "text-muted-foreground" };
  return { Icon: LoaderCircle, tone: "text-info", spin: isRunningOrQueuedThread(thread) };
}

export function ProjectThreadsTriageKanban({
  items,
  pendingApprovalIds,
  selectedId,
  onInspect,
}: {
  items: ChatProjectThread[];
  pendingApprovalIds: ReadonlySet<string>;
  selectedId?: string;
  onInspect: (thread: ChatProjectThread) => void;
}) {
  const { t, formatDateTime } = useI18n();
  const executionItems = items.filter((item) => item.kind !== "discussion");
  const columns = executionItems.some((item) => threadBoardColumn(item) === "cancelled")
    ? ([...KANBAN_COLUMNS, "cancelled"] as const)
    : KANBAN_COLUMNS;

  return (
    <div data-slot="project-threads-columns" data-view="kanban" className="flex w-max min-w-full items-start gap-2.5 p-4">
      {columns.map((column) => {
        const colItems = executionItems.filter((item) => threadBoardColumn(item) === column);
        return (
          <section key={column} aria-label={t(`chat.threads.column.${column}`)} className="w-56 shrink-0 space-y-2 rounded-lg bg-surface-subtle p-2">
            <h3 className="flex items-center justify-between px-1 text-xs font-semibold text-foreground">
              <span>{t(`chat.threads.column.${column}`)}</span>
              <span className="font-normal tabular-nums text-muted-foreground">{colItems.length}</span>
            </h3>
            {!colItems.length && <p className="px-1 py-2 text-2xs text-muted-foreground">{t("chat.threadHub.triage.emptyColumn")}</p>}
            {colItems.map((thread) => {
              const visual = resolveTriageRowVisual(thread, pendingApprovalIds.has(thread.id));
              const Icon = visual.Icon;
              const overview = threadOverview(thread);
              const time = overview?.lastProgressAt || thread.updatedAt;
              const selected = selectedId === thread.id;
              return (
                <article
                  key={thread.id}
                  aria-label={thread.title}
                  data-selected={selected || undefined}
                  className={cn(
                    "space-y-1.5 rounded-lg border border-border-soft bg-surface-raised p-2.5 transition-colors hover:border-border-strong",
                    selected && "border-console-action bg-surface-selected",
                  )}
                >
                  <div className="flex items-center justify-between gap-2 text-2xs text-muted-foreground">
                    <span className={cn("inline-flex items-center gap-1 font-medium", visual.tone)}>
                      <Icon className={cn("size-3 shrink-0", visual.spin && "animate-spin")} aria-hidden="true" />
                      {visual.tagKey ? t(visual.tagKey) : t(threadStatus(thread))}
                    </span>
                    {time && <time dateTime={time}>{formatRelativeThreadTime(time, t, formatDateTime)}</time>}
                  </div>
                  <Button
                    type="button"
                    variant="ghost"
                    onClick={() => onInspect(thread)}
                    className="block h-auto w-full justify-start px-0 py-0 text-left text-xs font-semibold leading-snug whitespace-normal text-foreground outline-none hover:bg-transparent hover:text-console-action focus-visible:ring-3 focus-visible:ring-focus-soft"
                  >
                    {thread.title}
                  </Button>
                  <p className="line-clamp-2 text-2xs text-console-secondary">
                    {overview?.blocker?.reason || overview?.progress?.summary || thread.objective}
                  </p>
                </article>
              );
            })}
          </section>
        );
      })}
    </div>
  );
}
