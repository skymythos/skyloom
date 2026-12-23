// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ChatConversation } from "../../lib/types";
import { usePendingApprovalSidebarSync } from "./use-workspace-chat-composer-panel";

afterEach(cleanup);

function SyncProbe(props: {
  workspaceId: string;
  conversationId: string;
  isAgentSession: boolean;
  activeTurn: boolean;
  pendingPermissionIds: readonly string[];
}) {
  usePendingApprovalSidebarSync(props);
  return null;
}

describe("usePendingApprovalSidebarSync", () => {
  it("活跃会话出现待审批权限时立即更新侧栏缓存并触发失效，清空后恢复运行态或空闲态", () => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const queryKey = ["chat-conversations", "ws-1", "cloud", "agent_session", "u-1"] as const;
    const conversations: ChatConversation[] = [
      {
        id: "conv-1",
        userId: "u-1",
        workspaceId: "ws-1",
        title: "Quick Chat",
        createdAt: "2026-12-09T00:00:00Z",
        updatedAt: "2026-12-09T00:00:00Z",
        executionState: "running",
        runningTurnCount: 1,
      },
      {
        id: "conv-other",
        userId: "u-1",
        workspaceId: "ws-1",
        title: "Other",
        createdAt: "2026-12-09T00:00:00Z",
        updatedAt: "2026-12-09T00:00:00Z",
        executionState: "running",
        runningTurnCount: 1,
      },
    ];
    queryClient.setQueryData(queryKey, conversations);
    const archivedKey = ["chat-conversations", "ws-1", "cloud", "archived", "u-1"] as const;
    queryClient.setQueryData(archivedKey, { items: [], total: 0 });
    const invalidateSpy = vi.spyOn(queryClient, "invalidateQueries");

    const { rerender } = render(
      <QueryClientProvider client={queryClient}>
        <SyncProbe workspaceId="ws-1" conversationId="conv-1" isAgentSession activeTurn pendingPermissionIds={[]} />
      </QueryClientProvider>,
    );
    expect(invalidateSpy).not.toHaveBeenCalled();

    rerender(
      <QueryClientProvider client={queryClient}>
        <SyncProbe workspaceId="ws-1" conversationId="conv-1" isAgentSession activeTurn pendingPermissionIds={["perm-1"]} />
      </QueryClientProvider>,
    );
    const duringApproval = queryClient.getQueryData<ChatConversation[]>(queryKey);
    expect(duringApproval?.[0]?.executionState).toBe("awaiting_approval");
    expect(duringApproval?.[1]?.executionState).toBe("running");
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ["chat-conversations", "ws-1"] });

    rerender(
      <QueryClientProvider client={queryClient}>
        <SyncProbe workspaceId="ws-1" conversationId="conv-1" isAgentSession activeTurn pendingPermissionIds={[]} />
      </QueryClientProvider>,
    );
    expect(queryClient.getQueryData<ChatConversation[]>(queryKey)?.[0]?.executionState).toBe("running");
    expect(invalidateSpy).toHaveBeenCalledTimes(2);

    rerender(
      <QueryClientProvider client={queryClient}>
        <SyncProbe workspaceId="ws-1" conversationId="conv-1" isAgentSession activeTurn={false} pendingPermissionIds={["perm-2"]} />
      </QueryClientProvider>,
    );
    expect(queryClient.getQueryData<ChatConversation[]>(queryKey)?.[0]?.executionState).toBe("awaiting_approval");

    rerender(
      <QueryClientProvider client={queryClient}>
        <SyncProbe workspaceId="ws-1" conversationId="conv-1" isAgentSession activeTurn={false} pendingPermissionIds={[]} />
      </QueryClientProvider>,
    );
    expect(queryClient.getQueryData<ChatConversation[]>(queryKey)?.[0]?.executionState).toBe("");
    expect(queryClient.getQueryData<{ items: unknown[]; total: number }>(archivedKey)).toEqual({ items: [], total: 0 });
  });
});
