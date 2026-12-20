import { readFrame, type ACPArtifactScope, type ACPItem, type ACPProjection, type ACPQuestionAnchor, type ACPTool, type ConnectorAuthorizationRequired } from "./agent-acp-frames";
import { projectACPTimeline } from "./agent-acp-projector";
export { createACPTimelineProjector, projectACPTimeline } from "./agent-acp-projector";
export type { ACPProjection, ACPQuestionAnchor, ACPTool } from "./agent-acp-frames";
import { useI18n } from "./use-i18n";
import { lazy, memo, Suspense, useMemo, type ReactNode } from "react";
import { Check, X } from "lucide-react";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";
import { cn } from "../lib/utils";
import { AgentReasoning } from "./agent-reasoning";
import { AgentThinkingStatus } from "./agent-thinking-status";
import { AgentToolGroup } from "./agent-tool-group";
import { AgentToolActivity, agentToolStatus } from "./agent-tool-activity";
import { ACPToolDiffList } from "./agent-tool-diffs";
import { AgentPermissionDetail, formatPermissionSummary, permissionOptionLabel } from "./agent-permission-detail";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { ChatConnectorAuthorization } from "./chat-connector-authorization";

const ChatMarkdown = lazy(() => import("./chat-markdown").then((module) => ({ default: module.ChatMarkdown })));
const emptyAuthorizations: readonly ConnectorAuthorizationRequired[] = [];

type ACPDisplayItem = Exclude<ACPItem, { type: "tool" }> | { type: "tools"; tools: ACPTool[] };

// 只合并相邻工具：正文、提问和权限节点保留原位，后续状态更新不改变分组身份。
function groupToolItems(items: ACPItem[]): ACPDisplayItem[] {
  const grouped: ACPDisplayItem[] = [];
  for (const item of items) {
    if (item.type !== "tool") { grouped.push(item); continue; }
    const previous = grouped.at(-1);
    if (previous?.type === "tools") previous.tools.push(item.tool);
    else grouped.push({ type: "tools", tools: [item.tool] });
  }
  return grouped;
}

// process 是成员执行记录：保留思考、工具与待处理交互，但不重复成员结果里的最终正文。
// reply 在默认模式下仅保留最后一条回复、待处理交互，以及失败的工具调用（异常破窗）。
function presentationItems(items: ACPItem[], presentation: "all" | "reply" | "process", showFailedToolsInReply = true): ACPItem[] {
  if (presentation === "all") return items;
  const lastMessage = items.length - 1 - [...items].reverse().findIndex((candidate) => candidate.type === "message");
  return items.filter((item, index) => {
    if (item.type === "question" || item.type === "permission") return true;
    if (item.type === "message") return presentation === "reply" && index === lastMessage;
    if (presentation === "reply" && item.type === "tool") {
      return showFailedToolsInReply && agentToolStatus(item.tool.status).state === "failed";
    }
    return presentation === "process";
  });
}

function ToolGroup({ tools }: { tools: ACPTool[] }) {
  return <AgentToolGroup statuses={tools.map(tool => tool.status)}>{tools.map(tool => <ToolCard key={tool.id} tool={tool} />)}</AgentToolGroup>;
}

/** 在默认模式下只将失败的工具项按原相邻分组内联展示，供已落库轮次异常破窗使用。 */
export function ACPFailedToolGroups({ items }: { items: ACPItem[] }) {
  const failedGroups = useMemo(
    () => groupToolItems(items.filter((item): item is Extract<ACPItem, { type: "tool" }> => item.type === "tool" && agentToolStatus(item.tool.status).state === "failed")),
    [items],
  );
  if (!failedGroups.length) return null;
  return <div className="mb-2 grid min-w-0 gap-2">
    {failedGroups.map((item) => item.type === "tools" ? <ToolGroup key={item.tools[0]!.id} tools={item.tools} /> : null)}
  </div>;
}

