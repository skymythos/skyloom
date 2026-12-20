// @vitest-environment jsdom
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { WorkspaceChatDraftProvider, useWorkspaceChatDraftStore } from "./workspace-chat-draft-provider";
import { useChatMessageReference } from "./use-chat-message-reference";

const first = { conversationId: "conversation-a", messageId: "message-a", role: "assistant" as const, text: "方案 A", truncated: false };
const second = { ...first, messageId: "message-b", text: "方案 B" };
afterEach(cleanup);

describe("消息引用草稿作用域", () => {
  it("workspace、conversation和authoring scope分别保留引用", () => {
    const hook = renderHook(({ scope }) => useChatMessageReference(scope), { initialProps: { scope: "workspace-a/conversation-a" } });
    act(() => hook.result.current.setReference(first));
    hook.rerender({ scope: "workspace-b/conversation-a" });
    expect(hook.result.current.reference).toBeUndefined();
    act(() => hook.result.current.setReference(second));
    hook.rerender({ scope: "workspace-a/conversation-a" });
    expect(hook.result.current.reference).toBe(first);
    act(() => hook.result.current.setReference(undefined));
    expect(hook.result.current.reference).toBeUndefined();
    hook.rerender({ scope: "workspace-b/conversation-a" });
    expect(hook.result.current.reference).toBe(second);
  });
  it("旧请求成功只清理自己提交的引用，不能覆盖后来选择的来源", () => {
    const hook = renderHook(() => useChatMessageReference("scope"));
    act(() => hook.result.current.setReference(first));
    act(() => hook.result.current.setReference(second));
    act(() => hook.result.current.clearSubmitted("scope", first));
    expect(hook.result.current.reference).toBe(second);
    act(() => hook.result.current.clearSubmitted("scope", undefined));
    expect(hook.result.current.reference).toBe(second);
    act(() => hook.result.current.clearSubmitted("scope", second));
    expect(hook.result.current.reference).toBeUndefined();
  });
  it("Shell保存引用，切换后的旧响应清理原作用域而不清理当前引用", () => {
    const hook = renderHook(({ scope }) => useChatMessageReference(scope, useWorkspaceChatDraftStore()), { initialProps: { scope: "a" }, wrapper: WorkspaceChatDraftProvider });
    act(() => hook.result.current.setReference(first));
    hook.rerender({ scope: "b" });
    act(() => hook.result.current.setReference(second));
    act(() => hook.result.current.clearSubmitted("a", first));
    expect(hook.result.current.reference).toBe(second);
    hook.rerender({ scope: "a" });
    expect(hook.result.current.reference).toBeUndefined();
  });
});
