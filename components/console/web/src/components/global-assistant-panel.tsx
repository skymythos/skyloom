import { useRegisterTaskCreationStageOneHost, useTaskCreationBinding } from "./task-creation-context";
import { TaskCreationAssistantResponse } from "./task-creation-assistant-response";
import { taskCreationInstruction, taskCreationResource } from "../lib/task-creation-instruction";
import { useMarketplaceCreation } from "./marketplace-creation-context";
import { creationInstruction } from "../lib/marketplace-creation-instruction";
import { ConsoleStateVisibility, useConsoleStateQuery as useQuery } from "./console-state-provider";
import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Link, useLocation } from "react-router-dom";
import { ArrowUpRight, CircleHelp, History, Inbox, Plus, Search, X } from "lucide-react";
import { getChatConversation, listChatConversations } from "../lib/http-api";
import { BrandLogo } from "./brand-logo";
import { useAgentDesignBinding, type AgentDesignChangeEvent } from "./agent-page-context";
import { resolveAssistantPageContext, type AssistantPageContext } from "../lib/assistant-page-context";
import { Button, buttonVariants } from "./ui/button";
import { Input } from "./ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover";
import { SelectControl } from "./ui/select";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { cn } from "../lib/utils";
import type { ChatConversationDetail, ChatMessageReference, AssistantFeature } from "../lib/types";
import { useAssistantAuthoring } from "./assistant-authoring-context";
import { AssistantAuthoringTask } from "./assistant-authoring-task";
import { authoringCandidate, authoringPrompt } from "../lib/assistant-authoring";
import { useEmployeeDraftBinding } from "./employee/employee-draft-context";
import { resourceCreationStageOneConfig } from "./resource-creation-stage-one";
import { ResourceProposalSummaryCards } from "./resource-creation-stage-two-bars";
import { useResourceCreationSession } from "./resource-creation-session";

const AssistantMarketplaceTask = lazy(() => import("./assistant-marketplace-task").then(module => ({ default: module.AssistantMarketplaceTask })));
const WorkspaceChatPage = lazy(() => import("../pages/workspace-chat-page").then(module => ({ default: module.WorkspaceChatPage })));

export const assistantFeatures = (t: Translator = fallbackTranslator) => ([
  { value: "agentbot", label: t("chat.interface.fusionBot") }, { value: "workflow", label: t("chat.interface.tasks") },
  { value: "cowork", label: t("chat.interface.fusionAgents") }, { value: "knowledge", label: t("chat.interface.knowledge") },
  { value: "marketplace", label: t("chat.interface.marketplace") }, { value: "workspace", label: t("chat.interface.workspace") },
  { value: "settings", label: t("chat.globalAssistant.settings") },
]);

export interface GlobalAssistantPanelProps {
  workspaceId: string;
  open: boolean;
  setOpen: React.Dispatch<React.SetStateAction<boolean>>;
  history: boolean;
  setHistory: React.Dispatch<React.SetStateAction<boolean>>;
  associated: boolean;
  setAssociated: React.Dispatch<React.SetStateAction<boolean>>;
  params: URLSearchParams;
  setParams: React.Dispatch<React.SetStateAction<URLSearchParams>>;
  onPinnedChange: (value: boolean) => void;
  creationId: string;
  setCreationId: React.Dispatch<React.SetStateAction<string>>;
  activeCreationId: React.MutableRefObject<string>;
  authoringId: string;
  setAuthoringId: React.Dispatch<React.SetStateAction<string>>;
  launchedAuthoringId: string;
  setLaunchedAuthoringId: React.Dispatch<React.SetStateAction<string>>;
  taskSessionId: string;
  setTaskSessionId: React.Dispatch<React.SetStateAction<string>>;
}

