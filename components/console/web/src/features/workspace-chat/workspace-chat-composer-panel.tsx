import { type ComponentProps, type RefObject } from "react";
import { BookOpen, Code2, Laptop, X } from "lucide-react";
import type { ChatProject, ChatProjectThread } from "../../api/chat-projects";
import { AgentActionModeSelector } from "../../components/agent-action-mode-control";
import { AgentWorkModeSelector } from "../../components/agent-work-mode-control";
import { ChatContextIndicator } from "../../components/chat-context-indicator";
import { ChatMessageReferenceCard } from "../../components/chat-message-reference";
import { ChatModelPicker, useChatModelChoice } from "../../components/chat-model-picker";
import type { ChatPromptInputHandle } from "../../components/chat-prompt-input";
import { type ChatAgentMention } from "../../components/chat-prompt-input";
import { ComposerCapabilities } from "../../components/composer-capabilities";
import { useComposerFiles } from "../../components/composer-files";
import { ComposerProjectPicker } from "../../components/composer-project-picker";
import { ComposerReferenceChip } from "../../components/composer-reference-chip";
import { EmployeeChatContext } from "../../components/employee/employee-chat-context";
import { LocalConnectorTargetBar } from "../../components/local-connector-target-bar";
import { NativeModelPicker, useNativeThinking } from "../../components/native-model-picker";
import { PlatformResourceContextChip } from "../../components/platform-resource-workspace";
import { QuickChatRepositories } from "../../components/quick-chat-repositories";
import { RoleWorkIntentControl, type RoleWorkIntent } from "../../components/role-work-intent";
import type { FileReference } from "../../components/session-editor-state";
import { referenceLabel } from "../../components/session-editor-state";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Dialog } from "../../components/ui/dialog";
import { Input } from "../../components/ui/input";
import { useI18n } from "../../components/use-i18n";
import { usePlatformResourceDrafts } from "../../components/use-platform-resource-drafts";
import { useQuickChatDraft } from "../../components/use-quick-chat-draft";
import { useChatDraftMetadata } from "../../components/workspace-chat-draft-provider";
import { WorkspaceChatDraftComposer } from "../../components/workspace-chat-draft-composer";
import { isChatAgentServerUnavailable } from "../../lib/agent-conversation-availability";
import { isPlatformAssistantMention } from "../../lib/platform-assistant-employee";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import { renderChatFeedback, type ChatFeedback } from "../../lib/i18n/chat-feedback";
import type {
  AgentActionMode,
  AgentWorkMode,
  ChatConversationDetail,
  ChatConversationTurn,
  ChatMessageReference,
  DevelopmentEnvironment,
} from "../../lib/types";
import { cn } from "../../lib/utils";
import { ChatPendingApprovalBanner, type PendingApprovalItem } from "./chat-pending-approval-banner";
import type { Employee } from "../../store/colleague-store";
import type { EmbeddedAssistant } from "./workspace-chat-helpers";

type DraftComposerProps = ComponentProps<typeof WorkspaceChatDraftComposer>;

