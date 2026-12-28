import { useCallback, useEffect, useMemo, type Dispatch, type SetStateAction } from "react";
import {
  listChatProjectDispatches,
  type ChatProject,
  type ChatProjectThread,
} from "../../api/chat-projects";
import { createACPTimelineProjector, type ACPQuestionAnchor } from "../../components/agent-acp-timeline";
import {
  assistantQuestionTurnIds,
  assistantSettledQuestionResponseTurnIds,
} from "../../components/assistant-creation-questions";
import type { ChatAgentMention } from "../../components/chat-prompt-input";
import { useConsoleStateQuery as useQuery } from "../../components/console-state-provider";
import { adaptivePollInterval } from "../../lib/query-feedback";
import { useI18n } from "../../components/use-i18n";
import type { MainChatItem } from "../../lib/assistant-chat-messages";
import {
  visibleAssistantMessage,
  type AssistantMessageContext,
} from "../../lib/assistant-message-context";
import { sourceMessageId } from "../../lib/chat-source-location";
import {
  buildConversationStreamItems,
} from "../../lib/chat-stream-items";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import { listChatQuestions } from "../../lib/http-api";
import {
  listLocalConnectorJobs,
  localConnectorJobsQueryKey,
} from "../../lib/local-connector-api";
import { enrichProjectionsWithLiveLocalJobs } from "../../lib/local-connector-live-tools";
import { platformAssistantTurnMember } from "../../lib/platform-assistant-employee";
import { collectProjectA2uiThreadIds } from "../../lib/project-main-a2ui";
import {
  isProjectThreadAgentMessage,
} from "../../lib/project-thread-attention";
import type {
  ChatActionProposal,
  ChatConversationDetail,
  ChatConversationMessage,
  ChatRoleAgentSender,
  RoleAgentSession,
} from "../../lib/types";
import { visibleQuestionHistory } from "../../lib/user-question-history";
import {
  buildDisplayMessages,
  buildQuestionAnchors,
  buildTurnReplyOwner,
  collectAssistantToolTurnIds,
  collectContinuedMessageIds,
  collectRenderedACPTurnIds,
  collectSupersededTurnIds,
  createTimelineEventIndexer,
  filterDeliveredMessagesWithIndex,
  type TimelineTurnMember,
} from "./workspace-chat-timeline-projections";

const emptyTurnIdSet = new Set<string>();
const emptyQuestionAnchors: ACPQuestionAnchor[] = [];

export type ChatSourceAnchor = {
  conversationId: string;
  message?: string;
  turn?: string;
};

export type UseWorkspaceChatTimelineOptions = {
  workspaceId: string;
  conversationId: string;
  conversationData?: ChatConversationDetail;
  conversationConfirmed: boolean;
  executionEnvironment: ExecutionEnvironment;
  executionEnvironmentScope: string;
  executionDetailSource: string;
  isAgentSession: boolean;
  isCompanionEnvironment: boolean;
  projectMainSelected: boolean;
  project?: ChatProject;
  mainWorkbenchThreads?: ChatProjectThread[];
  proposals: ChatActionProposal[];
  mentionAgents: ChatAgentMention[];
  roleAgentSessions?: RoleAgentSession[];
  assistantPageContext?: AssistantMessageContext["page"];
  hasThreadChat: boolean;
  threadSourceAnchor?: ChatSourceAnchor;
  searchParams: URLSearchParams;
  activeReferenceFocusId?: string;
  historyViewingPast: boolean;
  historyWindowKey?: string;
  historyDismissedSource: boolean;
  hasDormantRunningTurn: boolean;
  hasExecutionDetailSelection: boolean;
  chatDetailMode: string;
  setQuestionDrafts?: Dispatch<SetStateAction<Record<string, Record<string, unknown>>>>;
};

