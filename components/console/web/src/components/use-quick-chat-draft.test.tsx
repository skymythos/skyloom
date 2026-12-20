// @vitest-environment jsdom
import { renderHook, act, cleanup } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { WorkspaceChatDraftProvider } from "./workspace-chat-draft-provider";
import { useQuickChatDraft } from "./use-quick-chat-draft";
afterEach(cleanup);
const repositories = [{ id: "one", connectorId: "github", repository: "https://github.com/fixture/one.git", directoryName: "custom-name" }];
it("Quick Chat 仓库草稿在离开后保留，新建和身份环境切换隔离", () => {
  const { result, rerender } = renderHook(({ user, workspace, environment, draft }) => useQuickChatDraft(user, workspace, environment, draft), {
    initialProps: { user: "u", workspace: "w", environment: "cloud", draft: "first" as string | null }, wrapper: WorkspaceChatDraftProvider,
  });
  act(() => result.current.setRepositories(repositories));
  rerender({ user: "u", workspace: "w", environment: "cloud", draft: null });
  expect(result.current.draftId).toBe("first");
  expect(result.current.repositories).toEqual(repositories);
  rerender({ user: "other", workspace: "w", environment: "cloud", draft: null });
  expect(result.current.repositories).toEqual([]);
  rerender({ user: "u", workspace: "other", environment: "cloud", draft: null });
  expect(result.current.repositories).toEqual([]);
  rerender({ user: "u", workspace: "w", environment: "machine:other", draft: null });
  expect(result.current.repositories).toEqual([]);
  rerender({ user: "u", workspace: "w", environment: "cloud", draft: null });
  expect(result.current.repositories).toEqual(repositories);
  rerender({ user: "u", workspace: "w", environment: "cloud", draft: "second" });
  expect(result.current.repositories).toEqual([]);
});