export type AgentACPTimelineProps = {
  projectionByTurn?: ReadonlyMap<string, ACPProjection>;
  query?: string;
  presentation?: "all" | "reply" | "process";
  showFailedToolsInReply?: boolean;
  showMessages?: boolean;
  showThinkingStatus?: boolean;
  superseded?: boolean;
  readOnlyInteractions?: boolean;
  onLocateInteraction?: () => void;
  artifactScope?: ACPArtifactScope;
  events: ChatConversationEvent[];
  turns: ChatConversationTurn[];
  turnId?: string;
  pending?: boolean;
  pendingPermissionId?: string;
  resolvedPermissionIds?: ReadonlySet<string>;
  error?: string;
  permissionError?: { requestId: string; message: string };
  onPermission: (input: { turnId: string; requestId: string; optionId: string }) => void;
  onContinueAuthorization?: (item: ConnectorAuthorizationRequired) => void;
  questions?: ACPQuestionAnchor[];
  renderQuestion?: (id: string) => ReactNode;
  renderReadOnlyQuestion?: (id: string) => ReactNode;
};

function areQuestionsEqualForTurn(turnId: string, previous: ACPQuestionAnchor[] = [], next: ACPQuestionAnchor[] = []) {
  if (previous === next) return true;
  const previousForTurn = previous.filter((item) => item.turnId === turnId);
  const nextForTurn = next.filter((item) => item.turnId === turnId);
  if (previousForTurn.length !== nextForTurn.length) return false;
  return previousForTurn.every((item, index) => item.id === nextForTurn[index]!.id && item.createdAt === nextForTurn[index]!.createdAt && Boolean(item.pending) === Boolean(nextForTurn[index]!.pending));
}

function areArtifactScopesEqual(previous?: ACPArtifactScope, next?: ACPArtifactScope) {
  return previous === next || (
    previous?.workspaceId === next?.workspaceId
    && previous?.conversationId === next?.conversationId
    && previous?.scopeKey === next?.scopeKey
  );
}

/** 仅按当前 Turn 的不可变投影、状态及活跃交互字段判定是否需要重渲染。 */
export function sameACPTimelineProps(previous: AgentACPTimelineProps, next: AgentACPTimelineProps): boolean {
  if (!previous.turnId || previous.turnId !== next.turnId || !previous.projectionByTurn || !next.projectionByTurn) return false;
  const turnId = next.turnId;
  const nextProjection = next.projectionByTurn.get(turnId);
  if (previous.projectionByTurn.get(turnId) !== nextProjection) return false;
  const previousTurn = previous.turns.find((item) => item.id === turnId);
  const nextTurn = next.turns.find((item) => item.id === turnId);
  if (previousTurn !== nextTurn && !(
    previousTurn && nextTurn
    && previousTurn.id === nextTurn.id
    && previousTurn.status === nextTurn.status
    && previousTurn.failureCode === nextTurn.failureCode
    && previousTurn.text === nextTurn.text
    && previousTurn.workspaceId === nextTurn.workspaceId
  )) return false;
  if (
    previous.presentation !== next.presentation
    || (previous.showFailedToolsInReply ?? true) !== (next.showFailedToolsInReply ?? true)
    || previous.showMessages !== next.showMessages
    || (previous.showThinkingStatus ?? true) !== (next.showThinkingStatus ?? true)
    || Boolean(previous.superseded) !== Boolean(next.superseded)
    || previous.readOnlyInteractions !== next.readOnlyInteractions
    || previous.query !== next.query
    || previous.pending !== next.pending
    || previous.pendingPermissionId !== next.pendingPermissionId
    || previous.resolvedPermissionIds !== next.resolvedPermissionIds
    || previous.error !== next.error
    || previous.permissionError?.requestId !== next.permissionError?.requestId
    || previous.permissionError?.message !== next.permissionError?.message
    || !areArtifactScopesEqual(previous.artifactScope, next.artifactScope)
    || !areQuestionsEqualForTurn(turnId, previous.questions, next.questions)
  ) return false;
  const hasInteractiveItems = Boolean(nextProjection?.items.some((item) => item.type === "question" || (item.type === "permission" && !item.resolved)));
  if (hasInteractiveItems && (
    previous.onPermission !== next.onPermission
    || previous.renderQuestion !== next.renderQuestion
    || previous.renderReadOnlyQuestion !== next.renderReadOnlyQuestion
    || previous.onLocateInteraction !== next.onLocateInteraction
  )) return false;
  if (nextProjection?.authorizationRequired && previous.onContinueAuthorization !== next.onContinueAuthorization) return false;
  return true;
}

