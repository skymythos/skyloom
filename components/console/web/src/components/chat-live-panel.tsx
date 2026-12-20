import { useEffect, useRef, useState, type ReactNode, type Ref, type RefObject } from "react";
import { ArrowRight, ChevronDown, ChevronRight } from "lucide-react";
import type { ChatMemberUsage, ChatRuntimeUsage } from "../lib/chat-runtime-usage";
import type { ChatConversationTurn, TaskSnapshot } from "../lib/types";
import { cn } from "../lib/utils";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { TaskRuntimeList } from "./task-runtime-list";
import { RuntimeSummarySection } from "./runtime-summary-section";
import { ChatMemberAvatar } from "./chat-member-avatar";
import { Popover, PopoverAnchor, PopoverContent, PopoverTrigger } from "./ui/popover";

/** 主聊天消息流居中上限 max-w-320 (1280px)；右侧留白需容纳 w-80 (320px) + 页头右边距 32px + 安全间距 12px。 */
export const LIVE_PANEL_MIN_UNOBSTRUCTED_WIDTH = 1280 + 2 * (320 + 32 + 12);

export function canAutoRevealLivePanel(host?: HTMLElement | null): boolean {
  if (!host) return true;
  const width = host.getBoundingClientRect().width || host.clientWidth;
  // width <= 0 代表未完成布局测量（如 jsdom 单元测试），保持原有自动展示合同。
  return width <= 0 || width >= LIVE_PANEL_MIN_UNOBSTRUCTED_WIDTH;
}

interface ChatLiveDetail {
  id: string;
  label: string;
  meta: string;
  content: ReactNode;
  paths?: string[];
}

export interface ChatLivePanelProps {
  open: boolean;
  autoReveal?: boolean;
  onOpenChange: (open: boolean) => void;
  onCloseAutoFocus?: (event: Event) => void;
  triggerRef?: Ref<HTMLButtonElement>;
  anchorRef?: RefObject<HTMLElement | null>;
  hostContainerRef?: RefObject<HTMLElement | null>;
  count: number;
  tasks: TaskSnapshot[];
  turns: ChatConversationTurn[];
  members: ChatMemberUsage[];
  usage?: ChatRuntimeUsage;
  tasksOpen: boolean;
  onTasksToggle: (open: boolean) => void;
  onNavigate: (path: string) => void;
  triggerAriaLabel?: string;
  dialogAriaLabel?: string;
  title?: string;
  description?: ReactNode;
  overviewFooter?: ReactNode;
  overviewBody?: ReactNode;
  details?: ChatLiveDetail[];
  running?: boolean;
}

type LiveContentProps = ChatLivePanelProps & { onViewChange: (view: string) => void };

function LiveTrigger({ open, count, running = true, triggerAriaLabel, triggerRef }: Pick<ChatLivePanelProps, "open" | "count" | "running" | "triggerAriaLabel" | "triggerRef">) {
  const { t } = useI18n();
  return <PopoverTrigger asChild><Button ref={triggerRef} type="button" variant={open ? "default" : "outline"} size="sm" aria-label={triggerAriaLabel} className="gap-2 rounded-full py-0 pr-2.5 pl-3 text-sm @max-[500px]/thread-header:gap-1 @max-[500px]/thread-header:px-2">
    <i aria-hidden="true" className={cn("relative size-2 rounded-full", running ? "bg-success before:absolute before:inset-0 before:animate-ping before:rounded-full before:bg-success before:content-[''] motion-reduce:before:animate-none" : "bg-muted-foreground", open && "before:hidden")} />
    <span className="@max-[500px]/thread-header:sr-only">{t("chat.workspaceChatPage.runLive")}</span><small className={cn("rounded-full px-1.5 py-px text-2xs tabular-nums", open ? "bg-background/15 text-current" : "bg-surface-subtle text-muted-foreground")}>{count}</small>
    <ChevronDown className={cn("size-3.5 transition-transform @max-[500px]/thread-header:hidden", open ? "rotate-180 text-current" : "text-muted-foreground")} />
  </Button></PopoverTrigger>;
}