export function GlobalAssistantPanel({
  workspaceId,
  open,
  setOpen,
  history,
  setHistory,
  associated,
  setAssociated,
  params,
  setParams,
  onPinnedChange,
  creationId,
  setCreationId,
  activeCreationId,
  authoringId,
  setAuthoringId,
  launchedAuthoringId,
  setLaunchedAuthoringId,
  taskSessionId,
  setTaskSessionId,
}: GlobalAssistantPanelProps) {
  const { locale, t } = useI18n();
  const location = useLocation();
  const [filter, setFilter] = useState("all");
  const [search, setSearch] = useState("");
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [messageReferenceDrafts, setMessageReferenceDrafts] = useState<Record<string, ChatMessageReference>>({});
  const page = useMemo(() => resolveAssistantPageContext(location.pathname, location.search, t), [location.pathname, location.search, t]);
  const feature = page.feature;
  const creationMethod = new URLSearchParams(location.search).get("method") ?? new URLSearchParams(location.search).get("create");
  const binding = useAgentDesignBinding();
  const employeeDraft = useEmployeeDraftBinding(workspaceId);
  const employeeDraftSnapshot = JSON.stringify(employeeDraft?.read());
  const registeredTask = useTaskCreationBinding(workspaceId);
  useRegisterTaskCreationStageOneHost();
  const taskDraft = registeredTask?.id === taskSessionId ? registeredTask : undefined;
  const taskSnapshot = registeredTask?.read();
  const authoring = useAssistantAuthoring();
  const creation = useMarketplaceCreation();
  const resourceSession = useResourceCreationSession();
  const conversationId = params.get("conversation") ?? "";
  const creationTask = creation?.task?.id === creationId ? creation.task : undefined;
  const fieldTask = !creationTask && authoring?.task?.id === authoringId ? authoring.task : undefined;

  const taskDraftStageOne = !creationTask && !fieldTask && creationMethod !== "experience" ? taskDraft?.stageOne?.() : undefined;
  const inStageOneMode = Boolean(taskDraftStageOne || (resourceSession?.active && resourceSession.kind && resourceSession.stage === "stage1" && !fieldTask && !taskDraft && creationMethod !== "experience"));
  const stageOnePortalTarget = taskDraftStageOne ? taskDraftStageOne.element : (resourceSession?.active && resourceSession.stage === "stage1" ? resourceSession.stageOneElement : null);
  const inStageOnePortal = Boolean(inStageOneMode && stageOnePortalTarget);
  const taskRequest = taskDraft && (!taskSnapshot?.conversationId || conversationId === taskSnapshot.conversationId) ? taskSnapshot?.request : undefined;

  const historyQuery = useQuery({ queryKey: ["chat-conversations", workspaceId, "assistant_chat"], queryFn: () => listChatConversations(workspaceId, "assistant_chat"), enabled: open && history, retry: false });
  const detail = useQuery<ChatConversationDetail>({ queryKey: ["chat", workspaceId, conversationId], queryFn: () => getChatConversation(workspaceId, conversationId, { kind: "cloud" }), enabled: false });

  useEffect(() => {
    if (resourceSession?.active) resourceSession.syncProposals(detail.data?.proposals ?? []);
  }, [resourceSession?.active, detail.data?.proposals, resourceSession?.syncProposals]);

  const handled = useRef(new Set<string>());
  useEffect(() => {
    if (!associated || !binding) return;
    for (const event of detail.data?.events ?? []) {
      const key = `${conversationId}:${event.cursor}`;
      if (handled.current.has(key) || !event.type.startsWith("design.change.")) continue;
      const data = event.data as AgentDesignChangeEvent;
      if (!data || data.assetKind !== binding.assetKind || data.assetName !== binding.assetName) continue;
      handled.current.add(key);
      if (event.type === "design.change.applied") void binding.onApplied?.(data);
      if (event.type === "design.change.pending") binding.onPending?.(data);
    }
  }, [associated, binding, conversationId, detail.data]);

  useEffect(() => { onPinnedChange(!inStageOneMode && open && !authoring?.host?.container); return () => onPinnedChange(false); }, [inStageOneMode, open, authoring?.host?.container, onPinnedChange]);

  const resourceDraftPayload = useMemo(() => {
    const draft = resourceSession?.contextDraft;
    if (!resourceSession?.active || !draft) return undefined;
    return JSON.stringify({
      draftId: draft.draftId,
      resourceKind: draft.resourceKind,
      revision: draft.revision,
      scope: draft.scope,
      source: draft.source,
      ...(draft.parentDraftId ? { parentDraftId: draft.parentDraftId } : {}),
    });
  }, [resourceSession?.active, resourceSession?.contextDraft]);

  const resourceSessionView = useMemo(() => {
    if (!resourceSession?.active || !resourceSession.kind || fieldTask || taskDraft || creationMethod === "experience") return undefined;
    const baseView = creationTask
      ? { ...page.view, operation: "create", type: creationTask.kind, scope: creationTask.scope, creationRevision: String(creationTask.revision) }
      : { ...page.view, operation: "create", type: resourceSession.kind, scope: resourceSession.scope };
    if (!resourceDraftPayload || !resourceSession.contextDraft) return baseView;
    return {
      ...baseView,
      type: resourceSession.contextDraft.resourceKind,
      scope: resourceSession.contextDraft.scope,
      resourceDraft: resourceDraftPayload,
    };
  }, [resourceSession?.active, resourceSession?.kind, resourceSession?.scope, resourceSession?.contextDraft, fieldTask, taskDraft, creationMethod, creationTask, page.view, resourceDraftPayload]);

  const context = useMemo(() => associated ? {
    title: creationTask ? t("marketCreate.title", { resource: t(`marketCreate.${creationTask.kind}`) }) : taskDraft ? t("taskCreation.title", { resource: taskCreationResource(taskDraft.kind) }) : page.title, feature, page: creationTask && !resourceSessionView ? { ...page, view: { ...page.view, operation: "create", type: creationTask.kind, scope: creationTask.scope, creationRevision: String(creationTask.revision) } } : taskDraft && taskSnapshot && !fieldTask ? { ...page, title: t("taskCreation.title", { resource: taskCreationResource(taskDraft.kind) }), view: { ...page.view, operation: "create", type: taskDraft.kind, creationDraftId: taskDraft.id, creationRevision: String(taskSnapshot.revision) }, description: t("taskCreation.help"), suggestions: [t("taskCreation.goalSuggestion"), t(taskDraft.kind === "automation" ? "taskCreation.automationVersionSuggestion" : "taskCreation.dependenciesSuggestion")], help: [t("taskCreation.help")] } : resourceSessionView && !fieldTask ? { ...page, view: resourceSessionView, ...(employeeDraft && resourceSession?.kind === "employee" ? { description: `${page.description}\n${t("agentCreate.assistantDraftContext")}\n${employeeDraftSnapshot}` } : {}) } : employeeDraft && !fieldTask ? { ...page, view: { ...page.view, ...(employeeDraft.draftId ? { employeeDraftId: employeeDraft.draftId } : {}) }, description: `${page.description}\n${t("agentCreate.assistantDraftContext")}\n${employeeDraftSnapshot}` } : page,
    designSession: !creationTask && !fieldTask && !taskDraft && !resourceSessionView && binding ? { assetKind: binding.assetKind, assetName: binding.assetName, baseRevision: binding.baseRevision } : undefined,
    authoring: creationTask && !resourceSession?.active ? { requestId: creationTask.id, instruction: creationInstruction(creationTask, t) } : fieldTask ? { requestId: fieldTask.id, instruction: authoringPrompt(fieldTask, t) } : taskDraft && taskSnapshot ? { requestId: taskDraft.id, instruction: taskCreationInstruction(taskDraft.kind, taskSnapshot, t) } : undefined,
  } : undefined, [associated, page, feature, binding, employeeDraft, employeeDraftSnapshot, fieldTask, creationTask, taskDraft, taskSnapshot, resourceSessionView, resourceSession?.kind, t]);

  const startNewAssistantConversation = () => {
    setTaskSessionId("");
    setCreationId("");
    activeCreationId.current = "";
    setAuthoringId("");
    authoring?.leave();
    setParams(new URLSearchParams({ mode: "assistant", new: "1" }));
    setHistory(false);
  };

  const pageGuide = associated && !creationTask && !(resourceSession?.active && resourceSession.controller.drafts.length > 0)
    ? <AssistantPageHelp key={page.pageId} page={page} container={authoring?.host?.container} />
    : undefined;
  const rows = (historyQuery.data ?? []).filter(row => row.type === "assistant_chat" && row.title.toLocaleLowerCase().includes(search.toLocaleLowerCase()) &&
    (filter === "all" || row.assistantFeatures?.includes((filter === "current" ? feature : filter) as AssistantFeature)))
    .sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt));
  const stageOneConfig = taskDraftStageOne?.config ?? (inStageOneMode && resourceSession?.kind
    ? resourceCreationStageOneConfig(resourceSession.kind, t, resourceSession.enterManualMode)
    : undefined);
  const activeScopeId = creationTask?.id ?? fieldTask?.id ?? taskDraft?.id ?? (resourceSession?.active && creationMethod !== "experience" ? resourceSession.sessionId : undefined);
  const chatSurface = (
    <WorkspaceChatPage key={activeScopeId ?? "assistant"} assistant={{workspaceId,params,onParamsChange:(next)=>{
      const nextConversation = next.get("conversation");
      if (taskDraft && nextConversation && nextConversation !== taskSnapshot?.conversationId && (params.get("new") === taskDraft.id || params.get("conversation") === taskSnapshot?.conversationId || !taskSnapshot?.conversationId)) {
        taskDraft.conversation(nextConversation);
      }
      setParams(current=>current===params?next:current);
    },context,onDetachContext:()=>setAssociated(false),draftStore:{drafts,setDrafts,messageReferenceDrafts,setMessageReferenceDrafts},draftScope:activeScopeId,initialRequest:fieldTask && launchedAuthoringId !== fieldTask.id ? { id: fieldTask.id, text: fieldTask.trialContext ? (fieldTask.trialContext.feedback?.trim() ? t("authoring.trialRequestWithFeedback", { field: fieldTask.label, feedback: fieldTask.trialContext.feedback.trim() }) : t("authoring.trialRequest", { field: fieldTask.label })) : t("authoring.request", { field: fieldTask.label }) } : taskRequest,onInitialRequestConsumed:id=>{ if (taskSnapshot?.request?.id === id) taskDraft?.consume(id); else setLaunchedAuthoringId(id); },creationStageOne:stageOneConfig,pageGuide}}/>
  );

  return <>
      {!inStageOneMode && open && (
      <>
      <header className="flex h-12 shrink-0 items-center justify-between gap-2 border-b border-border px-4">
        <span className="flex min-w-0 items-center gap-2 text-sm font-semibold"><BrandLogo compact decorative className="h-5 w-5 shrink-0" /><span className="truncate">{t("chat.globalAssistant.assistant")}</span></span>
        <div className="flex shrink-0 items-center gap-1">
          <Link to={`/w/${encodeURIComponent(workspaceId)}/inbox`} className={cn(buttonVariants({ variant: "outline", size: "xs" }), "gap-1 px-2 text-xs text-muted-foreground hover:text-foreground")}>
            <Inbox size={13} aria-hidden="true" />
            <span>{t("workOverview.inbox")}</span>
            <ArrowUpRight size={11} aria-hidden="true" />
          </Link>
          <span className="mx-0.5 h-3.5 w-px bg-border" aria-hidden="true" />
          <Button type="button" variant="ghost" size="icon" className="size-7 min-h-7" aria-label={t("chat.globalAssistant.createANewAssistantConversation")} title={t("chat.globalAssistant.createANewAssistantConversation")} onClick={startNewAssistantConversation}><Plus size={15} /></Button>
          <Button type="button" variant="ghost" size="icon" className={cn("size-7 min-h-7", history && "bg-muted text-foreground")} aria-label={history ? t("chat.globalAssistant.returnToConversation") : t("chat.globalAssistant.chatHistory")} title={history ? t("chat.globalAssistant.returnToConversation") : t("chat.globalAssistant.chatHistory")} aria-pressed={history} onClick={() => setHistory(current => !current)}><History size={14} /></Button>
          <Button type="button" variant="ghost" size="icon" className="size-7 min-h-7" aria-label={t("chat.globalAssistant.closeAssistant")} title={t("chat.globalAssistant.closeAssistant")} onClick={() => setOpen(false)}><X size={16} /></Button>
        </div>
      </header>
      {history && <section className="flex min-h-0 flex-1 flex-col px-4 pt-3" aria-label={t("chat.globalAssistant.assistantHistory")}>
        <label className="flex items-center gap-2 rounded-xl border border-border bg-surface-input px-3"><Search size={14}/><Input aria-label={t("chat.globalAssistant.searchAssistantHistory")} placeholder={t("chat.globalAssistant.searchHistoricalConversations")} className="border-0 bg-transparent px-0 shadow-none focus-visible:ring-0" value={search} onChange={event => setSearch(event.target.value)}/></label>
        <div className="my-3 grid gap-2"><Tabs value={filter === "current" ? "current" : "all"} onValueChange={setFilter}><TabsList aria-label={t("chat.globalAssistant.historicalScope")} className="grid w-full grid-cols-2"><TabsTrigger value="all">{t("chat.globalAssistant.all")}</TabsTrigger><TabsTrigger value="current">{t("chat.globalAssistant.currentFeature")}</TabsTrigger></TabsList></Tabs><SelectControl ariaLabel={t("chat.globalAssistant.filterByFunction")} value={filter === "current" ? "all" : filter} placeholder={t("chat.globalAssistant.allFeatures")} options={[{value:"all",label:t("chat.globalAssistant.allFeatures")},...assistantFeatures(t)]} onChange={setFilter} triggerClassName="w-full text-xs"/></div>
        <div className="flex justify-between border-b border-border pb-2 text-2xs text-muted-foreground"><span>{filter === "current" ? t("chat.globalAssistant.currentFunctionality", { value1: (assistantFeatures(t).find(f=>f.value===feature)?.label) ?? ""}) : filter === "all" ? t("chat.globalAssistant.allConversations") : assistantFeatures(t).find(f=>f.value===filter)?.label}</span><span>{t("chat.globalAssistant.latestUpdates")}</span></div>
        <div className="min-h-0 flex-1 overflow-y-auto py-2">{historyQuery.isPending ? <p role="status" className="py-6 text-sm text-muted-foreground">{t("chat.globalAssistant.loadingHistoricalConversations")}</p> : historyQuery.isError ? <div role="alert" className="py-5 text-sm">{t("chat.globalAssistant.failedToReadHistoricalConversation")}<Button variant="ghost" onClick={()=>void historyQuery.refetch()}>{t("chat.globalAssistant.retry")}</Button></div> : !rows.length ? <p className="py-8 text-center text-sm text-muted-foreground">{t("chat.globalAssistant.noMatchingConversations")}</p> : rows.map(row => <Button key={row.id} variant="ghost" className="h-auto w-full flex-col items-start gap-2 rounded-lg px-2 py-3 text-left font-normal whitespace-normal" onClick={()=>{setTaskSessionId("");setCreationId("");activeCreationId.current="";setAuthoringId("");authoring?.leave();setParams(new URLSearchParams({mode:"assistant",conversation:row.id}));setHistory(false);}}><span className="line-clamp-2 break-words text-sm">{row.title}</span><span className="flex w-full flex-wrap items-center gap-1">{row.assistantFeatures?.map(tag=><span className="rounded bg-muted px-1.5 py-0.5 text-3xs text-muted-foreground" key={tag}>{assistantFeatures(t).find(f=>f.value===tag)?.label??tag}</span>)}<time className="ml-auto text-3xs text-muted-foreground" dateTime={row.updatedAt}>{new Date(row.updatedAt).toLocaleDateString(locale)}</time></span></Button>)}</div>
      </section>}
      <div className={cn("flex min-h-0 flex-1 flex-col", history && "hidden")}>
        {creationTask && !resourceSession?.active && <Suspense fallback={<p role="status" className="p-4 text-sm text-muted-foreground">{t("common.loading")}</p>}><AssistantMarketplaceTask key={creationTask.id} task={creationTask} detail={detail.data} /></Suspense>}
        {resourceSession?.active && resourceSession.controller.drafts.length > 0 && (
          <ResourceProposalSummaryCards
            controller={resourceSession.controller}
            workspaceId={workspaceId}
            onSelectDraft={(selected) => resourceSession.setSelectedDraftId(selected.draftId === resourceSession.primaryDraft?.draftId ? "primary" : selected.draftId)}
          />
        )}
        {taskDraft && !creationTask && !fieldTask && <TaskCreationAssistantResponse key={taskDraft.id} binding={taskDraft} detail={detail.data} />}
        {!associated && <div className="flex shrink-0 items-center justify-between gap-1 px-4 py-2 text-2xs text-muted-foreground"><span>{t("chat.globalAssistant.noPageContextAttached")}</span><Button variant="ghost" size="sm" onClick={()=>setAssociated(true)}>{t("chat.globalAssistant.attachPageContext")}</Button></div>}
        <ConsoleStateVisibility visible={open && !history}><Suspense fallback={<p role="status" className="p-4 text-sm text-muted-foreground">{t("chat.globalAssistant.loadingHistoricalConversations")}</p>}>
          {chatSurface}
        </Suspense></ConsoleStateVisibility>
        {fieldTask && <AssistantAuthoringTask key={fieldTask.id} task={fieldTask} candidate={authoringCandidate(detail.data)} onDismiss={() => { setOpen(false); authoring?.dismiss(); }} />}
      </div>
      </>
      )}
    {inStageOnePortal && stageOnePortalTarget ? createPortal(
      <div data-slot="resource-creation-stage-one-surface" className="flex min-h-0 flex-1 flex-col">
        {taskDraft && !creationTask && !fieldTask && <TaskCreationAssistantResponse key={taskDraft.id} binding={taskDraft} detail={detail.data} silent />}
        <ConsoleStateVisibility visible>
          <Suspense fallback={<p role="status" className="p-4 text-sm text-muted-foreground">{t("chat.globalAssistant.loadingHistoricalConversations")}</p>}>
            {chatSurface}
          </Suspense>
        </ConsoleStateVisibility>
      </div>,
      stageOnePortalTarget,
    ) : null}
  </>;
}