export const AgentACPTimeline = memo(function AgentACPTimeline({ events, turns, turnId, pending, pendingPermissionId, resolvedPermissionIds, error, permissionError, onPermission, onContinueAuthorization, questions = [], renderQuestion, renderReadOnlyQuestion, artifactScope, presentation = "all", showFailedToolsInReply = true, showMessages = true, showThinkingStatus = true, superseded = false, readOnlyInteractions = false, onLocateInteraction, query = "", projectionByTurn }: AgentACPTimelineProps) {
  const { t } = useI18n();
  const projections = useMemo(() => {
    const projected = projectionByTurn ?? new Map(projectACPTimeline(events, questions, t).map(item => [item.turnId, item]));
    const selected = turnId ? projected.has(turnId) ? [projected.get(turnId)!] : [] : [...projected.values()];
    return selected.filter(item => Boolean(item.thoughts || item.items.length || item.completed || item.failed || item.authorizationRequired));
  }, [events, questions, turnId, t, projectionByTurn]);
  if (!projections.length) return null;
  return <section className="grid min-w-0 gap-3" aria-label={t("chat.agentAcpTimeline.agentSessionTimeline")}>
    {projections.map((projection) => {
      const turn = turns.find((item) => item.id === projection.turnId);
      const awaitingPermission = turn?.status === "failed" && turn?.failureCode === "permission_interrupted";
      const active = turn?.status === "running" || turn?.status === "queued";
      const canResolvePermission = active || awaitingPermission;
      const hasPendingPermission = projection.permissions.some((permission) => !resolvedPermissionIds?.has(permission.id));
      const hasPendingQuestion = questions.some((question) => question.turnId === projection.turnId && question.pending);
      const hasPendingAuthorization = (projection.authorizationRequests ?? emptyAuthorizations).some((item) => item.waitState !== "authorized");
      const hasRunningTool = projection.tools.some((tool) => agentToolStatus(tool.status).state === "running");
      const showThinking = showThinkingStatus && !superseded && !readOnlyInteractions && active && !projection.completed && !projection.failed && !hasPendingPermission && !hasPendingQuestion && !hasPendingAuthorization;
      const reasoningRunning = Boolean(active && !superseded && !projection.completed && !projection.failed && !hasPendingPermission && !hasPendingQuestion && !hasPendingAuthorization && !hasRunningTool && projection.items.at(-1)?.type !== "message");
      const displayItems = groupToolItems(presentationItems(projection.items, presentation, showFailedToolsInReply).filter((item) => (showMessages || item.type !== "message") && (!query || (item.type === "message" ? item.text : item.type === "tool" ? `${item.tool.title} ${item.tool.input ?? ""} ${item.tool.content ?? ""}` : item.type === "permission" ? `${item.permission.title} ${item.permission.input ?? ""} ${item.permission.reason ?? ""}` : "").toLocaleLowerCase().includes(query.toLocaleLowerCase()))));
      let lastMessageKey: string | undefined;
      for (let index = displayItems.length - 1; index >= 0; index--) {
        const entry = displayItems[index]!;
        if (entry.type === "message") { lastMessageKey = entry.key; break; }
      }
      return <div key={projection.turnId} className="grid min-w-0 gap-2" data-acp-turn={projection.turnId}>
        {presentation === "all" && projection.thoughts && <AgentReasoning title={t("chat.agentAcpTimeline.reasoning")} running={reasoningRunning}><p className="whitespace-pre-wrap break-words text-xs leading-5 text-muted-foreground">{projection.thoughts}</p></AgentReasoning>}
        {showMessages && presentation === "reply" && !projection.items.some((item) => item.type === "message") && turn?.status !== "running" && turn?.status !== "queued" && turn?.text && <Suspense fallback={null}><ChatMarkdown content={turn.text} /></Suspense>}
        {displayItems.map((item) => item.type === "message" ? <div key={item.key} className="min-w-0 text-sm leading-normal text-console-secondary"><Suspense fallback={<p className="text-sm text-muted-foreground">{t("chat.agentAcpTimeline.renderingReply")}</p>}><ChatMarkdown content={item.text} streaming={active && item.key === lastMessageKey} /></Suspense></div> : item.type === "tools" ? <ToolGroup key={item.tools[0]!.id} tools={item.tools} /> : item.type === "question" ? <div key={`question-${item.id}`}>{readOnlyInteractions ? <>{renderReadOnlyQuestion?.(item.id)}{onLocateInteraction && <Button variant="link" onClick={onLocateInteraction}>{t("chat.execution.locateInteraction")}</Button>}</> : renderQuestion?.(item.id)}</div> : !item.resolved && !resolvedPermissionIds?.has(item.permission.id) && (readOnlyInteractions ? (onLocateInteraction ? <Button key={item.permission.id} variant="link" onClick={onLocateInteraction}>{formatPermissionSummary(item.permission, projection.tools, t)}</Button> : null) : <PermissionCard key={item.permission.id} permission={item.permission} tools={projection.tools} active={canResolvePermission} pending={pendingPermissionId ? pendingPermissionId === item.permission.id : pending} error={permissionError ? (permissionError.requestId === item.permission.id ? permissionError.message : undefined) : error} turnId={projection.turnId} onPermission={onPermission} />))}
        {!readOnlyInteractions && presentation !== "process" && <ChatConnectorAuthorization events={events} turnId={projection.turnId} workspaceId={turn?.workspaceId ?? artifactScope?.workspaceId} authorizations={projection.authorizationRequests ?? emptyAuthorizations} onContinue={onContinueAuthorization} />}
        {showThinking && <AgentThinkingStatus phase={turn?.status === "queued" ? "queued" : hasRunningTool ? "runningTools" : "thinking"} />}
        {presentation === "all" && projection.completed && <p className="flex items-center gap-1.5 text-xs text-muted-foreground"><Check size={14} aria-hidden="true" />{t("chat.agentAcpTimeline.turnComplete")}</p>}
        {projection.failed && (
          projection.failureCode === "permission_denied" || projection.failureCode === "permission_interrupted" || projection.failureCode === "cancelled"
            ? <p className="text-xs text-muted-foreground" role="status">{projection.failed}</p>
            : <p className="text-xs text-destructive" role="alert">{projection.failed}</p>
        )}
      </div>;
    })}
  </section>;
}, sameACPTimelineProps);

