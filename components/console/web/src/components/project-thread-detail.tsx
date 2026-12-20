import { AgentACPTimeline, createACPTimelineProjector } from "./agent-acp-timeline";
import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "./console-state-provider";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ArrowLeft, ExternalLink, Info, Users, X } from "lucide-react";
import { AgentAvatar } from "./agent-avatar";
import { ChatReply, ChatUserMessage } from "./chat-message-presentation";
import { captureChatProjectDelivery, reviewChatProjectThread, getChatProjectThread, type ChatProjectThread } from "../api/chat-projects";
import { archiveChatProjectThread } from "../api/chat-thread-lifecycle";
import { useOnboardingScope } from "../pages/use-onboarding-scope";
import { DropdownMenuItem } from "./ui/dropdown-menu";
import { ApiClientError, isResourceAccessError } from "../api/errors";
import { adaptivePollInterval } from "../lib/query-feedback";
import { chatQueryKey, currentExecutionEnvironment, executionEnvironmentKey, type ExecutionEnvironment } from "../lib/execution-environment";
import { getChatConversation, subscribeToChat } from "../lib/http-api";
import { appendChatEvents, chatEventCursor, chatEventNeedsSnapshot, mergeChatSnapshot } from "../lib/chat-event-projection";
import { createChatEventBatcher } from "../lib/chat-event-batcher";
import { threadOverview } from "../lib/project-thread-overview";
import type { ChatConversationDetail, ChatConversationEvent, ChatConversationMessage } from "../lib/types";
import { conversationChatMessage, conversationChatMessageId } from "../lib/assistant-chat-messages";
import { AssistantMessages, AssistantThread } from "./assistant-ui/assistant-thread";
import { ChatHistoryViewportContext, type ChatHistoryNavigation } from "./chat-history-window";
import { MessageContentRenderer } from "./assistant-ui/message-content-renderer";
import { ProjectThreadProgress } from "./project-thread-progress";
import { ProjectThreadDispatches } from "./project-thread-dispatches";
import type { MessageKey } from "../lib/i18n";
import { useProjectCommandIdentity } from "./use-project-command-identity";
import { Textarea } from "./ui/textarea";
import { formatTranslatedError } from "../lib/i18n-errors";
import { SleepingEnvironmentWakeNotice } from "./sleeping-environment-wake";
import { useCompanionRepositoryAccess } from "./use-companion-repository-access";
import { Button } from "./ui/button";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover";
import { useI18n } from "./use-i18n";

const ProjectIDEWorkspace = lazy(() => import("./project-ide-workspace").then(module => ({ default: module.ProjectIDEWorkspace })));
const SessionRepositoryChanges = lazy(() => import("./session-repository-changes").then(module => ({ default: module.SessionRepositoryChanges })));
const ResultMarkdown = lazy(() => import("./result-markdown").then(module => ({ default: module.ResultMarkdown })));
export type ThreadDetailView = "overview" | "chat" | "delivery" | "files" | "diff" | "workspace";
const views: Exclude<ThreadDetailView, "chat">[] = ["overview", "delivery", "workspace", "files", "diff"];
export type ThreadChatHeader = (tools?: ReactNode) => ReactNode;
export type ThreadChatInfo = { open: boolean; onOpen: () => void; view: ThreadDetailView; onHandled: () => void };

