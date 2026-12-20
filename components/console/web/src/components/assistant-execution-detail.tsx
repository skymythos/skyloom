import type { ReactNode } from "react";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";
import { agentToolStatus } from "./agent-tool-activity";
import { AssistantToolActivity, projectAssistantToolActivities } from "./assistant-tool-activity";
import { ChatReasoning, turnPresentation } from "./chat-message-presentation";
import { LazyChatMarkdown as ChatMarkdown } from "./lazy-markdown";
import { ChatExecutionDetailPanel, ExecutionDetailSummary, useChatExecutionDetails } from "./chat-execution-details";
import { useConsolePreferences } from "./console-preferences";
import { useI18n } from "./use-i18n";
import type { ConnectorAuthorizationRequired } from "./agent-acp-frames";
import { parseConnectorAuthorization } from "./agent-acp-frames";
import { projectAssistantQuestions } from "./assistant-creation-questions";
import { AgentThinkingStatus } from "./agent-thinking-status";
import { ChatConnectorAuthorization } from "./chat-connector-authorization";

function hasPendingAssistantAuthorization(events: ChatConversationEvent[], turnId: string, workspaceId?: string) {
  const entries = new Map<string, ConnectorAuthorizationRequired>();
  for (const event of events) {
    if (event.turnId !== turnId) continue;
    const parsed = parseConnectorAuthorization(event);
    if (!parsed || (workspaceId && parsed.workspaceId !== workspaceId)) continue;
    const kind = parsed.connectorKind ?? "lark";
    const key = kind !== "lark"
      ? `${kind}:${parsed.connectorId ?? parsed.provider ?? "connector"}`
      : `${kind}:${parsed.provider ?? "enterprise"}`;
    entries.set(key, parsed);
  }
  return [...entries.values()].some((item) => item.waitState !== "authorized");
}

export function AssistantExecutionReply({ sourceKey, title, events, turns, turnId, content, children, onLocate, showAuthorization = true, presentation = "both", onContinueAuthorization }: {
  sourceKey: string; title: string; events: ChatConversationEvent[]; turns: ChatConversationTurn[]; turnId: string;
  content?: string; children?: ReactNode; onLocate?: () => void; showAuthorization?: boolean; presentation?: "reply" | "detail" | "both";
  onContinueAuthorization?: (item: ConnectorAuthorizationRequired) => void;
}) {
  const { t } = useI18n();
  const { chatDetailMode } = useConsolePreferences();
  const context = useChatExecutionDetails();
  const activities = projectAssistantToolActivities(events, turnId);
  const turnMetadata = turnPresentation(events, turnId);
  const failure = turnMetadata.toolArgumentFailure;
  const turn = turns.find(item => item.id === turnId);
  const authorization = showAuthorization && <ChatConnectorAuthorization events={events} turnId={turnId} workspaceId={turn?.workspaceId} onContinue={onContinueAuthorization} />;
  const turnActive = turn?.status === "running" || turn?.status === "queued";
  const hasRunningTool = activities.some((item) => agentToolStatus(item.status).state === "running");
  const awaitingQuestion = projectAssistantQuestions(events, turns).some((item) => item.turnId === turnId && item.status === "pending");
  const awaitingAuthorization = showAuthorization && hasPendingAssistantAuthorization(events, turnId, turn?.workspaceId);
  const showThinking = chatDetailMode === "verbose" && presentation !== "detail" && turnActive && !content && !hasRunningTool && !awaitingQuestion && !awaitingAuthorization;
  const thinkingNode = showThinking ? <AgentThinkingStatus phase={turn?.status === "queued" ? "queued" : "thinking"} /> : null;
  if (chatDetailMode === "verbose") {
    if (presentation === "detail") return null;
    if (!activities.length && !failure && !turnMetadata.reasoning) return <>{children}{authorization}{thinkingNode}</>;
    return <>
      {turnMetadata.reasoning && <ChatReasoning events={events} turnId={turnId} />}
      <AssistantToolActivity events={events} turnId={turnId} />
      {children}
      {authorization}
      {thinkingNode}
    </>;
  }
  if (!activities.length && !failure && !turnMetadata.reasoning) return presentation === "detail" ? null : <>{children}{authorization}</>;
  const count = activities.length + (failure ? 1 : 0);
  const failedToolCount = activities.filter(item => agentToolStatus(item.status).state === "failed").length + (failure ? 1 : 0);
  const isDetailOpenForTurn = Boolean(context?.selection?.sourceKey === sourceKey && context.selection.turnId === turnId);
  const categories = [
    { id: "all", label: t("chat.execution.all") },
    ...(content ? [{ id: "message", label: t("chat.execution.message"), count: 1 }] : []),
    ...(count ? [{ id: "tool", label: t("chat.execution.tool"), count }] : []),
  ];
  return <>{presentation !== "detail" && <>{!isDetailOpenForTurn && failedToolCount > 0 && <AssistantToolActivity events={events} turnId={turnId} onlyFailed />}{children}{authorization}<ExecutionDetailSummary sourceKey={sourceKey} turnId={turnId} toolCount={count} failedToolCount={failedToolCount} status={turn?.status} divided={Boolean(content || children || authorization)} /></>}
    {presentation !== "reply" && <ChatExecutionDetailPanel sourceKey={sourceKey} turnId={turnId} title={title} status={turn?.status} categories={categories} onLocate={onLocate}>{(category, query) => {
      const term = query.toLocaleLowerCase();
      const matchesMessage = Boolean(content && (!term || content.toLocaleLowerCase().includes(term)));
      const matchesTool = !term || activities.some(item => item.toolName.toLocaleLowerCase().includes(term)) || Boolean(failure?.toolName.toLocaleLowerCase().includes(term));
      const showReasoning = category === "all" && Boolean(turnMetadata.reasoning && (!term || turnMetadata.reasoning.toLocaleLowerCase().includes(term)));
      const showMessage = category !== "tool" && matchesMessage;
      const showTools = category !== "message" && matchesTool;
      return <div className="grid min-w-0 gap-2">
        {showReasoning && <ChatReasoning events={events} turnId={turnId} />}
        {showTools && <AssistantToolActivity events={events} turnId={turnId} />}
        {showMessage && <ChatMarkdown content={content!} />}
        {!showMessage && !showTools && !showReasoning && <p className="text-sm text-muted-foreground">{t("chat.execution.empty")}</p>}
      </div>;
    }}</ChatExecutionDetailPanel>}
  </>;
}