function LiveState({ children }: { children: ReactNode }) {
  return <div className="py-2 text-2xs text-muted-foreground">{children}</div>;
}

function LiveDetailRow({ label, meta, onClick, view }: { label: string; meta: string; onClick: () => void; view: string }) {
  return <Button type="button" variant="ghost" aria-label={`${label} ${meta}`} data-live-view={view} className="min-h-10 min-w-0 w-full justify-between rounded-none px-4 text-sm" onClick={onClick}>
    <span className="min-w-0 flex-1 truncate text-left" title={label}>{label}</span><span className="flex shrink-0 items-center gap-1 text-xs font-normal text-muted-foreground">{meta}<ChevronRight className="size-3.5 shrink-0" aria-hidden="true" /></span>
  </Button>;
}

function LiveTaskGroup({ tasks, tasksOpen, onTasksToggle, onNavigate }: Pick<ChatLivePanelProps, "tasks" | "tasksOpen" | "onTasksToggle" | "onNavigate">) {
  const { t } = useI18n();
  return <div className="px-4 pt-1 pb-3"><RuntimeSummarySection title={t("chat.workspaceChatPage.aiTasks")} count={tasks.length} open={tasksOpen} onOpenChange={onTasksToggle}>
    <TaskRuntimeList tasks={tasks} onOpenTask={taskId => onNavigate(`tasks/${taskId}`)} />
  </RuntimeSummarySection></div>;
}

function LiveUsageRows({ usage }: Pick<LiveContentProps, "usage">) {
  const { t } = useI18n();
  const { skills, mcp, processes } = usage ?? { skills: [], mcp: [], processes: [] };
  return <div className="space-y-3 px-4">
    {skills.length > 0 && <section aria-label={t("chat.workspaceChatPage.skills")}><RuntimeSummarySection title={t("chat.workspaceChatPage.skills")} count={skills.length} defaultOpen><LiveSkillDetails usage={usage} /></RuntimeSummarySection></section>}
    {mcp.length > 0 && <section aria-label="MCP"><RuntimeSummarySection title="MCP" count={mcp.length} defaultOpen><LiveMcpDetails usage={usage} /></RuntimeSummarySection></section>}
    {processes.length > 0 && <section aria-label={t("chat.workspaceChatPage.backgroundProcess")}><RuntimeSummarySection title={t("chat.workspaceChatPage.backgroundProcess")} count={processes.length} defaultOpen><LiveProcessDetails usage={usage} /></RuntimeSummarySection></section>}
  </div>;
}

function LiveMembers({ members }: Pick<ChatLivePanelProps, "members">) {
  const { t } = useI18n();
  if (!members.length) return null;
  return <section className="px-4" aria-label={t("chat.workspaceChatPage.collaborationMembers")}><RuntimeSummarySection title={t("chat.workspaceChatPage.collaborationMembers")} count={members.length} defaultOpen>
    <ul className="space-y-2">{members.map(member => <li key={member.id} className="flex min-w-0 items-center gap-2">
      <ChatMemberAvatar name={member.name} preset={member.avatarPreset} identity={member.avatarIdentity} size={24} state={member.state} />
      <span className="min-w-0 flex-1 break-words">{member.name}</span><span className="shrink-0 text-muted-foreground">{member.status}</span>
    </li>)}</ul>
  </RuntimeSummarySection></section>;
}

function LiveAgentState({ turns }: Pick<ChatLivePanelProps, "turns">) {
  const { t } = useI18n();
  const activeTurns = turns.filter(turn => turn.status === "queued" || turn.status === "running").length;
  return <div className="flex min-h-10 items-center justify-between px-4 text-sm"><span>{t("chat.workspaceChatPage.agentSession")}</span><span className="text-xs text-muted-foreground">{activeTurns ? t("chat.workspaceChatPage.running_7ebe0a", { value1: activeTurns }) : turns.length ? t("chat.workspaceChatPage.ended") : t("chat.workspaceChatPage.notStartedYet")}</span></div>;
}

