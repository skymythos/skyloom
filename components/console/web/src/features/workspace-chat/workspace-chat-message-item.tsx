import { Fragment } from "react";
import { CalendarClock, ChevronRight, LoaderCircle, MessagesSquare, X } from "lucide-react";
import { AgentAvatar, AssistantAvatar } from "../../components/agent-avatar";
import { AgentACPReply } from "../../components/agent-execution-detail";
import { AssistantExecutionReply } from "../../components/assistant-execution-detail";
import { MessageContentRenderer } from "../../components/assistant-ui/message-content-renderer";
import { ChatOutboxStatus } from "../../components/chat-local-cold-banner";
import { ChatMemberAvatar } from "../../components/chat-member-avatar";
import { ChatMessageActions, ChatReply, ChatUserMessage } from "../../components/chat-message-presentation";
import { ChatReferencedMessageBody } from "../../components/chat-message-reference-actions";
import { referenceLabel } from "../../components/session-editor-state";
import { ChatTurnFailure } from "../../components/chat-turn-failure";
import { SkybotScheduleTurnCards } from "../../components/skybot-schedule-inline-card";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Textarea } from "../../components/ui/textarea";
import { useI18n } from "../../components/use-i18n";
import { visibleAssistantMessage } from "../../lib/assistant-message-context";
import { platformAssistantMention, platformAssistantTurnMember } from "../../lib/platform-assistant-employee";
import { isProjectThreadAgentMessage } from "../../lib/project-thread-attention";
import { stripScheduledPromptEnvelope } from "../../lib/skybot-schedule-cadence";
import type { ChatConversationMessage } from "../../lib/types";
import { cn } from "../../lib/utils";
import { actionLabel } from "./workspace-chat-helpers";
import {
  renderLazyMarkdownText,
  renderScheduleProposalCards,
  type WorkspaceChatStreamItemSharedProps,
} from "./workspace-chat-stream-item";

