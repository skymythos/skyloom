import {
  useCallback,
  useRef,
  useSyncExternalStore,
  type Dispatch,
  type ReactNode,
  type SetStateAction,
} from "react";
import { ArrowRight, BookOpen, Code2, Rocket, Sparkles } from "lucide-react";
import type { ChatQuestionResponse } from "../../components/chat-native-interactions";
import type { ArtifactConfigurationBinding } from "../../components/environment-binding-select";
import type { ChatMessageReferenceDraftStore } from "../../components/use-chat-message-reference";
import {
  createChatTextDraftChannel,
  type ChatTextDraftChannel,
} from "../../components/workspace-chat-draft-provider";
import type { ChatProjectThread } from "../../api/chat-projects";
import type { AssistantMessageContext } from "../../lib/assistant-message-context";
import { chatDraftKey, transferChatDraft } from "../../lib/chat-draft-transfer";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import {
  controlChatQueue,
  getChatConversation,
  sendChatMessage as sendChatMessageRequest,
} from "../../lib/http-api";
import { HTTPClientError } from "../../lib/http-error";
import { fallbackTranslator, type Translator } from "../../lib/i18n";
import { formatTranslatedError } from "../../lib/i18n-errors";
import type { SerializedSendRequest } from "../../lib/local-chat-store/protocol";
import { createRequestId } from "../../lib/request-id";
import type {
  ChatActionProposal,
  ChatConversationDetail,
  ChatConversationMessage,
  ChatConversationTurn,
  ChatConversationType,
  ConversationFileScope,
  RoleAgentArtifactConfiguration,
} from "../../lib/types";

export type AssistantDraftStore = {
  drafts: Record<string, string>;
  setDrafts: Dispatch<SetStateAction<Record<string, string>>>;
} & Partial<ChatMessageReferenceDraftStore>;

export type AssistantCreationStageOneConfig = {
  title: string;
  subtitle?: string;
  composerHeader?: ReactNode;
  suggestions: string[];
  manualLabel: string;
  hideManualFooter?: boolean;
  onManualCreate: () => void;
};

export type EmbeddedAssistant = {
  workspaceId?: string;
  draftStore: AssistantDraftStore;
  params: URLSearchParams;
  onParamsChange: (params: URLSearchParams) => void;
  context?: AssistantMessageContext;
  onDetachContext?: () => void;
  draftScope?: string;
  initialRequest?: { id: string; text: string };
  onInitialRequestConsumed?: (id: string) => void;
  draftRequest?: { id: string; text: string };
  onDraftRequestConsumed?: (id: string) => void;
  creationStageOne?: AssistantCreationStageOneConfig;
  pageGuide?: ReactNode;
  surface?: "panel" | "page";
  emptyTitle?: string;
  emptyDescription?: string;
  composerHeader?: ReactNode;
  onInternalLinkClick?: (href: string) => boolean;
};

export const agentSuggestions = (t: Translator = fallbackTranslator) => [
  { label: t("chat.workspaceChatPage.iWantToWriteCodeFixA"), icon: Code2 },
  { label: t("chat.workspaceChatPage.letAIHelpMeCompleteADevelopment"), icon: Sparkles },
  { label: t("chat.workspaceChatPage.putAServiceOnline"), icon: Rocket },
  { label: t("chat.workspaceChatPage.checkTeamDocumentsAndSpecifications"), icon: BookOpen },
];

export const assistantSuggestions = (t: Translator = fallbackTranslator) => [
  { label: t("chat.workspaceChatPage.whatCanThisPageDo"), icon: Sparkles },
  { label: t("chat.workspaceChatPage.explainTheCurrentWorkspaceStatus"), icon: BookOpen },
  { label: t("chat.workspaceChatPage.whereShouldIStart"), icon: ArrowRight },
];

export function roleAgentDispatchErrorMessage(error: unknown, t: Translator = fallbackTranslator): string {
  const code = error && typeof error === "object" && "code" in error && typeof error.code === "string"
    ? error.code
    : "";
  const detail = formatTranslatedError(t, error, "chat.workspaceChatPage.dispatchRequestFailed");
  if (
    code === "role_agent.execution_binding_missing"
    || code === "role_agent.default_binding_missing"
    || code === "role_agent.execution_binding_required"
  ) {
    return t("chat.workspaceChatPage.pleaseConfigureTheModelInTheAgent", { value1: detail });
  }
  return detail;
}