type Props = {
  workspaceId: string; projectId: string; parentConversationId: string; threadId: string;
  environment: ExecutionEnvironment; view: ThreadDetailView;
  onViewChange?: (view: ThreadDetailView, replace?: boolean) => void; onBack: () => void;
  onOpenWorkspace: (thread: ChatProjectThread) => void;
  onClose?: () => void; onLifecycleChanged?: () => void;
  tabbed?: boolean; onResolved?: (thread: ChatProjectThread) => void;
  renderChat?: (thread: ChatProjectThread, header: ThreadChatHeader, info: ThreadChatInfo) => ReactNode;
};
export function ProjectThreadDetail(props: Props) {
  return <ThreadDetail key={`${props.workspaceId}:${executionEnvironmentKey(props.environment)}:${props.projectId}:${props.tabbed ? "tabs" : props.parentConversationId}:${props.threadId}`} {...props} />;
}
function ThreadDetail({ workspaceId, projectId, parentConversationId, threadId, environment, view, onViewChange, onBack, onClose, onOpenWorkspace, renderChat, onLifecycleChanged, tabbed, onResolved }: Props) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [localView, setLocalView] = useState(view);
  const activeView = onViewChange ? view : localView;
  const changeView = (next: ThreadDetailView, replace?: boolean) => onViewChange ? (replace ? onViewChange(next, true) : onViewChange(next)) : setLocalView(next);
  const scope = executionEnvironmentKey(environment);
  const environmentAllowed = environment.kind === "cloud" && executionEnvironmentKey(currentExecutionEnvironment()) === scope;
  const matchesScope = (value: ChatProjectThread) => value.workspaceId === workspaceId && value.projectId === projectId && value.id === threadId
    && (value.parentConversationId === parentConversationId || Boolean(tabbed && value.kind === "discussion" && !value.parentConversationId));
  const queryKey = ["chat-project-thread", workspaceId, scope, projectId, threadId];
  const thread = useQuery({ queryKey, enabled: environmentAllowed, queryFn: async () => {
    const result = await getChatProjectThread(workspaceId, projectId, threadId, environment);
    if (!matchesScope(result)) throw new ApiClientError(403, "chat.thread_scope_mismatch", "Thread scope mismatch", null);
    return result;
  }, retry: false, refetchInterval: adaptivePollInterval({ baseMs: 3_000, maxMs: 30_000, when: query => query.state.status !== "error" }) });
  useEffect(() => {
    if (!thread.isError || !isResourceAccessError(thread.error)) return;
    // 撤权或身份失配后清除子会话与文件缓存；主会话缓存不受影响。
    client.removeQueries({ predicate: query => query.queryKey.includes(workspaceId) && query.queryKey.includes(threadId) });
  }, [thread.isError, thread.error, client, workspaceId, threadId]);
  // 后台临时失败保留已验证的子会话；撤权/范围失配仍立即隐藏，不能等 Effect 清缓存。
  const ready = environmentAllowed && thread.data && matchesScope(thread.data) && !isResourceAccessError(thread.error);
  useEffect(() => { if (ready && thread.data) onResolved?.(thread.data); }, [ready, thread.data, onResolved]);
  const metadataOnly = Boolean(renderChat);
  const infoOpen = activeView !== "chat" && (!metadataOnly || activeView === "overview" || activeView === "workspace");
  const renderHeader: ThreadChatHeader = tools => <>
    <ThreadHeader tabbed={tabbed} onLifecycleChanged={onLifecycleChanged} tools={tools} metadataOnly={metadataOnly} thread={ready ? thread.data : undefined} view={activeView} onViewChange={changeView} onBack={onBack} onClose={onClose} onOpenWorkspace={onOpenWorkspace} environment={environment} />
    {ready && thread.isError && <div role="alert" className="flex shrink-0 items-center gap-2 px-4 py-2 text-xs text-warning"><span>{t("chat.threads.detail.refreshFailed")}</span><Button variant="ghost" size="xs" onClick={() => void thread.refetch()}>{t("common.retry")}</Button></div>}
  </>;
  return <div data-slot="project-thread-detail" className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
    {!ready ? <>{renderHeader()}{!environmentAllowed ? <p role="alert" className="p-4 text-xs">{t("environment.cloudOnly.description")}</p> : thread.isPending ? <p role="status" className="p-4 text-xs text-muted-foreground">{t("common.loading")}</p> : <SleepingEnvironmentWakeNotice environment={environment} error={thread.error} onRetry={() => void thread.refetch()} onReady={() => void thread.refetch()} fallback={<div className="space-y-3"><p>{t("chat.threads.detail.failed")}</p><Button variant="outline" size="xs" onClick={() => void thread.refetch()}>{t("common.retry")}</Button></div>} />}</> : renderChat ? renderChat(thread.data, renderHeader, { open: infoOpen, onOpen: () => changeView("overview"), view: activeView, onHandled: () => changeView("chat", true) }) : <>{renderHeader()}<ThreadChatHistory workspaceId={workspaceId} thread={thread.data} environment={environment} /></>}
  </div>;
}
function ThreadHeader({ onLifecycleChanged, tools, metadataOnly, thread, view, onViewChange, onBack, onClose, onOpenWorkspace, environment, tabbed }: { onLifecycleChanged?: () => void; tools?: ReactNode; metadataOnly: boolean; thread?: ChatProjectThread; view: ThreadDetailView; onViewChange: (view: ThreadDetailView) => void; onBack: () => void; onClose?: () => void; onOpenWorkspace: (thread: ChatProjectThread) => void; environment: ExecutionEnvironment; tabbed?: boolean }) {
  const { t } = useI18n();
  const infoOpen = view !== "chat" && (!metadataOnly || view === "overview" || view === "workspace");
  return <header className="@container/thread-header flex min-w-0 shrink-0 flex-row items-center gap-2 border-b border-border px-3 py-2">
    <div className="flex min-w-0 flex-1 items-center gap-2">
      {!tabbed && <Button variant="ghost" size="icon" className="size-7 min-h-7" aria-label={t("chat.threads.detail.back")} onClick={onBack}><ArrowLeft className="size-3" /></Button>}
      {thread && <><h3 className="min-w-0 flex-1 truncate text-sm font-semibold" title={thread.title}>{thread.title}</h3>
        {tools && <div className="shrink-0" data-slot="thread-toolbar">{tools}</div>}<Popover open={infoOpen} onOpenChange={open => onViewChange(open ? "overview" : "chat")}>
          <PopoverTrigger asChild><Button variant="ghost" size="xs" aria-label={t("chat.threads.detail.info")} data-slot="thread-info-trigger"><Info className="size-3.5" /></Button></PopoverTrigger>
          <PopoverContent align="end" aria-label={t("chat.threads.detail.info")} onInteractOutside={event => {
            // 旧独立详情中的文件与交付浮层仍属于信息卡，保留原嵌套交互边界。
            if (!metadataOnly && event.target instanceof Element && event.target.closest('[data-slot="popover-content"], [data-slot="dialog-content"], [role="alertdialog"], [data-slot="dropdown-menu-content"], [data-slot="dropdown-menu-sub-content"], [data-slot="select-content"], [data-slot="combobox-content"]')) event.preventDefault();
          }} className={`flex max-h-[var(--radix-popover-content-available-height)] w-96 min-w-0 flex-col overflow-hidden p-0 text-xs ${!metadataOnly && (view === "files" || view === "diff") ? "h-128" : ""}`}>
            <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border px-3 py-2">
              <h4 className="font-semibold">{t("chat.threads.detail.info")}</h4>
              <div className="flex shrink-0 items-center gap-1">
                <Button variant="outline" size="xs" onClick={() => onOpenWorkspace(thread)}><ExternalLink className="size-3" />{t("chat.threads.detail.open")}</Button>
                <Button variant="ghost" size="icon" className="size-6 min-h-6" aria-label={t("common.closeNamed", { name: t("chat.threads.detail.info") })} onClick={() => onViewChange("chat")}><X className="size-3.5" /></Button>
              </div>
            </div>
            <ThreadInfoContent metadataOnly={metadataOnly} thread={thread} view={view === "chat" ? "overview" : view} onViewChange={onViewChange} environment={environment} />
            <div className="flex shrink-0 items-center justify-end border-t border-border px-3 py-2"><ThreadLifecycleAction thread={thread} environment={environment} onChanged={onLifecycleChanged} /></div>
          </PopoverContent>
        </Popover>
      </>}
      {onClose && <Button variant="ghost" size="icon" className="size-7 min-h-7" aria-label={t("chat.threads.detail.close")} onClick={onClose}><X className="size-3.5" /></Button>}
    </div>
  </header>;
}
function ThreadInfoContent({ metadataOnly, thread, view, onViewChange, environment }: { metadataOnly: boolean; thread: ChatProjectThread; view: Exclude<ThreadDetailView, "chat">; onViewChange: (view: ThreadDetailView) => void; environment: ExecutionEnvironment }) {
  const { t } = useI18n();
  const discussion = thread.kind === "discussion";
  const infoViews = metadataOnly || discussion ? ["overview", "workspace"] as const : views;
  const visibleView = discussion && !infoViews.includes(view as "overview" | "workspace") ? "overview" : view;
  const companionRepo = useCompanionRepositoryAccess(
    thread.workspaceId,
    thread.id,
    environment,
    !metadataOnly && !discussion && visibleView === "diff",
  );
  return <>
    <div className="shrink-0 overflow-x-auto px-2 pt-2"><Tabs value={visibleView} onValueChange={value => onViewChange(value as ThreadDetailView)}><TabsList variant="underline" aria-label={t("chat.threads.detail.views")}>{infoViews.map(value => <TabsTrigger variant="underline" key={value} value={value}>{t(`chat.threads.detail.${value}`)}</TabsTrigger>)}</TabsList></Tabs></div>
    <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
      {visibleView === "overview" && (metadataOnly || discussion ? <div className="space-y-4 p-4 text-xs leading-6"><ThreadBackground thread={thread} /></div> : <ThreadOverviewDetails thread={thread} environment={environment} />)}
      {!metadataOnly && !discussion && visibleView === "delivery" && <ThreadDeliveryDetails thread={thread} environment={environment} />}
      {visibleView === "workspace" && <ThreadWorkspaceDetails thread={thread} showInstructions={!metadataOnly} />}
      {!metadataOnly && !discussion && visibleView === "files" && <Suspense fallback={<p role="status" className="p-4 text-xs">{t("common.loading")}</p>}><ProjectIDEWorkspace key={thread.id} embedded workspaceId={thread.workspaceId} conversationId={thread.id} initialScope="repositories" active readOnly /></Suspense>}
      {!metadataOnly && !discussion && visibleView === "diff" && <Suspense fallback={<p role="status" className="p-4 text-xs">{t("common.loading")}</p>}><SessionRepositoryChanges key={thread.id} workspaceId={thread.workspaceId} conversationId={thread.id} access={companionRepo.repositoryAccess} pollInterval={companionRepo.pollInterval} /></Suspense>}
    </div>
  </>;
}
function safeTaskHref(workspaceId: string, task: { taskId: string; link?: string }) {
  if (task.link && task.link.startsWith("/") && !task.link.startsWith("//")) return task.link;
  return `/workspaces/${encodeURIComponent(workspaceId)}/tasks/${encodeURIComponent(task.taskId)}`;
}
function ThreadWorkspaceDetails({ thread, showInstructions }: { thread: ChatProjectThread; showInstructions: boolean }) {
  const { t } = useI18n();
  return <dl className="space-y-3 break-words p-4 text-xs leading-6">
    <div><dt className="text-muted-foreground">{t("chat.threads.detail.rootPath")}</dt><dd className="break-all font-mono">{thread.rootPath}</dd></div>
    {showInstructions && <div><dt className="text-muted-foreground">{t("chat.threads.detail.frozenInstructions")}</dt><dd className="whitespace-pre-wrap">{thread.context.project.instructions || t("chat.threads.detail.noInstructions")}</dd></div>}
    <div><dt className="text-muted-foreground">{t("chat.threads.detail.worktrees")}</dt><dd>{thread.repositories.length ? <ul className="space-y-2">{thread.repositories.map(repository => <li key={repository.path}><p>{repository.path}{repository.baseBranch ? <span className="ml-1.5 text-2xs text-muted-foreground">({t("chat.threads.detail.baseBranch")}: {repository.baseBranch})</span> : null}</p><p className="break-all font-mono text-2xs text-muted-foreground">{repository.worktreePath}</p></li>)}</ul> : t("chat.threads.detail.noRepositories")}</dd></div>
    {thread.upstreamDeliveries?.length ? <div><dt className="text-muted-foreground">{t("chat.threads.detail.upstreamDeliveries")}</dt><dd><ul className="space-y-1.5">{thread.upstreamDeliveries.map(upstream => <li key={`${upstream.workItemId}:${upstream.threadId}`} className="rounded border border-border px-2 py-1"><p className="font-medium">{upstream.title || upstream.workItemId}{upstream.inheritBaseline ? <span className="ml-1.5 text-2xs text-info">· {t("chat.threads.detail.upstreamBaseline")}</span> : null}</p>{upstream.deliveryId && <p className="break-all font-mono text-2xs text-muted-foreground">{upstream.deliveryId}</p>}</li>)}</ul></dd></div> : null}
  </dl>;
}
function threadStateLabel(value: string | undefined): MessageKey {
  const labels: Record<string, MessageKey> = { idle: "chat.threads.status.empty", queued: "chat.threads.status.queued", running: "chat.threads.status.running", waiting_input: "chat.threads.status.waitingInput", cancel_requested: "chat.threads.status.stopping", succeeded: "chat.threads.status.succeeded", failed: "chat.threads.status.failed", cancelled: "chat.threads.status.canceled", canceled: "chat.threads.status.canceled", unknown: "chat.threads.status.unknown", none: "chat.threads.review.none", pending: "chat.threads.column.review", accepted: "chat.threads.accepted", changes_requested: "chat.threads.status.rejected" };
  return labels[value ?? ""] ?? "chat.threads.detail.unconfirmed";
}
function ThreadBackground({ thread }: { thread: ChatProjectThread }) {
  const { t } = useI18n();
  if (thread.kind === "discussion") return <div className="space-y-2"><p>{t(thread.archived ? "chat.threads.closed" : "chat.threads.discussion")}</p>{thread.source && <p>{t(`chat.threads.source.${thread.source}`)}</p>}</div>;
  return <>
    <p className="whitespace-pre-wrap break-words">{thread.objective}</p>
    {thread.acceptanceCriteria?.length ? <section aria-label={t("chat.threads.detail.criteria")}><h4 className="font-semibold">{t("chat.threads.detail.criteria")}</h4><ul className="list-inside list-disc">{thread.acceptanceCriteria.map((criterion, index) => <li key={index}>{criterion}</li>)}</ul></section> : null}
  </>;
}
function ThreadExecutionDetails({ thread, environment, onDispatchDecided }: { thread: ChatProjectThread; environment: ExecutionEnvironment; onDispatchDecided?: () => void }) {
  const { t } = useI18n();
  const overview = threadOverview(thread);
  if (thread.kind === "discussion") return null;
  return <>
    <ProjectThreadProgress thread={thread} />
    {!thread.archived && <ProjectThreadDispatches workspaceId={thread.workspaceId} projectId={thread.projectId} parentConversationId={thread.parentConversationId} threadId={thread.id} environment={environment} onDecided={onDispatchDecided} />}
    <dl className="space-y-2">{([
      ["execution", overview?.executionState], ["review", overview?.reviewState], ["generation", overview?.executionGeneration], ["requirements", overview?.requirementsRevision],
    ] as const).map(([key, value]) => <div key={key} className="flex flex-wrap justify-between gap-2 border-b border-border pb-2"><dt className="text-muted-foreground">{t(`chat.threads.detail.${key}`)}</dt><dd>{typeof value === "number" ? value : t(threadStateLabel(value))}</dd></div>)}</dl>
    {overview?.linkedTasks?.length ? <section aria-label={t("chat.threads.detail.linkedTasks")} className="space-y-1.5"><h4 className="font-semibold">{t("chat.threads.detail.linkedTasks")}</h4><ul className="space-y-1.5">{overview.linkedTasks.map(task => <li key={task.taskId} className="flex items-center justify-between gap-2 rounded border border-border px-2 py-1"><a href={safeTaskHref(thread.workspaceId, task)} className="min-w-0 truncate font-medium text-primary hover:underline">{task.title || task.taskId}</a>{task.status && <span className="shrink-0 font-mono text-2xs text-muted-foreground">{task.status}</span>}</li>)}</ul></section> : null}
    {overview?.blocker && <div className="space-y-2"><p>{overview.blocker.reason}</p><p>{t("chat.threads.owner")}: {overview.blocker.owner ?? t("chat.threads.detail.unconfirmed")}</p><p>{t("chat.threads.nextAction")}: {overview.blocker.nextAction ?? t("chat.threads.detail.unconfirmed")}</p>{overview.blocker.waitingSince && <time dateTime={overview.blocker.waitingSince}>{overview.blocker.waitingSince}</time>}</div>}
  </>;
}
function ThreadOverviewDetails({ thread, environment, onDispatchDecided }: { thread: ChatProjectThread; environment: ExecutionEnvironment; onDispatchDecided?: () => void }) {
  return <div className="min-h-0 space-y-4 overflow-y-auto p-4 text-xs leading-6"><ThreadBackground thread={thread} /><ThreadExecutionDetails thread={thread} environment={environment} onDispatchDecided={onDispatchDecided} /></div>;
}