export type WorkspaceChatComposerPanelProps = {
  workspaceId: string;
  userId: string;
  conversationId: string;
  projectId: string;
  searchParams: URLSearchParams;
  onSetSearchParams: (next: URLSearchParams) => void;
  assistant?: EmbeddedAssistant;
  isPageAssistant: boolean;
  isAgentSession: boolean;
  isCompanionEnvironment: boolean;
  isCenteredEmpty: boolean;
  isProjectMainComposer: boolean;
  projectMainSelected: boolean;
  threadStatus: {
    thread?: ChatProjectThread;
    readOnly: boolean;
    error: unknown;
    isError: boolean;
    isPending: boolean;
    keepDraft: boolean;
    hasThreadChat: boolean;
    onRetry: () => void;
  };
  projectsStatus: {
    data?: { items?: ChatProject[] };
    isPending: boolean;
    isError: boolean;
    error: unknown;
    onRetry: () => void;
  };
  employeeStatus: {
    blocked: boolean;
    data?: Employee;
    isError: boolean;
    identityIsError: boolean;
    onRetryEmployee: () => void;
    onRetryIdentity: () => void;
  };
  localPreview?: { path: string; content: string };
  onCloseLocalPreview: () => void;
  composerContainerRef: RefObject<HTMLDivElement | null>;
  attachmentInputRef: RefObject<HTMLInputElement | null>;
  inputRef: RefObject<ChatPromptInputHandle | null>;
  onAttachLocalFile: (file?: File) => void;
  showProjectScope: boolean;
  showQuickRepositories: boolean;
  showSessionRepositories: boolean;
  sendMessagePending: boolean;
  dispatchMentionPending: boolean;
  quickChatDraft: ReturnType<typeof useQuickChatDraft>;
  onRepositoryValidityChange: (valid: boolean) => void;
  conversationData?: ChatConversationDetail;
  composerFiles: ReturnType<typeof useComposerFiles>;
  draftComposerBaseProps: Omit<
    DraftComposerProps,
    "footerLeading" | "beforePrompt" | "toolbarLeading" | "toolbarTrailingBeforeSend" | "afterToolbar"
  >;
  showEnvironmentFooter: boolean;
  activeMachine?: DevelopmentEnvironment;
  cloudState: Parameters<typeof LocalConnectorTargetBar>[0]["environmentState"];
  wakeHistoryPending: boolean;
  wakingFromSubmission: boolean;
  onWakeMachine: () => void;
  draftMetadata: ReturnType<typeof useChatDraftMetadata>;
  waitingUploadSend: boolean;
  onCancelPendingUpload: () => void;
  mainHistoryPaused: boolean;
  recoverMainHistoryPending: boolean;
  queueCommandPending: boolean;
  onRecoverMainHistory: () => void;
  queuePaused: boolean;
  queueEditingTurnId?: string;
  onResumeQueue: () => void;
  selectedMention?: ChatAgentMention;
  onRemoveMention?: () => void;
  mentionWorkIntent: RoleWorkIntent;
  onChangeMentionWorkIntent: (value: RoleWorkIntent) => void;
  mentionRequirement?: number;
  fileReferences: FileReference[];
  onRevealFileReference: (ref: FileReference) => void;
  onRemoveFileReference: (index: number) => void;
  messageReference?: ChatMessageReference;
  referenceAuthorLabel: (ref: ChatMessageReference) => string | undefined;
  messageReferenceAnchor: (ref: ChatMessageReference) => unknown;
  onLocateMessageReference: (ref: ChatMessageReference) => void;
  onClearMessageReference: () => void;
  referenceError?: ChatFeedback;
  onOpenSkillPicker: () => void;
  actionMode: AgentActionMode;
  actionModeScope: string;
  onActionModeChange: (scope: string, mode: AgentActionMode) => void;
  actionModeInitializedScope: string;
  typing: boolean;
  mainInputBusy: boolean;
  displayedWorkMode: AgentWorkMode;
  planningModeSupported: boolean;
  onChooseWorkMode: (mode: AgentWorkMode) => void;
  executionEnvironment: ExecutionEnvironment;
  modelChoice: ReturnType<typeof useChatModelChoice>;
  latestConversationTurn?: ChatConversationTurn;
  nativeThinking: ReturnType<typeof useNativeThinking>;
  respondToQuestionPending: boolean;
  requestedModelGatewayId?: string;
  runtimeUnavailable: boolean;
  runtimeId: string;
  runtimeFrozen: boolean;
  preparedTeamActive: boolean;
  onSetNewRuntimeId: (id: string) => void;
  hasAnyUserMessage: boolean;
  pendingPromptActive: boolean;
  retiredTargetReason?: string;
  preparationReadyForDisplay: boolean;
  preparationIsFetching: boolean;
  platformResources: ReturnType<typeof usePlatformResourceDrafts>;
  pendingApprovals?: readonly PendingApprovalItem[];
  pendingPermissionId?: string;
  onPermission?: (input: { turnId: string; requestId: string; optionId: string }) => void;
  onLocatePermission?: (turnId: string, requestId: string) => void;
};

