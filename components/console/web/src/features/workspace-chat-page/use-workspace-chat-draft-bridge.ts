import { useCallback, useRef, useState, type MutableRefObject } from "react";
import { useChatExecutionSource } from "../../components/chat-execution-details";
import type { ChatPromptInputHandle } from "../../components/chat-prompt-input";
import { useChatCapabilityDraft } from "../../components/use-chat-capability-draft";
import { useChatMessageReference } from "../../components/use-chat-message-reference";
import type { SidecarChatSource } from "../../components/sidecar-chat";
import type { FileReference } from "../../components/session-editor-state";
import { useI18n } from "../../components/use-i18n";
import type { useWorkspaceChatNonTextDraftStore, useWorkspaceChatTextDraftChannel, useChatDraftMetadata } from "../../components/workspace-chat-draft-provider";
import { chatDraftKey } from "../../lib/chat-draft-transfer";
import type { AgentActionMode, AgentWorkMode, ChatConversationType, ChatLocalDirectoryBinding, ChatMessageReference, ChatRepositoryBinding, ConversationFileScope, ModelRef } from "../../lib/types";
import type { ChatAgentMention } from "../../components/chat-prompt-input";
import type { ChatTeamSelection } from "../../components/chat-team-picker";
import type { ThinkingSelection, ComposerSelection } from "../../lib/composer-types";
import type { RoleWorkIntent } from "../../components/role-work-intent";

export interface WorkspaceChatRetryRequest {
  text: string;
  retryTurnId?: string;
  idempotencyKey: string;
  actionMode: AgentActionMode;
  workMode?: AgentWorkMode;
  modelRef?: ModelRef;
  thinking?: ThinkingSelection;
  mcpSelection?: ComposerSelection["mcpSelection"];
  rawText?: string;
  messageReference?: ChatMessageReference;
  messageReferenceScope?: string;
  draftKey?: string;
  fileReferences?: FileReference[];
  skills?: Array<{ capabilityId: string; releaseVersion: string }>;
  team?: ChatTeamSelection;
  scope?: string;
  repositories?: ChatRepositoryBinding[];
  localDirectories?: ChatLocalDirectoryBinding[];
  assistantContext?: EmbeddedAssistant["context"];
  mention?: ChatAgentMention;
}

export interface WorkspaceChatMentionRetry {
  instruction: string;
  mention: ChatAgentMention;
  idempotencyKey: string;
  scope: string;
  actionMode?: AgentActionMode;
  workIntent?: RoleWorkIntent;
  expectedRequirementRevision?: number;
  repositories?: ChatRepositoryBinding[];
  localDirectories?: ChatLocalDirectoryBinding[];
}
import type { SessionInspectorTab } from "../workspace-chat/agent-session-inspector";
import type { ChatFileEntry } from "../workspace-chat/workspace-chat-thread-shell";
import { conversationFileScope, useScopedChatDraftChannel, type EmbeddedAssistant } from "../workspace-chat/workspace-chat-helpers";

interface WorkspaceChatDraftBridgeInput {
  assistant?: EmbeddedAssistant;
  hasThreadChat: boolean;
  workspaceId: string;
  userId?: string;
  conversationId: string;
  projectId: string;
  requestedConversationType: ChatConversationType;
  executionEnvironmentScope: string;
  newDraftScope?: string;
  selectedEmployeeId?: string;
  metadataKey: string;
  workspaceScope: string;
  draftMetadata: ReturnType<typeof useChatDraftMetadata>;
  workspaceDraftStore: ReturnType<typeof useWorkspaceChatNonTextDraftStore>;
  workspaceTextDraftChannel: ReturnType<typeof useWorkspaceChatTextDraftChannel>;
  searchParams: URLSearchParams;
  inputRef: MutableRefObject<ChatPromptInputHandle | null>;
  forkTriggerRef: MutableRefObject<HTMLButtonElement | null>;
  fileTriggerRef: MutableRefObject<HTMLButtonElement | null>;
  workspaceReturnRef: MutableRefObject<HTMLElement | null>;
  justPreparedConversationRef: MutableRefObject<string>;
}

