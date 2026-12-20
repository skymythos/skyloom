import { useEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { useConsoleStateQuery as useQuery } from "./console-state-provider";
import { useMutation } from "@tanstack/react-query";
import { Layers3 } from "lucide-react";
import { cleanupChatProjectThread, getChatProjectThread, listChatProjectThreads, type ChatProject, type ChatProjectThread } from "../api/chat-projects";
import { isResourceAccessError } from "../api/errors";
import { currentExecutionEnvironment, executionEnvironmentKey, type ExecutionEnvironment } from "../lib/execution-environment";
import { formatTranslatedError } from "../lib/i18n-errors";
import { adaptivePollInterval } from "../lib/query-feedback";
import type { MessageKey } from "../lib/i18n";
import { compareThreadAttention } from "../lib/project-workbench-order";
import { useProjectWorkbench } from "../lib/use-project-workbench";
import { cn } from "../lib/utils";
import { AlertDialog } from "./ui/alert-dialog";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { toast } from "./ui/sonner";
import { useI18n } from "./use-i18n";
import { useProjectCommandIdentity } from "./use-project-command-identity";
import { ProjectThreadDispatches, ProjectThreadDispatchScope, useProjectThreadDispatchStatus } from "./project-thread-dispatches";
import { ProjectThreadDetail, type ThreadDetailView, type ThreadChatHeader, type ThreadChatInfo } from "./project-thread-detail";
import { matchesThreadFilters, ProjectThreadFilters, useThreadFilters } from "./project-thread-filters";
import { isExecuting, ProjectThreadItems, threadStatus } from "./project-thread-list";
import { ProjectThreadHub, ProjectThreadHubToolbar } from "./project-thread-hub";
import { ProjectPullRequests } from "./project-pull-requests";
import { ProjectThreadsTriagePanel } from "./project-threads-triage-panel";
import { SleepingEnvironmentWakeNotice } from "./sleeping-environment-wake";

export type TriageFocusTarget = { threadId: string; view?: ThreadDetailView; nonce: number };

type Props = {
  workspaceId: string;
  project: ChatProject;
  conversationId: string;
  onOpenThread: (thread: ChatProjectThread, workspace: boolean) => void;
  onOpenPanel?: () => void;
  renderChat?: (thread: ChatProjectThread, header: ThreadChatHeader, info: ThreadChatInfo) => ReactNode;
};

/** 项目工作区提供统一管理入口；独立调用仍支持内联面板。 */
export function ProjectThreadsBoard(props: Props) {
  const environmentKey = executionEnvironmentKey(currentExecutionEnvironment());
  return <ThreadsEntry key={`${props.workspaceId}:${environmentKey}:${props.project.id}:${props.conversationId}`} {...props} />;
}
function ThreadsEntry({ onOpenPanel, ...props }: Props) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [view, setView] = useState<"list" | "kanban">("list");
  const trigger = useRef<HTMLButtonElement>(null);
  return <>
    <Button ref={trigger} size="sm" variant="ghost" aria-expanded={open} onClick={() => onOpenPanel ? onOpenPanel() : setOpen(value => !value)}><Layers3 className="size-3.5" />{t("chat.threads.trigger")}</Button>
    {!onOpenPanel && open && <ProjectThreadsPanel {...props} view={view} onViewChange={setView} onClose={() => { setOpen(false); trigger.current?.focus(); }} />}
  </>;
}

export type ProjectThreadsPanelProps = Omit<Props, "onOpenPanel"> & {
  environment?: ExecutionEnvironment;
  selectedThreadId?: string;
  threadView?: ThreadDetailView;
  view?: "list" | "kanban";
  onSelectThread?: (id: string | undefined) => void;
  onThreadViewChange?: (view: ThreadDetailView, replace?: boolean) => void;
  onViewChange?: (view: "list" | "kanban") => void;
  onNewDiscussion?: () => void;
  onClose: () => void;
  hideClose?: boolean;
  triageMode?: boolean;
  focusTarget?: TriageFocusTarget;
};
type PanelScopeProps = ProjectThreadsPanelProps & { environment: ExecutionEnvironment; environmentKey: string };
type PanelCollection = Pick<ReturnType<typeof useProjectWorkbench>, "loading" | "stale" | "error" | "refresh" | "unauthorized"> & {
  snapshot?: Pick<NonNullable<ReturnType<typeof useProjectWorkbench>["snapshot"]>, "threads" | "workItems" | "observedAt" | "staleReason">;
};

