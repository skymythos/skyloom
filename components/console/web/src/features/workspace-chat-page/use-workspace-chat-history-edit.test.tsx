// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import * as api from "../../lib/http-api";
import { withAssistantMessageContext } from "../../lib/assistant-message-context";
import type { ChatConversationDetail, ChatConversationMessage } from "../../lib/types";
import { useWorkspaceChatHistoryEdit } from "./use-workspace-chat-history-edit";

vi.mock("../../lib/http-api", () => ({
  dispatchRoleAgent: vi.fn(),
  forkChatConversation: vi.fn(),
}));

let queryClient: QueryClient;

beforeEach(() => {
  vi.resetAllMocks();
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
});

afterEach(() => {
  cleanup();
  queryClient.clear();
});

const wrapper = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
);

function makeMessage(patch: Partial<ChatConversationMessage>): ChatConversationMessage {
  return {
    id: "m-1",
    conversationId: "conv-1",
    role: "user",
    text: "原消息",
    createdAt: "2026-12-01T00:00:00Z",
    ...patch,
  };
}

function baseProps(overrides: Partial<Parameters<typeof useWorkspaceChatHistoryEdit>[0]> = {}): Parameters<typeof useWorkspaceChatHistoryEdit>[0] {
  return {
    workspaceId: "ws-1",
    conversationId: "conv-1",
    executionEnvironment: { kind: "cloud" },
    executionEnvironmentScope: "cloud",
    isAgentSession: true,
    projectMainSelected: false,
    isThreadChat: false,
    threadReadOnly: false,
    submittingMessage: false,
    activeTurn: undefined,
    cancelTurnPending: false,
    cleanContextPending: false,
    historyViewingPast: false,
    historyEventsIncomplete: false,
    recoverableMessageId: undefined,
    allMessages: [],
    streamItems: [],
    turnForMessage: new Map(),
    acpTurnByID: new Map(),
    conversationScopeRef: { current: "ws-1:conv-1" },
    searchParams: new URLSearchParams("mode=agent&conversation=conv-1"),
    setSearchParams: vi.fn(),
    actionMode: "smart_approval",
    workMode: "default",
    runtimeId: "rt-1",
    requestedModel: undefined,
    nativeSelectedThinking: undefined,
    assistantContext: undefined,
    inputRef: { current: null },
    quoteSetReference: vi.fn(),
    setReferenceFocus: vi.fn(),
    setReferenceError: vi.fn(),
    editingHistoryMessage: null,
    setEditingHistoryMessage: vi.fn(),
    locateConversationMessage: vi.fn(),
    verifyThreadConversation: (detail) => detail,
    sendChatMessage: vi.fn(),
    ...overrides,
  };
}

