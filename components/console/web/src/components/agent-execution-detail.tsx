import { memo, useMemo, type ReactNode } from "react";
import { ACPFailedToolGroups, AgentACPTimeline, projectACPTimeline, sameACPTimelineProps, type ACPProjection, type AgentACPTimelineProps } from "./agent-acp-timeline";
import { ACPExecutionTools } from "./agent-execution-tools";
import { agentToolStatus } from "./agent-tool-activity";
import { ChatExecutionDetailPanel, ExecutionDetailSummary, useChatExecutionDetails } from "./chat-execution-details";
import { ChatConnectorAuthorization } from "./chat-connector-authorization";
import { NativePlanSteps, projectNativeInteractions } from "./chat-native-interactions";
import { useConsolePreferences } from "./console-preferences";
import { useI18n } from "./use-i18n";
import { LazyChatMarkdown as ChatMarkdown } from "./lazy-markdown";

type TimelineProps = AgentACPTimelineProps;
type ReplyPresentation = NonNullable<TimelineProps["presentation"]> | "summary";
type Props = Omit<TimelineProps, "presentation"> & {
  sourceKey: string;
  title: string;
  presentation?: ReplyPresentation;
  detailEvents?: TimelineProps["events"];
  detailProjectionByTurn?: TimelineProps["projectionByTurn"];
  fallbackMessage?: string;
  superseded?: boolean;
  children?: ReactNode;
  onLocate?: () => void;
};

export const AgentACPReply = memo(function AgentACPReply({
  sourceKey,
  title,
  onLocate,
  presentation = "reply",
  detailEvents,
  detailProjectionByTurn,
  fallbackMessage,
  superseded = false,
  children,
  ...timeline
}: Props) {
  const context = useChatExecutionDetails();
  const { chatDetailMode } = useConsolePreferences();
  const { t } = useI18n();
  const projectionByTurn = useMemo(() => timeline.projectionByTurn ?? new Map(projectACPTimeline(timeline.events, timeline.questions, t).map(item => [item.turnId, item])), [timeline.projectionByTurn, timeline.events, timeline.questions, t]);
  // 独立入口计算一次；正文、分类详情和降级呈现复用同一会话投影。
  const timelinePresentation: NonNullable<TimelineProps["presentation"]> = presentation === "process" ? "process" : presentation === "all" ? "all" : "reply";
  const projectedTimeline: TimelineProps = { ...timeline, presentation: timelinePresentation, projectionByTurn };
  const projection = timeline.turnId ? projectionByTurn.get(timeline.turnId) : undefined;
  const resolvedDetailProjectionByTurn = detailProjectionByTurn ?? projectionByTurn;
  const detailProjection = timeline.turnId ? (resolvedDetailProjectionByTurn.get(timeline.turnId) ?? projection) : undefined;
  const detailTimeline: TimelineProps = {
    ...timeline,
    events: detailEvents ?? timeline.events,
    projectionByTurn: resolvedDetailProjectionByTurn,
  };
  const turnId = timeline.turnId;
  const turn = turnId ? (detailTimeline.turns.find((item) => item.id === turnId) ?? timeline.turns.find((item) => item.id === turnId)) : undefined;
  if (chatDetailMode === "verbose") {
    if (presentation === "summary") {
      return <>
        <AgentACPTimeline {...detailTimeline} presentation="all" showMessages={false} showThinkingStatus={false} superseded={superseded} />
        {children}
        {!timeline.readOnlyInteractions && !detailProjection && turnId && (
          <ChatConnectorAuthorization
            events={detailTimeline.events}
            turnId={turnId}
            workspaceId={turn?.workspaceId ?? timeline.artifactScope?.workspaceId}
            onContinue={timeline.onContinueAuthorization}
          />
        )}
      </>;
    }
    if (presentation === "process") {
      return <AgentACPTimeline {...projectedTimeline} presentation="all" showMessages={false} superseded={superseded} />;
    }
    if (!projection && turn?.text && turn.status !== "running" && turn.status !== "queued") {
      return <ChatMarkdown content={turn.text} />;
    }
    return <>
      <AgentACPTimeline {...projectedTimeline} presentation="all" superseded={superseded} />
      {projection && !projection.items.some((item) => item.type === "message") && turn?.text && turn.status !== "running" && turn.status !== "queued" && <ChatMarkdown content={turn.text} />}
    </>;
  }
  if (!context || !turnId) {
    return presentation === "summary"
      ? <>{children}</>
      : <AgentACPTimeline {...projectedTimeline} presentation={presentation === "process" ? "process" : "all"} />;
  }
  const tools = detailProjection?.tools ?? [];
  const failedTools = tools.filter((tool) => agentToolStatus(tool.status).state === "failed");
  const isDetailOpenForTurn = Boolean(context.selection?.sourceKey === sourceKey && context.selection.turnId === turnId);
  const fileCount = new Set(tools.flatMap((tool) => tool.diffs ?? []).map((diff) => diff.path)).size;
  const categories = [
    { id: "all", label: t("chat.execution.all") },
    { id: "message", label: t("chat.execution.message") },
    { id: "thought", label: t("chat.execution.thought") },
    { id: "tool", label: t("chat.execution.tool"), count: tools.length },
    { id: "plan", label: t("chat.execution.plan") },
  ];
  const locateInteraction = !superseded && !timeline.readOnlyInteractions
    ? () => { context.close(); requestAnimationFrame(() => onLocate?.()); }
    : undefined;
  const unresolvedPermissions = (detailProjection?.permissions ?? []).filter((permission) => !timeline.resolvedPermissionIds?.has(permission.id));
  const awaitingApproval = Boolean(
    !superseded
    && !timeline.readOnlyInteractions
    && unresolvedPermissions.length
    && (turn?.status === "running" || turn?.status === "queued" || (turn?.status === "failed" && turn?.failureCode === "permission_interrupted")),
  );
  const effectiveStatus = superseded && (turn?.status === "running" || turn?.status === "queued") ? "canceled" : turn?.status;
  return <>
    {presentation === "summary"
      ? <>
          {!isDetailOpenForTurn && failedTools.length > 0 && <ACPFailedToolGroups items={detailProjection?.items ?? []} />}
          {children}
          {!timeline.readOnlyInteractions && (
            <ChatConnectorAuthorization
              events={detailTimeline.events}
              turnId={turnId}
              workspaceId={turn?.workspaceId ?? timeline.artifactScope?.workspaceId}
              authorizations={detailProjection?.authorizationRequests}
              onContinue={timeline.onContinueAuthorization}
            />
          )}
        </>
      : presentation !== "process" && !projection && turn?.text && turn.status !== "running" && turn.status !== "queued"
        ? <ChatMarkdown content={turn.text} />
        : <AgentACPTimeline {...projectedTimeline} presentation={timelinePresentation} showFailedToolsInReply={!isDetailOpenForTurn} showThinkingStatus={false} superseded={superseded} />}
    <ExecutionDetailSummary
      sourceKey={sourceKey}
      turnId={turnId}
      toolCount={tools.length}
      failedToolCount={failedTools.length}
      changeCount={fileCount}
      status={effectiveStatus}
      awaitingApproval={awaitingApproval}
      divided={presentation === "summary" ? Boolean(children) : true}
    />
    <ChatExecutionDetailPanel sourceKey={sourceKey} turnId={turnId} title={title} status={effectiveStatus} awaitingApproval={awaitingApproval} categories={categories} onLocate={onLocate}>
      {(category, query) => <ACPExecutionContent category={category} query={query} projection={detailProjection} timeline={detailTimeline} fallbackMessage={fallbackMessage} onLocateInteraction={locateInteraction} />}
    </ChatExecutionDetailPanel>
  </>;
}, (previous, next) => (
  previous.sourceKey === next.sourceKey
  && previous.title === next.title
  && previous.presentation === next.presentation
  && previous.fallbackMessage === next.fallbackMessage
  && Boolean(previous.superseded) === Boolean(next.superseded)
  && previous.children === next.children
  && (!next.turnId || !previous.detailProjectionByTurn && !next.detailProjectionByTurn || previous.detailProjectionByTurn?.get(next.turnId) === next.detailProjectionByTurn?.get(next.turnId))
  && sameACPTimelineProps(
    { ...previous, presentation: previous.presentation === "process" ? "process" : previous.presentation === "all" ? "all" : "reply" },
    { ...next, presentation: next.presentation === "process" ? "process" : next.presentation === "all" ? "all" : "reply" },
  )
));