export function ProjectThreadsPanel(props: ProjectThreadsPanelProps) {
  const environment = props.environment ?? currentExecutionEnvironment();
  const environmentKey = executionEnvironmentKey(environment);
  const Entry = props.conversationId ? MainThreadsPanel : DiscussionThreadsPanel;
  return <Entry key={`${props.workspaceId}:${environmentKey}:${props.project.id}:${props.conversationId}`} {...props} environment={environment} environmentKey={environmentKey} />;
}
function MainThreadsPanel(props: PanelScopeProps) {
  const workbench = useProjectWorkbench({ workspaceId: props.workspaceId, projectId: props.project.id, parentConversationId: props.conversationId, environment: props.environment });
  const content = <ThreadsPanel {...props} workbench={workbench} />;
  return workbench.snapshot
    ? <ProjectThreadDispatchScope key={workbench.snapshot.scope.key} workspaceId={props.workspaceId} projectId={props.project.id} parentConversationId={props.conversationId} environment={props.environment}>{content}</ProjectThreadDispatchScope>
    : <ThreadsPanel key="no-snapshot" {...props} workbench={workbench} />;
}
/** 没有主会话时只读取项目讨论目录，不构造执行工作台或创建主会话。 */
function DiscussionThreadsPanel(props: PanelScopeProps) {
  const query = useQuery({ queryKey: ["chat-project-threads", props.workspaceId, props.environmentKey, props.project.id], queryFn: () => listChatProjectThreads(props.workspaceId, props.project.id, props.environment), retry: false, refetchInterval: adaptivePollInterval({ baseMs: 3_000, maxMs: 30_000 }) });
  const denied = isResourceAccessError(query.error);
  const snapshot = query.data && !denied ? { threads: query.data.items, workItems: [], observedAt: query.dataUpdatedAt ? new Date(query.dataUpdatedAt).toISOString() : "", staleReason: undefined } : undefined;
  return <ThreadsPanel {...props} workbench={{ snapshot, loading: query.isPending, stale: query.isError, error: query.error, unauthorized: denied, refresh: () => { void query.refetch(); } }} />;
}

