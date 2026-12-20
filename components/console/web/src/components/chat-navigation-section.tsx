import { countSidebarStatuses, sidebarThreadStatus } from "../lib/sidebar-thread-status";
import { SidebarStatusBadges } from "./sidebar-status-presentation";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { Archive, ChevronRight, MessagesSquare, MoreHorizontal, SquarePen } from "lucide-react";
import { Link } from "react-router-dom";
import type { ChatProject } from "../api/chat-projects";
import type { ChatConversation } from "../lib/types";
import { cn } from "../lib/utils";
import { useI18n } from "./use-i18n";
import { ChatProjectThreadList, useSidebarProjectThreads } from "./chat-project-thread-list";
import { sidebarNavigationLabels } from "../lib/sidebar-navigation-labels";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { Button } from "./ui/button";
import { DisclosureRoot, DisclosureContent, DisclosureTrigger } from "./ui/disclosure";
import { sidebarItemVariants } from "./ui/sidebar-item";

export function chatProjectURL(workspaceId: string, project: ChatProject) {
  const params = new URLSearchParams({ mode: "agent", project: project.id });
  if (project.mainConversationId) params.set("conversation", project.mainConversationId);
  return `/w/${workspaceId}/chat?${params}`;
}

function useStoredDisclosure(storageKey: string | undefined, revealKey?: string) {
  const [open, setOpen] = useState(() => {
    try { return !storageKey || window.localStorage.getItem(storageKey) !== "true"; } catch { return true; }
  });
  const localNavigation = useRef(false);
  useEffect(() => {
    if (revealKey && !localNavigation.current) setOpen(true);
    localNavigation.current = false;
  }, [revealKey]);
  const changeOpen = (next: boolean) => {
    setOpen(next);
    if (!storageKey) return;
    try { window.localStorage.setItem(storageKey, String(!next)); } catch { /* 存储不可用不阻止本次操作。 */ }
  };
  const changeOpenForNavigation = (next: boolean) => {
    // 本行导航已经决定展开状态，路由更新不能再次自动展开。
    localNavigation.current = true;
    changeOpen(next);
  };
  return [open, changeOpen, changeOpenForNavigation] as const;
}

type SectionProps = {
  title: string; section: string; storageKey?: string; revealKey?: string; badges?: ReactNode; action?: ReactNode; children: ReactNode;
};

export function ChatNavigationSection({ title, section, storageKey, revealKey, badges, action, children }: SectionProps) {
  const [open, changeOpen] = useStoredDisclosure(storageKey, revealKey);
  return <DisclosureRoot asChild open={open} onOpenChange={changeOpen}>
    <section className="mb-3 min-w-0" data-slot={`chat-navigation-${section}`}>
      <div className="mb-1 flex min-w-0 items-center gap-1" data-slot="chat-navigation-heading">
        <h3 className="min-w-0 flex-1"><DisclosureTrigger asChild><Button type="button" variant="ghost" className="w-full justify-start gap-1 px-2 text-xs font-normal text-muted-foreground"><ChevronRight className={cn("size-3 shrink-0 transition-transform", open && "rotate-90")} aria-hidden /><span className="truncate">{title}</span></Button></DisclosureTrigger></h3>
        {badges}
        {action}
      </div>
      <DisclosureContent className="min-w-0">{children}</DisclosureContent>
    </section>
  </DisclosureRoot>;
}

type ProjectGroupProps = {
  project: ChatProject; workspaceId: string; environmentKey: string; en: boolean;
  items: ChatConversation[]; current: boolean; revealKey?: string; onSettings: () => void; onAgents?: () => void; onMemory?: () => void; onNewSession: () => void; onArchive: (trigger: HTMLButtonElement | null) => void;
};

