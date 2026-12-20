// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { getChatConversationPreparation, type ChatConversationPreparation } from "../api/chat-conversation-preparation";
import { useConversationPreparation } from "./session-preparation";

vi.mock("../api/chat-conversation-preparation", () => ({ getChatConversationPreparation: vi.fn() }));
const scope = { userId: "user", workspaceId: "workspace", conversationId: "conversation", environmentKey: "cloud", enabled: true };
const ready: ChatConversationPreparation = { state: "ready", resources: [
  { id: "environment", kind: "environment", name: "environment", state: "ready" },
  { id: "workspace", kind: "workspace", name: "workspace", state: "ready" },
] };
const preparing: ChatConversationPreparation = { state: "preparing", resources: [ready.resources[0], { ...ready.resources[1], state: "running" }] };
const failed: ChatConversationPreparation = { state: "failed", resources: [ready.resources[0], { ...ready.resources[1], state: "failed" }] };
type Scope = Parameters<typeof useConversationPreparation>[0];
function mount(initial: ChatConversationPreparation) {
  vi.mocked(getChatConversationPreparation).mockResolvedValue(initial);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return renderHook((input: Scope) => useConversationPreparation(input), {
    initialProps: scope,
    wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
  });
}
async function refresh(hook: ReturnType<typeof mount>, state: ChatConversationPreparation["state"]) {
  await act(async () => { await hook.result.current.refetch(); });
  await waitFor(() => {
    expect(hook.result.current.isSuccess).toBe(true);
    expect(hook.result.current.data?.state).toBe(state);
    expect(hook.result.current.isFetching).toBe(false);
  });
}
beforeEach(() => vi.resetAllMocks());
afterEach(cleanup);

it("首次准备不开放草稿；同一会话确认就绪后重复准备只保留草稿，不授予执行许可", async () => {
  const hook = mount(preparing);
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true));
  expect(hook.result.current.rechecking).toBe(false);
  expect(hook.result.current.readyForDisplay).toBe(false);
  vi.mocked(getChatConversationPreparation).mockResolvedValue(ready);
  await refresh(hook, "ready");
  expect(hook.result.current.verifiedReady).toBe(true);
  vi.mocked(getChatConversationPreparation).mockResolvedValue(preparing);
  for (let repeat = 0; repeat < 2; repeat++) {
    await refresh(hook, "preparing");
    expect(hook.result.current.rechecking).toBe(true);
    expect(hook.result.current.readyForDisplay).toBe(false);
    expect(hook.result.current.verifiedReady).toBe(false);
  }
  vi.mocked(getChatConversationPreparation).mockResolvedValue(ready);
  await refresh(hook, "ready");
  expect(hook.result.current.rechecking).toBe(false);
  expect(hook.result.current.verifiedReady).toBe(true);
});

it.each(["failed", "read-error", "disabled", "userId", "workspaceId", "conversationId", "environmentKey"] as const)("%s 撤销草稿延续，恢复 preparing 仍须重新确认 ready", async kind => {
  const hook = mount(ready);
  await waitFor(() => expect(hook.result.current.verifiedReady).toBe(true));
  vi.mocked(getChatConversationPreparation).mockResolvedValue(preparing);
  await refresh(hook, "preparing");
  expect(hook.result.current.rechecking).toBe(true);
  if (kind === "failed" || kind === "read-error") {
    if (kind === "failed") vi.mocked(getChatConversationPreparation).mockResolvedValue(failed);
    else vi.mocked(getChatConversationPreparation).mockRejectedValue(new Error("not authorized"));
    await act(async () => { await hook.result.current.refetch(); });
    await waitFor(() => expect(kind === "failed" ? hook.result.current.data?.state === "failed" : hook.result.current.isError).toBe(true));
  } else {
    hook.rerender(kind === "disabled" ? { ...scope, enabled: false } : { ...scope, [kind]: "other" });
  }
  await waitFor(() => expect(hook.result.current.rechecking).toBe(false));
  expect(hook.result.current.verifiedReady).toBe(false);
  vi.mocked(getChatConversationPreparation).mockResolvedValue(preparing);
  hook.rerender(scope);
  await refresh(hook, "preparing");
  expect(hook.result.current.rechecking).toBe(false);
  expect(hook.result.current.verifiedReady).toBe(false);
});