export function WorkspaceChatComposerPanel(props: WorkspaceChatComposerPanelProps) {
  const { t } = useI18n();
  const {
    workspaceId, userId, conversationId, projectId, searchParams, onSetSearchParams, assistant, isPageAssistant, isAgentSession, isCompanionEnvironment, isCenteredEmpty, isProjectMainComposer, projectMainSelected, threadStatus, projectsStatus, employeeStatus, localPreview, onCloseLocalPreview, composerContainerRef, attachmentInputRef, inputRef, onAttachLocalFile, showProjectScope, showQuickRepositories, showSessionRepositories, sendMessagePending, dispatchMentionPending, quickChatDraft, onRepositoryValidityChange, conversationData, composerFiles, draftComposerBaseProps, showEnvironmentFooter, activeMachine, cloudState, wakeHistoryPending, wakingFromSubmission, onWakeMachine, draftMetadata, waitingUploadSend, onCancelPendingUpload, mainHistoryPaused, recoverMainHistoryPending, queueCommandPending, onRecoverMainHistory, queuePaused, queueEditingTurnId, onResumeQueue, selectedMention, onRemoveMention, mentionWorkIntent, onChangeMentionWorkIntent, mentionRequirement, fileReferences, onRevealFileReference, onRemoveFileReference, messageReference, referenceAuthorLabel, messageReferenceAnchor, onLocateMessageReference, onClearMessageReference, referenceError, onOpenSkillPicker, actionMode, actionModeScope, onActionModeChange, actionModeInitializedScope, typing, mainInputBusy, displayedWorkMode, planningModeSupported, onChooseWorkMode, executionEnvironment, modelChoice, latestConversationTurn, nativeThinking, respondToQuestionPending, requestedModelGatewayId, runtimeUnavailable, runtimeId, runtimeFrozen, preparedTeamActive, onSetNewRuntimeId, hasAnyUserMessage, pendingPromptActive, retiredTargetReason, preparationReadyForDisplay, preparationIsFetching, platformResources, pendingApprovals, pendingPermissionId, onPermission, onLocatePermission,
  } = props;

  if (threadStatus.readOnly && !threadStatus.keepDraft) {
    return (
      <div role={threadStatus.isError ? "alert" : "status"} className="px-3 py-4 text-xs text-muted-foreground">
        {t(threadStatus.isError ? "chat.threadWorkspace.failed" : threadStatus.isPending ? "chat.threadWorkspace.loading" : "chat.threadWorkspace.readOnly")}
        {threadStatus.isError && <Button variant="ghost" size="sm" onClick={threadStatus.onRetry}>{t("chat.threadWorkspace.retry")}</Button>}
      </div>
    );
  }

  return (
    <>
      <PlatformResourceContextChip controller={platformResources} />
      <div ref={composerContainerRef} data-slot={!assistant ? "chat-composer" : undefined} className={cn("relative", !assistant && "max-[1100px]:pr-8")}>
        <Dialog open={Boolean(localPreview)} title={localPreview?.path ?? t("chat.workspaceChatPage.attachmentSnapshot")} onClose={onCloseLocalPreview}>
          <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-words text-xs">{localPreview?.content}</pre>
        </Dialog>
        {isAgentSession && (
          <Input ref={attachmentInputRef} type="file" className="hidden" aria-label={t("chat.workspaceChatPage.addTextFile")} onChange={(event) => { const file = event.target.files?.[0]; event.target.value = ""; onAttachLocalFile(file); }} />
        )}
        {(showProjectScope || showSessionRepositories || (!isCompanionEnvironment && !projectId && Boolean(conversationData?.conversation.localDirectories?.length))) && (
          <div className="mb-2 flex min-w-0 flex-wrap items-center gap-1.5" data-slot="composer-scope-bar">
            {showProjectScope && (
              <ComposerProjectPicker
                workspaceId={workspaceId}
                userId={userId}
                projects={projectsStatus.data?.items ?? []}
                projectId={projectId || undefined}
                loading={projectsStatus.isPending && !projectsStatus.data}
                failed={projectsStatus.isError && !(projectsStatus.data && isChatAgentServerUnavailable(projectsStatus.error))}
                disabled={sendMessagePending || dispatchMentionPending || employeeStatus.blocked}
                onRetry={projectsStatus.onRetry}
                onSelect={(target) => {
                  if ((target?.id ?? "") === projectId && (target || !conversationId)) return;
                  const next = new URLSearchParams({ mode: "agent" });
                  if (searchParams.get("environment")) next.set("environment", searchParams.get("environment")!);
                  if (target) {
                    next.set("project", target.id);
                    if (target.mainConversationId) next.set("conversation", target.mainConversationId);
                  } else {
                    next.set("new", "1");
                  }
                  onSetSearchParams(next);
                }}
              />
            )}
            {showQuickRepositories && (
              <QuickChatRepositories
                key={quickChatDraft.draftId}
                workspaceId={workspaceId}
                userId={userId}
                value={quickChatDraft.repositories}
                onChange={quickChatDraft.setRepositories}
                localDirectories={quickChatDraft.localDirectories}
                onLocalDirectoriesChange={quickChatDraft.setLocalDirectories}
                onValidityChange={onRepositoryValidityChange}
                disabled={sendMessagePending || dispatchMentionPending || employeeStatus.blocked || !userId}
              />
            )}
            {!isCompanionEnvironment &&
              !projectId &&
              conversationData?.conversation.localDirectories?.map((dir) => (
                <Badge key={dir.id || dir.path} tone="muted" className="max-w-full gap-1 font-normal">
                  <Laptop className="size-3 shrink-0" aria-hidden="true" />
                  <span className="truncate">{t("chat.localDirectories.boundReadOnly", { label: dir.label || dir.path })}</span>
                </Badge>
              ))}
            {showSessionRepositories && composerFiles.repositoryControl}
          </div>
        )}
        <WorkspaceChatDraftComposer
          {...draftComposerBaseProps}
          footerLeading={
            showEnvironmentFooter ? (
              <LocalConnectorTargetBar
                enabled
                environment={activeMachine}
                environmentState={cloudState}
                wakingEnvironment={wakeHistoryPending || wakingFromSubmission}
                onWakeEnvironment={activeMachine ? onWakeMachine : undefined}
              />
            ) : undefined
          }
          beforePrompt={
            <>
              {isAgentSession && !assistant && pendingApprovals && pendingApprovals.length > 0 && onPermission && (
                <ChatPendingApprovalBanner
                  approvals={pendingApprovals}
                  pendingPermissionId={pendingPermissionId}
                  disabled={threadStatus.readOnly}
                  onPermission={onPermission}
                  onLocate={onLocatePermission}
                />
              )}
              {isAgentSession && !assistant && employeeStatus.data && (
                <EmployeeChatContext
                  employee={employeeStatus.data}
                  disabled={sendMessagePending || dispatchMentionPending}
                  onRemove={() => {
                    draftMetadata.update((current) => ({ ...current, employeeId: undefined }));
                    inputRef.current?.focus();
                  }}
                />
              )}
              {isAgentSession && !assistant && selectedMention && !isPlatformAssistantMention(selectedMention) && (
                <div
                  className="mb-2 flex flex-wrap items-center justify-between gap-2 rounded-md bg-surface-subtle px-2.5 py-1.5 text-xs text-muted-foreground"
                  data-slot="sticky-mention-bar"
                  role="status"
                >
                  <span className="min-w-0 truncate">
                    {t("chat.workspaceChatPage.talkingWithMember", { value1: selectedMention.displayName })}
                  </span>
                  {onRemoveMention && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="xs"
                      disabled={dispatchMentionPending}
                      onClick={() => {
                        onRemoveMention();
                        inputRef.current?.focus();
                      }}
                    >
                      {t("chat.workspaceChatPage.switchBackToSkybot")}
                    </Button>
                  )}
                </div>
              )}
              {isAgentSession && composerFiles.panel}
              {waitingUploadSend && (
                <div className="mb-2 flex items-center justify-between gap-2 rounded-md bg-surface-subtle px-2.5 py-1.5 text-xs text-muted-foreground" role="status">
                  <span>
                    {composerFiles.pendingUploadCount > 0
                      ? t("chat.composerFiles.waitingUploadsBeforeSend", { value1: composerFiles.pendingUploadCount })
                      : t("chat.composerFiles.preparingForSession")}
                  </span>
                  <Button type="button" variant="ghost" size="xs" onClick={onCancelPendingUpload}>
                    {t("chat.composerFiles.cancelWaitingSend")}
                  </Button>
                </div>
              )}
              {mainHistoryPaused && (
                <div className="mb-2 flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground" role="status">
                  <span>{t("chat.mainInput.historyPaused")}</span>
                  <Button type="button" variant="ghost" size="sm" disabled={recoverMainHistoryPending || queueCommandPending || threadStatus.readOnly} onClick={onRecoverMainHistory}>
                    {t("chat.mainInput.recoverHistory")}
                  </Button>
                </div>
              )}
              {!projectMainSelected && queuePaused && (
                <div className="mb-2 flex items-center justify-between gap-2 text-xs text-muted-foreground" role="status">
                  <span>{t("chat.composer.queuePaused")}</span>
                  <Button type="button" variant="ghost" size="sm" disabled={threadStatus.readOnly || queueCommandPending || Boolean(queueEditingTurnId)} onClick={onResumeQueue}>
                    {t("chat.composer.resumeQueue")}
                  </Button>
                </div>
              )}
              {isPageAssistant && !isCenteredEmpty && assistant?.composerHeader && (
                <div className="mb-2 flex flex-wrap items-center justify-between gap-2" data-slot="retrieval-composer-header">
                  {assistant.composerHeader}
                </div>
              )}
              {((assistant?.context && !isPageAssistant) || assistant?.pageGuide) && (
                <div className="mb-2 flex flex-wrap items-center justify-between gap-1.5">
                  {assistant?.context && !isPageAssistant && (
                    <ComposerReferenceChip label={assistant.context.title} icon={BookOpen} removeLabel={t("chat.globalAssistant.detachPageContext")} onRemove={() => assistant.onDetachContext?.()} />
                  )}
                  {assistant?.pageGuide}
                </div>
              )}
              {isAgentSession && selectedMention && !selectedMention.employeeId && (
                <RoleWorkIntentControl value={mentionWorkIntent} onChange={onChangeMentionWorkIntent} busy={dispatchMentionPending} requirementRevision={mentionRequirement} />
              )}
              {isAgentSession && fileReferences.length > 0 && (
                <div className="mb-2 flex flex-wrap gap-1.5" aria-label={t("chat.workspaceChatPage.questionDocumentCitation")}>
                  {fileReferences.map((reference, index) => (
                    <div key={`${reference.scope}/${referenceLabel(reference)}/${index}`} className="flex max-w-full items-center rounded-lg bg-surface-subtle text-xs">
                      <Button variant="ghost" size="sm" className="min-w-0 max-w-64" type="button" onClick={() => onRevealFileReference(reference)}>
                        <Code2 size={13} />
                        <span className="truncate">
                          {referenceLabel(reference)}
                          {reference.unsaved ? t("chat.workspaceChatPage.notSaved") : ""}
                        </span>
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        className="size-6 min-h-6"
                        type="button"
                        aria-label={t("chat.workspaceChatPage.removeReference", { value1: referenceLabel(reference) })}
                        onClick={() => onRemoveFileReference(index)}
                      >
                        <X size={12} />
                      </Button>
                    </div>
                  ))}
                </div>
              )}
              {messageReference && (
                <div className="mb-2">
                  <ChatMessageReferenceCard
                    reference={messageReference}
                    assistantLabel={referenceAuthorLabel(messageReference)}
                    unavailable={!messageReferenceAnchor(messageReference)}
                    onLocate={() => onLocateMessageReference(messageReference)}
                    onCancel={onClearMessageReference}
                  />
                </div>
              )}
              {referenceError && (
                <p role="alert" className="mb-2 text-xs text-destructive">
                  {renderChatFeedback(t, referenceError)}
                </p>
              )}
            </>
          }
          toolbarLeading={
            <>
              {isAgentSession && <ComposerCapabilities onOpen={onOpenSkillPicker} />}
              <AgentActionModeSelector
                workspaceId={workspaceId}
                conversationId={conversationId || undefined}
                value={actionMode}
                onValueChange={(value) => onActionModeChange(actionModeScope, value)}
                disabled={typing || mainInputBusy}
                agentSession={isAgentSession}
                initializeValue={actionModeInitializedScope !== actionModeScope}
              />
              {isAgentSession && (
                <AgentWorkModeSelector
                  value={displayedWorkMode}
                  planningSupported={planningModeSupported}
                  disabled={typing || mainInputBusy}
                  onValueChange={onChooseWorkMode}
                />
              )}
            </>
          }
          toolbarTrailingBeforeSend={
            <div className="flex min-w-0 flex-1 items-center justify-end gap-0.5" aria-label={t("chat.workspaceChatPage.conversationModelAndContext")}>
              {isAgentSession && executionEnvironment.kind !== "machine" && (
                <NativeModelPicker
                  label={modelChoice.needsSandboxModel ? t("chat.chatModelPicker.selectSessionModel") : latestConversationTurn?.model?.modelId || t("chat.composer.localCLIModel")}
                  thinking={nativeThinking}
                  catalog={modelChoice.catalog.data}
                  model={modelChoice.model}
                  loading={modelChoice.catalog.isPending}
                  failed={modelChoice.catalog.isError}
                  disabled={mainInputBusy || sendMessagePending || respondToQuestionPending || employeeStatus.blocked}
                  runtime={isProjectMainComposer ? undefined : {
                    runtimes: modelChoice.runtimeCatalog.data,
                    runtimeId,
                    frozen: runtimeFrozen || preparedTeamActive || hasAnyUserMessage || pendingPromptActive,
                    loading: modelChoice.runtimeCatalog.isPending || Boolean(employeeStatus.blocked && !employeeStatus.isError && !employeeStatus.identityIsError),
                    failed: modelChoice.runtimeCatalog.isError,
                    disabled: typing || employeeStatus.blocked,
                    availability: modelChoice.runtimeAvailability,
                    onChange: onSetNewRuntimeId,
                    onRetry: () => void modelChoice.runtimeCatalog.refetch(),
                  }}
                  onChange={modelChoice.onChange}
                  onRetry={() => void modelChoice.catalog.refetch()}
                />
              )}
              {!isAgentSession && (
                <ChatModelPicker
                  assistant
                  catalog={modelChoice.catalog.data}
                  model={modelChoice.model}
                  loading={modelChoice.catalog.isPending}
                  failed={modelChoice.catalog.isError}
                  disabled
                  onChange={() => {}}
                  onRetry={() => void modelChoice.catalog.refetch()}
                />
              )}
              {(hasAnyUserMessage || pendingPromptActive) && (
                <ChatContextIndicator usage={conversationData?.contextUsage} compact={Boolean(assistant && !isPageAssistant)} />
              )}
            </div>
          }
          afterToolbar={
            <>
              {!threadStatus.hasThreadChat && threadStatus.isError && threadStatus.thread?.state === "active" && !isChatAgentServerUnavailable(threadStatus.error) && !threadStatus.keepDraft && (
                <div role="alert" className="mt-1 flex items-center gap-2 px-1 text-xs text-warning">
                  <span>{t("chat.threads.detail.refreshFailed")}</span>
                  <Button variant="ghost" size="xs" onClick={threadStatus.onRetry}>
                    {t("common.retry")}
                  </Button>
                </div>
              )}
              {employeeStatus.blocked && (
                <div className="mt-1 flex items-center gap-2 px-1 text-xs text-muted-foreground" role={employeeStatus.isError || employeeStatus.identityIsError ? "alert" : "status"}>
                  {t(employeeStatus.isError || employeeStatus.identityIsError ? "chat.workspaceChatPage.employeeUnavailable" : "chat.workspaceChatPage.employeeLoading")}
                  {(employeeStatus.isError || employeeStatus.identityIsError) && (
                    <Button type="button" variant="ghost" size="xs" onClick={() => (employeeStatus.identityIsError ? employeeStatus.onRetryIdentity() : employeeStatus.onRetryEmployee())}>
                      {t("common.retry")}
                    </Button>
                  )}
                </div>
              )}
              {isAgentSession && !employeeStatus.blocked && !modelChoice.catalog.isPending && !modelChoice.catalog.isError && !modelChoice.runtimeCatalog.isPending && !modelChoice.runtimeCatalog.isError && (modelChoice.unavailable || runtimeUnavailable) && (
                <p role="status" className="mt-1 px-1 text-xs text-muted-foreground">
                  {t(modelChoice.needsSandboxModel ? "connectors.skybot.selectSandboxModel" : requestedModelGatewayId === "sandbox-subscription:qwen" ? "connectors.skybot.qwenModelUnavailable" : requestedModelGatewayId === "sandbox-subscription:openai" ? "connectors.skybot.openaiModelUnavailable" : "chat.projectPicker.modelUnavailable")}
                </p>
              )}
              {retiredTargetReason && <p className="mt-1 min-w-0 break-words px-1 text-xs leading-5 text-muted-foreground" role="status">{retiredTargetReason}</p>}
              {isAgentSession && conversationId && preparationReadyForDisplay && preparationIsFetching && <p role="status" className="mt-1 px-1 text-xs text-muted-foreground">{t("chat.preparation.running")}</p>}
            </>
          }
        />
      </div>
    </>
  );
}