export function ProjectNavigationGroup({ project, workspaceId, environmentKey, en, current, revealKey, onSettings, onAgents, onMemory, onNewSession, onArchive }: ProjectGroupProps) {
  const { t } = useI18n();
  const menuTrigger = useRef<HTMLButtonElement>(null);
  const storageKey = `fusion-project-collapsed:${JSON.stringify([project.userId, workspaceId, environmentKey, project.id])}`;
  const [open, changeOpen, changeOpenForNavigation] = useStoredDisclosure(storageKey, revealKey);
  const labels = sidebarNavigationLabels(t);
  const projectURL = chatProjectURL(workspaceId, project);
  const threads = useSidebarProjectThreads({ project, workspaceId, environmentKey });
  const activeThreads = threads.items.filter(item => !item.archived);
  const counts = countSidebarStatuses(activeThreads.map(item => sidebarThreadStatus(item, threads.pendingApprovalIds)));
  const { runningCount } = counts;
  return <DisclosureRoot asChild open={open} onOpenChange={changeOpen}>
    <section className="mb-2 min-w-0" data-project-id={project.id} data-current-project={current || undefined}>
      <div className="group/project flex min-w-0 items-center gap-1" data-slot="project-group-heading">
        <Link className={cn(sidebarItemVariants(), "min-w-0 flex-1 gap-1.5 px-2 font-normal")} data-active={current || undefined} to={projectURL} aria-label={project.name} onClick={event => { if (!event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey && event.button === 0) changeOpenForNavigation(!open); }} onKeyDown={event => { if (event.key === " " && !event.repeat) { event.preventDefault(); event.currentTarget.click(); } }} aria-expanded={open} aria-current={current ? "location" : undefined} title={project.name}><MessagesSquare className="size-4 shrink-0 text-muted-foreground" aria-hidden /><span className="min-w-0 flex-1 truncate">{project.name}</span><SidebarStatusBadges counts={counts} labels={{ failed: (count) => t("chat.sidebar.failedCount", { count }), approval: (count) => t("chat.sidebar.approvalCount", { count }), waiting: (count) => t("chat.sidebar.waitingCount", { count }), review: (count) => t("chat.sidebar.reviewCount", { count }), running: (count) => t("chat.sidebar.runningCount", { count }) }} /></Link>
        <div className="flex shrink-0 items-center opacity-0 group-hover/project:opacity-100 group-focus-within/project:opacity-100">
          <DropdownMenu><DropdownMenuTrigger asChild><Button ref={menuTrigger} type="button" variant="ghost" size="icon" className="size-6 min-h-6" aria-label={`${labels.more}: ${project.name}`}><MoreHorizontal className="size-3.5" /></Button></DropdownMenuTrigger><DropdownMenuContent><DropdownMenuItem onSelect={onNewSession}><SquarePen className="size-3.5" />{labels.newDiscussion}</DropdownMenuItem><DropdownMenuItem onSelect={onSettings}>{labels.settings}</DropdownMenuItem>{onAgents && <DropdownMenuItem onSelect={onAgents}>{t("chat.projectAgents.menuAgents")}</DropdownMenuItem>}{onMemory && <DropdownMenuItem onSelect={onMemory}>{t("chat.projectAgents.menuMemory")}</DropdownMenuItem>}<DropdownMenuSeparator /><DropdownMenuItem onSelect={() => onArchive(menuTrigger.current)}><Archive aria-hidden className="size-3.5" />{t("chat.projectArchive.menu")}</DropdownMenuItem></DropdownMenuContent></DropdownMenu>

        </div>
      </div>
      {!open && activeThreads.length > 0 && <div className="mb-1 ml-4 mt-1 flex min-w-0 items-center gap-2 text-2xs leading-5 text-muted-foreground" data-slot="project-collapsed-summary" title={t("chat.sidebar.childCountHint")}><span aria-hidden className="-mt-2 h-3 w-3 shrink-0 rounded-bl-md border-b border-l border-border" /><span>{t("chat.sidebar.collapsedSummary", { count: activeThreads.length })}{runningCount > 0 && <> · {t("chat.sidebar.runningSummary", { count: runningCount })}</>}</span></div>}
      <DisclosureContent className="ml-6 mt-1 grid min-w-0 gap-0.5 pl-2">
        <ChatProjectThreadList project={project} workspaceId={workspaceId} environmentKey={environmentKey} en={en} data={threads} />
      </DisclosureContent>
    </section>
  </DisclosureRoot>;
}
