import { useCallback, useMemo, useRef, type Dispatch, type MutableRefObject, type RefObject, type SetStateAction } from "react";
import { ChatFileMessage } from "../../components/chat-file-message";
import type { ChatPromptInputHandle } from "../../components/chat-prompt-input";
import { promptWithReferences, referenceLabel, type FileReference } from "../../components/session-editor-state";
import { useOpenChatFile, useResolveChatFile } from "../../components/use-chat-file-navigation";
import type { ChatImagePreviewContextValue } from "../../components/chat-file-navigation";
import { attachLocalUTF8File } from "../../features/workspace-chat/workspace-chat-send-helper";
import { visibleAssistantMessage } from "../../lib/assistant-message-context";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import type { ChatFeedback } from "../../lib/i18n/chat-feedback";
import { stripScheduledPromptEnvelope } from "../../lib/skybot-schedule-cadence";
import type { ConversationFileScope } from "../../lib/types";

export function useWorkspaceChatAttachments({
  workspaceId,
  conversationId,
  projectId,
  userId,
  executionEnvironment,
  conversationScopeRef,
  rootPath,
  isAgentSession,
  cloudEnvironmentReady,
  isCompanionEnvironment,
  companionReadFile,
  fileReferences,
  setFileReferences,
  setReferenceError,
  setLocalPreview,
  setRevealReference,
  setRevealChanges,
  setFileScope,
  openWorkspace,
  platformResourcesBusy,
  platformResourcesActiveId,
  closePlatformStore,
  threadWorkspaceOpen,
  setThreadWorkspace,
  threadsPanelOpen,
  closeThreadPanel,
  workspaceReturnRef,
  closeExecutionDetails,
  inputRef,
}: {
  workspaceId: string;
  conversationId: string;
  projectId: string;
  userId: string;
  executionEnvironment: ExecutionEnvironment;
  conversationScopeRef: MutableRefObject<string>;
  rootPath?: string;
  isAgentSession: boolean;
  cloudEnvironmentReady: boolean;
  isCompanionEnvironment: boolean;
  companionReadFile?: ChatImagePreviewContextValue["readFile"];
  fileReferences: FileReference[];
  setFileReferences: Dispatch<SetStateAction<FileReference[]>>;
  setReferenceError: Dispatch<SetStateAction<ChatFeedback>>;
  setLocalPreview: (reference?: FileReference) => void;
  setRevealReference: (reference?: FileReference & { nonce: number }) => void;
  setRevealChanges: (nonce?: number) => void;
  setFileScope: (scope: ConversationFileScope) => void;
  openWorkspace: () => void;
  platformResourcesBusy: string[];
  platformResourcesActiveId?: string;
  closePlatformStore: () => void;
  threadWorkspaceOpen: boolean;
  setThreadWorkspace: (open: boolean) => void;
  threadsPanelOpen: boolean;
  closeThreadPanel: () => void;
  workspaceReturnRef: MutableRefObject<HTMLElement | null>;
  closeExecutionDetails?: () => void;
  inputRef: RefObject<ChatPromptInputHandle | null>;
}) {
  const attachReference = (reference: FileReference) => {
    if (reference.workspaceId !== workspaceId || reference.conversationId !== conversationId) return;
    if (fileReferences.length >= 8 || new TextEncoder().encode(promptWithReferences("", [...fileReferences, reference])).length > (24 << 10)) {
      setReferenceError({ render: (currentT) => currentT("chat.workspaceChatPage.theMaximumNumberOfReferencesIs8") });
      return;
    }
    setFileReferences((items) => [
      ...items.filter((item) => referenceLabel(item) !== referenceLabel(reference) || item.scope !== reference.scope),
      reference,
    ]);
    setReferenceError("");
    window.setTimeout(() => inputRef.current?.focus(), 0);
  };

  const revealFileReference = (reference: FileReference) => {
    if (reference.local) { setLocalPreview(reference); return; }
    if (platformResourcesBusy.includes(platformResourcesActiveId ?? "")) return;
    closePlatformStore();
    if (threadWorkspaceOpen) setThreadWorkspace(false);
    if (threadsPanelOpen) closeThreadPanel();
    setRevealReference({ ...reference, nonce: Date.now() });
    setFileScope(reference.scope);
    openWorkspace();
  };

  const revealFileReferenceRef = useRef(revealFileReference);
  revealFileReferenceRef.current = revealFileReference;

  const renderUserMessageText = useCallback((text: string) => {
    const stripped = stripScheduledPromptEnvelope(visibleAssistantMessage(text));
    return (
      <ChatFileMessage
        appearance="bubble"
        text={stripped.body}
        workspaceId={workspaceId}
        conversationId={conversationId}
        onReference={(reference) => revealFileReferenceRef.current(reference)}
      />
    );
  }, [workspaceId, conversationId]);

  const scopeKey = `${userId}:${conversationScopeRef.current}`;
  const openReplyFile = useOpenChatFile({
    workspaceId,
    conversationId,
    projectId,
    environment: executionEnvironment,
    scopeKey,
    rootPath,
    enabled: isAgentSession && cloudEnvironmentReady,
    onOpen: (reference, trigger) => {
      workspaceReturnRef.current = trigger;
      setRevealChanges(undefined);
      closeExecutionDetails?.();
      revealFileReference(reference);
    },
  });

  const resolveReplyImage = useResolveChatFile({
    workspaceId,
    conversationId,
    projectId,
    environment: executionEnvironment,
    scopeKey,
    rootPath,
    enabled: Boolean(isAgentSession && cloudEnvironmentReady && !isCompanionEnvironment),
  });

  const chatImagePreviewValue = useMemo(() => ({
    workspaceId,
    conversationId,
    enabled: Boolean(isAgentSession && cloudEnvironmentReady && workspaceId && conversationId),
    readFile: isCompanionEnvironment ? companionReadFile : undefined,
    resolveTarget: isCompanionEnvironment
      ? async (target: { path: string; startLine?: number; endLine?: number }) => ({ ...target, scope: "project" as const })
      : resolveReplyImage,
  }), [workspaceId, conversationId, isAgentSession, cloudEnvironmentReady, isCompanionEnvironment, companionReadFile, resolveReplyImage]);

  const attachLocalFile = (file?: File) =>
    attachLocalUTF8File({
      file,
      conversationScopeRef,
      workspaceId,
      conversationId,
      attachReference,
      setReferenceError,
    });

  return { attachReference, revealFileReference, renderUserMessageText, openReplyFile, chatImagePreviewValue, attachLocalFile };
}
