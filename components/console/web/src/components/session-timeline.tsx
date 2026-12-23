import { ChatExecutionWorkspace, useChatExecutionDetails, useChatExecutionSource, ExecutionDetailSummary, ChatExecutionDetailPanel } from "./chat-execution-details";
import { MessageContentRenderer } from "./assistant-ui/message-content-renderer";
import { assistantMessageContent, chatContentText } from "../lib/chat-message-content";
import { loadSessionMessageSnapshot, projectSessionMessages, readSessionMessage, sessionMessageReferenceKey, type SessionMessageSnapshot } from "../lib/session-message-content";
import { SessionMessageContentLoader } from "./session-message-content-loader";
import { TaskMemberReceipts } from "./task-member-receipts";
import { renderChatFeedback, type ChatFeedback } from "../lib/i18n/chat-feedback";
import { formatTranslatedError } from "../lib/i18n-errors";
import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ArrowDown, ChevronDown, ChevronRight, ChevronUp, CircleCheck, FileText, ListChecks, LoaderCircle, ScanLine, Search, Send, Sparkles, X } from "lucide-react";
import type { EventContentChunk, StageSnapshot, TaskEvent, TaskSnapshot, SessionMessageModel } from "../lib/types";
import { cn, formatTime } from "../lib/utils";
import { Button } from "./ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import { Input } from "./ui/input";
import { AgentToolActivity } from "./agent-tool-activity";
import { AgentToolGroup } from "./agent-tool-group";
import { AgentReasoning } from "./agent-reasoning";
import { ChatMessageActions, ChatReply } from "./chat-message-presentation";
import { SessionUserMessageItem, useSessionUserMessageEdit } from "./session-timeline/session-user-message-item";
import { activityEventKey, buildTranscript, eventLabel, formatBytes, isSuccessfulSystemEvent, toolActivityStatus, type TranscriptEvent } from "./session-timeline/session-timeline-helpers";
import { ChatContextIndicator, type ChatContextSegment, type ChatContextUsage } from "./chat-context-indicator";
import { TaskChatComposer } from "./task-chat-composer";
import { AgentAvatar } from "./agent-avatar";
import { AgentThinkingStatus } from "./agent-thinking-status";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { SessionRecordState } from "./session-record-state";
import { AssistantMessage, AssistantThread } from "./assistant-ui/assistant-thread";

const SessionMarkdown = lazy(() => import("./chat-markdown").then((module) => ({ default: module.ChatMarkdown })));

interface SessionTimelineProps {
  workspaceId?: string;
  taskId?: string;
  executionGeneration?: number; runtimeGeneration?: number;
  taskModel?: TaskSnapshot["model"];
  stage?: StageSnapshot;
  activeStages: StageSnapshot[];
  events: TaskEvent[];
  connected: boolean;
  runtimeAvailable?: boolean;
  followsActiveStage: boolean;
  sending: boolean;
  awaitingInput?: boolean;
  targetEventSeq?: number;
  onSelectStage: (workNodeId: string) => void;
  onFollowActive: () => void;
  onLoadEventContent: (contentId: string, offset: number) => Promise<EventContentChunk>;
  onSend: (message: string, force: boolean, model?: SessionMessageModel) => Promise<void>;
  onResume?: (message: string) => Promise<void> | void;
}

export function SessionTimeline(props: SessionTimelineProps) {
  const context = useChatExecutionDetails();
  const scope = JSON.stringify([props.workspaceId, props.taskId, props.stage?.id, props.stage?.attempt, props.executionGeneration, props.runtimeGeneration]);
  return context ? <SessionTimelineContent {...props} /> : <ChatExecutionWorkspace scopeKey={scope}><SessionTimelineContent {...props} /></ChatExecutionWorkspace>;
}

