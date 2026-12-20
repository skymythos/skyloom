import { Activity, useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import type { ChatProject, ChatProjectThread } from "../api/chat-projects";
import { executionEnvironmentKey, type ExecutionEnvironment } from "../lib/execution-environment";
import { sidebarThreadStatus, type SidebarThread, type SidebarThreadStatus } from "../lib/sidebar-thread-status";
import { useChatExecutionDetails } from "./chat-execution-details";
import { useSidebarProjectThreads } from "./chat-project-thread-list";
import { ProjectConversationTabs } from "./project-conversation-tabs";
import { ProjectThreadDetail, type ThreadChatHeader, type ThreadChatInfo, type ThreadDetailView } from "./project-thread-detail";
import { ProjectThreadDispatchScope, useProjectThreadDispatchStatus } from "./project-thread-dispatches";
import { ProjectThreadsPanel, type TriageFocusTarget } from "./project-threads-board";
import { useProjectConversationTabs } from "./use-project-conversation-tabs";
import { useI18n } from "./use-i18n";
import { InteractionScope } from "./ui/interaction-boundary";
import { TabsContent } from "./ui/tabs";

type Props = {
  scopeKey: string; workspaceId: string; project: ChatProject; mainId: string; environment: ExecutionEnvironment;
  requestedThreadId?: string; requestedWorkspace: boolean; threadView: ThreadDetailView;
  managerOpen: boolean; listView: "list" | "kanban";
  overviewFocus?: TriageFocusTarget;
  onActiveChange: (id: string, workspace?: boolean) => void;
  onManagerChange: (open: boolean) => void;
  onThreadViewChange: (view: ThreadDetailView, replace?: boolean) => void;
  onListViewChange: (view: "list" | "kanban") => void;
  onNewDiscussion?: () => void;
  main: ReactNode;
  renderChat: (thread: ChatProjectThread, header: ThreadChatHeader, info: ThreadChatInfo, workspace: boolean, onWorkspaceChange: (open: boolean) => void) => ReactNode;
};

function OverviewTabBadges({ threads, pendingApprovalIds }: { threads: SidebarThread[]; pendingApprovalIds: ReadonlySet<string> }) {
  const { t } = useI18n();
  const active = threads.filter((item) => !item.archived);
  const statuses = active.map((item) => sidebarThreadStatus(item, pendingApprovalIds));
  const failed = statuses.filter((s) => s === "failed" || s === "blocked").length;
  const approval = statuses.filter((s) => s === "awaiting_approval").length;
  const waiting = statuses.filter((s) => s === "waiting_input").length;
  const review = statuses.filter((s) => s === "review").length;
  const working = statuses.filter((s) => s === "running" || s === "preparing" || s === "queued").length;

  if (!failed && !approval && !waiting && !review && !working) {
    return active.length > 0 ? <span aria-hidden="true" className="text-2xs font-normal tabular-nums text-muted-foreground">{active.length}</span> : null;
  }
  return (
    <span className="inline-flex items-center gap-1" aria-hidden="true">
      {failed > 0 && <span className="rounded-full bg-destructive-soft px-1.5 py-0.5 text-3xs font-semibold leading-none tabular-nums text-destructive" title={t("chat.sidebar.failedCount", { count: failed })}>{failed}</span>}
      {approval > 0 && <span className="rounded-full bg-approval-soft px-1.5 py-0.5 text-3xs font-semibold leading-none tabular-nums text-approval" title={t("chat.sidebar.approvalCount", { count: approval })}>{approval}</span>}
      {waiting > 0 && <span className="rounded-full bg-warning-soft px-1.5 py-0.5 text-3xs font-semibold leading-none tabular-nums text-warning" title={t("chat.sidebar.waitingCount", { count: waiting })}>{waiting}</span>}
      {review > 0 && <span className="rounded-full bg-review-soft px-1.5 py-0.5 text-3xs font-semibold leading-none tabular-nums text-review" title={t("chat.sidebar.reviewCount", { count: review })}>{review}</span>}
      {working > 0 && <span className="rounded-full bg-info-soft px-1.5 py-0.5 text-3xs font-semibold leading-none tabular-nums text-info" title={t("chat.sidebar.runningCount", { count: working })}>{working}</span>}
    </span>
  );
}

function useWorkspaceThreadMeta(props: Props) {
  const environmentKey = executionEnvironmentKey(props.environment);
  const sidebarThreads = useSidebarProjectThreads({ project: props.project, workspaceId: props.workspaceId, environmentKey });
  const dispatches = useProjectThreadDispatchStatus()?.data;
  const pendingApprovalIds = useMemo(() => new Set((dispatches ?? []).filter(op => op.phase === "awaiting_approval" && op.threadId).map(op => op.threadId!)), [dispatches]);
  const threadStatuses = useMemo(() => {
    const map: Record<string, SidebarThreadStatus> = {};
    for (const item of sidebarThreads.items) map[item.id] = sidebarThreadStatus(item, pendingApprovalIds);
    return map;
  }, [sidebarThreads.items, pendingApprovalIds]);
  return { sidebarThreads, pendingApprovalIds, threadStatuses };
}

/** 一个项目拥有一个标签宿主；scope 改变时隔离窗口元信息，聊天/执行仍由原会话负责。 */
export function ProjectConversationWorkspace(props: Props) {
  return (
    <ProjectThreadDispatchScope workspaceId={props.workspaceId} projectId={props.project.id} parentConversationId={props.mainId} environment={props.environment}>
      <ScopedProjectWorkspace key={props.scopeKey} {...props} />
    </ProjectThreadDispatchScope>
  );
}

const TAB_PANEL_CLASS = "col-start-1 row-start-1 flex min-h-0 min-w-0 flex-col data-[state=inactive]:invisible data-[state=inactive]:[content-visibility:hidden]";

function ScopedProjectWorkspace(props: Props) {
  const { t } = useI18n();
  const mainTabId = `project-main:${props.project.id}`;
  const overviewTabId = `project-overview:${props.project.id}`;
  const tabs = useProjectConversationTabs({ scopeKey: props.scopeKey, mainId: mainTabId, requestedThreadId: props.requestedThreadId });
  const [panelIds, setPanelIds] = useState(tabs.threadIds);
  const missingPanels = tabs.threadIds.filter(id => !panelIds.includes(id));
  if (missingPanels.length) setPanelIds([...panelIds, ...missingPanels]);
  const { titles, workspaces, setWorkspace, onResolved } = useProjectTabViews(props);
  const details = useChatExecutionDetails();
  const { sidebarThreads, pendingApprovalIds, threadStatuses } = useWorkspaceThreadMeta(props);
  const dismissDetails = () => { if (details?.selection) details.dismissSource(details.selection.sourceKey); };
  const select = (id: string, workspace = workspaces.has(id)) => {
    dismissDetails();
    if (id === overviewTabId) { props.onManagerChange(true); return; }
    tabs.open(id);
    props.onActiveChange(id === mainTabId ? props.mainId : id, workspace);
  };
  const close = (id: string) => {
    const next = tabs.close(id);
    if (!next || id !== tabs.activeId) return;
    dismissDetails();
    if (next === overviewTabId) props.onManagerChange(true);
    else props.onActiveChange(next === mainTabId ? props.mainId : next, workspaces.has(next));
  };
  const openThread = (thread: ChatProjectThread, workspace: boolean) => {
    if (thread.projectId !== props.project.id || thread.workspaceId !== props.workspaceId || thread.parentConversationId !== props.mainId && !(thread.kind === "discussion" && !thread.parentConversationId)) return;
    onResolved(thread); if (workspace) setWorkspace(thread.id, true); select(thread.id, workspace || workspaces.has(thread.id));
  };
  const labels = Object.fromEntries(tabs.threadIds.map(id => [id, titles.get(id) ?? sidebarThreads.items.find(item => item.id === id)?.title ?? t("chat.projectTabs.loading", { id: id.slice(-8) })]));
  const effectiveActiveId = props.managerOpen ? overviewTabId : tabs.activeId;
  const activeMain = effectiveActiveId === mainTabId;
  const activeOverview = effectiveActiveId === overviewTabId;
  return <ProjectConversationTabs mainId={mainTabId} mainLabel={t("chat.sidebar.mainConversation")}
    overviewId={overviewTabId} overviewLabel={t("chat.projectTabs.overview")} overviewBadge={<OverviewTabBadges threads={sidebarThreads.items} pendingApprovalIds={pendingApprovalIds} />}
    threadIds={tabs.threadIds} activeId={effectiveActiveId} threadLabels={labels} threadStatuses={threadStatuses}
    onNewDiscussion={props.onNewDiscussion} newDiscussionLabel={t("chat.projectTabs.newDiscussion")}
    listLabel={t("chat.projectTabs.list")} closeLabel={name => t("chat.projectTabs.close", { name })} onSelect={id => select(id)} onClose={close}>
    <div className="grid min-h-0 min-w-0 flex-1 grid-cols-1 grid-rows-[minmax(0,1fr)]" data-slot="project-conversation-panels">
      <TabsContent value={mainTabId} forceMount aria-hidden={!activeMain} inert={!activeMain} className={TAB_PANEL_CLASS}><InteractionScope blocked={!activeMain}>{props.main}</InteractionScope></TabsContent>
      <TabsContent value={overviewTabId} forceMount aria-hidden={!activeOverview} inert={!activeOverview} className={TAB_PANEL_CLASS}>
        <Activity mode={activeOverview ? "visible" : "hidden"}><InteractionScope blocked={!activeOverview}>
          <ProjectThreadsPanel triageMode hideClose workspaceId={props.workspaceId} project={props.project} conversationId={props.mainId} environment={props.environment} view={props.listView}
            focusTarget={props.overviewFocus} onViewChange={props.onListViewChange} onClose={() => props.onManagerChange(false)} onOpenThread={openThread} onSelectThread={id => { if (id) select(id); }} onNewDiscussion={props.onNewDiscussion} />
        </InteractionScope></Activity>
      </TabsContent>
      {panelIds.map(id => {
        const active = !props.managerOpen && tabs.activeId === id;
        return <TabsContent key={id} value={id} forceMount aria-hidden={!active} inert={!active} className={TAB_PANEL_CLASS}>
          <Activity mode={tabs.threadIds.includes(id) ? "visible" : "hidden"}><InteractionScope blocked={!active}>
            <ProjectThreadDetail tabbed workspaceId={props.workspaceId} projectId={props.project.id} parentConversationId={props.mainId} threadId={id} environment={props.environment}
              view={active ? props.threadView : "chat"} onViewChange={(view, replace) => { if (active) props.onThreadViewChange(view, replace); }}
              onBack={() => select(mainTabId)} onResolved={onResolved} onOpenWorkspace={thread => openThread(thread, true)}
              renderChat={(thread, header, info) => props.renderChat(thread, header, info, workspaces.has(id), open => { setWorkspace(id, open); if (active) props.onActiveChange(id, open); })} />
          </InteractionScope></Activity>
        </TabsContent>;
      })}
    </div>
  </ProjectConversationTabs>;
}

function useProjectTabViews(props: Props) {
  const [titles, setTitles] = useState(() => new Map<string, string>());
  const [workspaces, setWorkspaces] = useState(() => new Set<string>());
  const setWorkspace = useCallback((id: string, open: boolean) => setWorkspaces(current => {
    if (current.has(id) === open) return current;
    const next = new Set(current); if (open) next.add(id); else next.delete(id); return next;
  }), []);
  useEffect(() => { if (props.requestedThreadId) setWorkspace(props.requestedThreadId, props.requestedWorkspace); }, [props.requestedThreadId, props.requestedWorkspace, setWorkspace]);
  const onResolved = useCallback((thread: ChatProjectThread) => {
    if (thread.workspaceId !== props.workspaceId || thread.projectId !== props.project.id || thread.parentConversationId !== props.mainId && !(thread.kind === "discussion" && !thread.parentConversationId)) return;
    setTitles(current => current.get(thread.id) === thread.title ? current : new Map(current).set(thread.id, thread.title));
  }, [props.workspaceId, props.project.id, props.mainId]);
  return { titles, workspaces, setWorkspace, onResolved };
}
