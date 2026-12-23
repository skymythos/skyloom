import { useId, useRef, type ReactNode } from "react";
import { ChevronRight, MoreHorizontal } from "lucide-react";
import type { ChatProjectThread } from "../api/chat-projects";
import type { MessageKey } from "../lib/i18n";
import { threadBoardColumn, threadOverview } from "../lib/project-thread-overview";
import { cn } from "../lib/utils";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { ThreadLifecycleAction } from "./project-thread-detail";
import { threadColumns } from "./project-thread-filters";
import { useI18n } from "./use-i18n";

export function isExecuting(thread: ChatProjectThread) {
  const execution = threadOverview(thread)?.executionState;
  return ["running", "queued", "cancel_requested"].includes(execution ?? "") || thread.activeTurnCount > 0 || thread.lastTurnStatus === "running" || thread.lastTurnStatus === "queued";
}
export function threadStatus(thread: ChatProjectThread): MessageKey {
  if (thread.archived) return "chat.threads.closed";
  if (thread.kind === "discussion") return "chat.threads.discussion";
  if (thread.state === "failed") return "chat.threads.status.workspaceFailed";
  if (thread.state !== "active") return `chat.threads.status.${thread.state}`;
  return activeThreadStatus(thread);
}
function activeThreadStatus(thread: ChatProjectThread): MessageKey {
  const execution = threadOverview(thread)?.executionState;
  const states = { cancel_requested: "stopping", waiting_input: "waitingInput", unknown: "unknown", queued: "queued" } as const;
  if (execution && execution in states) return `chat.threads.status.${states[execution as keyof typeof states]}`;
  if (thread.lastTurnStatus === "queued") return "chat.threads.status.queued";
  if (isExecuting(thread)) return "chat.threads.status.running";
  if (thread.reviewStatus === "rejected") return "chat.threads.status.rejected";
  if (threadBoardColumn(thread) === "done") return "chat.threads.column.done";
  const outcomes = { failed: "failed", cancelled: "canceled", succeeded: "succeeded" } as const;
  if (execution && execution in outcomes) return `chat.threads.status.${outcomes[execution as keyof typeof outcomes]}`;
  return legacyThreadStatus(thread);
}
function legacyThreadStatus(thread: ChatProjectThread): MessageKey {
  if (!threadOverview(thread) && thread.lastTurnStatus === "canceled") return "chat.threads.status.unknown";
  return thread.lastTurnStatus ? `chat.threads.status.${thread.lastTurnStatus}` : "chat.threads.status.empty";
}
function cardBadgeTone(thread: ChatProjectThread, pendingApproval?: boolean) {
  const column = threadBoardColumn(thread);
  const execution = threadOverview(thread)?.executionState;
  if (pendingApproval) return "approval" as const;
  if (execution === "failed" || thread.state === "failed" || thread.lastTurnStatus === "failed") return "destructive" as const;
  if (column === "blocked") return "warning" as const;
  if (column === "review") return "review" as const;
  if (column === "progress") return "info" as const;
  if (column === "done") return "success" as const;
  return "muted" as const;
}

