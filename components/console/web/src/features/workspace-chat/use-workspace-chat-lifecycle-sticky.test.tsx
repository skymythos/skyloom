// @vitest-environment jsdom
import { renderHook, act } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { deriveDirectRoleMention, useStickyMentionPersistence } from "./use-workspace-chat-lifecycle";
import type { ChatAgentMention } from "../../components/chat-prompt-input";
import type { ChatConversationMessage, RoleAgentSession } from "../../lib/types";

const sampleMention: ChatAgentMention = {
  agentAssetId: "agent-weather",
  releaseVersion: "1.0.0",
  displayName: "天气助手",
  description: "",
  scope: "",
  sessionId: "rs-1",
};

const sampleSession: RoleAgentSession = {
  id: "rs-1",
  recommendationId: "rec-1",
  conversationId: "conv-1",
  workspaceId: "ws-1",
  userId: "user-1",
  status: "ready",
  revision: 1,
  createdAt: "2026-12-20T00:00:00Z",
  updatedAt: "2026-12-20T00:00:00Z",
  agent: {
    workspaceId: "ws-1",
    assetId: "agent-weather",
    assetName: "weather",
    displayName: "天气助手",
    releaseId: "rel-1",
    releaseVersion: "1.0.0",
    releaseDigest: "sha256:abc",
    interfaceUrl: "",
    protocolBinding: "",
    protocolVersion: "",
    streaming: false,
    securitySchemes: [],
  },
};

function userMsg(id: string, sessionId?: string): ChatConversationMessage {
  return {
    id,
    conversationId: "conv-1",
    role: "user",
    text: "hi",
    createdAt: "2026-12-20T00:00:00Z",
    ...(sessionId
      ? {
          recipient: {
            kind: "role_agent",
            agentAssetId: "agent-weather",
            sessionId,
            displayName: "天气助手",
          },
        }
      : {}),
  };
}

describe("sticky mention persistence and direct-role recovery", () => {
  beforeEach(() => {
    window.sessionStorage.clear();
  });

  it("clears __draft__ when promoted to a real conversation and when returning to draft", () => {
    const setSelectedMention = vi.fn();
    const { rerender } = renderHook(
      (props: { conversationId: string; selectedMention?: ChatAgentMention }) =>
        useStickyMentionPersistence({
          enabled: true,
          userId: "user-1",
          workspaceId: "ws-1",
          conversationId: props.conversationId,
          selectedMention: props.selectedMention,
          setSelectedMention,
        }),
      { initialProps: { conversationId: "", selectedMention: sampleMention as ChatAgentMention | undefined } },
    );

    const draftKey = "skymythos:sticky-mention:user-1:ws-1:__draft__";
    const convKey = "skymythos:sticky-mention:user-1:ws-1:conv-1";
    expect(window.sessionStorage.getItem(draftKey)).toContain("天气助手");

    rerender({ conversationId: "conv-1", selectedMention: sampleMention });
    expect(window.sessionStorage.getItem(draftKey)).toBeNull();
    expect(window.sessionStorage.getItem(convKey)).toContain("天气助手");

    rerender({ conversationId: "", selectedMention: undefined });
    expect(window.sessionStorage.getItem(draftKey)).toBeNull();
    expect(setSelectedMention).not.toHaveBeenCalled();
  });

  it("restores direct-role conversations including mixed threads and respects manual clear sentinel", () => {
    expect(deriveDirectRoleMention([userMsg("m1", "rs-1")], [sampleSession])?.displayName).toBe("天气助手");
    expect(deriveDirectRoleMention([userMsg("m1"), userMsg("m2", "rs-1")], [sampleSession])?.displayName).toBe("天气助手");
    expect(deriveDirectRoleMention([userMsg("m1", "rs-1"), userMsg("m2")], [sampleSession])).toBeUndefined();
    expect(deriveDirectRoleMention([], [sampleSession], { kind: "role_agent", agentAssetId: "agent-weather", sessionId: "rs-1", displayName: "天气助手" })?.displayName).toBe("天气助手");

    const setSelectedMention = vi.fn();
    const convKey = "skymythos:sticky-mention:user-1:ws-1:conv-1";
    const { rerender } = renderHook(
      (props: { selectedMention?: ChatAgentMention }) =>
        useStickyMentionPersistence({
          enabled: true,
          userId: "user-1",
          workspaceId: "ws-1",
          conversationId: "conv-1",
          selectedMention: props.selectedMention,
          setSelectedMention,
          messages: [userMsg("m1", "rs-1")],
          roleAgentSessions: [sampleSession],
        }),
      { initialProps: { selectedMention: undefined as ChatAgentMention | undefined } },
    );

    expect(setSelectedMention).toHaveBeenCalledWith(expect.objectContaining({ sessionId: "rs-1", displayName: "天气助手" }));

    act(() => {
      rerender({ selectedMention: sampleMention });
    });
    setSelectedMention.mockClear();
    act(() => {
      rerender({ selectedMention: undefined });
    });
    expect(window.sessionStorage.getItem(convKey)).toBe("__cleared__");
    expect(setSelectedMention).not.toHaveBeenCalled();
  });
});