function LiveEmployeeExperience({ usage, onNavigate }: Pick<ChatLivePanelProps, "usage" | "onNavigate">) {
  const { t } = useI18n();
  const employeeId = usage?.employeeId;
  if (!employeeId) return null;
  return <Button variant="ghost" type="button" className="w-full justify-between rounded-none px-4 text-sm" onClick={() => onNavigate(`my-ai?employee=${encodeURIComponent(employeeId)}&tab=memory`)}><span>{t("chat.workspaceChatPage.experienceDistillation")}</span><span className="text-xs text-muted-foreground">{t("chat.workspaceChatPage.viewEmployeeExperiences")}</span></Button>;
}

function LiveSessionRows({ members, usage, turns, details = [], onViewChange, onNavigate }: Pick<LiveContentProps, "members" | "usage" | "turns" | "details" | "onViewChange" | "onNavigate">) {
  const { t } = useI18n();
  return <div className="space-y-1 pt-2 pb-3" aria-label={t("chat.workspaceChatPage.thisSession")}>
    <p className="px-4 py-1.5 text-2xs font-semibold text-muted-foreground">{t("chat.workspaceChatPage.thisSession")}</p>
    <LiveMembers members={members} />
    <LiveUsageRows usage={usage} /><LiveAgentState turns={turns} /><LiveEmployeeExperience usage={usage} onNavigate={onNavigate} />
    {details.map(detail => <LiveDetailRow key={detail.id} view={detail.id} label={detail.label} meta={detail.meta} onClick={() => onViewChange(detail.id)} />)}
  </div>;
}

function LiveOverview(props: LiveContentProps) {
  const { t } = useI18n();
  return <>
    <header className="flex min-w-0 items-center justify-between gap-2 px-4 pt-3 pb-1"><strong className="min-w-0 flex-1 truncate text-xs font-normal text-muted-foreground" title={props.title ?? t("chat.workspaceChatPage.myRunningLive")}>{props.title ?? t("chat.workspaceChatPage.myRunningLive")}</strong><span className="shrink-0 text-2xs text-muted-foreground">{t("chat.workspaceChatPage.realTimeRefresh")}</span></header>
    {props.description && <div className="px-4 py-2 text-2xs leading-5 text-muted-foreground">{props.description}</div>}
    {props.overviewBody ?? <>{props.tasks.length > 0 && <LiveTaskGroup {...props} />}<LiveSessionRows {...props} /></>}
    {props.overviewFooter && <div className="sticky bottom-0 bg-surface-raised">{props.overviewFooter}</div>}
  </>;
}

type LiveHistoryRow = { id: string; name: string; meta: string };

function LiveHistoryList({ rows }: { rows: LiveHistoryRow[] }) {
  return <ul className="max-h-136 space-y-2 overflow-y-auto py-1 text-xs">{rows.map(row => <li key={row.id} className="flex justify-between gap-3"><span className="min-w-0 break-words">{row.name}</span><span className="shrink-0 text-muted-foreground">{row.meta}</span></li>)}</ul>;
}

function LiveSkillDetails({ usage }: Pick<ChatLivePanelProps, "usage">) {
  const { t } = useI18n();
  const rows = (usage?.skills ?? []).map(skill => ({ id: `${skill.id}:${skill.releaseVersion ?? ""}`, name: skill.name, meta: t("chat.workspaceChatPage.used") }));
  return <LiveHistoryList rows={rows} />;
}