/** 页面指南按需以非模态浮层展示，让对话区和输入区始终保留完整可视高度。 */
function AssistantPageHelp({ page, container }: { page: AssistantPageContext; container?: HTMLElement }) {
  const { t } = useI18n();
  return <Popover>
    <PopoverTrigger asChild>
      <Button type="button" variant="ghost" size="xs" className="h-6 min-h-6 gap-1 rounded-md border border-dashed border-border px-2 text-2xs text-muted-foreground hover:text-foreground" aria-label={t("chat.globalAssistant.viewThePageGuide")}>
        <CircleHelp size={12} aria-hidden="true" />
        <span>{t("chat.globalAssistant.pageGuide")}</span>
      </Button>
    </PopoverTrigger>
    <PopoverContent container={container} side="top" align="end" className="w-80 max-h-[min(28dvh,15rem,var(--radix-popover-content-available-height))] overflow-y-auto overscroll-contain rounded-xl p-3 text-xs leading-5 text-muted-foreground">
      <p className="font-medium text-foreground">{page.title}</p>
      <ol className="list-decimal space-y-1 py-2 pr-1 pl-4">{page.help.map(item => <li key={item}>{item}</li>)}</ol>
      {page.resources.length > 0 && <p className="break-all py-1" aria-label={t("chat.globalAssistant.linkedResources")}>{t("chat.globalAssistant.currentResourceID", { value1: page.resources.map(item => item.id).join("；") })}</p>}
      {page.links.length > 0 && <nav aria-label={t("chat.globalAssistant.pageHelpEntrance")} className="flex flex-wrap gap-1 py-2">{page.links.map(link => <Link key={link.path} to={link.path} className={cn(buttonVariants({variant:"outline",size:"sm"}), "h-auto min-h-8 max-w-full py-1.5 text-xs whitespace-normal")}>{link.label}</Link>)}</nav>}
      <p>{t("chat.globalAssistant.theAssistantSearchesForInformationBasedOn")}</p>
    </PopoverContent>
  </Popover>;
}