function ThreadsPanel(props: PanelScopeProps & { workbench: PanelCollection }) {
  const { workspaceId, project, conversationId, onOpenThread, renderChat, environment, environmentKey, selectedThreadId, threadView = "chat", view = "list", onSelectThread, onThreadViewChange, onViewChange, onNewDiscussion, onClose, hideClose, triageMode, focusTarget, workbench } = props;
  const { t, formatDateTime } = useI18n();
  const dispatchStatus = useProjectThreadDispatchStatus();
  const cleanupFocus = useRef<HTMLElement | null>(null);
  const [cleanupTarget, setCleanupTarget] = useState<ChatProjectThread>();
  const [notice, setNotice] = useState<MessageKey>();
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [tab, setTab] = useState<"threads" | "pr">("threads");
  const [layout, setLayout] = useState<"overview" | "list" | "kanban">(view === "kanban" ? "kanban" : "overview");
  useEffect(() => { if (view === "kanban") setLayout(view); }, [view]);
  const { filters, setFilters, resetFilters, filtered } = useThreadFilters(`fusion-thread-filters:${workspaceId}:${environmentKey}:${project.id}:${conversationId}`);
  const snapshot = workbench.snapshot;
  const allItems = snapshot?.threads.filter(thread => !conversationId || thread.parentConversationId === conversationId) ?? [];
  const items = allItems.filter(thread => matchesThreadFilters(thread, filters)).sort((left, right) => compareThreadAttention(left, right, snapshot?.workItems ?? []));
  const dispatches = conversationId && snapshot ? dispatchStatus?.data : undefined;
  const pendingApprovalIds = useMemo(() => new Set((dispatches ?? []).filter(op => op.phase === "awaiting_approval" && op.threadId).map(op => op.threadId!)), [dispatches]);
  const scrollRef = useRef<HTMLDivElement>(null);
  const scrollKey = `fusion-thread-scroll:${workspaceId}:${environmentKey}:${project.id}:${conversationId}:${view}`;
  useEffect(() => {
    if (selectedThreadId || !snapshot) return;
    try {
      const position = JSON.parse(sessionStorage.getItem(scrollKey) ?? "null") as { left?: number; top?: number } | null;
      if (scrollRef.current && position) { scrollRef.current.scrollLeft = position.left ?? 0; scrollRef.current.scrollTop = position.top ?? 0; }
    } catch { /* 存储不可用时仍可在当前面板滚动。 */ }
  }, [scrollKey, selectedThreadId, Boolean(snapshot)]);
  const navigate = (thread: ChatProjectThread, workspace: boolean) => { if (!workspace && onSelectThread) onSelectThread(thread.id); else onOpenThread(thread, workspace); };
  const dispatchFor = (thread: ChatProjectThread) => !conversationId || thread.kind === "discussion" || thread.archived ? null : <ProjectThreadDispatches workspaceId={workspaceId} projectId={project.id} parentConversationId={conversationId} environment={environment} threadId={thread.id} presentation="compact" />;
  const title = t("chat.threads.title", { name: project.name });

  const listBody = (
    <div ref={scrollRef} onScroll={event => { try { sessionStorage.setItem(scrollKey, JSON.stringify({ left: event.currentTarget.scrollLeft, top: event.currentTarget.scrollTop })); } catch { /* 无持久存储仍可滚动。 */ } }} className="min-h-0 min-w-0 flex-1 overflow-auto overscroll-contain" data-slot="project-threads-scroll">
      {snapshot && workbench.stale && <div role="status" className="flex flex-wrap items-center gap-2 px-3 py-2 text-xs text-warning"><span>{t("chat.status.refreshFailed")} <time dateTime={snapshot.observedAt}>{snapshot.observedAt && !Number.isNaN(Date.parse(snapshot.observedAt)) ? formatDateTime(snapshot.observedAt) : "—"}</time></span><Button size="sm" variant="outline" onClick={workbench.refresh}>{t("chat.status.refresh")}</Button></div>}
      {tab === "threads" && conversationId && snapshot && <div className="px-3"><ProjectThreadDispatches workspaceId={workspaceId} projectId={project.id} parentConversationId={conversationId} environment={environment} threadIds={allItems.map(thread => thread.id)} presentation="compact" /></div>}
      {notice && <p role="status" className="px-3 py-2 text-xs">{t(notice)}</p>}
      {workbench.loading && <p role="status" className="p-3 text-xs text-muted-foreground">{t("common.loading")}</p>}
      {workbench.unauthorized && <div role="alert" className="flex flex-wrap items-center gap-3 p-3 text-xs text-destructive"><span>{t("consoleState.unauthorized")}</span><Button size="sm" variant="outline" onClick={workbench.refresh}>{t("chat.status.recheckAccess")}</Button></div>}
      {!snapshot && !workbench.unauthorized && Boolean(workbench.error) && <SleepingEnvironmentWakeNotice environment={environment} error={workbench.error} onRetry={workbench.refresh} onReady={workbench.refresh} className="p-3 text-xs" fallback={<div className="flex items-center gap-3 text-destructive"><span>{t("chat.threads.loadFailed")} {formatTranslatedError(t, workbench.error)}</span><Button size="sm" variant="outline" onClick={workbench.refresh}>{t("common.retry")}</Button></div>} />}
      {tab === "pr" && snapshot && <ProjectPullRequests workspaceId={workspaceId} projectId={project.id} threads={allItems} environment={environment} onOpen={navigate} />}
      {tab === "threads" && layout === "overview" && snapshot && <ProjectThreadHub items={items} pendingApprovalThreadIds={pendingApprovalIds} dispatchFor={dispatchFor} onOpen={navigate} onLifecycleChanged={workbench.refresh} onCleanup={(thread, origin) => { cleanupFocus.current = origin ?? null; setCleanupTarget({ ...thread }); }} />}
      {tab === "threads" && layout === "overview" && snapshot && !items.length && <p className="px-5 py-3 text-xs text-muted-foreground">{t(allItems.length ? "chat.threads.filter.empty" : "chat.threads.empty")}</p>}
      {tab === "threads" && layout !== "overview" && snapshot && (items.length ? <ProjectThreadItems onLifecycleChanged={workbench.refresh} items={items} view={layout} pendingApprovalThreadIds={pendingApprovalIds} dispatchFor={dispatchFor} onOpen={navigate} onCleanup={(thread, origin) => { cleanupFocus.current = origin ?? null; setCleanupTarget({ ...thread }); }} /> : <div className="px-5 py-12 text-center"><p className="text-xs leading-6 text-muted-foreground">{t(allItems.length ? "chat.threads.filter.empty" : "chat.threads.empty")}</p></div>)}
    </div>
  );

  const content = triageMode && !selectedThreadId ? (
    <>
      <ProjectThreadsTriagePanel
        workspaceId={workspaceId}
        project={project}
        conversationId={conversationId}
        environment={environment}
        initialLayout={view}
        focusTarget={focusTarget}
        workbench={workbench}
        onViewChange={onViewChange}
        onOpenThread={navigate}
        onCleanupThread={(thread, origin) => { cleanupFocus.current = origin ?? null; setCleanupTarget({ ...thread }); }}
        onNewDiscussion={onNewDiscussion}
        cleanupOpen={Boolean(cleanupTarget)}
      />
      {cleanupTarget && <CleanupThreadDialog fallbackFocusRef={cleanupFocus} workspaceId={workspaceId} thread={cleanupTarget} onRechecked={next => { setCleanupTarget(next); workbench.refresh(); }} blocked={allItems.some(thread => thread.id === cleanupTarget.id && (thread.archived || thread.kind === "discussion" || isExecuting(thread) || thread.state === "preparing" || thread.state === "cleaned"))} onClose={() => setCleanupTarget(undefined)} onCleaned={() => { setCleanupTarget(undefined); toast.success(t("chat.threads.cleanedNotice")); workbench.refresh(); }} />}
    </>
  ) : <section aria-label={title} data-slot="project-threads-panel" className={cn("flex h-full min-h-0 w-full min-w-0 flex-col overflow-hidden", !triageMode && "border-l border-border")}>
    {!selectedThreadId && <ProjectThreadHubToolbar title={title} count={items.length} totalCount={allItems.length} tab={tab} onTabChange={setTab} layout={layout} onLayoutChange={next => { setLayout(next); if (next !== "overview") onViewChange?.(next); }} filtersOpen={filtersOpen} filtered={filtered} onToggleFilters={() => setFiltersOpen(value => !value)} refreshing={workbench.loading} onRefresh={workbench.refresh} onClose={hideClose ? undefined : onClose} closeDisabled={Boolean(cleanupTarget)} />}
    {selectedThreadId && (snapshot || !conversationId) ? <ProjectThreadDetail workspaceId={workspaceId} projectId={project.id} parentConversationId={conversationId} threadId={selectedThreadId} environment={environment} view={threadView} onViewChange={onThreadViewChange} onBack={() => onSelectThread?.(undefined)} onClose={onClose} onOpenWorkspace={thread => onOpenThread(thread, true)} renderChat={renderChat} onLifecycleChanged={workbench.refresh} /> : <>
      {tab === "threads" && <ProjectThreadFilters workspaceId={workspaceId} expanded={filtersOpen} items={allItems} filters={filters} onChange={setFilters} onReset={resetFilters} />}
      {listBody}
    </>}
    {cleanupTarget && <CleanupThreadDialog fallbackFocusRef={cleanupFocus} workspaceId={workspaceId} thread={cleanupTarget} onRechecked={next => { setCleanupTarget(next); workbench.refresh(); }} blocked={allItems.some(thread => thread.id === cleanupTarget.id && (thread.archived || thread.kind === "discussion" || isExecuting(thread) || thread.state === "preparing" || thread.state === "cleaned"))} onClose={() => setCleanupTarget(undefined)} onCleaned={() => { setCleanupTarget(undefined); setNotice("chat.threads.cleanedNotice"); workbench.refresh(); }} />}
  </section>;
  return content;
}