function LiveMcpDetails({ usage }: Pick<ChatLivePanelProps, "usage">) {
  const { t } = useI18n();
  const rows = (usage?.mcp ?? []).map(server => {
    const calls = server.activeCalls > 0 ? t("chat.workspaceChatPage.callsInProgress", { value1: server.activeCalls, count: server.activeCalls }) : t("chat.workspaceChatPage.calls", { value1: server.callCount, count: server.callCount });
    const facts = [calls, server.failedCalls ? t("chat.workspaceChatPage.failedCalls", { value1: server.failedCalls }) : undefined, server.cancelledCalls ? t("chat.workspaceChatPage.cancelledCalls", { value1: server.cancelledCalls }) : undefined];
    return { id: JSON.stringify([server.id, server.releaseVersion]), name: server.name, meta: facts.filter(Boolean).join(" · ") };
  });
  return <LiveHistoryList rows={rows} />;
}

function LiveProcessDetails({ usage }: Pick<ChatLivePanelProps, "usage">) {
  const { t } = useI18n();
  const rows = (usage?.processes ?? []).map(process => ({ id: process.id, name: process.name, meta: process.state === "running" ? t("chat.workspaceChatPage.running") : t("chat.workspaceChatPage.ended") }));
  return <LiveHistoryList rows={rows} />;
}

function LiveDetailItems({ view, members, usage }: Pick<ChatLivePanelProps, "members" | "usage"> & { view: string }) {
  const contents: Record<string, ReactNode> = {
    members: <LiveHistoryList rows={members.map(member => ({ id: member.id, name: member.name, meta: member.status }))} />,
    skills: <LiveSkillDetails usage={usage} />,
    mcp: <LiveMcpDetails usage={usage} />,
    processes: <LiveProcessDetails usage={usage} />,
  };
  return contents[view];
}

function LiveDetails({ view, onBack, details = [], members, usage }: Pick<ChatLivePanelProps, "details" | "members" | "usage"> & { view: string; onBack: () => void }) {
  const { t } = useI18n();
  const detail = details.find(item => item.id === view);
  const labels: Record<string, string> = { members: t("chat.workspaceChatPage.collaborationMembers"), skills: "Skills", mcp: "MCP", processes: t("chat.workspaceChatPage.backgroundProcess") };
  return <section aria-label={t("chat.workspaceChatPage.runLiveDetails")}>
    <header className="flex min-w-0 items-center gap-2 px-3 pt-2 pb-1"><Button autoFocus type="button" variant="ghost" size="icon" className="size-7 shrink-0" aria-label={t("chat.workspaceChatPage.returnToRunningLive")} onClick={onBack}><ArrowRight className="size-4 rotate-180" /></Button><strong className="min-w-0 flex-1 truncate text-sm" title={detail?.label ?? labels[view]}>{detail?.label ?? labels[view]}</strong></header>
    {detail ? detail.content : <LiveDetailItems view={view} members={members} usage={usage} />}
  </section>;
}

