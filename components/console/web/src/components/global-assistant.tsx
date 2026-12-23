import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { useRegisterTaskCreationStageOneHost, useTaskCreationBinding } from "./task-creation-context";
import { useMarketplaceCreation } from "./marketplace-creation-context";
import { useI18n } from "./use-i18n";
import { BrandLogo } from "./brand-logo";
import { resolveAssistantPageContext } from "../lib/assistant-page-context";
import { AssistantLauncher } from "./ui/assistant-launcher";
import { AssistantPanel } from "./ui/assistant-panel";
import { cn } from "../lib/utils";
import { useAssistantAuthoring } from "./assistant-authoring-context";
import { createRequestId } from "../lib/request-id";
import { useRegisterResourceCreationStageOneHost, useResourceCreationSession } from "./resource-creation-session";

let loadedPanel: typeof import("./global-assistant-panel") | undefined;
let panelPromise: Promise<typeof import("./global-assistant-panel")> | undefined;

const loadGlobalAssistantPanel = () => {
  if (loadedPanel) return Promise.resolve(loadedPanel);
  return (panelPromise ??= import("./global-assistant-panel").then((module) => {
    loadedPanel = module;
    return module;
  }));
};

export function preloadGlobalAssistantPanel(): Promise<unknown> {
  return loadGlobalAssistantPanel();
}

const LazyGlobalAssistantPanel = lazy(() =>
  loadGlobalAssistantPanel().then((module) => ({ default: module.GlobalAssistantPanel })),
);

