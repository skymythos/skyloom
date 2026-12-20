// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PropsWithChildren } from "react";
import { useCallback, useRef, useState } from "react";
import { ConsoleStateProvider } from "../../components/console-state-provider";
import { WorkspaceChatDraftProvider, useChatDraftMetadata, useWorkspaceChatDraftStore } from "../../components/workspace-chat-draft-provider";
import type { ChatAgentMention } from "../../components/chat-prompt-input";
import type { AgentWorkMode } from "../../lib/types";
import { useWorkspaceChatLifecycle } from "./use-workspace-chat-lifecycle";

const mentionA: ChatAgentMention = {
  employeeId: "emp-1",
  agentAssetId: "asset-1",
  releaseVersion: "1.0.0",
  displayName: "氛围组员工",
  description: "协作",
  scope: "已雇佣",
};

function Wrapper({ userId = "user-1", children }: PropsWithChildren<{ userId?: string }>) {
  const [client] = useState(() => new QueryClient({ defaultOptions: { queries: { retry: false } } }));
  return (
    <QueryClientProvider client={client}>
      <ConsoleStateProvider userId={userId} workspaceId="ws-1">
        <WorkspaceChatDraftProvider>{children}</WorkspaceChatDraftProvider>
      </ConsoleStateProvider>
    </QueryClientProvider>
  );
}

function useStickyProbe(userId: string, conversationId: string) {
  const store = useWorkspaceChatDraftStore();
  const draftMetadata = useChatDraftMetadata(`ws-1/cloud/chat/${conversationId}`, store);
  const selectedMention = draftMetadata.metadata.mention;
  const setSelectedMention = useCallback(
    (mention?: ChatAgentMention) => draftMetadata.update((current) => ({ ...current, mention })),
    [draftMetadata.update],
  );
  const [workMode, setWorkMode] = useState<AgentWorkMode>("default");
  const noop = useCallback(() => {}, []);
  const noopAsync = useCallback(async () => undefined, []);
  const abortRef = useRef<AbortController | undefined>(undefined);
  const strRef = useRef("");
  const boolRef = useRef(true);
  const falseRef = useRef(false);
  const workModeRef = useRef<AgentWorkMode>("default");
  const inputRef = useRef(null);
  const focusRef = useRef<HTMLElement | null>(null);
  const actionRef = useRef({ send: () => undefined, getInput: () => "" });
  const unknownRef = useRef<unknown>(null);
  const mapRef = useRef(new Map<string, string>());

  useWorkspaceChatLifecycle({
    userId,
    workspaceId: "ws-1",
    executionEnvironmentScope: "cloud",
    projectId: "",
    conversationId,
    newDraftScope: null,
    hasThreadChat: false,
    isAgentSession: true,
    cloudEnvironmentKind: "cloud",
    cloudEnvironmentReady: true,
    cloudChatAccessible: true,
    environmentBlocked: false,
    environmentRechecking: false,
    conversationConfirmed: true,
    conversationQueryError: false,
    conversationNotFound: false,
    refetchConversation: noopAsync,
    hasRunningOrQueuedTurn: false,
    hasActiveCollaboration: false,
    hasScheduledUserMessage: false,
    messagesLength: 2,
    workflowTaskKey: "",
    selectedMention,
    setSelectedMention,
    setMentionWorkIntent: noop,
    mountedRef: boolRef,
    preparationAbortRef: abortRef,
    justPreparedConversationRef: strRef,
    preparationVerifiedReady: true,
    sidecarScopeRef: strRef,
    setSidecarSource: noop,
    attachmentScopeRef: strRef,
    preparedContextTransitionRef: strRef,
    conversationScopeRef: strRef,
    setFileReferences: noop,
    setTeamSelection: noop,
    preparedTeamRef: unknownRef,
    setLocalPreview: noop,
    setRevealReference: noop,
    workMode,
    recoveredWorkMode: "default",
    workModeScope: "ws-1/conv-1",
    planningModeSupported: true,
    workModeScopeRef: strRef,
    workModeDirtyRef: falseRef,
    workModeValueRef: workModeRef,
    setWorkMode,
    promptSetupPending: false,
    isPromptEntry: false,
    inputRef,
    pendingEntryFocusRef: falseRef,
    pendingRepositoryReturnFocusRef: falseRef,
    projectSettingsTab: undefined,
    conversationSetupActive: false,
    repositoryFocusRef: focusRef,
    setLiveScheduleProposalIds: noop,
    questionResponseRetryRef: unknownRef,
    structuredQuestionRetryRef: mapRef,
    retryRequestRef: unknownRef,
    resetSendMessage: noop,
    setInput: noop,
    composerActionRefs: actionRef,
    setPendingUploadSend: noop,
    pendingUploadCount: 0,
    blockedUploadCount: 0,
    setReferenceError: noop,
  });

  return { selectedMention, setSelectedMention };
}

describe("SkyBot 会话内持续直聊锁定态持久化", () => {
  beforeEach(() => {
    window.sessionStorage.clear();
  });
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    window.sessionStorage.clear();
  });

  it("页面卸载重建后自动恢复该会话的持续直聊对象，手动退出后彻底清除，且不同用户隔离", async () => {
    const first = renderHook(() => useStickyProbe("user-1", "conv-1"), {
      wrapper: ({ children }) => <Wrapper userId="user-1">{children}</Wrapper>,
    });

    act(() => first.result.current.setSelectedMention(mentionA));
    await waitFor(() => {
      expect(window.sessionStorage.getItem("skymythos:sticky-mention:user-1:ws-1:conv-1")).toContain("氛围组员工");
    });

    first.unmount();

    const reloaded = renderHook(() => useStickyProbe("user-1", "conv-1"), {
      wrapper: ({ children }) => <Wrapper userId="user-1">{children}</Wrapper>,
    });
    await waitFor(() => {
      expect(reloaded.result.current.selectedMention).toEqual(mentionA);
    });

    const otherUser = renderHook(() => useStickyProbe("user-2", "conv-1"), {
      wrapper: ({ children }) => <Wrapper userId="user-2">{children}</Wrapper>,
    });
    expect(otherUser.result.current.selectedMention).toBeUndefined();

    act(() => reloaded.result.current.setSelectedMention(undefined));
    await waitFor(() => {
      expect(window.sessionStorage.getItem("skymythos:sticky-mention:user-1:ws-1:conv-1")).toBeNull();
    });
  });
});
