import { useRef, useState } from "react";
import { AlertTriangle, Archive, CheckCircle, ChevronDown, ChevronRight, CirclePause, ClipboardCheck, ListFilter, LoaderCircle, MessageCircleQuestion, MessageSquare, MoreHorizontal, RefreshCw, ShieldAlert, X } from "lucide-react";
import type { ChatProjectThread } from "../api/chat-projects";
import { threadBoardColumn, threadOverview } from "../lib/project-thread-overview";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./ui/tooltip";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { useI18n } from "./use-i18n";
import { ThreadActions, threadStatus, type ItemActions } from "./project-thread-list";

const groups = ["attention", "review", "working", "resolved", "cancelled", "discussion", "archived"] as const;
type Group = typeof groups[number];
export function threadHubGroup(thread: ChatProjectThread): Group {
  const column = threadBoardColumn(thread);
  if (thread.archived) return "archived";
  if (column === "discussion") return "discussion";
  if (column === "cancelled") return "cancelled";
  if (column === "done") return "resolved";
  if (column === "review") return "review";
  if (column === "blocked") return "attention";
  return "working";
}

function rowVisual(thread: ChatProjectThread, group: Group, pendingApproval?: boolean) {
  const overview = threadOverview(thread);
  const failed = overview?.executionState === "failed" || thread.state === "failed" || thread.lastTurnStatus === "failed";
  const waitingInput = overview?.executionState === "waiting_input";
  if (group === "attention") {
    if (waitingInput) return { Icon: MessageCircleQuestion, tone: "text-warning" };
    if (pendingApproval && !failed) return { Icon: ShieldAlert, tone: "text-approval" };
    if (failed) return { Icon: AlertTriangle, tone: "text-destructive" };
    return { Icon: AlertTriangle, tone: "text-warning" };
  }
  if (group === "review") return { Icon: ClipboardCheck, tone: "text-review" };
  if (group === "resolved") return { Icon: CheckCircle, tone: "text-success" };
  if (group === "discussion") return { Icon: MessageSquare, tone: "text-muted-foreground" };
  if (group === "archived") return { Icon: Archive, tone: "text-muted-foreground" };
  if (group === "cancelled") return { Icon: CirclePause, tone: "text-muted-foreground" };
  return { Icon: LoaderCircle, tone: "text-info" };
}