export function ToolCard({ tool }: { tool: ACPTool }) {
  const { t } = useI18n();
  const diffs = tool.diffs ?? [];
  return <AgentToolActivity title={tool.title} toolName={tool.kind} callId={tool.id} status={tool.status} input={tool.input} output={tool.content} truncated={tool.truncated}>
    {(tool.locations.length > 0 || tool.terminalIds.length > 0 || diffs.length > 0) ? <div className="grid min-w-0 gap-1 text-xs text-muted-foreground">
      {tool.locations.map((path) => <p key={path} className="break-all font-mono">{path}</p>)}
      {tool.terminalIds.length > 0 && <p className="break-all">{t("chat.agentAcpTimeline.terminalResult", { value1: tool.terminalIds.join("、") })}</p>}
      {diffs.length > 0 && <ACPToolDiffList diffs={diffs} />}
    </div> : undefined}
  </AgentToolActivity>;
}

function PermissionCard({ permission, tools, active, pending, error, turnId, onPermission }: { permission: ACPProjection["permissions"][number]; tools: readonly ACPTool[]; active: boolean; pending?: boolean; error?: string; turnId: string; onPermission: (input: { turnId: string; requestId: string; optionId: string }) => void }) {
  const { t } = useI18n();
  const primaryAllowId = permission.options.find((option) => option.kind.startsWith("allow"))?.id;
  return <div data-slot="permission-card" data-permission-id={permission.id} className={cn("grid min-w-0 gap-3 rounded-xl border p-3.5", active ? "border-warning bg-warning-soft" : "border-border bg-surface-raised")} aria-label={t("chat.agentAcpTimeline.agentPermissionRequest")}>
    <AgentPermissionDetail permission={permission} tools={tools} badge={active ? <Badge tone="warning">{t("chat.agentAcpTimeline.awaitingApprovalBadge")}</Badge> : undefined} />
    <div className="flex flex-wrap items-center gap-2">
      {permission.options.map((option) => {
        const isAllow = option.kind.startsWith("allow");
        const isPrimaryAllow = isAllow && option.id === primaryAllowId;
        return <Button key={option.id} type="button" variant={isPrimaryAllow ? "default" : isAllow ? "secondary" : "outline"} size="sm" disabled={!active || pending} onClick={() => onPermission({ turnId, requestId: permission.id, optionId: option.id })}>
          {isPrimaryAllow ? <Check size={14} aria-hidden="true" /> : !isAllow ? <X size={14} aria-hidden="true" /> : null}
          {permissionOptionLabel(option, t)}
        </Button>;
      })}
      {active && <span className="text-xs font-medium text-warning">{t("chat.agentAcpTimeline.confirmPermissionHint")}</span>}
    </div>
    {error && <p role="alert" className="text-xs text-destructive">{error}</p>}
  </div>;
}