function SessionTimelineContent({ workspaceId, taskId, executionGeneration, runtimeGeneration, taskModel, stage, activeStages, events, connected, runtimeAvailable, followsActiveStage, sending, awaitingInput = false, targetEventSeq, onSelectStage, onFollowActive, onLoadEventContent, onSend, onResume }: SessionTimelineProps) {
  const { t } = useI18n();
  const parentRef = useRef<HTMLDivElement>(null);
  const followingRef = useRef(true);
  const locatedTarget = useRef<string | undefined>(undefined);
  const [readingHistory, setReadingHistory] = useState(false);
  const searchRef = useRef<HTMLInputElement>(null);
  const searchButtonRef = useRef<HTMLButtonElement>(null);
  const restoreSearchFocusRef = useRef(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const [searchQuery, setSearchQuery] = useState("");
  const [searchIndex, setSearchIndex] = useState(-1);
  const [scrollProgress, setScrollProgress] = useState(0);
  const [previewIndex, setPreviewIndex] = useState<number>();
  const latestAttempt = stage ? Math.max(stage.attempt ?? 1, ...(stage.attempts?.map((attempt) => attempt.attempt) ?? [1])) : 1;
  const sessionEvents = useMemo(() => events.filter((event) => event.workNodeId === stage?.id && (event.attempt ?? 1) === latestAttempt), [events, latestAttempt, stage?.id]);
  const contextUsage = useMemo(() => currentSessionContextUsage(sessionEvents), [sessionEvents]);
  const sessionStarted = [...sessionEvents].reverse().find((event) => event.type === "session.started");
  const sessionId = sessionStarted?.sessionId;
  const turnModel = [...sessionEvents].reverse().find((event) => event.type === "session.turn.started" && event.sessionId === sessionId)?.data?.model;
  const currentModel = turnModel && typeof turnModel === "object" && "gatewayId" in turnModel && "profile" in turnModel ? turnModel as TaskSnapshot["model"] : taskModel;
  const offeredModels = Array.isArray(sessionStarted?.data?.modelOptions) ? sessionStarted.data.modelOptions.filter((value): value is string => typeof value === "string") : [];
  const currentPlan = useMemo(() => currentSessionPlan(sessionEvents), [sessionEvents]);
  const assistantScope = JSON.stringify([workspaceId, taskId, stage?.id, sessionId, latestAttempt, executionGeneration ?? 1, runtimeGeneration ?? 1]);
  const [resolvedMessages, setResolvedMessages] = useState<Record<string, SessionMessageSnapshot>>({});
  const requests = useRef(new Map<string, Promise<SessionMessageSnapshot>>());
  const latestLoad = useRef(onLoadEventContent);
  const latestScope = useRef(assistantScope);
  latestLoad.current = onLoadEventContent;
  latestScope.current = assistantScope;
  useEffect(() => { setResolvedMessages({}); }, [assistantScope]);
  const loadMessage = useCallback((key: string, message: SessionMessageSnapshot) => {
    const current = requests.current.get(key);
    if (current) return current;
    const pending = loadSessionMessageSnapshot(message, (id, offset) => latestLoad.current(id, offset));
    requests.current.set(key, pending);
    void pending.then(() => { if (requests.current.get(key) === pending) requests.current.delete(key); }, () => { if (requests.current.get(key) === pending) requests.current.delete(key); });
    return pending;
  }, []);
  const rememberMessage = useCallback((key: string, scope: string, message: SessionMessageSnapshot) => {
    if (latestScope.current === scope) setResolvedMessages(current => ({ ...current, [key]: message }));
  }, []);
  const projectedEvents = useMemo(() => projectSessionMessages(sessionEvents.filter((event) => !isPlanEvent(event))), [sessionEvents]);
  const transcriptEvents = useMemo(() => buildTranscript(projectedEvents.map(event => {
    const message = readSessionMessage(event);
    if (!message?.contentRef) return event;
    const resolved = resolvedMessages[sessionMessageReferenceKey(assistantScope, event, message)];
    return resolved ? { ...event, message: chatContentText(resolved.content), data: { ...event.data, message: resolved } } : event;
  })), [assistantScope, projectedEvents, resolvedMessages]);
  const transcriptItems = useMemo(() => groupActivityEvents(transcriptEvents), [transcriptEvents]);
  const hasRunningTool = useMemo(() => transcriptEvents.some((event) => toolActivityStatus(event) === "running"), [transcriptEvents]);
  const detailGroups = useMemo(() => buildExecutionDetailGroups(transcriptItems), [transcriptItems]);
  useChatExecutionSource(assistantScope);
  const searchMatches = useMemo(() => {
    const term = searchQuery.trim().toLocaleLowerCase();
    return term ? transcriptEvents.filter(event => ["session.user_message", "session.assistant_message", "session.message.pending", "session.message.dropped"].includes(event.type) && event.message?.toLocaleLowerCase().includes(term)).map(event => event.seq) : [];
  }, [transcriptEvents, searchQuery]);
  useEffect(() => { restoreSearchFocusRef.current = false; setSearchOpen(false); setSearchQuery(""); setSearchIndex(-1); followingRef.current = true; locatedTarget.current = undefined; setReadingHistory(false); }, [assistantScope]);
  useEffect(() => {
    if (searchOpen) {
      searchRef.current?.focus();
    } else if (restoreSearchFocusRef.current) {
      restoreSearchFocusRef.current = false;
      searchButtonRef.current?.focus();
    }
  }, [searchOpen]);
  const virtualizer = useVirtualizer({ count: transcriptItems.length, getScrollElement: () => parentRef.current, estimateSize: (index) => transcriptItems[index]?.kind === "activity" ? 184 : 118, initialRect: { width: 800, height: 600 }, overscan: 10 });
  useEffect(() => {
    if (transcriptItems.length === 0) return;
    if (targetEventSeq === undefined) locatedTarget.current = undefined;
    const targetKey = targetEventSeq === undefined ? undefined : `${assistantScope}:${targetEventSeq}`;
    if (targetKey && locatedTarget.current !== targetKey) {
      const targetIndex = transcriptItems.findIndex(item => item.events.some(event => event.seq >= targetEventSeq!));
      if (targetIndex >= 0) { locatedTarget.current = targetKey; followingRef.current = false; setReadingHistory(true); virtualizer.scrollToIndex(targetIndex, { align: "center" }); return; }
    }
    if (followingRef.current) virtualizer.scrollToIndex(transcriptItems.length - 1, { align: "end" });
  }, [targetEventSeq, transcriptItems, virtualizer, assistantScope]);
  const liveMessage = stage?.status === "running" && Boolean(sessionId || !taskId) && runtimeAvailable !== false;
  const fusionResume = Boolean(stage && (stage.status === "completed" || stage.status === "failed") && runtimeAvailable !== false && onResume);
  const canSend = liveMessage || Boolean(sessionId && stage && (stage.status === "completed" || stage.status === "failed") && runtimeAvailable !== false);
  const {
    editingEventKey, editingText, editError, editPending, canEditUserEvent,
    startEditing, changeEditingText, cancelEditing, submitEditing,
  } = useSessionUserMessageEdit({ assistantScope, canSend, fusionResume, sending, onSend, onResume, t });
  const virtualItems = virtualizer.getVirtualItems();
  const renderedItems = virtualItems.length > 0
    ? virtualItems
    : transcriptItems.slice(-30).map((_, offset, visibleItems) => {
      const index = transcriptItems.length - visibleItems.length + offset;
      return { index, start: index * 118 };
    });

  useEffect(() => {
    const stream = parentRef.current;
    if (!stream) return;
    const update = () => setScrollProgress(stream.scrollHeight <= stream.clientHeight ? 0 : stream.scrollTop / (stream.scrollHeight - stream.clientHeight));
    update();
    stream.addEventListener("scroll", update, { passive: true });
    return () => stream.removeEventListener("scroll", update);
  }, [transcriptEvents.length]);

  const seekSession = (ratio: number) => {
    const bounded = Math.max(0, Math.min(1, ratio));
    const eventIndex = Math.round(bounded * Math.max(0, transcriptEvents.length - 1));
    const targetEvent = transcriptEvents[eventIndex];
    const itemIndex = targetEvent ? transcriptItems.findIndex((item) => item.events.some((event) => event.seq === targetEvent.seq)) : -1;
    followingRef.current = false; setReadingHistory(true);
    setScrollProgress(bounded);
    if (itemIndex >= 0) virtualizer.scrollToIndex(itemIndex, { align: "center" });
  };

  const canFollowActiveRun =
    !followsActiveStage &&
    activeStages.length > 0 &&
    !activeStages.some((item) => item.id === stage?.id);

  const stepSearchMatch = (direction: 1 | -1) => {
    if (!searchMatches.length) return;
    const next =
      searchIndex < 0
        ? direction < 0
          ? searchMatches.length - 1
          : 0
        : (searchIndex + direction + searchMatches.length) % searchMatches.length;
    setSearchIndex(next);
    const itemIndex = transcriptItems.findIndex((item) =>
      item.events.some((part) => part.seq === searchMatches[next]),
    );
    if (itemIndex >= 0) {
      followingRef.current = false;
      setReadingHistory(true);
      virtualizer.scrollToIndex(itemIndex, { align: "center" });
    }
  };

  const closeSearch = () => {
    restoreSearchFocusRef.current = true;
    setSearchOpen(false);
    setSearchQuery("");
    setSearchIndex(-1);
  };

  return (
    <section data-slot="session-timeline" className="flex h-full max-h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-surface-raised">
      <div data-slot="session-top-bar" className="shrink-0 px-6 @2xl/session:px-12">
        <header data-slot="session-node-header" className="mx-auto flex min-h-10 w-full max-w-192 min-w-0 items-center justify-between gap-2.5 border-b border-border-soft py-1.5">
          {stage ? (
            <div className="flex min-w-0 flex-1 items-center gap-2">
              <AgentAvatar state={stage.status === "running" ? "working" : stage.status === "failed" ? "error" : "idle"} size={20} label={t("chat.sessionTimeline.worknodeagent")} />
              <strong className="truncate text-xs font-semibold text-foreground" title={stage.title}>{stage.title}</strong>
              <span aria-hidden="true" className="shrink-0 text-border-strong">·</span>
              <span className="truncate text-2xs text-muted-foreground">{t("chat.sessionTimeline.worknodeExecution", { value1: stage.id, value2: String(latestAttempt) })}</span>
              <span className="shrink-0 rounded-full bg-surface-subtle px-2 py-0.5 text-3xs text-muted-foreground">{stageStatusText(stage.status, t)}</span>
            </div>
          ) : (
            <div className="min-w-0 flex-1" />
          )}
          <div className="ml-auto flex shrink-0 items-center gap-1.5">
            {canFollowActiveRun && (
              <Button type="button" variant="outline" size="xs" className="gap-1 rounded-full text-2xs" onClick={onFollowActive}>
                <ScanLine size={12} aria-hidden="true" />
                {t("chat.sessionTimeline.followTheCurrentRun")}
              </Button>
            )}
            {searchOpen ? (
              <div
                className="flex min-w-0 items-center gap-1"
                onKeyDown={(event) => {
                  if (event.key === "Escape") {
                    event.preventDefault();
                    closeSearch();
                  }
                }}
              >
                <Input
                  ref={searchRef}
                  aria-label={t("chat.history.search")}
                  placeholder={t("chat.history.loadedMessages")}
                  className="h-7 min-h-7 w-40 @xl/session:w-56 text-xs"
                  value={searchQuery}
                  onChange={(event) => {
                    setSearchQuery(event.target.value);
                    setSearchIndex(-1);
                  }}
                  onKeyDown={(event) => {
                    if (event.key === "Enter" && !event.nativeEvent.isComposing) {
                      event.preventDefault();
                      stepSearchMatch(event.shiftKey ? -1 : 1);
                    }
                  }}
                />
                <span aria-live="polite" className="shrink-0 px-1 text-2xs tabular-nums text-muted-foreground">
                  {searchIndex < 0 ? 0 : searchIndex + 1}/{searchMatches.length}
                </span>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="size-7 min-h-7"
                  disabled={!searchMatches.length}
                  aria-label={t("chat.history.previousMatch")}
                  title={t("chat.history.previousMatch")}
                  onClick={() => stepSearchMatch(-1)}
                >
                  <ChevronUp size={14} />
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="size-7 min-h-7"
                  disabled={!searchMatches.length}
                  aria-label={t("chat.history.nextMatch")}
                  title={t("chat.history.nextMatch")}
                  onClick={() => stepSearchMatch(1)}
                >
                  <ChevronDown size={14} />
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="size-7 min-h-7"
                  aria-label={t("chat.history.closeSearch")}
                  onClick={closeSearch}
                >
                  <X size={14} />
                </Button>
              </div>
            ) : (
              <Button
                ref={searchButtonRef}
                type="button"
                variant="ghost"
                size="icon"
                className="size-7 min-h-7"
                aria-label={t("chat.history.search")}
                onClick={() => setSearchOpen(true)}
              >
                <Search size={14} />
              </Button>
            )}
          </div>
        </header>
        {activeStages.length > 1 && (
          <div className="mx-auto flex w-full max-w-192 min-w-0 items-center gap-1.5 overflow-x-auto border-b border-border-soft py-1.5 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
            <span className="shrink-0 font-mono text-3xs uppercase tracking-[.08em] text-muted-foreground">
              {t("chat.sessionTimeline.runningSessions")}
            </span>
            {activeStages.map((item) => (
              <Button
                key={item.id}
                type="button"
                variant={item.id === stage?.id ? "default" : "outline"}
                size="xs"
                className="shrink-0 gap-1.5 rounded-full text-2xs"
                onClick={() => onSelectStage(item.id)}
              >
                <i className="size-1.5 rounded-full bg-current" />
                <span className="max-w-44 truncate">{item.title}</span>
                <small className="font-mono text-3xs opacity-70">
                  {t("workflow.interface.attempt2")} {item.attempt ?? 1}
                </small>
              </Button>
            ))}
          </div>
        )}
      </div>
      {currentPlan && <div className="mx-auto shrink-0 w-[calc(100%-6rem)] max-w-192"><PlanEvent entries={currentPlan} /></div>}

      <div data-slot="session-stream-shell" className="relative flex min-h-0 min-w-0 flex-1 overflow-hidden">
        {transcriptEvents.length > 1 && <SessionContentMinimap events={transcriptEvents} progress={scrollProgress} previewIndex={previewIndex} onPreview={setPreviewIndex} onSeek={seekSession} />}
        <div ref={parentRef} data-slot="session-stream" onScroll={event => { const element = event.currentTarget; if (element.scrollHeight - element.clientHeight - element.scrollTop > 24) { followingRef.current = false; setReadingHistory(true); } }} className="min-h-0 min-w-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-contain px-12 pt-2 pb-7 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
          <SessionRecordState stage={stage} hasTranscript={transcriptItems.length > 0} />
          {transcriptItems.length > 0 && <AssistantThread scope={assistantScope} items={transcriptItems} getMessage={transcriptMessage} isRunning={stage?.status === "running"}>
            <div data-slot="transcript" className="relative mx-auto w-full max-w-192" style={{ height: virtualizer.getTotalSize() }}>
              {renderedItems.map((row) => {
                const item = transcriptItems[row.index];
                if (!item) return null;
                const itemKey = transcriptItemId(item);
                const firstEvent = item.events[0]!;
                const isEditableUserEvent = canEditUserEvent && (firstEvent.type === "session.user_message" || firstEvent.type === "session.message.dropped");
                return <div key={itemKey} ref={virtualizer.measureElement} data-slot="virtual-event" data-index={row.index} data-search-current={item.events.some(event => event.seq === searchMatches[searchIndex]) ? "true" : undefined} className="absolute left-0 top-0 w-full min-w-0 data-[search-current=true]:rounded-lg data-[search-current=true]:bg-info-soft data-[search-current=true]:ring-2 data-[search-current=true]:ring-info" style={{ transform: `translateY(${row.start}px)` }}>
                  <AssistantMessage id={itemKey}>{item.kind === "activity" ? <ExecutionDetailSummary sourceKey={assistantScope} turnId={detailGroups.find(group => group.events.includes(firstEvent))?.id ?? itemKey} toolCount={item.events.filter(event => event.type.startsWith("session.tool.")).length} status={stage?.status === "running" && item.events.some(event => toolActivityStatus(event) === "running") ? "running" : undefined} /> : <SessionEvent workspaceId={workspaceId} scopeKey={assistantScope} event={firstEvent} onLoadContent={onLoadEventContent} loadMessage={loadMessage} onMessageResolved={rememberMessage} onEditMessage={isEditableUserEvent ? () => startEditing(itemKey, firstEvent.message ?? "") : undefined} isEditing={editingEventKey === itemKey} editingText={editingText} editError={editError} editPending={editPending} onChangeEditingText={changeEditingText} onCancelEditing={cancelEditing} onSubmitEditing={() => void submitEditing()} />}</AssistantMessage>
                </div>;
              })}
            </div>
          </AssistantThread>}
          {transcriptItems.length > 0 && stage?.status === "running" && !awaitingInput && !hasRunningTool && (
            <div className="mx-auto mt-2 w-full max-w-192">
              <AgentThinkingStatus />
            </div>
          )}
        </div>
        {readingHistory && <Button variant="outline" size="icon" className="absolute right-4 bottom-3 z-10" aria-label={t("chat.chatMessageStream.jumpToLatestMessage")} onClick={() => { followingRef.current = true; setReadingHistory(false); if (transcriptItems.length) virtualizer.scrollToIndex(transcriptItems.length - 1, { align: "end" }); }}><ArrowDown size={16} /></Button>}
      </div>

      {detailGroups.map(group => <ChatExecutionDetailPanel key={group.id} sourceKey={assistantScope} turnId={group.id} title={t("chat.sessionTimeline.executionActivity")} onLocate={() => {
        const index = transcriptItems.findIndex(item => group.events.includes(item.events[0]!));
        if (index < 0) return;
        followingRef.current = false;
        setReadingHistory(true);
        virtualizer.scrollToIndex(index, { align: "center" });
        requestAnimationFrame(() => {
          const row = parentRef.current?.querySelector<HTMLElement>(`[data-index="${index}"]`);
          if (row) { row.tabIndex = -1; row.focus({ preventScroll: true }); }
        });
      }} categories={[{ id: "all", label: t("chat.execution.all") }, ...(group.events.some(event => event.type === "session.assistant_message") ? [{ id: "message", label: t("chat.execution.messages") }] : []), ...(group.events.some(event => event.type.startsWith("session.tool.")) ? [{ id: "tool", label: t("chat.execution.tools") }] : [])]}>{(category, query) => {
        const filtered = group.events.filter(event => category === "message" ? event.type === "session.assistant_message" : category === "tool" ? event.type.startsWith("session.tool.") : true);
        const term = query.trim().toLocaleLowerCase();
        const matching = term ? filtered.filter(event => [event.message, event.summary, event.toolName, event.type].some(value => value?.toLocaleLowerCase().includes(term))) : filtered;
        return groupActivityEvents(matching).map(item => item.kind === "activity" ? <SessionActivityGroup key={transcriptItemId(item)} workspaceId={workspaceId} events={item.events} onLoadContent={onLoadEventContent} /> : <SessionEvent key={transcriptItemId(item)} workspaceId={workspaceId} scopeKey={assistantScope} showMessageUi={false} event={item.events[0]!} onLoadContent={onLoadEventContent} loadMessage={loadMessage} onMessageResolved={rememberMessage} />);
      }}</ChatExecutionDetailPanel>)}
      <footer data-slot="session-composer-dock" className="relative z-10 shrink-0 bg-surface-raised px-4 pt-3 pb-4 @2xl/session:px-12">
        <div data-slot="session-composer-layout" className="relative mx-auto w-full max-w-192 min-w-0">
          <div data-slot="contextual-agent-slot" className="absolute bottom-0 -left-12 hidden size-12 items-center justify-center @2xl/session:flex" aria-label={t("chat.sessionTimeline.assistantQuickEntry")} />
          <TaskChatComposer executionGeneration={executionGeneration} runtimeGeneration={runtimeGeneration} workspaceId={workspaceId} taskId={taskId} workNodeId={stage?.id} sessionId={sessionId} attempt={latestAttempt}
            runtimeId={stage?.agent?.runtime.id} runtimeName={stage?.agent?.runtime.displayName} currentModel={currentModel} offeredModels={offeredModels}
            modelSwitchSupported={liveMessage && sessionStarted?.data?.modelSwitchSupported === true} usage={contextUsage} canSend={canSend} running={liveMessage} sending={sending}
            placeholder={composerPlaceholder(stage, runtimeAvailable, t)} onSend={onSend} onResume={fusionResume ? onResume : undefined} />
        </div>
      </footer>
    </section>
  );
}

// ACP reports occupancy independently of billable tokens. Never sum usage events.
export function currentSessionContextUsage(events: TaskEvent[]): ChatContextUsage | undefined {
  const ordered = [...events].sort((a, b) => b.seq - a.seq);
  const latestSession = ordered.find((event) => event.type === "session.started");
  const sessionId = latestSession?.sessionId ?? ordered.find((event) => event.sessionId)?.sessionId;
  const latest = ordered.find((event) =>
    (event.type === "session.context.updated" || event.type === "session.usage") &&
    (!latestSession || event.seq >= latestSession.seq) && event.sessionId === sessionId,
  );
  const currentModel = ordered.find((event) => event.type === "session.turn.started" && event.sessionId === sessionId)?.data?.model;
  if (currentModel && typeof currentModel === "object" && "modelId" in currentModel && currentModel.modelId !== latest?.data?.modelId) return undefined;
  const used = latest?.data?.used;
  const size = latest?.data?.size;
  const breakdown = latest?.data?.breakdown;
  const snapshot = latest?.data?.contextUsage as ChatContextUsage | undefined;
  if (snapshot && validContextNumber(snapshot.usedTokens) && validContextNumber(snapshot.capacityTokens)) return { ...snapshot, breakdown: Array.isArray(snapshot.breakdown) ? snapshot.breakdown.filter(isContextSegment) : undefined };
  return validContextNumber(used) && validContextNumber(size) && size > 0
    ? { usedTokens: used, capacityTokens: size, estimated: false, observedAt: latest?.at, ...(Array.isArray(breakdown) ? { breakdown: breakdown.filter(isContextSegment) } : {}) } : undefined;
}

function validContextNumber(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function isContextSegment(value: unknown): value is ChatContextSegment {
  return typeof value === "object" && value !== null && typeof (value as ChatContextSegment).category === "string" && typeof (value as ChatContextSegment).tokens === "number";
}

function SessionContentMinimap({ events, progress, previewIndex, onPreview, onSeek }: { events: TaskEvent[]; progress: number; previewIndex?: number; onPreview: (index?: number) => void; onSeek: (ratio: number) => void }) {
  const { t } = useI18n();
  const tickCount = Math.max(18, Math.min(30, events.length * 2));
  const activeTick = Math.round(progress * (tickCount - 1));
  const previewEvent = previewIndex === undefined ? undefined : events[Math.round(previewIndex / Math.max(1, tickCount - 1) * (events.length - 1))];
  const seekPointer = (event: React.PointerEvent<HTMLDivElement>) => {
    const rect = event.currentTarget.getBoundingClientRect();
    const ratio = rect.height ? (event.clientY - rect.top) / rect.height : 0;
    const tick = Math.max(0, Math.min(tickCount - 1, Math.round(ratio * (tickCount - 1))));
    onPreview(tick);
    onSeek(tick / Math.max(1, tickCount - 1));
  };
  return <div data-slot="session-content-minimap-wrap" className="absolute bottom-5 left-1.5 top-5 z-10 w-4 items-center justify-center flex">
    {previewEvent && <div data-slot="session-minimap-preview" className="absolute left-6 top-1/2 hidden w-48 -translate-y-1/2 gap-1 rounded-lg border border-border bg-surface-raised p-2.5 text-3xs shadow-lg xl:grid" role="status"><strong className="text-foreground">{minimapTitle(previewEvent, t)}</strong><span className="line-clamp-2 text-muted-foreground">{minimapSummary(previewEvent)}</span></div>}
    <div className="grid h-full w-3 cursor-pointer content-center gap-1 rounded-full outline-none focus-visible:ring-2 focus-visible:ring-focus-soft" role="slider" tabIndex={0} aria-label={t("chat.sessionTimeline.agentSessionContentNavigation")} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(progress * 100)} onPointerDown={(event) => { event.currentTarget.setPointerCapture?.(event.pointerId); seekPointer(event); }} onPointerMove={(event) => { if (event.buttons === 1) seekPointer(event); else { const rect = event.currentTarget.getBoundingClientRect(); onPreview(Math.max(0, Math.min(tickCount - 1, Math.round((event.clientY - rect.top) / Math.max(1, rect.height) * (tickCount - 1))))); } }} onPointerLeave={(event) => { if (!event.currentTarget.hasPointerCapture?.(event.pointerId)) onPreview(undefined); }} onPointerUp={(event) => { event.currentTarget.releasePointerCapture?.(event.pointerId); onPreview(undefined); }} onKeyDown={(event) => { const step = 1 / Math.max(1, tickCount - 1); if (event.key === "Home") onSeek(0); else if (event.key === "End") onSeek(1); else if (event.key === "ArrowDown") onSeek(progress + step); else if (event.key === "ArrowUp") onSeek(progress - step); else return; event.preventDefault(); }}>
      {Array.from({ length: tickCount }, (_, index) => { const eventIndex = Math.round(index / Math.max(1, tickCount - 1) * (events.length - 1)); const event = events[eventIndex]; return <i key={index} className={cn("mx-auto block h-px w-1.5 rounded-full bg-border-strong transition-[width,background-color]", index === activeTick && "w-2.5 bg-foreground", minimapWeight(event) === "message" && "h-0.5")} aria-hidden="true" />; })}
    </div>
  </div>;
}

function minimapTitle(event: TaskEvent, t: Translator = fallbackTranslator) {
  if (event.type === "session.user_message") return t("chat.sessionTimeline.userInstructions");
  if (event.type === "session.assistant_message") return event.agentName ?? t("chat.sessionTimeline.agentReply");
  if (event.type.startsWith("session.tool.")) return event.summary ?? event.toolName ?? t("chat.sessionTimeline.toolExecution");
  if (event.type === "session.reasoning") return t("chat.sessionTimeline.reasoning");
  if (event.type === "session.plan.updated") return t("chat.sessionTimeline.executionPlan");
  return eventLabel(event, t);
}
function minimapSummary(event: TaskEvent) { return (event.message ?? event.summary ?? event.type).replace(/\s+/g, " ").slice(0, 96); }
function minimapWeight(event: TaskEvent) { return event.type === "session.assistant_message" || event.type === "session.user_message" ? "message" : event.type.startsWith("session.tool.") || event.type === "session.reasoning" ? "event" : "system"; }

type TranscriptItem = { kind: "event" | "activity"; events: TranscriptEvent[] };

function transcriptItemId(item: TranscriptItem) {
  const event = item.events[0]!;
  const messageId = event.data?.messageId;
  return typeof messageId === "string" && messageId
    ? `${event.sessionId ?? ""}/${event.type}/${messageId}/${event.transcriptStartSeq ?? event.seq}`
    : `${event.sessionId ?? ""}/${activityEventKey(event)}`;
}

function transcriptMessage(item: TranscriptItem) {
  const event = item.events[0]!;
  const role = ["session.user_message", "session.message.pending", "session.message.dropped"].includes(event.type) ? "user" as const : "assistant" as const;
  const text = item.events.map((part) => part.message ?? part.summary ?? part.type).join("\n");
  const snapshot = event.type === "session.assistant_message" ? readSessionMessage(event) : undefined;
  return { id: transcriptItemId(item), role, content: assistantMessageContent(snapshot?.content, text) };
}

export function buildExecutionDetailGroups(transcriptItems: TranscriptItem[]) {
    const groups: Array<{ id: string; events: TranscriptEvent[]; isTurn: boolean }> = [];
    let current: typeof groups[number] | undefined;
    for (const item of transcriptItems) {
      for (const event of item.events) {
        if (event.type === "session.turn.started") {
          current = { id: `${event.sessionId ?? ""}/turn/${event.seq}`, events: [], isTurn: true };
          groups.push(current);
        }
        if (current && (current.events[0]?.sessionId !== undefined && current.events[0].sessionId !== event.sessionId)) current = undefined;
        if (current) current.events.push(event);
        if (event.type === "session.turn.completed") current = undefined;
      }
      if (item.kind === "activity" && !groups.some(group => group.events.includes(item.events[0]!))) groups.push({ id: transcriptItemId(item), events: item.events, isTurn: false });
    }
    return groups;
}

function groupActivityEvents(events: TranscriptEvent[]): TranscriptItem[] {
  return events.reduce<TranscriptItem[]>((items, event) => {
    if (!isActivityEvent(event)) {
      items.push({ kind: "event", events: [event] });
      return items;
    }
    const previous = items.at(-1);
    if (previous?.kind === "activity" && previous.events[0]?.sessionId === event.sessionId && (previous.events[0]?.attempt ?? 1) === (event.attempt ?? 1) && event.type !== "session.turn.started" && previous.events.at(-1)?.type !== "session.turn.completed") previous.events.push(event);
    else items.push({ kind: "activity", events: [event] });
    return items;
  }, []);
}

function isActivityEvent(event: TaskEvent) {
  return !event.type.endsWith(".failed") && !["session.user_message", "session.assistant_message", "session.message.pending", "session.message.dropped"].includes(event.type);
}

function isPlanEvent(event: TaskEvent) {
  return event.type === "session.plan.updated" || event.type === "session.plan.removed";
}

function currentSessionPlan(events: TaskEvent[]) {
  const currentSession = events.reduce<TaskEvent | undefined>((latest, event) => event.type === "session.started" && event.seq >= (latest?.seq ?? -Infinity) ? event : latest, undefined);
  let latestPlan: Record<string, unknown>[] | undefined;
  let latestSequence = -Infinity;
  for (const event of events) {
    if (!isPlanEvent(event) || event.seq < latestSequence || event.seq < (currentSession?.seq ?? -Infinity) || (currentSession?.sessionId !== undefined && event.sessionId !== currentSession.sessionId)) continue;
    latestSequence = event.seq;
    latestPlan = event.type === "session.plan.updated" && Array.isArray(event.data?.entries)
      ? event.data.entries.filter((entry): entry is Record<string, unknown> => Boolean(entry) && typeof entry === "object")
      : undefined;
  }
  return latestPlan && latestPlan.length > 0 ? latestPlan : undefined;
}

function SessionActivityGroup({ workspaceId, events, onLoadContent }: { workspaceId?: string; events: TaskEvent[]; onLoadContent: SessionTimelineProps["onLoadEventContent"] }) {
  const { language, t } = useI18n();
  const systemEvents = events.filter(isSuccessfulSystemEvent);
  const rows = events.filter(event => !isSuccessfulSystemEvent(event)).reduce<TaskEvent[][]>((groups, event) => {
    const previous = groups.at(-1);
    if (event.type.startsWith("session.tool.") && previous?.[0]?.type.startsWith("session.tool.") && previous[0].sessionId === event.sessionId) previous.push(event);
    else groups.push([event]);
    return groups;
  }, []);
  return <section data-slot="session-activity-group" className="mb-5 min-w-0 space-y-2" role="region" aria-label={t("chat.sessionTimeline.executionActivity")}>
    {systemEvents.length > 0 && <DisclosureRoot className="group min-w-0 text-xs text-muted-foreground"><DisclosureTrigger className="flex min-h-9 w-full items-center gap-2 rounded-md px-2 text-left outline-none hover:bg-surface-subtle focus-visible:ring-2 focus-visible:ring-ring"><ChevronRight size={13} className="transition-transform group-data-[state=open]:rotate-90" /><span>{t("chat.sessionTimeline.operationDetailsSystemUpdates", { value1: systemEvents.length })}</span></DisclosureTrigger><DisclosureContent><ul className="grid gap-1 py-2 pl-5">{systemEvents.map(event => <li key={event.seq}>{eventLabel(event, t)} · {formatTime(event.at, language)}</li>)}</ul></DisclosureContent></DisclosureRoot>}
    {rows.map(group => <div data-slot="session-activity-row" className="min-w-0" key={activityEventKey(group[0]!)}>{group[0]!.type.startsWith("session.tool.") ? <AgentToolGroup statuses={group.map(toolActivityStatus)}>{group.map(event => <SessionEvent workspaceId={workspaceId} key={activityEventKey(event)} event={event} onLoadContent={onLoadContent} />)}</AgentToolGroup> : <SessionEvent workspaceId={workspaceId} event={group[0]!} onLoadContent={onLoadContent} />}</div>)}
  </section>;
}

function SessionEvent({ workspaceId, scopeKey = "", showMessageUi = true, event, onLoadContent, loadMessage, onMessageResolved, onEditMessage, isEditing, editingText = "", editError = "", editPending = false, onChangeEditingText, onCancelEditing, onSubmitEditing }: { workspaceId?: string; scopeKey?: string; showMessageUi?: boolean; event: TaskEvent; onLoadContent: SessionTimelineProps["onLoadEventContent"]; loadMessage?: (key: string, message: SessionMessageSnapshot) => Promise<SessionMessageSnapshot>; onMessageResolved?: (key: string, scope: string, message: SessionMessageSnapshot) => void; onEditMessage?: () => void; isEditing?: boolean; editingText?: string; editError?: string; editPending?: boolean; onChangeEditingText?: (value: string) => void; onCancelEditing?: () => void; onSubmitEditing?: () => void }) {
  const { language, t } = useI18n();
  if (event.type.startsWith("session.members.")) return <TaskMemberReceipts workspaceId={workspaceId} event={event} />;
  if (event.type === "session.user_message" || event.type === "session.message.pending" || event.type === "session.message.dropped") {
    return (
      <SessionUserMessageItem
        event={event} showMessageUi={showMessageUi} onEditMessage={onEditMessage}
        isEditing={isEditing} editingText={editingText} editError={editError} editPending={editPending}
        onChangeEditingText={onChangeEditingText} onCancelEditing={onCancelEditing} onSubmitEditing={onSubmitEditing}
      />
    );
  }
  if (event.type.startsWith("session.tool.")) {
    return <AgentToolActivity title={event.summary ?? event.toolName ?? t("chat.sessionTimeline.toolCall")} toolName={String(event.data?.toolKind ?? event.toolName ?? "tool")} callId={event.toolCallId} status={toolActivityStatus(event)} output={event.message} durationMs={event.durationMs} truncated={Boolean(event.content)}>{event.content && <EventContentPager event={event} onLoad={onLoadContent} />}</AgentToolActivity>;
  }
  if (event.type === "session.reasoning") return <AgentReasoning>{event.message && <Suspense fallback={<p className="whitespace-pre-wrap break-words">{event.message}</p>}><SessionMarkdown content={event.message} /></Suspense>}<EventContentPager event={event} onLoad={onLoadContent} /></AgentReasoning>;
  if (event.type !== "session.assistant_message") {
    const failed = event.type.endsWith(".failed");
    if (failed) return <ChatReply layout="slack" avatar={<AgentAvatar state="error" size={20} label={t("chat.sessionTimeline.agentReply")} />} heading={event.agentName ?? "Agent"} time={formatTime(event.at, language)}><p className="break-words text-sm text-destructive">{eventLabel(event, t)}</p><EventContentPager event={event} onLoad={onLoadContent} /></ChatReply>;
    return <div className="my-2 grid min-w-0 grid-cols-[16px_minmax(0,1fr)_auto] items-center gap-2 rounded-lg bg-surface-subtle px-3 py-2 text-2xs text-muted-foreground"><span><CircleCheck size={13} /></span><span className="min-w-0 break-words">{eventLabel(event, t)}</span><time className="shrink-0 text-3xs">{formatTime(event.at, language)}</time></div>;
  }
  const message = readSessionMessage(event);
  const content = showMessageUi ? message?.content : message?.content?.filter(part => part.type === "text");
  const refKey = message?.contentRef ? sessionMessageReferenceKey(scopeKey, event, message) : undefined;
  return <ChatReply layout="slack" data-slot="assistant-event" avatar={<AgentAvatar state="idle" size={20} label={t("chat.sessionTimeline.agentReply")} />} heading={event.agentName ?? "Agent"} time={formatTime(event.at, language)} actions={<ChatMessageActions text={event.message} />}>{message?.contentRef && refKey && loadMessage && onMessageResolved ? <SessionMessageContentLoader key={refKey} identity={refKey} load={() => loadMessage(refKey, message)} onResolved={resolved => onMessageResolved(refKey, scopeKey, resolved)} /> : <MessageContentRenderer content={content} text={event.message ?? ""} contentRevision={message?.contentRevision} source={{ workspaceId: workspaceId ?? "", scopeKey: JSON.stringify([scopeKey, event.taskId, event.workNodeId, event.sessionId, event.attempt ?? 1]), messageId: message?.id ?? transcriptItemId({ kind: "event", events: [event] }) }} renderText={text => <Suspense fallback={<p className="whitespace-pre-wrap break-words text-sm">{text}</p>}><SessionMarkdown content={text} /></Suspense>} />}<EventContentPager event={event} onLoad={onLoadContent} /></ChatReply>;
}

function PlanEvent({ entries }: { entries: Record<string, unknown>[] }) {
  const { t } = useI18n();
  const completed = entries.filter((entry) => entry.status === "completed").length;
  const running = entries.some((entry) => entry.status === "in_progress");
  return (
    <section
      className="my-3 max-h-48 min-w-0 overflow-y-auto overscroll-contain border-b border-border-soft outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-border-strong"
      aria-label={t("chat.sessionTimeline.currentExecutionPlan")}
      tabIndex={0}
    >
      <header className="sticky top-0 z-10 bg-surface-raised pb-3 pt-1">
        <div className="flex items-center justify-between gap-3">
          <div className="flex min-w-0 items-center gap-2 text-console-secondary">
            <ListChecks size={15} aria-hidden="true" />
            <span className="text-xs font-semibold">{t("chat.sessionTimeline.executionPlan")}</span>
            <span className="text-2xs text-muted-foreground">{completed === entries.length ? t("chat.sessionTimeline.completed") : running ? t("chat.sessionTimeline.inProgress") : t("chat.sessionTimeline.toBeExecuted")}</span>
          </div>
          <span className="shrink-0 text-2xs tabular-nums text-muted-foreground">
            <strong className="font-medium text-console-secondary">{completed}</strong> {t("chat.sessionTimeline.completed_f941dc", { value1: entries.length })}</span>
        </div>
        <div className="mt-2.5 flex gap-1" role="progressbar" aria-label={t("chat.sessionTimeline.planCompletionProgress")} aria-valuemin={0} aria-valuemax={entries.length} aria-valuenow={completed}>
          {entries.map((entry, index) => <span key={index} className={cn("h-0.5 min-w-0 flex-1 rounded-full bg-border-soft", entry.status === "completed" && "bg-console-secondary", entry.status === "in_progress" && "bg-muted-foreground")} />)}
        </div>
      </header>
      <ol className="grid min-w-0 gap-1 pb-3">
        {entries.map((entry, index) => {
          const active = entry.status === "in_progress";
          const done = entry.status === "completed";
          return (
            <li key={index} aria-current={active ? "step" : undefined} className={cn("grid min-w-0 grid-cols-[20px_minmax(0,1fr)] items-start gap-x-2.5 rounded-md px-2 py-2", active && "bg-surface-subtle")}>
              <span aria-hidden="true" className={cn("mt-0.5 grid size-5 place-items-center rounded-full border border-border text-3xs tabular-nums text-muted-foreground", active && "border-foreground bg-foreground text-surface-raised", done && "border-transparent")}>
                {done ? <CircleCheck size={15} /> : index + 1}
              </span>
              <div className="min-w-0">
                <p className={cn("text-xs leading-5 break-words [overflow-wrap:anywhere] text-console-secondary", active && "font-medium text-foreground", done && "text-muted-foreground")}>{String(entry.content ?? entry.title ?? entry.name ?? t("chat.sessionTimeline.step", { value1: index + 1 }))}</p>
                <div className="mt-0.5 flex flex-wrap items-center gap-x-2 text-3xs leading-4 text-muted-foreground">
                  <span>{planEntryStatus(entry.status, t)}</span>
                  <span aria-hidden="true">·</span>
                  <span>{planEntryPriority(entry.priority, t)}</span>
                </div>
              </div>
            </li>
          );
        })}
      </ol>
    </section>
  );
}

function planEntryStatus(value: unknown, t: Translator = fallbackTranslator) {
  if (value === "pending") return t("chat.sessionTimeline.pending");
  if (value === "in_progress") return t("chat.sessionTimeline.inProgress");
  if (value === "completed") return t("chat.sessionTimeline.completed");
  return t("chat.sessionTimeline.statusUnknown");
}

function planEntryPriority(value: unknown, t: Translator = fallbackTranslator) {
  if (value === "high") return t("chat.sessionTimeline.highPriority");
  if (value === "medium") return t("chat.sessionTimeline.mediumPriority");
  if (value === "low") return t("chat.sessionTimeline.lowPriority");
  return t("chat.sessionTimeline.priorityUnknown");
}

export function EventContentPager({ event, onLoad }: { event: TaskEvent; onLoad: SessionTimelineProps["onLoadEventContent"] }) {
  const { t } = useI18n();
  const [content, setContent] = useState("");
  const [nextOffset, setNextOffset] = useState(0);
  const [done, setDone] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<ChatFeedback>();
  if (!event.content) return null;
  const load = async () => {
    setLoading(true); setError(undefined);
    try {
      const chunk = await onLoad(event.content!.id, nextOffset);
      setContent((value) => nextOffset === 0 ? chunk.data : value + chunk.data);
      setNextOffset(chunk.nextOffset); setDone(chunk.done);
    } catch (reason) { setError({ render: (currentT) => formatTranslatedError(currentT, reason, "chat.sessionTimeline.unableToLoadContent") }); }
    finally { setLoading(false); }
  };
  return <div className="mt-3 min-w-0 rounded-lg border border-border p-3"><div className="grid min-w-0 grid-cols-[18px_minmax(0,1fr)] gap-2 text-muted-foreground"><FileText size={14} /><span className="grid min-w-0 gap-0.5"><strong className="text-2xs text-console-secondary">{t("chat.sessionTimeline.largeOutputStoredSeparately")}</strong><small className="truncate font-mono text-3xs">{formatBytes(event.content.size)} · SHA-256 {event.content.sha256.slice(0, 10)}</small></span></div>{content && <pre className="mt-3 max-h-72 min-w-0 overflow-auto rounded-lg bg-foreground p-3 text-2xs leading-5 text-border"><code className="whitespace-pre-wrap break-words">{content}</code></pre>}<div className="mt-3 flex min-w-0 flex-wrap items-center gap-2 text-3xs text-muted-foreground"><Button variant="outline" size="sm" type="button" disabled={loading || done} onClick={() => void load()}>{loading && <LoaderCircle size={13} className="animate-spin" />}{done ? t("chat.sessionTimeline.fullTextLoaded") : nextOffset === 0 ? t("chat.sessionTimeline.loadTheFirstContentSegment") : t("chat.sessionTimeline.loadMore")}</Button><span>{formatBytes(nextOffset)} / {formatBytes(event.content.size)}</span>{error && <em className="text-destructive not-italic">{renderChatFeedback(t, error)}</em>}</div></div>;
}

function composerPlaceholder(stage?: StageSnapshot, runtimeAvailable?: boolean, t: Translator = fallbackTranslator) {
  if (stage?.status === "running") return t("chat.sessionTimeline.addInstructionsToTheCurrentWorkNode");
  if ((stage?.status === "completed" || stage?.status === "failed") && runtimeAvailable !== false) return t("chat.sessionTimeline.continueTheCurrentWorkNodeConversation");
  if (runtimeAvailable === false) return t("chat.sessionTimeline.runtimeIsNotAvailablePleaseRestoreFirst");
  return t("chat.sessionTimeline.waitForTheWorkNodeToStartBefore");
}
function stageStatusText(status: StageSnapshot["status"], t: Translator = fallbackTranslator) { return status === "running" ? t("chat.sessionTimeline.realTimeUpdates") : status === "completed" ? t("chat.sessionTimeline.completed") : status === "failed" ? t("chat.sessionTimeline.needToBeProcessed") : status === "superseded" ? t("chat.sessionTimeline.hasBeenReplaced") : t("chat.sessionTimeline.waitingForUpstream"); }