/** 工作区拥有助手导航；仅在展开或 StageOne 激活时懒加载重型面板与指令编译器，同时保住触发按钮 DOM 稳定。 */
export function GlobalAssistant({ workspaceId, userId: _userId = "", onPinnedChange, width, onWidthChange }: { workspaceId: string; userId?: string; onPinnedChange: (value: boolean) => void; width?: number; onWidthChange?: (width: number) => void }) {
  const { t } = useI18n();
  const location = useLocation();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const [activated, setActivated] = useState(false);
  const [history, setHistory] = useState(false);
  const [associated, setAssociated] = useState(true);
  const [params, setParams] = useState(() => new URLSearchParams({ mode: "assistant" }));
  const triggerRef = useRef<HTMLButtonElement>(null);
  const page = resolveAssistantPageContext(location.pathname, location.search, t);
  const creationMethod = new URLSearchParams(location.search).get("method") ?? new URLSearchParams(location.search).get("create");
  const employeeCreationPage = page.pageId === "employees.create";
  const employeeCreation = employeeCreationPage && creationMethod !== "experience";
  const registeredTask = useTaskCreationBinding(workspaceId);
  useRegisterTaskCreationStageOneHost();
  const [taskSessionId, setTaskSessionId] = useState("");
  const taskDraft = registeredTask?.id === taskSessionId ? registeredTask : undefined;
  const taskSnapshot = registeredTask?.read();
  const authoring = useAssistantAuthoring();
  const creation = useMarketplaceCreation();
  const resourceSession = useResourceCreationSession();
  useRegisterResourceCreationStageOneHost();
  const [creationId, setCreationId] = useState("");
  const creationTask = creation?.task?.id === creationId ? creation.task : undefined;
  const activeCreationId = useRef("");
  const conversationId = params.get("conversation") ?? "";

  useEffect(() => {
    const task = creation?.task;
    if (!task) { setCreationId(""); activeCreationId.current = ""; return; }
    authoring?.leave(); setAuthoringId("");
    const sameTask = activeCreationId.current === task.id;
    if (!sameTask) setParams(new URLSearchParams({ mode: "assistant", ...(task.conversationId ? { conversation: task.conversationId } : { new: task.id }) }));
    activeCreationId.current = task.id; setCreationId(task.id);
    const openForTask = sameTask || !resourceSession || Boolean(task.source) || (resourceSession.active && resourceSession.stage !== "stage1");
    setOpen(openForTask); setHistory(false); setAssociated(true);
  }, [creation?.openRequest, creation?.task?.id]);

  useEffect(() => {
    if (!creation?.closeRequest) return;
    setOpen(false);
  }, [creation?.closeRequest]);

  const [authoringId, setAuthoringId] = useState("");
  const [launchedAuthoringId, setLaunchedAuthoringId] = useState("");
  const fieldTask = !creationTask && authoring?.task?.id === authoringId ? authoring.task : undefined;
  useEffect(() => {
    if (!authoring?.task) {
      if (authoringId) { if (!creationTask) setOpen(false); setAuthoringId(""); }
      return;
    }
    setCreationId(""); activeCreationId.current = "";
    setAuthoringId(authoring.task.id);
    setParams(new URLSearchParams({ mode: "assistant", new: authoring.task.id }));
    setOpen(true); setHistory(false); setAssociated(true);
  }, [authoring?.task]);

  const employeeCreationStarted = useRef(false);
  useEffect(() => {
    if (resourceSession?.active) { employeeCreationStarted.current = false; return; }
    if (!employeeCreationPage) { employeeCreationStarted.current = false; return; }
    if (!employeeCreation) return;
    if (!employeeCreationStarted.current) {
      employeeCreationStarted.current = true;
      setCreationId(""); activeCreationId.current = ""; setAuthoringId(""); authoring?.leave();
      setParams(new URLSearchParams({ mode: "assistant", new: createRequestId() }));
    }
    setOpen(true); setHistory(false); setAssociated(true);
  }, [resourceSession?.active, employeeCreationPage, employeeCreation]);

  const activeResourceSessionId = useRef("");
  const hasResourceConversationOrDraft = Boolean(
    conversationId || resourceSession?.controller.drafts.length || creationTask?.conversationId,
  );
  useEffect(() => {
    if (!resourceSession?.active || fieldTask || taskDraft || creationMethod === "experience") {
      if (!resourceSession?.active) activeResourceSessionId.current = "";
      return;
    }
    if (activeResourceSessionId.current !== resourceSession.sessionId) {
      activeResourceSessionId.current = resourceSession.sessionId;
      setAuthoringId(""); authoring?.leave();
      setParams(new URLSearchParams({ mode: "assistant", new: resourceSession.sessionId }));
      setAssociated(true); setHistory(false);
      setOpen(resourceSession.stage === "stage2" && Boolean(resourceSession.controller.drafts.length));
    }
  }, [resourceSession?.active, resourceSession?.sessionId, resourceSession?.stage, resourceSession?.controller.drafts.length, creationTask, fieldTask, taskDraft, creationMethod, authoring?.leave]);

  const taskDraftStageOne = !creationTask && !fieldTask && creationMethod !== "experience" ? taskDraft?.stageOne?.() : undefined;
  const resourceStageOne = Boolean(
    resourceSession?.active &&
    resourceSession.kind &&
    resourceSession.stage === "stage1" &&
    !fieldTask &&
    !taskDraft &&
    creationMethod !== "experience",
  );
  const previousTaskStageOne = useRef(false);
  useEffect(() => {
    const active = Boolean(taskDraftStageOne);
    if (previousTaskStageOne.current && !active) {
      setOpen(Boolean(conversationId));
    }
    previousTaskStageOne.current = active;
  }, [taskDraftStageOne, conversationId]);

  const previousResourceStageOne = useRef(false);
  useEffect(() => {
    const active = resourceStageOne;
    if (previousResourceStageOne.current && !active) {
      setOpen(hasResourceConversationOrDraft);
    }
    previousResourceStageOne.current = active;
  }, [resourceStageOne, hasResourceConversationOrDraft]);

  useEffect(() => {
    if (!registeredTask) { setTaskSessionId(""); return; }
    setTaskSessionId(registeredTask.id);
    setCreationId(""); activeCreationId.current = "";
    setAuthoringId(""); authoring?.leave();
    const previous = registeredTask.read().conversationId;
    setParams(new URLSearchParams({ mode: "assistant", ...(previous ? { conversation: previous } : { new: registeredTask.id }) }));
    setOpen(!registeredTask.stageOne?.()); setHistory(false); setAssociated(true);
  }, [registeredTask?.id]);

  useEffect(() => {
    if (!registeredTask || !taskSnapshot?.request) return;
    setTaskSessionId(registeredTask.id);
    setAuthoringId(""); authoring?.leave();
    setParams(new URLSearchParams({ mode: "assistant", ...(taskSnapshot.conversationId ? { conversation: taskSnapshot.conversationId } : { new: registeredTask.id }) }));
    setOpen(true); setHistory(false); setAssociated(true);
  }, [taskSnapshot?.request?.id]);

  useEffect(() => { if (creationTask && conversationId) creation?.conversation(creationTask.id, conversationId); }, [creationTask?.id, conversationId, creation?.conversation]);
  useEffect(() => { if (resourceSession?.active && conversationId) resourceSession.setConversationId(conversationId); }, [resourceSession?.active, conversationId, resourceSession?.setConversationId]);

  const inStageOneMode = Boolean(taskDraftStageOne || resourceStageOne);

  useEffect(() => {
    if (!creationTask) return;
    creation?.setAssistantOpen(!inStageOneMode && open);
  }, [creationTask?.id, inStageOneMode, open, creation?.setAssistantOpen]);

  useEffect(() => {
    const show = (event: Event) => {
      const eventDetail = event instanceof CustomEvent ? event.detail as unknown : undefined;
      if (eventDetail && typeof eventDetail === "object" && "workspaceId" in eventDetail && (eventDetail as { workspaceId?: unknown }).workspaceId !== workspaceId) return;
      setActivated(true);
      setOpen(true); setHistory(false);
    };
    window.addEventListener("fusion:open-assistant", show);
    return () => window.removeEventListener("fusion:open-assistant", show);
  }, [workspaceId]);

  useEffect(() => {
    const legacy = new URLSearchParams(location.search);
    if (!location.pathname.endsWith("/chat") || legacy.get("mode") !== "assistant") return;
    setParams(legacy); setActivated(true); setOpen(true); setHistory(false);
    navigate(`${location.pathname}?mode=agent`, { replace: true });
  }, [location.pathname, location.search, navigate]);

  useEffect(() => {
    if (open || inStageOneMode) setActivated(true);
  }, [open, inStageOneMode]);

  const panelProps = {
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
  };

  const PanelComponent = loadedPanel?.GlobalAssistantPanel ?? LazyGlobalAssistantPanel;

  const panelNode = activated ? (
    loadedPanel ? (
      <PanelComponent {...panelProps} />
    ) : (
      <Suspense fallback={null}>
        <PanelComponent {...panelProps} />
      </Suspense>
    )
  ) : null;

  return (
    <>
      <AssistantPanel
        open={inStageOneMode ? false : open}
        onOpenChange={(next) => {
          if (next) setActivated(true);
          setOpen(next);
        }}
        triggerRef={triggerRef}
        width={width}
        onWidthChange={onWidthChange}
        portalContainer={authoring?.host?.container}
        returnFocus={authoring?.host?.returnFocus}
        trigger={
          <AssistantLauncher
            ref={triggerRef}
            aria-label={t("chat.globalAssistant.openAssistant")}
            title={t("chat.globalAssistant.assistantDragToMoveK")}
            variant="ghost"
            data-slot="global-assistant-launcher"
            onPointerEnter={() => { void preloadGlobalAssistantPanel(); }}
            onFocus={() => { void preloadGlobalAssistantPanel(); }}
            className={cn((open || inStageOneMode) && "sr-only")}
          >
            <span aria-hidden="true" className="pointer-events-none flex items-center gap-0 transition-all duration-200 group-hover:gap-2 group-focus-visible:gap-2">
              <span className="flex size-7 shrink-0 items-center justify-center rounded-full bg-surface ring-1 ring-border/70">
                <BrandLogo compact decorative className="h-5 w-5 shrink-0" />
              </span>
              <span className="grid grid-cols-[0fr] opacity-0 transition-all duration-200 group-hover:grid-cols-[1fr] group-hover:opacity-100 group-focus-visible:grid-cols-[1fr] group-focus-visible:opacity-100">
                <span className="overflow-hidden whitespace-nowrap pr-0.5 text-xs font-medium text-foreground">
                  {t("chat.globalAssistant.assistant")} · {t("shell.shortcut.commandDot")}
                </span>
              </span>
            </span>
          </AssistantLauncher>
        }
      >
        {!inStageOneMode ? panelNode : null}
      </AssistantPanel>
      {inStageOneMode ? panelNode : null}
    </>
  );
}