function isACPStreamedMessageEvent(event: ChatConversationEvent): boolean {
  if (event.type !== "agent.acp") return false;
  const frame = readFrame(event.data);
  return frame?.kind === "message" && Boolean(frame.text?.trim());
}

export function acpStreamedTurnIds(events: ChatConversationEvent[] | undefined): ReadonlySet<string> {
  const streamed = new Set<string>();
  if (!events) return streamed;
  for (const event of events) {
    if (event.turnId && !streamed.has(event.turnId) && isACPStreamedMessageEvent(event)) streamed.add(event.turnId);
  }
  return streamed;
}

export function hasACPStreamedMessage(events: ChatConversationEvent[] | undefined, turnId?: string) {
  return Boolean(turnId && events?.some((event) => event.turnId === turnId && isACPStreamedMessageEvent(event)));
}

export type ACPWorkModeConfiguration = { workModes: Array<{ id: "default" | "plan"; name: string }>; currentWorkMode: "default" | "plan" };

function parseWorkModeConfiguration(configuration: unknown): ACPWorkModeConfiguration | undefined {
  if (!configuration || typeof configuration !== "object") return undefined;
  const source = configuration as { workModes?: unknown; currentWorkMode?: unknown };
  if ((source.currentWorkMode !== "default" && source.currentWorkMode !== "plan") || !Array.isArray(source.workModes)) return undefined;
  const workModes = source.workModes.flatMap((mode) => mode && typeof mode === "object" && ((mode as { id?: unknown }).id === "default" || (mode as { id?: unknown }).id === "plan") && typeof (mode as { name?: unknown }).name === "string" ? [{ id: (mode as { id: "default" | "plan" }).id, name: (mode as { name: string }).name }] : []);
  return workModes.some((mode) => mode.id === source.currentWorkMode) ? { workModes, currentWorkMode: source.currentWorkMode } : undefined;
}

// 每个 Turn 的 configuration 是安全的完整快照；旧会话没有快照时不猜测运行时能力。
export function acpWorkModeConfiguration(events: ChatConversationEvent[] | undefined, turnId?: string): ACPWorkModeConfiguration | undefined {
  if (!turnId || !events?.length) return undefined;
  let bestCursor = -Infinity;
  let bestConfig: ACPWorkModeConfiguration | undefined;
  for (const event of events) {
    if (event.turnId !== turnId || event.type !== "agent.acp") continue;
    if (bestConfig !== undefined && !(event.cursor > bestCursor)) continue;
    const frame = readFrame(event.data);
    if (frame?.kind !== "configuration") continue;
    const config = parseWorkModeConfiguration(frame.configuration);
    if (config) {
      bestCursor = event.cursor;
      bestConfig = config;
    }
  }
  return bestConfig;
}