export function WorkspaceChatMessageItem({
  message,
  ...props
}: { message: ChatConversationMessage } & WorkspaceChatStreamItemSharedProps) {
  const { t } = useI18n();
  const ConversationAvatar = props.isAgentSession ? AgentAvatar : AssistantAvatar;
  const messageTurnId = message.turnId ?? props.turnForMessage.get(message.id);
  const messageTurn = messageTurnId ? props.acpTurnByID.get(messageTurnId) : undefined;
  const platformMember = platformAssistantTurnMember(messageTurn, t);
  const failure = messageTurnId && props.turnReplyOwner.get(messageTurnId) === message.id
    ? <ChatTurnFailure turn={messageTurn} events={props.attentionEvents} showToolArguments={props.isAgentSession} /> : null;
  const continued = message.id !== props.contextBoundaryMessageId && props.continuedMessageIds.has(message.id);
  const messageTime = props.messageTimeLabel(message.createdAt);
  const messageContent = props.conversationQueryIsError ? message.content?.filter(part => part.type === "text") : message.content;
  const contentSource = { workspaceId: props.workspaceId, conversationId: props.conversationId || undefined, scopeKey: props.assistantRuntimeScope, messageId: message.id, turnId: message.turnId };
  const renderKey = props.renderKeyByMessageId.get(message.id) ?? message.id;
  const outboxItem = props.outboxByMessageId.get(message.id);

  return (
    <Fragment key={renderKey}>
      {message.id === props.contextBoundaryMessageId && props.contextDivider}
      {message.role === "user" ? (
        <ChatUserMessage
          className={cn("group/message rounded-lg outline-none focus-visible:ring-2 focus-visible:ring-ring", props.hasAssistant && !props.isPageAssistant && "mb-4")}
          continued={continued}
          time={messageTime}
          heading={stripScheduledPromptEnvelope(message.text).isScheduled ? (
            <span className="inline-flex items-center gap-1 text-2xs text-muted-foreground">
              <CalendarClock className="size-3" aria-hidden="true" />
              {t("skybot.schedules.triggeredByTag")}
            </span>
          ) : undefined}
          data-chat-message-id={message.id}
          aria-current={props.sourceFocusId === message.id ? "location" : undefined}
          tabIndex={0}
        >
          {props.editingHistoryMessage?.id === message.id && props.editingHistoryMessage.scope === props.currentConversationScope ? (
            <div className="grid w-full min-w-64 gap-2" data-slot="history-message-editor">
              <Textarea
                aria-label={t("chat.reference.editMessage")}
                placeholder={t("chat.reference.editPlaceholder")}
                value={props.editingHistoryMessage.text}
                disabled={props.submitEditedHistoryPending}
                rows={3}
                onChange={(event) => props.onChangeEditingHistoryText(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === "Escape") { event.preventDefault(); if (!props.submitEditedHistoryPending) props.onCancelEditingHistory(); return; }
                  if ((event.metaKey || event.ctrlKey) && event.key === "Enter") {
                    event.preventDefault();
                    if (!props.submitEditedHistoryPending && props.editingHistoryMessage?.text.trim()) {
                      props.onSubmitEditedHistory(message, props.editingHistoryMessage.text);
                    }
                  }
                }}
              />
              {(props.editingHistoryMessage.fileContext?.repository || (props.editingHistoryMessage.fileContext?.paths.length ?? 0) > 0 || (props.editingHistoryMessage.references?.length ?? 0) > 0 || (props.editingHistoryMessage.skillReferences?.length ?? 0) > 0 || (props.editingHistoryMessage.mcpSelection?.artifacts.length ?? 0) > 0) && (
                <div className="flex flex-wrap items-center gap-1.5 text-2xs text-muted-foreground" data-slot="history-message-preserved-context" aria-label={t("chat.reference.editPreservedContext")}>
                  {props.editingHistoryMessage.fileContext?.repository && (
                    <Badge tone="default" className="gap-1 font-normal">
                      <span>{t("chat.reference.preservedRepository", { name: props.editingHistoryMessage.fileContext.repository })}</span>
                      {props.onUpdateEditingHistory && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon"
                          className="size-4 min-h-4 rounded-sm p-0"
                          aria-label={t("chat.reference.removeAttachment", { name: props.editingHistoryMessage.fileContext.repository })}
                          disabled={props.submitEditedHistoryPending}
                          onClick={() => props.onUpdateEditingHistory?.((current) => ({
                            ...current,
                            fileContext: current.fileContext?.paths.length ? { paths: current.fileContext.paths } : undefined,
                          }))}
                        >
                          <X className="size-3" aria-hidden="true" />
                        </Button>
                      )}
                    </Badge>
                  )}
                  {props.editingHistoryMessage.fileContext?.paths.map((path) => (
                    <Badge key={`ctx:${path}`} tone="default" className="gap-1 font-normal">
                      <span className="max-w-44 truncate">{path}</span>
                      {props.onUpdateEditingHistory && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon"
                          className="size-4 min-h-4 rounded-sm p-0"
                          aria-label={t("chat.reference.removeAttachment", { name: path })}
                          disabled={props.submitEditedHistoryPending}
                          onClick={() => props.onUpdateEditingHistory?.((current) => {
                            const nextPaths = (current.fileContext?.paths ?? []).filter((item) => item !== path);
                            return {
                              ...current,
                              fileContext: current.fileContext?.repository || nextPaths.length
                                ? { ...(current.fileContext?.repository ? { repository: current.fileContext.repository } : {}), paths: nextPaths }
                                : undefined,
                            };
                          })}
                        >
                          <X className="size-3" aria-hidden="true" />
                        </Button>
                      )}
                    </Badge>
                  ))}
                  {props.editingHistoryMessage.references?.map((reference, index) => {
                    const label = referenceLabel(reference);
                    return (
                      <Badge key={`ref:${reference.scope}:${label}:${index}`} tone="default" className="gap-1 font-normal">
                        <span className="max-w-44 truncate">{label}</span>
                        {props.onUpdateEditingHistory && (
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            className="size-4 min-h-4 rounded-sm p-0"
                            aria-label={t("chat.reference.removeAttachment", { name: label })}
                            disabled={props.submitEditedHistoryPending}
                            onClick={() => props.onUpdateEditingHistory?.((current) => {
                              const nextRefs = (current.references ?? []).filter((_, idx) => idx !== index);
                              return { ...current, references: nextRefs.length ? nextRefs : undefined };
                            })}
                          >
                            <X className="size-3" aria-hidden="true" />
                          </Button>
                        )}
                      </Badge>
                    );
                  })}
                  {props.editingHistoryMessage.skillReferences?.map((skill) => (
                    <Badge key={`skill:${skill.capabilityId}`} tone="muted" className="font-normal">
                      {skill.name || skill.capabilityId} @{skill.releaseVersion}
                    </Badge>
                  ))}
                  {props.editingHistoryMessage.mcpSelection?.artifacts.length ? (
                    <Badge tone="muted" className="font-normal">
                      {t("chat.reference.preservedMcp", { count: props.editingHistoryMessage.mcpSelection.artifacts.length })}
                    </Badge>
                  ) : null}
                </div>
              )}
              {props.editingHistoryMessage.error && <p role="alert" className="text-xs text-destructive">{props.editingHistoryMessage.error}</p>}
              <div className="flex flex-wrap items-center justify-end gap-2">
                <Button type="button" variant="ghost" size="sm" disabled={props.submitEditedHistoryPending} onClick={props.onCancelEditingHistory}>
                  {t("chat.reference.editCancel")}
                </Button>
                <Button type="button" size="sm" disabled={props.submitEditedHistoryPending || !props.editingHistoryMessage.text.trim()} onClick={() => props.onSubmitEditedHistory(message, props.editingHistoryMessage!.text)}>
                  {props.submitEditedHistoryPending && <LoaderCircle className="size-3.5 motion-safe:animate-spin" aria-hidden="true" />}
                  {t("chat.reference.editSaveResend")}
                </Button>
              </div>
            </div>
          ) : (
            <ChatReferencedMessageBody role="user" actions={props.referenceActions(message)}>
              {props.renderMessageReference(message.messageReference)}
              <MessageContentRenderer content={messageContent} text={message.text} contentRevision={message.contentRevision} source={contentSource} renderText={props.renderUserMessageText} />
            </ChatReferencedMessageBody>
          )}
          {(message.recipient || platformMember) && <span className="mt-1 text-xs text-muted-foreground">{t("chat.workspaceChatPage.dispatchedTo", { value1: (message.recipient ?? platformMember)!.displayName })}</span>}
          {message.skillReferences?.length ? <div className="mt-1 flex max-w-full flex-wrap justify-end gap-1 text-xs text-muted-foreground">{message.skillReferences.map((reference) => <span key={reference.capabilityId}>{reference.name || "Skill"} @{reference.releaseVersion}</span>)}</div> : null}
          {outboxItem && <ChatOutboxStatus item={outboxItem} disabled={props.recoveryPending} onRetry={() => props.onRetryOutbox(outboxItem)} onCancel={() => props.onCancelOutbox(outboxItem)} />}
          {props.projectMainSelected && message.mainInput && !outboxItem && <p role="status" className="mt-1 text-xs text-muted-foreground">{t(`chat.mainInput.${message.mainInput.state}`)}</p>}
          {props.projectMainSelected && message.mainInput && ["cancelled", "failed"].includes(message.mainInput.state) && <Button type="button" variant="ghost" size="sm" disabled={props.recoveryPending || props.hasDraft} onClick={() => props.onRestoreFailedMessage(message)}>{t("chat.workspaceChatPage.editAndResend")}</Button>}
          {!message.mainInput && props.recoverableMessageId === message.id && (
            <div className="mt-2 flex max-w-full flex-wrap justify-end gap-2" aria-label={t("chat.workspaceChatPage.failedMessageOperation")}>
              <Button type="button" variant="ghost" size="sm" disabled={props.recoveryPending} onClick={() => props.onRetryFailedMessage(message)}>{t("chat.workspaceChatPage.retry")}</Button>
              <Button type="button" variant="ghost" size="sm" disabled={props.recoveryPending || props.hasDraft} onClick={() => props.onRestoreFailedMessage(message)}>{t("chat.workspaceChatPage.editAndResend")}</Button>
              {props.hasDraft && <span className="w-full text-right text-xs text-muted-foreground">{t("chat.workspaceChatPage.pleaseSendOrClearTheCurrentDraft")}</span>}
            </div>
          )}
        </ChatUserMessage>
      ) : message.role === "assistant" && message.action === "role_agent_result" && message.sender ? (
        <ChatReply layout="slack" className="group/message rounded-lg outline-none focus-visible:ring-2 focus-visible:ring-ring" time={messageTime} key={message.id} data-chat-message-id={message.id} aria-current={props.sourceFocusId === message.id ? "location" : undefined} tabIndex={0} aria-label={t("chat.workspaceChatPage.resultsFor", { value1: message.sender.displayName })} avatar={<ChatMemberAvatar name={message.sender.displayName} preset={props.avatarPresetFor(message.sender)} size={20} />} heading={<><span className="min-w-0 break-words">{message.sender.displayName}</span><Badge>{t("chat.workspaceChatPage.memberResults")}</Badge></>} headerClassName="flex min-w-0 flex-wrap items-center gap-2">
          <ChatReferencedMessageBody role="assistant" actions={props.referenceActions(message)}>
            <div className="min-w-0 text-chat text-console-secondary">
              <MessageContentRenderer content={messageContent} text={message.text} contentRevision={message.contentRevision} source={contentSource} renderText={renderLazyMarkdownText} />
            </div>
            <Button
              className="mt-3"
              type="button"
              variant="outline"
              size="sm"
              disabled={props.dispatchMentionPending || !props.roleAgentSessions?.find((session) => session.id === message.sender?.sessionId)?.agent.releaseVersion}
              onClick={() => props.onSelectRoleAgentFollowUp({
                agentAssetId: message.sender!.agentAssetId,
                releaseVersion: props.roleAgentSessions?.find((session) => session.id === message.sender!.sessionId)?.agent.releaseVersion ?? "",
                sessionId: message.sender!.sessionId,
                displayName: message.sender!.displayName,
                description: t("chat.workspaceChatPage.continueCurrentMemberSession"),
                scope: t("chat.workspaceChatPage.currentSessionMembers"),
              })}
            >
              {t("chat.workspaceChatPage.keepAsking")}
            </Button>
            {failure}
          </ChatReferencedMessageBody>
        </ChatReply>
      ) : message.role === "system" && message.action === "collaboration_receipt" ? (
        <ChatReply layout="slack" time={messageTime} key={message.id} data-chat-message-id={message.id} aria-current={props.sourceFocusId === message.id ? "location" : undefined} tabIndex={props.sourceFocusId === message.id ? -1 : undefined} aria-label={t("chat.workspaceChatPage.collaborativeMemberReports")} avatar={message.sender ? <ChatMemberAvatar name={message.sender.displayName} preset={props.avatarPresetFor(message.sender)} size={20} /> : <AgentAvatar size={20} label={t("chat.workspaceChatPage.memberReport")} />} heading={<><span>{message.sender?.displayName ?? t("chat.workspaceChatPage.memberReport")}</span>{message.sender && <Badge>{t("chat.workspaceChatPage.memberReport")}</Badge>}</>} headerClassName="flex min-w-0 flex-wrap items-center gap-2" actions={<ChatMessageActions text={message.text} />}>
          <div className="min-w-0 text-chat text-console-secondary">
            <MessageContentRenderer content={messageContent} text={message.text} contentRevision={message.contentRevision} source={contentSource} renderText={renderLazyMarkdownText} />
          </div>
          {props.renderMessageThreads(message.id)}
        </ChatReply>
      ) : isProjectThreadAgentMessage(message) ? (
        <ChatReply layout="slack" time={messageTime} key={message.id} data-chat-message-id={message.id} aria-current={props.sourceFocusId === message.id ? "location" : undefined} tabIndex={props.sourceFocusId === message.id ? -1 : undefined} avatar={<ConversationAvatar state={message.action === "project_thread_failed" ? "error" : "success"} size={28} label={message.action === "project_thread_failed" ? props.isAgentSession ? t("chat.workspaceChatPage.agentExecutionFailed") : t("chat.workspaceChatPage.intelligentAssistantExecutionFailed") : props.isAgentSession ? t("chat.workspaceChatPage.agentHasFinishedReplying") : t("chat.workspaceChatPage.theSmartAssistantHasFinishedReplying")} />} heading={<><span>{props.defaultAgentSpeakerName}</span>{props.projectMainSelected && <Badge>{t("chat.workspaceChatPage.mainSession")}</Badge>}</>} headerClassName="flex min-w-0 flex-wrap items-center gap-2 text-sm font-semibold text-foreground" actions={<ChatMessageActions text={message.text} />}>
          <div className="min-w-0 text-chat text-console-secondary">
            <MessageContentRenderer content={messageContent} text={message.text} contentRevision={message.contentRevision} source={contentSource} renderText={renderLazyMarkdownText} />
          </div>
          {props.renderMessageThreads(message.id)}
        </ChatReply>
      ) : message.role === "system" ? (
        <ChatReply layout="slack" time={messageTime} key={message.id} data-chat-message-id={message.id} aria-label={t("chat.chatMessagePresentation.system")} aria-current={props.sourceFocusId === message.id ? "location" : undefined} tabIndex={props.sourceFocusId === message.id ? -1 : undefined} avatar={<MessagesSquare className="size-5 text-muted-foreground" aria-hidden="true" />} heading={t("chat.chatMessagePresentation.system")} actions={<ChatMessageActions text={message.text} />}>
          <MessageContentRenderer content={messageContent} text={message.text} contentRevision={message.contentRevision} source={contentSource} renderText={renderLazyMarkdownText} />
          {props.renderMessageThreads(message.id)}
        </ChatReply>
      ) : (
        <ChatReply layout="slack" continued={continued} time={messageTime} className="group/message mb-4 rounded-lg outline-none focus-visible:ring-2 focus-visible:ring-ring" key={message.id} data-chat-message-id={message.id} aria-current={props.sourceFocusId === message.id ? "location" : undefined} tabIndex={0} aria-label={platformMember ? t("chat.workspaceChatPage.resultsFor", { value1: platformMember.displayName }) : undefined} avatar={platformMember ? <AssistantAvatar size={28} label={platformMember.displayName} state={messageTurn?.status === "failed" ? "error" : "success"} /> : <ConversationAvatar state={messageTurn?.status === "failed" ? "error" : "success"} size={28} label={messageTurn?.status === "failed" ? props.isAgentSession ? t("chat.workspaceChatPage.agentExecutionFailed") : t("chat.workspaceChatPage.intelligentAssistantExecutionFailed") : props.isAgentSession ? t("chat.workspaceChatPage.agentHasFinishedReplying") : t("chat.workspaceChatPage.theSmartAssistantHasFinishedReplying")} />} heading={<> <span>{platformMember?.displayName ?? props.defaultAgentSpeakerName}</span>{props.projectMainSelected && !platformMember && <Badge>{t("chat.workspaceChatPage.mainSession")}</Badge>} </>} headerClassName="flex min-w-0 flex-wrap items-center gap-2 text-sm font-semibold text-foreground">
          <ChatReferencedMessageBody role="assistant" actions={props.referenceActions(message)}>
            {(() => {
              const body = (
                <div className="min-w-0 text-chat text-console-secondary">
                  <MessageContentRenderer content={messageContent} text={message.text} contentRevision={message.contentRevision} source={contentSource} renderText={renderLazyMarkdownText} />
                </div>
              );
              const fullTurnProjection = messageTurnId ? props.summaryACPProjectionByTurn.get(messageTurnId) : undefined;
              const hasExecutionDetails = Boolean(
                (fullTurnProjection && (fullTurnProjection.thoughts || fullTurnProjection.tools.length || fullTurnProjection.permissions.length || fullTurnProjection.authorizationRequired))
                || (messageTurnId && props.rawExecutionDetailTurnIds.has(messageTurnId)),
              );
              const showAgentSummary = Boolean(
                props.isAgentSession
                && messageTurnId
                && !props.renderedACPTurnIds.has(messageTurnId)
                && !props.memberByTurn.has(messageTurnId)
                && props.turnReplyOwner.get(messageTurnId) === message.id
                && (hasExecutionDetails || (props.executionSelectionSourceKey === props.executionDetailSource && props.executionSelectionTurnId === messageTurnId)),
              );
              if (showAgentSummary) {
                return (
                  <AgentACPReply
                    presentation="summary"
                    sourceKey={props.executionDetailSource}
                    title={platformMember?.displayName ?? props.conversationData?.conversation.title ?? t("chat.execution.title")}
                    projectionByTurn={props.summaryACPProjectionByTurn}
                    detailProjectionByTurn={props.fullACPProjectionByTurn}
                    events={props.publicRawEvents}
                    detailEvents={props.publicRawEvents}
                    turns={props.attentionTurns}
                    turnId={messageTurnId!}
                    fallbackMessage={visibleAssistantMessage(message.text)}
                    onLocate={() => props.locateConversationMessage(message.id)}
                    onPermission={props.onPermission}
                    onContinueAuthorization={props.continueAuthorization}
                    superseded={Boolean(messageTurnId && props.supersededTurnIds.has(messageTurnId))}
                    readOnlyInteractions={props.historyViewingPast || props.historyEventsIncomplete || Boolean(messageTurnId && props.supersededTurnIds.has(messageTurnId))}
                    onLocateInteraction={props.historyViewingPast || props.historyEventsIncomplete ? props.onHistoryReturnLatest : undefined}
                    artifactScope={{ workspaceId: props.workspaceId, conversationId: props.conversationId || undefined, scopeKey: props.assistantRuntimeScope }}
                    questions={props.questionAnchors}
                    renderQuestion={props.renderStructuredQuestion}
                    renderReadOnlyQuestion={(id) => props.renderStructuredQuestion(id, true)}
                    pendingPermissionId={props.pendingPermissionId}
                    resolvedPermissionIds={props.resolvedPermissionIds}
                    permissionError={props.scopedPermissionError}
                  >
                    {body}
                  </AgentACPReply>
                );
              }
              return (
                <AssistantExecutionReply presentation="reply" showAuthorization={Boolean(messageTurnId && props.turnReplyOwner.get(messageTurnId) === message.id)} sourceKey={props.executionDetailSource} title={props.conversationData?.conversation.title ?? t("chat.execution.title")} events={props.attentionEvents} turns={props.attentionTurns} turnId={message.turnId ?? props.turnForMessage.get(message.id) ?? ""} content={visibleAssistantMessage(message.text)} onLocate={() => props.locateConversationMessage(message.id)} onContinueAuthorization={props.continueAuthorization}>
                  {body}
                </AssistantExecutionReply>
              );
            })()}
            {failure}
            {platformMember && <Button className="mt-3" type="button" variant="outline" size="sm" disabled={props.submittingMessage} onClick={() => props.onSelectPlatformAssistantFollowUp(platformAssistantMention(t))}>{t("chat.workspaceChatPage.keepAsking")}</Button>}
            {messageTurnId && props.turnReplyOwner.get(messageTurnId) === message.id && (
              <>
                {renderScheduleProposalCards({ proposals: props.scheduleProposalsByTurn.get(messageTurnId), workspaceId: props.workspaceId, rejecting: props.decideProposalPending, controller: props.scheduleProposalController, onReject: props.onRejectScheduleProposal })}
                <SkybotScheduleTurnCards events={props.publicRawEvents} turnId={messageTurnId} workspaceId={props.workspaceId} />
              </>
            )}
            {props.renderMessageThreads(message.id)}
            {message.action && ["machine", "task", "knowledge", "serverless"].includes(message.action) && (
              <Button className="mt-3" type="button" size="sm" onClick={() => props.onOpenAction(message.action!, props.messages[props.messages.findIndex(item => item.id === message.id) - 1]?.text ?? "")}>
                {actionLabel(message.action, t)}<ChevronRight size={13} />
              </Button>
            )}
          </ChatReferencedMessageBody>
        </ChatReply>
      )}
    </Fragment>
  );
}