export function chatModelErrorMessage(error: unknown, t: Translator = fallbackTranslator): string | undefined {
  const code = error && typeof error === "object" && "code" in error ? error.code : undefined;
  switch (code) {
    case "chat.sandbox_subscription_changed":
      return t("connectors.skybot.qwenSubscriptionChanged");
    case "chat.sandbox_subscription_unavailable":
      return t("connectors.skybot.qwenModelUnavailable");
    case "chat.local_cli_authorization_required":
      return t("environment.cloudOnly.description");
    case "chat.local_cli_approval_unsupported":
      return t("environment.cloudOnly.description");
    case "chat.local_cli_unavailable":
      return t("environment.cloudOnly.description");
    default:
      return undefined;
  }
}

export function sameRoleAgentArtifactConfiguration(
  actual: RoleAgentArtifactConfiguration | undefined,
  expected: ArtifactConfigurationBinding | undefined,
): boolean {
  if (!expected) return true;
  if (!actual || actual.environmentId !== expected.environmentId || actual.artifacts.length !== expected.artifacts.length) return false;
  const key = (item: { kind: string; id: string; version: string; templateVersion: string }) =>
    `${item.kind}\u0000${item.id}\u0000${item.version}\u0000${item.templateVersion}`;
  const expectedArtifacts = expected.artifacts.map(key).sort();
  return actual.artifacts.map(key).sort().every((item, index) => item === expectedArtifacts[index]);
}

export function waitForPreparationPoll(signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal.aborted) { reject(new DOMException("Preparation cancelled", "AbortError")); return; }
    const cancel = () => { window.clearTimeout(timer); reject(new DOMException("Preparation cancelled", "AbortError")); };
    const timer = window.setTimeout(() => { signal.removeEventListener("abort", cancel); resolve(); }, 1_500);
    signal.addEventListener("abort", cancel, { once: true });
  });
}

const noDraftSubscribe = () => () => undefined;

export function useScopedChatDraftChannel(
  workspaceId: string,
  projectId: string,
  conversationId: string,
  conversationType: ChatConversationType,
  providerChannel?: ChatTextDraftChannel,
  externalStore?: AssistantDraftStore,
  environmentScope = "cloud",
  newDraftRole?: string,
) {
  const draftKey = chatDraftKey(
    workspaceId,
    environmentScope,
    projectId,
    conversationId || (newDraftRole ? `new:${newDraftRole}` : ""),
    conversationType,
  );
  const localChannelRef = useRef<ChatTextDraftChannel | null>(null);
  if (!localChannelRef.current) localChannelRef.current = createChatTextDraftChannel();
  const activeChannel = externalStore ? undefined : (providerChannel ?? localChannelRef.current);
  const latestExternalDrafts = useRef(externalStore?.drafts);
  latestExternalDrafts.current = externalStore?.drafts;
  const externalStoreRef = useRef(externalStore);
  externalStoreRef.current = externalStore;

  const hasInputText = useSyncExternalStore(
    activeChannel?.subscribe ?? noDraftSubscribe,
    () => activeChannel
      ? Boolean(activeChannel.getValue(draftKey).trim())
      : Boolean((externalStore?.drafts[draftKey] ?? "").trim()),
  );
  const activeSetDrafts = activeChannel ? activeChannel.setDrafts : externalStore!.setDrafts;

  const getInput = useCallback(
    () => activeChannel ? activeChannel.getValue(draftKey) : (externalStoreRef.current?.drafts[draftKey] ?? ""),
    [activeChannel, draftKey],
  );
  const setInput = useCallback((value: string | ((current: string) => string)) => {
    activeSetDrafts((current) => {
      const previous = current[draftKey] ?? "";
      const next = typeof value === "function" ? value(previous) : value;
      if (next === previous) return current;
      if (next) return { ...current, [draftKey]: next };
      const withoutDraft = { ...current };
      delete withoutDraft[draftKey];
      return withoutDraft;
    });
  }, [draftKey, activeSetDrafts]);
  const moveDraft = useCallback((id: string, targetProjectId = projectId) => {
    activeSetDrafts(current => transferChatDraft(
      current, draftKey, chatDraftKey(workspaceId, environmentScope, targetProjectId, id, conversationType),
    ));
  }, [activeSetDrafts, conversationType, draftKey, environmentScope, projectId, workspaceId]);
  const restoreDraft = useCallback((key: string, text: string) => {
    const currentText = activeChannel ? activeChannel.getValue(key) : (latestExternalDrafts.current?.[key] ?? "");
    if (currentText.trim()) return;
    activeSetDrafts(previous => previous[key]?.trim() ? previous : { ...previous, [key]: text });
  }, [activeChannel, activeSetDrafts]);

  return {
    draftKey,
    draftChannel: activeChannel,
    externalInput: externalStore ? (externalStore.drafts[draftKey] ?? "") : undefined,
    hasInputText,
    getInput,
    setInput,
    moveDraft,
    restoreDraft,
  };
}