/**
 * Manages workspace panel visibility, draft channels, sidecar focus, agent candidate metadata, and execution source tracking.
 */
export function useWorkspaceChatDraftBridge(input: WorkspaceChatDraftBridgeInput) {
  const {
    assistant,
    hasThreadChat,
    workspaceId,
    userId,
    conversationId,
    projectId,
    requestedConversationType,
    executionEnvironmentScope,
    newDraftScope,
    selectedEmployeeId,
    metadataKey,
    workspaceScope,
    draftMetadata,
    workspaceDraftStore,
    workspaceTextDraftChannel,
    searchParams,
    inputRef,
    forkTriggerRef,
    fileTriggerRef,
    workspaceReturnRef,
    justPreparedConversationRef,
  } = input;

  const { t } = useI18n();
  const [inspector, setInspector] = useState<{ open: boolean; tab: Exclude<SessionInspectorTab, "files"> }>({ open: false, tab: "collaboration" });
  const { open: inspectorOpen, tab: inspectorTab } = inspector;
  const setInspectorOpen = (open: boolean) => setInspector((current) => ({ ...current, open }));
  const setInspectorTab = (tab: Exclude<SessionInspectorTab, "files">) => setInspector((current) => ({ ...current, tab }));

  const [fileReveal, setFileReveal] = useState<{ scope: string; reference?: FileReference & { nonce: number }; changes?: number }>();
  const revealReference = fileReveal?.scope === workspaceScope ? fileReveal.reference : undefined;
  const revealChanges = fileReveal?.scope === workspaceScope ? fileReveal.changes : undefined;
  const setRevealReference = (reference?: FileReference & { nonce: number }) =>
    setFileReveal((current) => ({ ...(current?.scope === workspaceScope ? current : { scope: workspaceScope }), reference }));
  const setRevealChanges = (update: number | undefined | ((current: number | undefined) => number)) =>
    setFileReveal((current) => {
      const scoped = current?.scope === workspaceScope ? current : { scope: workspaceScope };
      return { ...scoped, changes: typeof update === "function" ? update(scoped.changes) : update };
    });

  const [workspacePanel, setWorkspacePanel] = useState<{ scope: string; open: boolean; mounted: boolean; expandedFor?: string }>(() => {
    const open = searchParams.has("files") && (!searchParams.get("thread") || searchParams.get("thread") === conversationId);
    return { scope: workspaceScope, open, mounted: open };
  });
  if (workspacePanel.scope !== workspaceScope) setWorkspacePanel({ scope: workspaceScope, open: false, mounted: false });
  const workspaceScopeRef = useRef(workspaceScope);
  workspaceScopeRef.current = workspaceScope;
  const workspaceOpen = workspacePanel.scope === workspaceScope && workspacePanel.open;
  const workspaceMounted = workspacePanel.scope === workspaceScope && workspacePanel.mounted;
  const filesExpanded = workspaceOpen && workspacePanel.expandedFor === metadataKey;
  const dismissExecutionSourceRef = useRef<() => void>(() => {});
  const openWorkspace = () => {
    dismissExecutionSourceRef.current();
    setWorkspacePanel((current) =>
      current.scope === workspaceScope ? { ...current, open: true, mounted: true } : { scope: workspaceScope, open: true, mounted: true },
    );
  };
  const closeWorkspace = () => {
    const returnTarget = workspaceReturnRef.current;
    workspaceReturnRef.current = null;
    const closingScope = workspaceScope;
    setWorkspacePanel((current) =>
      current.scope === workspaceScope ? { ...current, open: false, expandedFor: undefined } : { scope: workspaceScope, open: false, mounted: false },
    );
    requestAnimationFrame(() => {
      if (workspaceScopeRef.current !== closingScope) return;
      const available = (target: HTMLElement | null) => target?.isConnected && !target.closest('[hidden], [inert], [aria-hidden="true"]');
      const target = available(returnTarget) ? returnTarget : fileTriggerRef.current;
      if (available(target)) target?.focus();
    });
  };

  const [sidecarSource, setSidecarSource] = useState<SidecarChatSource>();
  const sidecarTransferRef = useRef(false);
  const [sidecarTransferPending, setSidecarTransferPending] = useState(false);
  const activeSidecar = sidecarSource?.workspaceId === workspaceId && sidecarSource.conversationId === conversationId ? sidecarSource : undefined;
  const sidecarScope = useRef("");
  const closeSidecar = () => {
    setSidecarSource(undefined);
    requestAnimationFrame(() => (forkTriggerRef.current?.isConnected ? forkTriggerRef.current : inputRef.current)?.focus());
  };

  const newRuntimeScope = `${workspaceId}/${executionEnvironmentScope}/${projectId}/${newDraftScope ?? "main"}/${selectedEmployeeId ?? "root"}`;
  const [runtimeChoices, setRuntimeChoices] = useState<Record<string, string>>({});
  const moveModelSelectionRef = useRef<((id: string) => void) | undefined>(undefined);
  const {
    draftKey: inputDraftKey,
    draftChannel,
    externalInput,
    hasInputText,
    getInput,
    setInput,
    moveDraft: moveInputDraft,
    restoreDraft,
  } = useScopedChatDraftChannel(
    workspaceId,
    projectId,
    conversationId,
    requestedConversationType,
    assistant ? undefined : workspaceTextDraftChannel,
    assistant?.draftStore,
    `${executionEnvironmentScope}${assistant?.draftScope ? `/authoring:${assistant.draftScope}` : ""}`,
    newDraftScope,
  );
  const inputDraft = { key: inputDraftKey, restoreDraft };
  const capabilityDraftKey = `${userId ?? ""}\0${chatDraftKey(
    workspaceId,
    executionEnvironmentScope,
    projectId,
    conversationId || (newDraftScope ? `new:${newDraftScope}` : ""),
    requestedConversationType,
  )}`;
  const {
    skills: skillReferences,
    mcp: mcpSelection,
    setSkills: setSkillReferences,
    setMCP: setMCPSelection,
    restore: restoreCapabilityReferences,
    move: moveCapabilityDraft,
  } = useChatCapabilityDraft(capabilityDraftKey, assistant ? undefined : workspaceDraftStore);
  const moveDraft = (id: string, targetProjectId = projectId) => {
    const target = chatDraftKey(workspaceId, executionEnvironmentScope, targetProjectId, id, requestedConversationType);
    const sourceRuntimeKey = conversationId ? `conversation:${workspaceId}/${conversationId}` : newRuntimeScope;
    setRuntimeChoices((current) => {
      const picked = current[sourceRuntimeKey] ?? current[newRuntimeScope];
      return picked ? { ...current, [`conversation:${workspaceId}/${id}`]: picked } : current;
    });
    moveInputDraft(id, targetProjectId);
    draftMetadata.move(target);
    moveCapabilityDraft(`${userId ?? ""}\0${target}`);
    moveModelSelectionRef.current?.(id);
  };
  const messageDraft = useChatMessageReference(`${capabilityDraftKey}\0${assistant?.draftScope ?? ""}`, assistant?.draftStore ?? workspaceDraftStore);
  const [referenceFocus, setReferenceFocus] = useState<{ scope: string; messageId: string }>();

  const agentCandidate =
    draftMetadata.metadata.agentCandidate ??
    (searchParams.get("agentCandidate")
      ? {
          assetId: searchParams.get("agentCandidate")!,
          releaseVersion: searchParams.get("agentVersion") || undefined,
          displayName: searchParams.get("agentName") || undefined,
        }
      : undefined);
  const agentCandidateId = agentCandidate?.assetId ?? "";
  const agentCandidateVersion = agentCandidate?.releaseVersion ?? "";
  const agentCandidateName = agentCandidate?.displayName ?? t("chat.workspaceChatPage.roleAgent");
  const clearAgentCandidate = () => draftMetadata.update((current) => ({ ...current, agentCandidate: undefined }));

  const [fileScopeChoice, setFileScopeChoice] = useState<{ key: string; value?: ConversationFileScope }>(() => ({
    key: workspaceScope,
    value: searchParams.has("files") ? conversationFileScope(searchParams.get("files"), hasThreadChat ? "" : projectId) : undefined,
  }));
  const fileScope = fileScopeChoice.key === workspaceScope ? fileScopeChoice.value : undefined;
  const setFileScope = (value: ConversationFileScope) => setFileScopeChoice({ key: workspaceScope, value });
  const [fileEntry, setFileEntry] = useState<ChatFileEntry>();
  const handledFileEntry = useRef<number | undefined>(undefined);
  const [chatStream, setChatStream] = useState<{ scope: string; connected: boolean }>();
  const chatStreamScope = `${workspaceId}/${executionEnvironmentScope}/${conversationId}`;
  const rawAssistantRuntimeScope = JSON.stringify([
    workspaceId,
    executionEnvironmentScope,
    projectId,
    conversationId,
    newDraftScope,
    requestedConversationType,
    assistant?.draftScope,
  ]);
  const promotedConversationRef = useRef<{ sourceId: string; targetId: string; runtimeScope: string } | undefined>(undefined);
  if (
    promotedConversationRef.current &&
    conversationId !== promotedConversationRef.current.sourceId &&
    conversationId !== promotedConversationRef.current.targetId
  ) {
    promotedConversationRef.current = undefined;
  }
  if (justPreparedConversationRef.current && conversationId && justPreparedConversationRef.current !== conversationId) {
    justPreparedConversationRef.current = "";
  }
  const assistantRuntimeScope =
    conversationId && promotedConversationRef.current?.targetId === conversationId ? promotedConversationRef.current.runtimeScope : rawAssistantRuntimeScope;
  const executionDetailSource = `${userId ?? ""}:${assistantRuntimeScope}`;
  const executionDetails = useChatExecutionSource(executionDetailSource);
  dismissExecutionSourceRef.current = () => {
    if (executionDetails?.selection) {
      executionDetails.dismissSource(executionDetails.selection.sourceKey);
    }
  };
  const conversationPaneRef = useRef<HTMLDivElement>(null);
  const locateConversationMessageImplRef = useRef<(id: string) => void>(() => {});
  const locateConversationMessage = useCallback((id: string) => {
    locateConversationMessageImplRef.current(id);
  }, []);

  return {
    inspectorOpen, inspectorTab, setInspector, setInspectorOpen, setInspectorTab,
    revealReference, revealChanges, setRevealReference, setRevealChanges,
    workspacePanel, setWorkspacePanel, workspaceOpen, workspaceMounted, filesExpanded,
    openWorkspace, closeWorkspace,
    sidecarSource, setSidecarSource, sidecarTransferRef, sidecarTransferPending, setSidecarTransferPending,
    activeSidecar, sidecarScope, closeSidecar,
    newRuntimeScope, runtimeChoices, setRuntimeChoices, moveModelSelectionRef,
    inputDraftKey, draftChannel, externalInput, hasInputText, getInput, setInput,
    inputDraft, skillReferences, mcpSelection, setSkillReferences, setMCPSelection,
    restoreCapabilityReferences, moveDraft, messageDraft, referenceFocus, setReferenceFocus,
    agentCandidateId, agentCandidateVersion, agentCandidateName, clearAgentCandidate,
    fileScope, setFileScopeChoice, setFileScope, fileEntry, setFileEntry, handledFileEntry,
    chatStream, setChatStream, chatStreamScope, rawAssistantRuntimeScope, promotedConversationRef,
    assistantRuntimeScope, executionDetailSource, executionDetails,
    conversationPaneRef, locateConversationMessageImplRef, locateConversationMessage,
  };
}