/** Thread 运行实况只汇总执行与交付事实；背景、文件和指令由各自工具负责。 */
export function ProjectThreadRuntime({ thread, environment }: { thread: ChatProjectThread; environment: ExecutionEnvironment }) {
  if (thread.kind === "discussion") return null;
  return <div className="min-w-0 space-y-4 p-4 text-xs leading-6" data-slot="project-thread-runtime">
    <ThreadExecutionDetails thread={thread} environment={environment} />
    {threadOverview(thread)?.latestDelivery && <ThreadDeliveryDetails thread={thread} environment={environment} showStatus={false} />}
  </div>;
}
function ThreadDeliveryDetails({ thread, environment, showStatus = true, onReviewed }: { thread: ChatProjectThread; environment: ExecutionEnvironment; showStatus?: boolean; onReviewed?: () => void }) {
  const { t } = useI18n();
  const overview = threadOverview(thread);
  const delivery = overview?.latestDelivery;
  const current = delivery && delivery.threadId === thread.id && delivery.requirementsRevision === overview?.requirementsRevision && delivery.executionGeneration === overview?.executionGeneration;
  return <div className="min-h-0 space-y-4 overflow-y-auto p-4 text-xs leading-6">{!current ? <p>{t("chat.threads.detail.noDelivery")}</p> : <>
    <dl className="space-y-3"><div><dt className="text-muted-foreground">{t("chat.threads.detail.deliveryId")}</dt><dd className="break-all font-mono">{delivery.id}</dd></div><div><dt className="text-muted-foreground">{t("chat.threads.detail.digest")}</dt><dd className="break-all font-mono">{delivery.digest}</dd></div>{showStatus && <><div><dt className="text-muted-foreground">{t("chat.threads.detail.execution")}</dt><dd>{t(threadStateLabel(delivery.executionStatus))}</dd></div><div><dt className="text-muted-foreground">{t("chat.threads.detail.review")}</dt><dd>{t(threadStateLabel(overview?.reviewState))}</dd></div></>}</dl>
    {delivery.outputRef && <p className="break-all font-mono">{delivery.outputRef}</p>}
    {delivery.outputDigest && <p className="break-all font-mono">{delivery.outputDigest}</p>}
    {delivery.missingEvidence?.length ? <ul className="list-inside list-disc text-warning">{delivery.missingEvidence.map(item => <li key={item}>{item}</li>)}</ul> : null}
    {thread.archived ? <p role="status" className="rounded-md border border-border bg-surface-subtle px-3 py-2 text-muted-foreground">{t("chat.threads.detail.archivedReviewHint")}</p> : <DeliveryReview key={`${delivery.id}:${delivery.digest}`} thread={thread} environment={environment} onReviewed={onReviewed} />}
    <h4 className="font-semibold">{t("chat.threads.detail.verification")}</h4>{delivery.verification.length === 0 ? <p>{t("chat.threads.detail.noVerification")}</p> : <ul className="space-y-3">{delivery.verification.map((item, index) => <li key={`${item.name}:${index}`} className="break-words border-b border-border pb-2"><p>{item.name} · <strong>{t(`chat.threads.verification.${item.status}`)}</strong></p>{item.evidenceRef && <p className="break-all font-mono text-2xs text-muted-foreground">{item.evidenceRef}</p>}</li>)}</ul>}
  </>}</div>;
}
function DeliveryReview({ thread, environment, onReviewed, compact = false }: { thread: ChatProjectThread; environment: ExecutionEnvironment; onReviewed?: () => void; compact?: boolean }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const command = useProjectCommandIdentity();
  const [snapshot, setSnapshot] = useState(() => ({ revision: thread.revision, overview: thread.overview }));
  const [note, setNote] = useState("");
  const delivery = snapshot.overview?.latestDelivery;
  const stale = snapshot.revision !== thread.revision || delivery?.id !== thread.overview?.latestDelivery?.id || delivery?.digest !== thread.overview?.latestDelivery?.digest;
  const refresh = () => { void client.invalidateQueries({ queryKey: ["chat-project-thread", thread.workspaceId, executionEnvironmentKey(environment), thread.projectId, thread.id] }); void client.invalidateQueries({ queryKey: ["chat-project-threads", thread.workspaceId] }); void client.invalidateQueries({ queryKey: ["chat-project-workbench", thread.workspaceId] }); };
  const review = useMutation({ mutationFn: (status: "accepted" | "rejected") => {
    if (!delivery || stale) throw new Error(t("chat.threads.dispatch.changed"));
    const payload = { workspaceId: thread.workspaceId, projectId: thread.projectId, conversationId: thread.id, expectedRevision: snapshot.revision, status, note, deliveryId: delivery.id, deliveryDigest: delivery.digest, requirementsRevision: snapshot.overview?.requirementsRevision, executionGeneration: snapshot.overview?.executionGeneration };
    return reviewChatProjectThread({ ...payload, idempotencyKey: command.key("review-delivery", payload) }, environment);
  }, onSuccess: () => { refresh(); onReviewed?.(); } });
  const capture = useMutation({ mutationFn: () => {
    if (!delivery || stale) throw new Error(t("chat.threads.dispatch.changed"));
    const payload = { workspaceId: thread.workspaceId, projectId: thread.projectId, conversationId: thread.id, deliveryId: delivery.id };
    return captureChatProjectDelivery({ ...payload, idempotencyKey: command.key("capture-delivery", payload) }, environment);
  }, onSuccess: refresh });
  const busy = review.isPending || capture.isPending;
  return <div className={compact ? "space-y-2.5 pt-1" : "space-y-3 border-y border-border py-3"}>
    {!compact && <p className="text-muted-foreground">{t("chat.threads.detail.reviewBinding")}</p>}
    {stale && <><p role="status">{t("chat.threads.dispatch.changed")}</p><Button variant="outline" size="xs" disabled={busy} onClick={() => { setSnapshot({ revision: thread.revision, overview: thread.overview }); review.reset(); capture.reset(); }}>{t("chat.threads.dispatch.recheck")}</Button></>}
    <label className="grid gap-1.5 text-xs"><span>{t(compact ? "chat.threadHub.triage.reviewNoteLabel" : "chat.threads.detail.reviewNote")}</span><Textarea maxLength={8000} value={note} onChange={event => setNote(event.target.value)} disabled={busy} /></label>
    {!compact && <p className="text-muted-foreground">{t("chat.threads.detail.reviewNoteRequired")}</p>}
    <div className="flex flex-wrap gap-2"><Button variant="outline" size="xs" disabled={busy || stale} onClick={() => capture.mutate()}>{t("chat.threads.detail.capture")}</Button><Button size="xs" disabled={busy || stale} onClick={() => review.mutate("accepted")}>{t("chat.threads.detail.accept")}</Button><Button variant="outline" size="xs" disabled={busy || stale || !note.trim()} onClick={() => review.mutate("rejected")}>{t("chat.threads.detail.reject")}</Button></div>
    {(review.isError || capture.isError) && <p role="alert" className="text-destructive">{formatTranslatedError(t, review.error ?? capture.error)}</p>}
    {(review.isSuccess || capture.isSuccess) && <p role="status">{t(capture.isSuccess ? "chat.threads.detail.captured" : "chat.threads.detail.reviewed")}</p>}
  </div>;
}
export { DeliveryReview };
export function ThreadChatHistory({ workspaceId, thread, environment }: { workspaceId: string; thread: ChatProjectThread; environment: ExecutionEnvironment }) {
  const { t, locale } = useI18n();
  const client = useQueryClient();
  const scope = executionEnvironmentKey(environment);
  const queryKey = chatQueryKey(workspaceId, thread.id, scope);
  const scrollRef = useRef<HTMLDivElement>(null);
  const [scrollElement, setScrollElement] = useState<HTMLDivElement | null>(null);
  const bindScroll = useCallback((node: HTMLDivElement | null) => {
    scrollRef.current = node;
    setScrollElement(node);
  }, []);
  const historyNavRef = useRef<ChatHistoryNavigation | null>(null);
  const viewport = useMemo(() => ({
    scrollRef,
    scrollElement,
    register: (navigation: ChatHistoryNavigation) => {
      historyNavRef.current = navigation;
      return () => {
        if (historyNavRef.current === navigation) historyNavRef.current = null;
      };
    },
    rendered: () => {},
  }), [scrollElement]);
  const conversation = useQuery({ queryKey, queryFn: async () => {
    const result = await getChatConversation(workspaceId, thread.id, environment);
    if (result.conversation.id !== thread.id || result.conversation.workspaceId !== workspaceId || result.conversation.projectId !== thread.projectId || (thread.kind === "discussion" ? Boolean(result.conversation.threadId) : result.conversation.threadId !== thread.id)) throw new ApiClientError(403, "chat.thread_scope_mismatch", "Conversation scope mismatch", null);
    return result;
  }, retry: false, refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000 }), structuralSharing: (current, next) => mergeChatSnapshot(current as ChatConversationDetail | undefined, next as ChatConversationDetail) });
  const acpProjector = useMemo(
    () => createACPTimelineProjector({ immutableEvents: true }),
    [workspaceId, thread.id, scope],
  );
  const conversationEvents = conversation.data?.events ?? [];
  const projectionByTurn = useMemo(
    () => new Map(acpProjector(conversationEvents, [], t).map((projection) => [projection.turnId, projection])),
    [acpProjector, conversationEvents, t],
  );
  const firstAssistantIdByTurn = useMemo(() => {
    const map = new Map<string, string>();
    for (const item of conversation.data?.messages ?? []) {
      if (item.role === "assistant" && item.turnId && !map.has(item.turnId)) {
        map.set(item.turnId, item.id);
      }
    }
    return map;
  }, [conversation.data?.messages]);
  const threadScopeKey = useMemo(
    () => JSON.stringify([workspaceId, scope, thread.projectId, thread.parentConversationId, thread.id]),
    [workspaceId, scope, thread.projectId, thread.parentConversationId, thread.id],
  );
  useEffect(() => {
    if (!conversation.data || conversation.isError) return;
    let disposed = false;
    const key = chatQueryKey(workspaceId, thread.id, scope);
    const batcher = createChatEventBatcher<ChatConversationEvent>({
      isImmediate: (event) => {
        const current = client.getQueryData<ChatConversationDetail>(key);
        if (!current || chatEventNeedsSnapshot(current, event)) return true;
        return event.type !== "agent.acp" && event.type !== "message.updated" && event.type !== "tool.activity";
      },
      onFlush: (events) => {
        if (disposed) return;
        const current = client.getQueryData<ChatConversationDetail>(key);
        if (!current) return;
        let cursor = chatEventCursor(current);
        const fresh: ChatConversationEvent[] = [];
        for (const event of events) {
          if (event.cursor <= cursor) continue;
          cursor = event.cursor;
          fresh.push(event);
        }
        if (!fresh.length) return;
        client.setQueryData(key, appendChatEvents(current, fresh));
        if (fresh.some((event) => chatEventNeedsSnapshot(current, event))) void client.invalidateQueries({ queryKey: key, exact: true });
      },
    });
    const unsubscribe = subscribeToChat(workspaceId, thread.id, chatEventCursor(client.getQueryData<ChatConversationDetail>(key)), event => {
      if (disposed) return;
      batcher.push(event);
    }, () => { if (!disposed) void client.invalidateQueries({ queryKey: key, exact: true }); }, undefined, environment);
    return () => { disposed = true; batcher.dispose(); unsubscribe(); };
  }, [workspaceId, thread.id, scope, client, conversation.data?.conversation.id, conversation.isError]);
  useEffect(() => {
    if (conversation.isError && conversation.error instanceof ApiClientError && [401, 403, 404].includes(conversation.error.status)) client.removeQueries({ queryKey, exact: true });
  }, [conversation.isError, conversation.error, client, workspaceId, thread.id, scope]);
  return <div ref={bindScroll} className="flex min-h-0 flex-col gap-4 overflow-y-auto p-4 text-xs leading-6" data-slot="thread-chat-history">
    {conversation.isPending ? <p role="status">{t("common.loading")}</p> : conversation.isError ? <div role="alert"><p>{t("chat.threads.detail.failed")}</p><Button variant="outline" size="xs" onClick={() => void conversation.refetch()}>{t("common.retry")}</Button></div> : conversation.data?.messages.length ? (
      <ChatHistoryViewportContext.Provider value={viewport}>
        <AssistantThread scope={threadScopeKey} items={conversation.data.messages} getMessage={conversationChatMessage} getMessageId={conversationChatMessageId}>
          <AssistantMessages<ChatConversationMessage> windowed>{message => {
            const time = message.createdAt ? new Date(message.createdAt).toLocaleString(locale) : undefined;
            const content = <><MessageContentRenderer content={message.content} text={message.text} contentRevision={message.contentRevision} source={{ workspaceId, conversationId: thread.id, scopeKey: threadScopeKey, messageId: message.id, turnId: message.turnId }} renderText={text => <Suspense fallback={<p className="whitespace-pre-wrap">{text}</p>}><ResultMarkdown content={text} /></Suspense>} />{message.role === "assistant" && message.turnId && firstAssistantIdByTurn.get(message.turnId) === message.id ? <AgentACPTimeline projectionByTurn={projectionByTurn} events={conversationEvents} turns={conversation.data?.turns ?? []} turnId={message.turnId} showMessages={message.content === undefined} artifactScope={{ workspaceId, conversationId: thread.id, scopeKey: threadScopeKey }} onPermission={() => undefined} /> : null}</>;
            if (message.role === "user") return <ChatUserMessage aria-label={message.role} time={time}><div className="rounded-xl bg-info/10 px-3.5 py-2.5 text-sm text-foreground">{content}</div></ChatUserMessage>;
            const member = message.action === "collaboration_receipt" || message.action === "role_agent_result";
            const heading = message.sender?.displayName ?? (member ? t("chat.workspaceChatPage.memberReport") : message.role === "system" ? t("chat.chatMessagePresentation.system") : "Agent");
            return <ChatReply aria-label={message.role} layout="slack" heading={heading} time={time} avatar={message.role === "system" && !message.sender ? <Users className="size-5 text-muted-foreground" /> : <AgentAvatar state="idle" size={20} label={heading} />}>{content}</ChatReply>;
          }}</AssistantMessages>
        </AssistantThread>
      </ChatHistoryViewportContext.Provider>
    ) : <p>{t("chat.threads.detail.emptyChat")}</p>}
  </div>;
}