export function dispatchOutboxSendRequest(req: SerializedSendRequest): Promise<ChatConversationDetail> {
  return sendChatMessageRequest(
    req.workspaceId,
    req.text,
    req.conversationId,
    req.idempotencyKey,
    undefined,
    req.actionMode,
    req.conversationType,
    req.skillReferences,
    undefined,
    req.modelRef,
    req.retryTurnId,
    req.runtimeId,
    req.workMode,
    req.assistantFeature,
    req.projectId,
    req.environment,
    req.employeeId,
    req.thinking,
    req.mcpSelection,
    req.projectRole,
    req.referencedMessageId,
    req.modelSource,
  );
}

export function matchesThreadConversation(detail: ChatConversationDetail, thread: ChatProjectThread) {
  const value = detail.conversation;
  return value.id === thread.id && value.workspaceId === thread.workspaceId && value.projectId === thread.projectId
    && (thread.kind === "discussion"
      ? !value.threadId && value.projectRole !== "main"
      : value.threadId === thread.id && value.parentConversationId === thread.parentConversationId);
}

export async function resumePausedQueueWithRetry(
  targetWorkspaceId: string,
  targetConversationId: string,
  expectedQueueRevision: number,
  environment?: ExecutionEnvironment,
  excludeTurnId?: string,
) {
  try {
    return await controlChatQueue(
      { workspaceId: targetWorkspaceId, conversationId: targetConversationId, action: "resume", expectedQueueRevision },
      environment,
    );
  } catch (error) {
    if (!(error instanceof HTTPClientError) || error.status !== 409) return undefined;
    const latest = await getChatConversation(targetWorkspaceId, targetConversationId, environment).catch(() => undefined);
    if (!latest?.queue?.paused || latest.queue.editingTurnId) return latest;
    const hasOtherQueued = (latest.turns ?? []).some(turn => turn.id !== excludeTurnId && turn.status === "queued");
    if (hasOtherQueued) return latest;
    return controlChatQueue(
      { workspaceId: targetWorkspaceId, conversationId: targetConversationId, action: "resume", expectedQueueRevision: latest.queue.revision },
      environment,
    ).catch(() => undefined);
  }
}

export function firstName(value?: string, t: Translator = fallbackTranslator) {
  const normalized = value?.trim();
  return normalized ? normalized.split(/\s+/)[0] : t("chat.workspaceChatPage.developer");
}

export function actionLabel(action: NonNullable<ChatConversationMessage["action"]>, t: Translator = fallbackTranslator) {
  return action === "machine"
    ? t("chat.workspaceChatPage.viewDevelopmentMachine")
    : action === "knowledge"
      ? t("chat.workspaceChatPage.queryCorporateKnowledge")
      : action === "serverless"
        ? t("chat.workspaceChatPage.openAgentSession")
        : t("chat.workspaceChatPage.createAITasks");
}

export function hasActiveTurn(turns?: ChatConversationTurn[]) {
  return turns?.some((turn) => turn.status === "queued" || turn.status === "running") ?? false;
}

export function latestTurn(turns?: ChatConversationTurn[]) {
  return turns?.at(-1);
}

export function newChatIdempotencyKey() {
  return createRequestId();
}

export function questionResponseText(response: ChatQuestionResponse, t: Translator = fallbackTranslator) {
  if (response.action === "accept") return t("chat.workspaceChatPage.answer", { value1: response.answer ?? "" });
  return response.action === "decline"
    ? t("chat.workspaceChatPage.iRefuseToAnswerThisQuestion")
    : t("chat.workspaceChatPage.iCanceledThisQuestion");
}

export function candidateKey(
  conversationId: string,
  assetId: string,
  releaseVersion: string,
) {
  return `${conversationId}:${assetId}:${releaseVersion || "latest"}`;
}

export function proposalPayloadString(proposal: ChatActionProposal, key: string) {
  const value = proposal.payload[key];
  return typeof value === "string" ? value : "";
}

export function conversationFileScope(value: string | null, projectId: string): ConversationFileScope {
  if (value === "inputs" || value === "repositories" || value === "artifacts" || (value === "project" && projectId)) return value;
  return projectId ? "project" : "inputs";
}