export type ItemActions = { dispatchFor: (thread: ChatProjectThread) => ReactNode; onOpen: (thread: ChatProjectThread, workspace: boolean) => void; onCleanup: (thread: ChatProjectThread, origin?: HTMLElement | null) => void; onLifecycleChanged?: () => void };
export function ProjectThreadItems({ items, view, selectedId, pendingApprovalThreadIds, onInspect, ...actions }: ItemActions & {
  items: ChatProjectThread[];
  view: "list" | "kanban";
  selectedId?: string;
  pendingApprovalThreadIds?: ReadonlySet<string>;
  onInspect?: (thread: ChatProjectThread) => void;
}) {
  const { t } = useI18n();
  if (view === "list") return <div data-slot="project-threads-columns" data-view={view} className="min-w-0 px-4">{items.map(thread => <ThreadCard key={thread.id} thread={thread} selected={selectedId === thread.id} pendingApproval={pendingApprovalThreadIds?.has(thread.id)} onInspect={onInspect} {...actions} />)}</div>;
  const columns = items.some(thread => threadBoardColumn(thread) === "cancelled") ? [...threadColumns, "cancelled" as const] : threadColumns;
  return <div data-slot="project-threads-columns" data-view={view} className="flex w-max min-w-full items-start gap-3 p-3">{columns.map(column => <section key={column} aria-label={t(`chat.threads.column.${column}`)} className="w-52 min-w-0 space-y-3"><h3 className="text-xs font-semibold">{t(`chat.threads.column.${column}`)} <span className="ml-1 font-normal text-muted-foreground">{items.filter(thread => threadBoardColumn(thread) === column).length}</span></h3>{items.filter(thread => threadBoardColumn(thread) === column).map(thread => <ThreadCard key={thread.id} thread={thread} kanban selected={selectedId === thread.id} pendingApproval={pendingApprovalThreadIds?.has(thread.id)} onInspect={onInspect} {...actions} />)}</section>)}</div>;
}
function ThreadCard({ thread, kanban = false, selected = false, pendingApproval = false, onInspect, dispatchFor, onOpen, onCleanup, onLifecycleChanged }: ItemActions & {
  thread: ChatProjectThread;
  kanban?: boolean;
  selected?: boolean;
  pendingApproval?: boolean;
  onInspect?: (thread: ChatProjectThread) => void;
}) {
  const { t, formatDateTime } = useI18n();
  const menuId = useId();
  const triggerRef = useRef<HTMLButtonElement>(null);
  const overview = threadOverview(thread);
  const progressAt = overview?.lastProgressAt || overview?.progress?.occurredAt;
  const column = threadBoardColumn(thread);
  const tone = cardBadgeTone(thread, pendingApproval);
  const statusKey = pendingApproval ? "chat.sidebar.awaiting_approval" : !thread.archived && thread.kind !== "discussion" && thread.state === "active" && column === "review" ? "chat.threads.column.review" : threadStatus(thread);
  const handleSelect = () => (onInspect ? onInspect(thread) : onOpen(thread, false));
  return <article aria-label={thread.title} data-selected={selected || undefined} className={cn("min-w-0 py-4", kanban ? "rounded-lg border border-border px-3" : "border-b border-border last:border-0", selected && "border-l-2 border-l-console-action bg-surface-selected pl-2")}>
    <div className="mb-2 flex min-w-0 items-center gap-2"><Badge tone={tone} className="min-w-0 truncate text-2xs font-normal">{t(statusKey)}</Badge>{thread.source && <span className="text-2xs text-muted-foreground">{t(`chat.threads.source.${thread.source}`)}</span>}{progressAt && <time className="ml-auto shrink-0 text-2xs text-muted-foreground" dateTime={progressAt} title={t("chat.threads.lastProgress")}>{formatDateTime(progressAt, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" })}</time>}
      <DropdownMenu><DropdownMenuTrigger asChild><Button size="icon" variant="ghost" className={cn("size-6 shrink-0", !progressAt && "ml-auto")} aria-label={t("chat.threads.moreActions", { name: thread.title })} id={menuId} ref={triggerRef}><MoreHorizontal className="size-3.5" /></Button></DropdownMenuTrigger><DropdownMenuContent align="end" aria-labelledby={menuId}><ThreadActions thread={thread} onLifecycleChanged={onLifecycleChanged} onOpen={onOpen} onCleanup={target => onCleanup(target, triggerRef.current)} /></DropdownMenuContent></DropdownMenu>
    </div>
    <Button type="button" variant="ghost" className="block h-auto w-full min-w-0 justify-start rounded px-0 py-0 text-left font-normal whitespace-normal outline-none hover:bg-transparent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring" onClick={handleSelect}><span className="flex items-start gap-2"><span className="min-w-0 flex-1 break-words text-sm font-medium leading-6">{thread.title}</span><ChevronRight className="mt-1 size-3.5 shrink-0 text-muted-foreground" /></span><span className="mt-1 block line-clamp-2 break-words text-xs leading-6 text-muted-foreground">{overview?.progress?.summary || thread.objective}</span></Button>
    {thread.kind !== "discussion" && !thread.archived && dispatchFor(thread)}
  </article>;
}
export function ThreadActions({ thread, onOpen, onCleanup, onLifecycleChanged, onRename }: Pick<ItemActions, "onOpen" | "onCleanup" | "onLifecycleChanged"> & { thread: ChatProjectThread; onRename?: () => void }) {
  const { t } = useI18n();
  const readOnly = thread.archived || thread.state === "cleaned" || thread.state === "cleaning";
  const blocked = isExecuting(thread) || thread.state === "preparing";
  return <><DropdownMenuItem onSelect={() => onOpen(thread, false)}>{t(readOnly ? "chat.threads.history" : "chat.threads.chat")}</DropdownMenuItem><DropdownMenuItem onSelect={() => onOpen(thread, true)}>{t(readOnly ? "chat.threads.snapshot" : "chat.threads.workspace")}</DropdownMenuItem>{onRename && <DropdownMenuItem onSelect={onRename}>{t("chat.threadHub.triage.rename")}</DropdownMenuItem>}{thread.kind !== "discussion" && !thread.archived && thread.state !== "cleaned" && <DropdownMenuItem disabled={blocked} title={blocked ? t("chat.threads.runningProtection") : undefined} onSelect={() => onCleanup(thread)}>{t("chat.threads.cleanup")}</DropdownMenuItem>}<ThreadLifecycleAction thread={thread} onChanged={onLifecycleChanged} menu /></>;
}