/** 关闭仅更新会话生命周期，运行中的执行继续由原有调度拥有。 */
export function ThreadLifecycleAction({ thread, environment = currentExecutionEnvironment(), onChanged, menu = false }: { thread: ChatProjectThread; environment?: ExecutionEnvironment; onChanged?: () => void; menu?: boolean }) {
  const { t, formatError } = useI18n();
  const client = useQueryClient();
  const command = useProjectCommandIdentity();
  const bind = useOnboardingScope(JSON.stringify([thread.workspaceId, executionEnvironmentKey(environment), thread.projectId, thread.id]));
  const mutation = useMutation({ mutationFn: async () => {
    const guard = bind();
    const payload = { workspaceId: thread.workspaceId, projectId: thread.projectId, conversationId: thread.id, archived: !thread.archived, expectedRevision: thread.revision };
    const result = await archiveChatProjectThread({ ...payload, idempotencyKey: command.key("archive-thread", payload) }, environment);
    guard(); return result;
  }, onSuccess: result => {
    client.setQueryData(["chat-project-thread", thread.workspaceId, executionEnvironmentKey(environment), thread.projectId, thread.id], result);
    for (const key of ["chat-project-workbench", "chat-project-threads", "chat-conversations", "chat-projects"]) void client.invalidateQueries({ queryKey: [key, thread.workspaceId] });
    onChanged?.();
  } });
  const label = t(thread.archived ? "chat.threads.reopen" : "chat.threads.archive");
  return <>{menu ? <DropdownMenuItem disabled={mutation.isPending} onSelect={event => { event.preventDefault(); mutation.mutate(); }}>{label}</DropdownMenuItem> : <Button variant="ghost" size="xs" disabled={mutation.isPending} onClick={() => mutation.mutate()}>{label}</Button>}{mutation.isError && <p role="alert" className="px-2 py-1 text-xs text-destructive">{formatError(mutation.error, "chat.threads.lifecycleFailed")}</p>}</>;
}
