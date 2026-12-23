// @vitest-environment jsdom
import { act, cleanup, renderHook } from "@testing-library/react";
import { type PropsWithChildren } from "react";
import { afterEach, expect, it } from "vitest";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { WorkspaceChatDraftProvider, useWorkspaceChatDraftStore } from "./workspace-chat-draft-provider";

afterEach(cleanup);

it("问题答案与正文分别保存，会话切换恢复且访问失效后清理并拒绝迟到写入", () => {
  const scope = new ClientDraftScope("user-a", "workspace-a");
  const wrapper = ({ children }: PropsWithChildren) => <ClientDraftScopeContext.Provider value={scope}>
    <WorkspaceChatDraftProvider>{children}</WorkspaceChatDraftProvider>
  </ClientDraftScopeContext.Provider>;
  const hook = renderHook(() => useWorkspaceChatDraftStore()!, { wrapper });
  act(() => {
    hook.result.current.setDrafts(() => ({ "chat-a": "尚未发送的正文" }));
    hook.result.current.setQuestionDrafts(() => ({ "chat-a/q": { plan: "small" }, "chat-b/q": { plan: "full" } }));
  });
  hook.rerender();
  expect(hook.result.current.questionDrafts["chat-a/q"]).toEqual({ plan: "small" });
  expect(hook.result.current.questionDrafts["chat-b/q"]).toEqual({ plan: "full" });
  expect(hook.result.current.drafts["chat-a"]).toBe("尚未发送的正文");
  const staleWrite = hook.result.current.setQuestionDrafts;
  act(() => scope.clear());
  expect(hook.result.current.questionDrafts).toEqual({});
  act(() => staleWrite(() => ({ "chat-a/q": { plan: "stale" } })));
  expect(hook.result.current.questionDrafts).toEqual({});
});