function CleanupThreadDialog({ fallbackFocusRef, workspaceId, thread, blocked, onClose, onCleaned, onRechecked }: { fallbackFocusRef: RefObject<HTMLElement | null>; workspaceId: string; thread: ChatProjectThread; blocked: boolean; onClose: () => void; onCleaned: () => void; onRechecked: (thread: ChatProjectThread) => void }) {
  const { t } = useI18n();
  const [discardChanges, setDiscardChanges] = useState(false);
  const identity = useRef({ workspaceId, projectId: thread.projectId, conversationId: thread.id });
  const command = useProjectCommandIdentity();
  const payload = { ...identity.current, expectedRevision: thread.revision, discardChanges };
  const cleanup = useMutation({ mutationFn: () => cleanupChatProjectThread({ ...payload, idempotencyKey: command.key("cleanup-thread", payload) }), onSuccess: onCleaned });
  const conflict = cleanup.error !== null && typeof cleanup.error === "object" && "status" in cleanup.error && cleanup.error.status === 409;
  const check = useMutation({
    mutationFn: () => getChatProjectThread(identity.current.workspaceId, identity.current.projectId, identity.current.conversationId),
    onMutate: () => setDiscardChanges(false),
    onSuccess: next => { onRechecked(next); cleanup.reset(); },
  });
  const unavailable = thread.archived || thread.kind === "discussion" || blocked || isExecuting(thread) || thread.state === "preparing" || thread.state === "cleaned";
  const needsCheck = conflict || check.isError;
  const busy = cleanup.isPending || check.isPending;
  return <AlertDialog fallbackFocusRef={fallbackFocusRef} open title={t("chat.threads.cleanupTitle", { name: thread.title })} description={t("chat.threads.cleanupDescription")} cancelLabel={t("common.cancel")} actionLabel={t(cleanup.isPending ? "chat.threads.cleanupPending" : "chat.threads.confirmCleanup")} busy={busy} actionDisabled={unavailable || needsCheck} onCancel={onClose} onAction={() => { if (!busy && !unavailable && !needsCheck) cleanup.mutate(); }}>
    <p role="status" className="text-xs text-muted-foreground">{t(threadStatus(thread))}</p>
    {unavailable && <p role="status" className="text-xs text-muted-foreground">{t("chat.threads.cleanupUnavailable")}</p>}
    <p className="break-all font-mono text-2xs text-muted-foreground">{thread.name}</p>
    <label className="flex items-start gap-2 text-xs leading-6"><Checkbox checked={discardChanges} disabled={busy || needsCheck} onCheckedChange={checked => setDiscardChanges(checked === true)} /><span>{t("chat.threads.discard")}</span></label>
    {cleanup.isError && <p role="alert" className="text-xs leading-6 text-destructive">{conflict ? t("chat.threads.cleanupConflict") : formatTranslatedError(t, cleanup.error, "chat.threads.cleanupFailed")}</p>}
    {needsCheck && <Button variant="outline" size="sm" disabled={busy} onClick={() => check.mutate()}>{t(check.isPending ? "chat.threads.rechecking" : "chat.threads.recheck")}</Button>}
    {check.isError && <p role="alert" className="text-xs text-destructive">{t("chat.threads.recheckFailed")}</p>}
  </AlertDialog>;
}