describe("useWorkspaceChatHistoryEdit", () => {
  it("disables history editing in threadChat mode and never forks conversation", async () => {
    const userMsg = makeMessage({ id: "m-u1" });
    const sendChatMessage = vi.fn();
    const { result } = renderHook(
      () => useWorkspaceChatHistoryEdit(baseProps({ isThreadChat: true, sendChatMessage })),
      { wrapper },
    );

    expect(result.current.canEditHistoryMessage(userMsg)).toBe(false);

    await act(async () => {
      await result.current.submitEditedHistoryMessage.mutateAsync({
        message: userMsg,
        editedText: "改写内容",
        scope: "ws-1:conv-1",
      });
    });

    expect(api.forkChatConversation).not.toHaveBeenCalled();
    expect(sendChatMessage).not.toHaveBeenCalled();
  });

  it("preserves original messageReference by remapping referenced message into forked conversation", async () => {
    const firstUser = makeMessage({ id: "m-u1", role: "user", text: "第一问" });
    const firstReply = makeMessage({ id: "m-a1", role: "assistant", text: "第一答" });
    const editedUser = makeMessage({
      id: "m-u2",
      role: "user",
      text: "第二问",
      messageReference: {
        conversationId: "conv-1",
        messageId: "m-a1",
        role: "assistant",
        text: "第一答",
        createdAt: "2026-12-01T00:00:05Z",
        truncated: false,
      },
    });
    const forkedDetail: ChatConversationDetail = {
      conversation: {
        id: "conv-fork-1",
        userId: "u-1",
        workspaceId: "ws-1",
        type: "agent_session",
        title: "会话",
        createdAt: "2026-12-01T00:01:00Z",
        updatedAt: "2026-12-01T00:01:00Z",
      },
      messages: [
        makeMessage({ id: "conv-fork-1-0", conversationId: "conv-fork-1", role: "user", text: "第一问" }),
        makeMessage({ id: "conv-fork-1-1", conversationId: "conv-fork-1", role: "assistant", text: "第一答" }),
      ],
    };
    const sendChatMessage = vi.fn().mockResolvedValue({
      ...forkedDetail,
      messages: [
        ...forkedDetail.messages,
        makeMessage({ id: "conv-fork-1-2", conversationId: "conv-fork-1", role: "user", text: "改写第二问" }),
      ],
    });
    vi.mocked(api.forkChatConversation).mockResolvedValue(forkedDetail);

    const { result } = renderHook(
      () => useWorkspaceChatHistoryEdit(baseProps({
        allMessages: [firstUser, firstReply, editedUser],
        sendChatMessage,
      })),
      { wrapper },
    );

    expect(result.current.canEditHistoryMessage(editedUser)).toBe(true);

    await act(async () => {
      await result.current.submitEditedHistoryMessage.mutateAsync({
        message: editedUser,
        editedText: "改写第二问",
        scope: "ws-1:conv-1",
      });
    });

    await waitFor(() => expect(sendChatMessage).toHaveBeenCalledTimes(1));
    const call = sendChatMessage.mock.calls[0]!;
    expect(call[1]).toBe("改写第二问");
    expect(call[2]).toBe("conv-fork-1");
    expect(call[20]).toBe("conv-fork-1-1");
  });

  it("preserves recipient on @employee messages and dispatches role agent after fork", async () => {
    const editedUser = makeMessage({
      id: "m-u1",
      role: "user",
      text: "@安全审查 请检查鉴权",
      recipient: {
        kind: "role_agent",
        agentAssetId: "agent-sec",
        sessionId: "member-s1",
        displayName: "安全审查",
      },
    });
    const forkedDetail: ChatConversationDetail = {
      conversation: {
        id: "conv-fork-role",
        userId: "u-1",
        workspaceId: "ws-1",
        type: "agent_session",
        title: "会话",
        createdAt: "2026-12-01T00:01:00Z",
        updatedAt: "2026-12-01T00:01:00Z",
      },
      messages: [],
    };
    const sendChatMessage = vi.fn();
    vi.mocked(api.forkChatConversation).mockResolvedValue(forkedDetail);
    vi.mocked(api.dispatchRoleAgent).mockResolvedValue({
      session: {
        id: "member-s-fork",
        conversationId: "conv-fork-role",
        agent: { assetId: "agent-sec", releaseVersion: "1.2.0", displayName: "安全审查", executionKind: "managed_role" },
        status: "active",
      } as never,
      invocation: { invocationId: "inv-1", sessionId: "member-s-fork", status: "queued" },
      acceptance: {
        message: makeMessage({ id: "m-fork-dispatch", conversationId: "conv-fork-role", text: "@安全审查 请检查权限与鉴权", recipient: editedUser.recipient }),
        turn: {
          id: "turn-fork-1",
          conversationId: "conv-fork-role",
          workspaceId: "ws-1",
          userId: "u-1",
          messageId: "m-fork-dispatch",
          personalMemorySnapshotId: "snap-1",
          personalMemorySnapshotSha256: "sha-1",
          requestSha256: "req-1",
          status: "running",
          revision: 1,
          nextEventSequence: 1,
          createdAt: "2026-12-01T00:01:05Z",
          updatedAt: "2026-12-01T00:01:05Z",
        },
        events: [],
      },
    });
    const setEditingHistoryMessage = vi.fn();
    const { result } = renderHook(
      () => useWorkspaceChatHistoryEdit(baseProps({
        allMessages: [editedUser],
        roleAgentSessions: [{
          id: "member-s1",
          conversationId: "conv-1",
          agent: { assetId: "agent-sec", releaseVersion: "1.2.0", displayName: "安全审查", executionKind: "managed_role" },
          status: "active",
        } as never],
        setEditingHistoryMessage,
        sendChatMessage,
      })),
      { wrapper },
    );

    act(() => {
      result.current.startEditHistoryMessage(editedUser);
    });
    expect(setEditingHistoryMessage).toHaveBeenCalledWith(expect.objectContaining({
      id: "m-u1",
      recipient: editedUser.recipient,
    }));

    await act(async () => {
      await result.current.submitEditedHistoryMessage.mutateAsync({
        message: editedUser,
        editedText: "@安全审查 请检查权限与鉴权",
        recipient: editedUser.recipient,
        scope: "ws-1:conv-1",
      });
    });

    await waitFor(() => expect(api.dispatchRoleAgent).toHaveBeenCalledTimes(1));
    expect(api.dispatchRoleAgent).toHaveBeenCalledWith(expect.objectContaining({
      workspaceId: "ws-1",
      conversationId: "conv-fork-role",
      agentAssetId: "agent-sec",
      releaseVersion: "1.2.0",
      instruction: "@安全审查 请检查权限与鉴权",
    }));
    expect(sendChatMessage).not.toHaveBeenCalled();
  });

  it("preserves selectedEmployeeId and assistant context envelope when editing SkyBot messages", async () => {
    const editedUser = makeMessage({
      id: "m-u-emp",
      text: withAssistantMessageContext("帮我创建一个技能", {
        title: "Skills",
        feature: "marketplace",
        page: {
          pageId: "marketplace",
          title: "Skills",
          description: "Skills catalog",
          feature: "marketplace",
          help: [],
          suggestions: [],
          resources: [],
          links: [],
          view: {},
        },
      }),
    });
    const forked: ChatConversationDetail = {
      conversation: {
        id: "conv-fork-emp",
        workspaceId: "ws-1",
        userId: "u-1",
        type: "agent_session",
        title: "分支会话",
        createdAt: "2026-12-01T00:01:00Z",
        updatedAt: "2026-12-01T00:01:00Z",
      },
      messages: [],
      turns: [],
      events: [],
    };
    const sendChatMessage = vi.fn().mockResolvedValue(forked);
    vi.mocked(api.forkChatConversation).mockResolvedValue(forked);
    const { result } = renderHook(
      () => useWorkspaceChatHistoryEdit(baseProps({
        allMessages: [editedUser],
        selectedEmployeeId: "emp-123",
        sendChatMessage,
      })),
      { wrapper },
    );

    await act(async () => {
      await result.current.submitEditedHistoryMessage.mutateAsync({
        message: editedUser,
        editedText: "帮我创建一个只读技能",
        scope: "ws-1:conv-1",
      });
    });

    await waitFor(() => expect(sendChatMessage).toHaveBeenCalledTimes(1));
    const args = sendChatMessage.mock.calls[0];
    expect(args[1]).toContain("fusion-assistant-page-context");
    expect(args[1]).toContain("帮我创建一个只读技能");
    expect(args[16]).toBe("emp-123");
  });
});