function searchableItem(item: ACPProjection["items"][number]): string {
  switch (item.type) {
    case "message": return item.text;
    case "tool": return `${item.tool.title} ${item.tool.input ?? ""} ${item.tool.content ?? ""}`;
    case "permission": return `${item.permission.title} ${item.permission.input ?? ""} ${item.permission.reason ?? ""}`;
    default: return "";
  }
}

function ACPExecutionContent({ category, query, projection, timeline, fallbackMessage, onLocateInteraction }: {
  category: string; query: string; projection?: ACPProjection; timeline: TimelineProps; fallbackMessage?: string; onLocateInteraction?: () => void;
}) {
  const { t } = useI18n();
  const { plan } = useMemo(() => projectNativeInteractions(timeline.events, timeline.turns.filter(turn => turn.id === timeline.turnId)), [timeline.events, timeline.turns, timeline.turnId]);
  const matches = (value: string) => value.toLocaleLowerCase().includes(query.toLocaleLowerCase());
  const empty = <p className="text-sm text-muted-foreground">{t("chat.execution.empty")}</p>;
  const trimmedFallback = fallbackMessage?.trim() ?? "";
  const projectionHasMessages = Boolean(projection?.items.some((item) => item.type === "message"));
  if (category === "all") {
    const fallbackMatches = Boolean(trimmedFallback && !projectionHasMessages && matches(trimmedFallback));
    const hasMatch = !query || (projection && [projection.thoughts, ...projection.items.map(searchableItem)].some(matches)) || fallbackMatches;
    if (!hasMatch) return empty;
    return <div className="grid gap-3">
      <AgentACPTimeline {...timeline} query={query} readOnlyInteractions onLocateInteraction={onLocateInteraction} />
      {fallbackMatches && <ChatMarkdown content={trimmedFallback} />}
    </div>;
  }
  if (category === "tool") return <ACPExecutionTools tools={projection?.tools ?? []} query={query} />;
  if (category === "thought") return projection?.thoughts && matches(projection.thoughts) ? <ChatMarkdown content={projection.thoughts} /> : empty;
  if (category === "plan") {
    return plan?.some(entry => matches(entry.content)) ? <NativePlanSteps entries={plan} /> : empty;
  }
  const messages = projection?.items.filter((item) => item.type === "message" && matches(item.text)) ?? [];
  if (messages.length) {
    return <div className="grid gap-3">{messages.map((item) => item.type === "message" && <ChatMarkdown key={item.key} content={item.text} />)}</div>;
  }
  return trimmedFallback && matches(trimmedFallback) ? <ChatMarkdown content={trimmedFallback} /> : empty;
}