export function ProjectThreadHub({ items, selectedId, pendingApprovalThreadIds, onInspect, ...actions }: ItemActions & {
  items: ChatProjectThread[];
  selectedId?: string;
  pendingApprovalThreadIds?: ReadonlySet<string>;
  onInspect?: (thread: ChatProjectThread) => void;
}) {
  return <div data-slot="project-thread-hub" className="space-y-3 p-3">{groups.filter(group => items.some(thread => threadHubGroup(thread) === group)).map(group => <ThreadGroup key={group} group={group} items={items.filter(thread => threadHubGroup(thread) === group)} selectedId={selectedId} pendingApprovalThreadIds={pendingApprovalThreadIds} onInspect={onInspect} {...actions} />)}</div>;
}
function ThreadGroup({ group, items, selectedId, pendingApprovalThreadIds, onInspect, ...actions }: ItemActions & {
  group: Group;
  items: ChatProjectThread[];
  selectedId?: string;
  pendingApprovalThreadIds?: ReadonlySet<string>;
  onInspect?: (thread: ChatProjectThread) => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(true);
  const [limit, setLimit] = useState(5);
  const title = t(`chat.threadHub.${group}`);
  return <section aria-label={title} className="min-w-0">
    <Button variant="ghost" size="xs" className="w-full justify-start gap-2 bg-muted/40 px-2 text-xs font-medium" aria-expanded={open} onClick={() => setOpen(value => !value)}>{open ? <ChevronDown className="size-3" /> : <ChevronRight className="size-3" />}{title}<span className="text-muted-foreground">{items.length}</span></Button>
    {open && items.slice(0, limit).map(thread => <CompactThreadRow key={thread.id} thread={thread} selected={selectedId === thread.id} pendingApproval={pendingApprovalThreadIds?.has(thread.id)} onInspect={onInspect} {...actions} />)}
    {open && items.length > limit && <Button size="xs" variant="ghost" className="w-full text-muted-foreground" onClick={() => setLimit(value => value + 5)}>{t("chat.threadHub.more", { count: items.length - limit })}</Button>}
  </section>;
}
function CompactThreadRow({ thread, selected, pendingApproval, onInspect, onOpen, onCleanup, onLifecycleChanged, dispatchFor }: ItemActions & {
  thread: ChatProjectThread;
  selected?: boolean;
  pendingApproval?: boolean;
  onInspect?: (thread: ChatProjectThread) => void;
}) {
  const { t, formatDateTime } = useI18n();
  const menuRef = useRef<HTMLButtonElement>(null);
  const overview = threadOverview(thread);
  const time = overview?.lastProgressAt || thread.updatedAt;
  const group = threadHubGroup(thread);
  const { Icon, tone } = rowVisual(thread, group, pendingApproval);
  const summary = overview?.blocker?.reason || overview?.progress?.summary || thread.objective;
  const statusKey = pendingApproval && group === "attention" ? "chat.sidebar.awaiting_approval" : threadStatus(thread);
  const handleSelect = () => (onInspect ? onInspect(thread) : onOpen(thread, false));
  return <article aria-label={thread.title} data-selected={selected || undefined} className={cn("group min-w-0 rounded-lg border-l-2 border-transparent px-2 py-3 hover:bg-muted/30 focus-within:bg-muted/30", selected && "border-l-console-action bg-surface-selected hover:bg-surface-selected")}>
    <div className="flex min-w-0 items-start gap-2">
      <Icon aria-hidden="true" className={cn("mt-1 size-3.5 shrink-0", tone, group === "working" && "animate-spin")} />
      <Button variant="ghost" className="h-auto min-w-0 flex-1 flex-col items-stretch gap-1 whitespace-normal p-0 text-left" onClick={handleSelect}>
        <span className="break-words text-xs font-medium">{thread.title}</span>
        <span className="break-words text-xs font-normal text-muted-foreground">{summary}</span>
        {overview?.blocker?.nextAction && <span className="break-words text-xs font-normal text-foreground">{overview.blocker.nextAction}</span>}
        <span className="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-2xs font-normal text-muted-foreground"><span className={tone}>{t(statusKey)}</span>{time && <time dateTime={time}>{t("chat.threadHub.updated")} {formatDateTime(time, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" })}</time>}</span>
        {group === "attention" && <span className="text-xs font-medium text-console-action">{t("chat.threadHub.details")}</span>}
      </Button>
      <DropdownMenu><DropdownMenuTrigger asChild><Button ref={menuRef} size="icon" variant="ghost" className="size-6 shrink-0 opacity-0 focus-visible:opacity-100 group-hover:opacity-100 data-[state=open]:opacity-100" aria-label={t("chat.threads.moreActions", { name: thread.title })}><MoreHorizontal className="size-3.5" /></Button></DropdownMenuTrigger><DropdownMenuContent align="end"><ThreadActions thread={thread} onOpen={onOpen} onCleanup={target => onCleanup(target, menuRef.current)} onLifecycleChanged={onLifecycleChanged} /></DropdownMenuContent></DropdownMenu>
    </div>
    {dispatchFor(thread)}
  </article>;
}

type HubToolbarProps = {
  tab: "threads" | "pr"; onTabChange: (tab: "threads" | "pr") => void;
  layout: "overview" | "list" | "kanban"; onLayoutChange: (layout: "overview" | "list" | "kanban") => void;
  count: number; totalCount?: number; onToggleFilters: () => void; filtered: boolean; filtersOpen: boolean;
  refreshing: boolean; onRefresh: () => void; onClose?: () => void; closeDisabled: boolean; title: string;
};
export function ProjectThreadHubToolbar(props: HubToolbarProps) {
  const { t } = useI18n();
  return <TooltipProvider><header data-slot="project-threads-toolbar" className="flex h-12 shrink-0 items-center gap-1 border-b border-border px-3">
    <Tabs value={props.tab} onValueChange={value => props.onTabChange(value as "threads" | "pr")} className="mr-auto h-full min-w-0"><TabsList variant="underline" className="h-full min-h-0 gap-3 border-b-0" aria-label={t("chat.threadHub.overview")}><TabsTrigger variant="underline" value="threads" className="h-full text-xs">{t("chat.threads.trigger")} <span className="text-2xs font-normal text-muted-foreground" title={t("chat.threadHub.count", { count: props.count, total: props.totalCount ?? props.count })} aria-label={t("chat.threadHub.count", { count: props.count, total: props.totalCount ?? props.count })}>{props.count}{props.totalCount !== undefined && props.totalCount !== props.count ? ` / ${props.totalCount}` : ""}</span></TabsTrigger><TabsTrigger variant="underline" value="pr" className="h-full text-xs">{t("chat.threadHub.pr")}</TabsTrigger></TabsList></Tabs>
    {props.tab === "threads" && <Tooltip><TooltipTrigger asChild><Button size="icon" variant={props.filtered ? "secondary" : "ghost"} className="size-7 shrink-0" aria-label={t("chat.threads.filters")} aria-expanded={props.filtersOpen} onClick={props.onToggleFilters}><ListFilter className="size-3.5" />{props.filtered && <span className="size-1 rounded-full bg-current" aria-label={t("chat.threads.filtersActive")} />}</Button></TooltipTrigger><TooltipContent>{t("chat.threads.filters")}</TooltipContent></Tooltip>}
    {props.tab === "threads" && <Tooltip><TooltipTrigger asChild><Button size="icon" variant="ghost" className="size-7 shrink-0" aria-label={t("chat.threads.refresh")} disabled={props.refreshing} onClick={props.onRefresh}><RefreshCw className="size-3.5" /></Button></TooltipTrigger><TooltipContent>{t("chat.threads.refresh")}</TooltipContent></Tooltip>}
    {props.tab === "threads" && <DropdownMenu><DropdownMenuTrigger asChild><Button size="icon" variant="ghost" className="size-7 shrink-0" aria-label={t("chat.threadHub.options")}><MoreHorizontal className="size-3.5" /></Button></DropdownMenuTrigger><DropdownMenuContent align="end">
      {(["overview", "list", "kanban"] as const).map(layout => <DropdownMenuItem key={layout} onSelect={() => { props.onTabChange("threads"); props.onLayoutChange(layout); }}>{t(layout === "overview" ? "chat.threadHub.overview" : `chat.threads.${layout}`)}</DropdownMenuItem>)}
    </DropdownMenuContent></DropdownMenu>}
    {props.onClose && <Button size="icon" variant="ghost" className="size-7 shrink-0" aria-label={t("common.closeNamed", { name: props.title })} disabled={props.closeDisabled} onClick={props.onClose}><X className="size-3.5" /></Button>}
  </header></TooltipProvider>;
}