export function ChatLivePanel(props: ChatLivePanelProps) {
  const { t } = useI18n();
  const [view, setView] = useState("overview");
  const content = useRef<HTMLDivElement>(null);
  const lastView = useRef("");
  const revealed = useRef(false);
  const manualOpen = useRef(false);
  const userDismissedRef = useRef(false);
  const autoHiddenByCompressionRef = useRef(false);
  const manualOpenWidthRef = useRef<number | null>(null);
  const openRef = useRef(props.open);
  openRef.current = props.open;
  const onOpenChangeRef = useRef(props.onOpenChange);
  onOpenChangeRef.current = props.onOpenChange;
  const [canFit, setCanFit] = useState(() => canAutoRevealLivePanel(props.hostContainerRef?.current));
  const hasActivity = props.members.length > 0 || Boolean(props.usage?.skills.length || props.usage?.mcp.length || props.usage?.processes.length);
  useEffect(() => {
    const host = props.hostContainerRef?.current;
    if (!host) {
      setCanFit(true);
      return;
    }
    let prevFits = canAutoRevealLivePanel(host);
    setCanFit(prevFits);
    const measure = () => {
      const nextWidth = host.getBoundingClientRect().width || host.clientWidth;
      const nextFits = nextWidth <= 0 || nextWidth >= LIVE_PANEL_MIN_UNOBSTRUCTED_WIDTH;
      if (openRef.current) {
        if (prevFits && !nextFits) {
          autoHiddenByCompressionRef.current = true;
          manualOpenWidthRef.current = null;
          setView("overview");
          onOpenChangeRef.current(false);
        } else if (!nextFits && manualOpenWidthRef.current !== null && nextWidth > 0 && nextWidth < manualOpenWidthRef.current - 24) {
          manualOpenWidthRef.current = null;
          setView("overview");
          onOpenChangeRef.current(false);
        }
      }
      prevFits = nextFits;
      setCanFit(nextFits);
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(host);
    return () => observer.disconnect();
  }, [props.hostContainerRef]);
  useEffect(() => {
    if (!props.autoReveal || !hasActivity || userDismissedRef.current) return;
    if (!canFit || !canAutoRevealLivePanel(props.hostContainerRef?.current)) return;
    if (revealed.current && !autoHiddenByCompressionRef.current) return;
    revealed.current = true;
    autoHiddenByCompressionRef.current = false;
    if (!props.open) props.onOpenChange(true);
  }, [props.autoReveal, hasActivity, canFit, props.open, props.onOpenChange, props.hostContainerRef]);
  useEffect(() => {
    if (view !== "overview") { lastView.current = view; return; }
    const rows = content.current?.querySelectorAll<HTMLButtonElement>("[data-live-view]");
    Array.from(rows ?? []).find(row => row.dataset.liveView === lastView.current)?.focus();
  }, [view]);
  const navigate = (path: string) => {
    const detail = props.details?.find(item => item.paths?.includes(path));
    if (detail) setView(detail.id);
    else props.onNavigate(path);
  };
  const changeOpen = (next: boolean) => {
    manualOpen.current = next;
    if (next) {
      revealed.current = true;
      autoHiddenByCompressionRef.current = false;
      const host = props.hostContainerRef?.current;
      manualOpenWidthRef.current = host ? (host.getBoundingClientRect().width || host.clientWidth) : null;
    } else {
      userDismissedRef.current = true;
      autoHiddenByCompressionRef.current = false;
      manualOpenWidthRef.current = null;
      setView("overview");
    }
    props.onOpenChange(next);
  };
  return <Popover open={props.open} onOpenChange={changeOpen}>
    {props.anchorRef && <PopoverAnchor virtualRef={props.anchorRef} />}
    <LiveTrigger open={props.open} count={props.count} running={props.running} triggerAriaLabel={props.triggerAriaLabel} triggerRef={props.triggerRef} />
    <PopoverContent ref={content} onOpenAutoFocus={event => { if (props.autoReveal && !manualOpen.current || document.activeElement?.getAttribute("role") === "textbox") event.preventDefault(); manualOpen.current = false; }} onFocusOutside={event => { if (props.autoReveal && event.target instanceof Element && event.target.closest('[role="textbox"]')) event.preventDefault(); }} onCloseAutoFocus={props.onCloseAutoFocus} className={cn("max-h-[min(calc(var(--spacing)*192),var(--radix-popover-content-available-height))] min-w-0 overflow-y-auto overscroll-contain p-0", props.overviewBody ? "w-96" : "w-80")} role="dialog" aria-label={props.dialogAriaLabel ?? t("chat.workspaceChatPage.runLive")} side="bottom" align="end" onEscapeKeyDown={event => event.stopPropagation()} onKeyDown={event => { if (event.key === "Escape") event.stopPropagation(); }}>
      {view === "overview" ? <LiveOverview {...props} onNavigate={navigate} onViewChange={setView} /> : <LiveDetails view={view} onBack={() => setView("overview")} details={props.details} members={props.members} usage={props.usage} />}
    </PopoverContent>
  </Popover>;
}