export function useWorkspaceChatTimeline({
  workspaceId,
  conversationId,
  conversationData,
  conversationConfirmed,
  executionEnvironment,
  executionEnvironmentScope,
  executionDetailSource,
  isAgentSession,
  isCompanionEnvironment,
  projectMainSelected,
  project,
  mainWorkbenchThreads,
  proposals,
  mentionAgents,
  roleAgentSessions,
  assistantPageContext,
  hasThreadChat,
  threadSourceAnchor,
  searchParams,
  activeReferenceFocusId,
  historyViewingPast,
  historyWindowKey,
  historyDismissedSource,
  hasDormantRunningTurn,
  hasExecutionDetailSelection,
  chatDetailMode,
  setQuestionDrafts,
}: UseWorkspaceChatTimelineOptions) {
  const { t } = useI18n();
  const contextStartAt = conversationData?.conversation.contextStartAt;
  const allMessages = conversationData?.messages ?? [];
  const historyContextIds = useMemo(() => {
    const pageIds = new Set(conversationData?.history?.pageMessageIds ?? []);
    return new Set(
      conversationData?.history
        ? (conversationData?.messages ?? []).filter(message => !pageIds.has(message.id)).map(message => message.id)
        : [],
    );
  }, [conversationData?.history?.pageMessageIds, conversationData?.messages]);
  const historyContextLabel = useCallback(
    (item: MainChatItem) => item.kind === "message" && historyContextIds.has(item.message.id) ? t("chat.history.activeContext") : undefined,
    [historyContextIds, t],
  );
  const mainA2uiVisible = Boolean(projectMainSelected && project && conversationId && !historyViewingPast);
  const mainProjectDispatches = useQuery({
    queryKey: ["chat-project-dispatches", workspaceId, executionEnvironmentScope, project?.id, conversationId],
    queryFn: () => listChatProjectDispatches(workspaceId, project!.id, conversationId, executionEnvironment),
    enabled: mainA2uiVisible,
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000 }),
  });
  const pendingA2uiThreadIds = useMemo(
    () => mainA2uiVisible ? collectProjectA2uiThreadIds(mainWorkbenchThreads ?? [], mainProjectDispatches.data ?? []) : new Set<string>(),
    [mainA2uiVisible, mainWorkbenchThreads, mainProjectDispatches.data],
  );
  const eventIndexer = useMemo(() => createTimelineEventIndexer(), [executionDetailSource, historyWindowKey]);
  const eventIndex = useMemo(
    () => eventIndexer(conversationData?.messages ?? [], conversationData?.turns ?? [], conversationData?.events ?? []),
    [eventIndexer, conversationData?.messages, conversationData?.turns, conversationData?.events],
  );
  const attention = useMemo(
    () => ({
      messages: eventIndex.attentionMessages,
      events: eventIndex.attentionEvents,
      turns: eventIndex.attentionTurns,
      internalTurns: eventIndex.internalTurns,
      persistedNativeSequences: eventIndex.persistedNativeSequences,
    }),
    [eventIndex.attentionMessages, eventIndex.attentionEvents, eventIndex.attentionTurns, eventIndex.internalTurns, eventIndex.persistedNativeSequences],
  );
  const messages = useMemo(
    () => filterDeliveredMessagesWithIndex(
      projectMainSelected,
      attention.messages,
      conversationData?.turns,
      eventIndex.startedTurnIds,
      eventIndex.queuedAcceptedMessages,
    ),
    [projectMainSelected, attention.messages, conversationData?.turns, eventIndex.startedTurnIds, eventIndex.queuedAcceptedMessages],
  );
  const turnForMessage = useMemo(
    () => new Map((conversationData?.turns ?? []).filter((turn) => turn.messageId).map((turn) => [turn.messageId!, turn.id])),
    [conversationData?.turns],
  );
  const questionTurnIds = useMemo(
    () => (isAgentSession ? emptyTurnIdSet : assistantQuestionTurnIds(conversationData?.events)),
    [isAgentSession, conversationData?.events],
  );
  const settledQuestionResponseTurnIds = useMemo(
    () => (isAgentSession ? emptyTurnIdSet : assistantSettledQuestionResponseTurnIds(conversationData?.events)),
    [isAgentSession, conversationData?.events],
  );
  // 主 Agent 的 ACP 正文保留单一锚点；成员 ACP 是可展开的过程，具名最终回执是正文权威。
  const displayMessages = useMemo(
    () => buildDisplayMessages({
      conversationData: isAgentSession ? undefined : conversationData,
      messages,
      isAgentSession,
      questionTurnIds,
      settledQuestionResponseTurnIds,
      precomputedStreamedTurnIds: eventIndex.streamedTurnIds,
      turnForMessage,
      assistantPageContext,
      t,
      projectMainSelected,
      project,
      pendingA2uiThreadIds,
    }),
    [isAgentSession, conversationData, messages, questionTurnIds, settledQuestionResponseTurnIds, eventIndex.streamedTurnIds, turnForMessage, assistantPageContext?.view.operation, assistantPageContext?.view.type, t, projectMainSelected, project, pendingA2uiThreadIds],
  );

  const sourceTargetId = searchParams.get("thread") || conversationId;
  const sourceAnchor: ChatSourceAnchor = {
    conversationId: sourceTargetId,
    message: searchParams.get("message") ?? undefined,
    turn: searchParams.get("turn") ?? undefined,
  };
  // 外层 Project 主会话只托管地址；消息定位由实际显示该会话的聊天实例消费。
  const sourceParams = hasThreadChat
    ? new URLSearchParams(threadSourceAnchor?.conversationId === conversationId ? {
      ...(threadSourceAnchor.message ? { message: threadSourceAnchor.message } : {}),
      ...(threadSourceAnchor.turn ? { turn: threadSourceAnchor.turn } : {}),
    } : {})
    : sourceTargetId === conversationId ? searchParams : new URLSearchParams();
  const sourceRequested = sourceParams.has("message") || sourceParams.has("turn");

  const memberByTurn = useMemo(() => {
    const members = new Map<string, TimelineTurnMember>();
    for (const message of messages) {
      if (message.action === "role_agent_result" && message.sender && message.turnId) members.set(message.turnId, message.sender);
      const turnId = turnForMessage.get(message.id);
      if (message.role === "user" && message.recipient && turnId) members.set(turnId, message.recipient);
    }
    for (const turn of conversationData?.turns ?? []) {
      const member = platformAssistantTurnMember(turn, t);
      if (member) members.set(turn.id, member);
    }
    return members;
  }, [messages, turnForMessage, conversationData?.turns, t]);
  const memberNameByTurn = useMemo(() => new Map([...memberByTurn].map(([turnId, member]) => [turnId, member.displayName] as const)), [memberByTurn]);
  // 成员结果已单独成消息时，过程只保留思考与工具，避免同一段回复出现两次。
  const memberResultTurnIds = useMemo(
    () => new Set(messages.flatMap((message) => message.action === "role_agent_result" && message.turnId ? [message.turnId] : [])),
    [messages],
  );
  // 成员头像优先取会话锁定的角色定义，其次取当前目录中的发布版本；未配置时回退到平台 Agent 形象。
  const memberAvatarPresets = useMemo(() => {
    const bySession = new Map<string, string>();
    const byAsset = new Map<string, string>();
    for (const agent of mentionAgents) {
      if (agent.avatarPreset) byAsset.set(agent.agentAssetId, agent.avatarPreset);
    }
    for (const session of roleAgentSessions ?? []) {
      const preset = session.agent.managedRole?.avatarPreset;
      if (!preset) continue;
      bySession.set(session.id, preset);
      byAsset.set(session.agent.assetId, preset);
    }
    return { bySession, byAsset };
  }, [mentionAgents, roleAgentSessions]);
  const avatarPresetFor = useCallback(
    (member?: Pick<ChatRoleAgentSender, "sessionId" | "agentAssetId">) =>
      member ? memberAvatarPresets.bySession.get(member.sessionId) ?? memberAvatarPresets.byAsset.get(member.agentAssetId) : undefined,
    [memberAvatarPresets],
  );

  const assistantToolTurnIds = useMemo(
    () => (isAgentSession ? emptyTurnIdSet : collectAssistantToolTurnIds(conversationData?.events, conversationData?.turns, questionTurnIds)),
    [conversationData?.events, conversationData?.turns, isAgentSession, questionTurnIds],
  );
  // 工具活动块只在没有该 Turn 的助手正文时独立成块；两种情况都算该轮的进行中内容，不能再叠加输入气泡。
  const assistantToolBlockTurnIds = useMemo(
    () => new Set([...assistantToolTurnIds].filter((turnId) =>
      !displayMessages.some((message) => message.role === "assistant" && (message.turnId ?? turnForMessage.get(message.id)) === turnId))),
    [assistantToolTurnIds, displayMessages, turnForMessage],
  );

  const questions = useQuery({
    queryKey: ["chat-questions", workspaceId, conversationId],
    queryFn: () => listChatQuestions(workspaceId, conversationId),
    enabled: conversationConfirmed && isAgentSession && Boolean(conversationId),
    retry: false,
  });
  const structuredQuestions = useMemo(() => isAgentSession ? visibleQuestionHistory(questions.data ?? []) : [], [isAgentSession, questions.data]);
  const questionByID = useMemo(() => new Map(structuredQuestions.map((question) => [question.id, question])), [structuredQuestions]);
  // 后续轮次已开始运行或结束时，更早轮次残留的权限/提问交互卡统一锁定为只读，防止旧轮次继续交互。
  const supersededTurnIds = useMemo(() => collectSupersededTurnIds(conversationData?.turns, emptyTurnIdSet), [conversationData?.turns]);

  useEffect(() => {
    const completed = structuredQuestions.filter(question => question.state !== "pending").map(question => JSON.stringify([executionDetailSource, question.id]));
    if (!setQuestionDrafts || !completed.length) return;
    setQuestionDrafts(current => {
      if (!completed.some(key => key in current)) return current;
      const next = { ...current };
      completed.forEach(key => { delete next[key]; });
      return next;
    });
  }, [structuredQuestions, executionDetailSource, setQuestionDrafts]);

  const questionAnchors = useMemo(
    () => buildQuestionAnchors(structuredQuestions, undefined, emptyQuestionAnchors, eventIndex.questionParentTurns),
    [structuredQuestions, eventIndex.questionParentTurns],
  );

  // 正式助手消息已有正文时，ACP 仅保留过程与本轮操作，不再回退到同一份 turn.text。
  const acpInternalTurns = useMemo(() => (conversationData?.turns ?? []).map((turn) => ({ ...turn, text: undefined })), [conversationData?.turns]);
  const formalReplyTurnIds = useMemo(
    () => new Set(displayMessages.flatMap((message) => message.role === "assistant" && message.content !== undefined && message.turnId ? [message.turnId] : [])),
    [displayMessages],
  );
  const latestAssistantReplyByTurn = useMemo(() => {
    const byTurn = new Map<string, ChatConversationMessage>();
    for (const message of allMessages) {
      if (message.role === "assistant" && message.turnId && message.nativeSequence === undefined && message.action !== "main_input_reply") byTurn.set(message.turnId, message);
    }
    return byTurn;
  }, [allMessages]);
  // 正式助手消息已有正文时，ACP 仅保留过程与本轮操作，不再回退到同一份 turn.text。
  const acpReplyTurns = useMemo(() => {
    const replied = new Set(displayMessages.flatMap(message => message.role === "assistant" ? [message.turnId ?? turnForMessage.get(message.id)] : []));
    return attention.turns.map(turn => replied.has(turn.id) ? { ...turn, text: undefined } : turn);
  }, [attention.turns, displayMessages, turnForMessage]);
  // 事件由网络解码和不可变Query更新发布；派生缓存仅属于当前身份/会话/历史窗口。
  const acpProjector = useMemo(() => createACPTimelineProjector({ immutableEvents: true }), [executionDetailSource, historyWindowKey]);
  const fullACPProjector = useMemo(() => createACPTimelineProjector({ immutableEvents: true }), [executionDetailSource, historyWindowKey]);
  const publicRawEvents = eventIndex.publicRawEvents;
  const runningTurnForLiveJobs = hasDormantRunningTurn
    ? undefined
    : (conversationData?.turns ?? []).find((turn) => turn.status === "running");
  const activeTurnJobs = useQuery({
    queryKey: [...localConnectorJobsQueryKey, "active-turn", conversationId, runningTurnForLiveJobs?.id],
    queryFn: () => listLocalConnectorJobs({ conversationId, turnId: runningTurnForLiveJobs!.id, limit: 20 }),
    enabled: Boolean(isAgentSession && isCompanionEnvironment && conversationId && runningTurnForLiveJobs?.id),
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 2_000, maxMs: 20_000 }),
  });
  const liveLocalJobs = isCompanionEnvironment && runningTurnForLiveJobs ? (activeTurnJobs.data?.jobs ?? []) : [];
  const needFullACPProjection = hasExecutionDetailSelection || chatDetailMode === "verbose";
  const rawExecutionDetailTurnIds = eventIndex.rawExecutionDetailTurnIds;
  const baseACPProjectionByTurn = useMemo(
    () => new Map(acpProjector(attention.events, questionAnchors, t).map((projection) => [projection.turnId, projection])),
    [acpProjector, attention.events, questionAnchors, t],
  );
  const acpProjectionByTurn = useMemo(
    () => enrichProjectionsWithLiveLocalJobs(baseACPProjectionByTurn, liveLocalJobs),
    [baseACPProjectionByTurn, liveLocalJobs],
  );
  const baseFullACPProjectionByTurn = useMemo(
    () => needFullACPProjection
      ? new Map(fullACPProjector(publicRawEvents, questionAnchors, t).map((projection) => [projection.turnId, projection]))
      : baseACPProjectionByTurn,
    [needFullACPProjection, fullACPProjector, publicRawEvents, questionAnchors, t, baseACPProjectionByTurn],
  );
  const fullACPProjectionByTurn = useMemo(
    () => needFullACPProjection
      ? enrichProjectionsWithLiveLocalJobs(baseFullACPProjectionByTurn, liveLocalJobs)
      : acpProjectionByTurn,
    [needFullACPProjection, baseFullACPProjectionByTurn, liveLocalJobs, acpProjectionByTurn],
  );
  const acpTurnByID = useMemo(() => new Map((conversationData?.turns ?? []).map((turn) => [turn.id, turn])), [conversationData?.turns]);
  const assistantEvents = isAgentSession ? undefined : conversationData?.events;
  const streamItems = useMemo(() => buildConversationStreamItems({
    isAgentSession,
    displayMessages,
    turnForMessage,
    persistedNativeSequences: attention.persistedNativeSequences,
    internalTurns: attention.internalTurns,
    acpProjectionByTurn,
    acpTurnById: acpTurnByID,
    memberNameByTurn,
    assistantToolTurnIds,
    questionAnchors,
    questionTurnIds,
    events: assistantEvents,
    proposals,
    labels: {
      agentExecutionFailed: t("chat.workspaceChatPage.agentExecutionFailed"),
      agentHasCompleted: t("chat.workspaceChatPage.agentHasCompleted"),
      agentIsProcessing: t("chat.workspaceChatPage.agentIsProcessing"),
      agentAskedAQuestion: t("chat.workspaceChatPage.agentAskedAQuestion"),
    },
  }), [attention.internalTurns, attention.persistedNativeSequences, proposals, acpProjectionByTurn, acpTurnByID, assistantToolTurnIds, displayMessages, isAgentSession, turnForMessage, questionAnchors, questionTurnIds, assistantEvents, memberNameByTurn, t]);

  const renderedACPTurnIds = useMemo(
    () => collectRenderedACPTurnIds({
      streamItems,
      internalTurns: attention.internalTurns,
      memberByTurn,
      formalReplyTurnIds,
      acpProjectionByTurn,
      acpTurnByID,
      questionAnchors,
      questionByID,
      memberResultTurnIds,
    }),
    [streamItems, attention.internalTurns, memberByTurn, formalReplyTurnIds, acpProjectionByTurn, acpTurnByID, questionAnchors, questionByID, memberResultTurnIds],
  );
  // 失败详情和授权恢复操作共用该轮唯一的助手外壳。
  const turnReplyOwner = useMemo(
    () => buildTurnReplyOwner({
      streamItems,
      turnForMessage,
      renderedACPTurnIds,
      internalTurns: attention.internalTurns,
      memberNameByTurn,
      assistantToolBlockTurnIds,
    }),
    [streamItems, turnForMessage, renderedACPTurnIds, attention.internalTurns, memberNameByTurn, assistantToolBlockTurnIds],
  );
  const summaryACPProjector = useMemo(() => createACPTimelineProjector({ immutableEvents: true }), [executionDetailSource, historyWindowKey]);
  const summaryDetailTurnIds = useMemo(() => {
    if (needFullACPProjection || !isAgentSession || rawExecutionDetailTurnIds.size === 0) return new Set<string>();
    const ids = new Set<string>();
    for (const turnId of rawExecutionDetailTurnIds) {
      if (!renderedACPTurnIds.has(turnId) && !memberByTurn.has(turnId) && turnReplyOwner.has(turnId)) ids.add(turnId);
    }
    return ids;
  }, [needFullACPProjection, isAgentSession, rawExecutionDetailTurnIds, renderedACPTurnIds, memberByTurn, turnReplyOwner]);
  const summaryRawEvents = useMemo(
    () => (summaryDetailTurnIds.size > 0 ? publicRawEvents.filter((event) => summaryDetailTurnIds.has(event.turnId)) : []),
    [publicRawEvents, summaryDetailTurnIds],
  );
  const summaryACPProjectionByTurn = useMemo(
    () => needFullACPProjection
      ? fullACPProjectionByTurn
      : summaryRawEvents.length > 0
        ? enrichProjectionsWithLiveLocalJobs(
            new Map(summaryACPProjector(summaryRawEvents, questionAnchors, t).map((projection) => [projection.turnId, projection])),
            liveLocalJobs,
          )
        : acpProjectionByTurn,
    [needFullACPProjection, fullACPProjectionByTurn, summaryRawEvents, summaryACPProjector, questionAnchors, t, liveLocalJobs, acpProjectionByTurn],
  );
  const continuedMessageIds = useMemo(
    () => collectContinuedMessageIds(streamItems, memberByTurn, turnForMessage),
    [streamItems, memberByTurn, turnForMessage],
  );
  const sourceFocusId = historyDismissedSource
    ? undefined
    : activeReferenceFocusId ?? sourceMessageId(conversationId, allMessages, conversationData?.turns ?? [], sourceParams, {
      messageIds: streamItems.flatMap(item => item.kind === "message" ? [item.message.id] : []),
      turnAnchors: streamItems.flatMap(item => item.kind === "acp" ? [{ id: item.id, turnId: item.turnId }] : []),
    });
  const streamNavigationMessages = useMemo(
    () => streamItems.flatMap<Pick<ChatConversationMessage, "id" | "role" | "text">>((item) =>
      item.kind === "message"
        ? [{ ...item.message, role: isProjectThreadAgentMessage(item.message) ? "assistant" : item.message.role, text: visibleAssistantMessage(item.message.text) }]
        : item.kind === "acp" && item.navigable
          ? [{ id: item.id, role: "assistant", text: item.text }]
          : [],
    ),
    [streamItems],
  );

  return {
    contextStartAt, allMessages, historyContextLabel, pendingA2uiThreadIds, attention, messages,
    turnForMessage, questionTurnIds, displayMessages, sourceTargetId, sourceAnchor, sourceRequested,
    memberByTurn, memberNameByTurn, memberResultTurnIds, avatarPresetFor,
    assistantToolTurnIds, assistantToolBlockTurnIds, questions, structuredQuestions, questionByID,
    supersededTurnIds, questionAnchors, acpInternalTurns, formalReplyTurnIds,
    latestAssistantReplyByTurn, acpReplyTurns, publicRawEvents, rawExecutionDetailTurnIds,
    acpProjectionByTurn, fullACPProjectionByTurn, acpTurnByID, streamItems, renderedACPTurnIds,
    turnReplyOwner, summaryACPProjectionByTurn, continuedMessageIds, sourceFocusId, streamNavigationMessages,
  };
}
