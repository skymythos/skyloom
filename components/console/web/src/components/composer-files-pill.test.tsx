// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import { useComposerFiles } from "./composer-files";

vi.mock("../lib/http-api", () => ({ listSessionRepositories: vi.fn(), prepareChatConversation: vi.fn() }));

afterEach(cleanup);

function CodeEntry() {
  const files = useComposerFiles({ workspaceId: "w", conversationId: "conversation-1", enabled: true, disabled: false, onPrepared: () => undefined });
  return <>{files.repositoryControl}</>;
}

describe("代码仓库胶囊", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [{ path: "api", name: "api", branch: "main", head: "abc" }], truncated: false });
  });

  it("只渲染共享下拉触发器本身，不再套外层边框或上下文标签", async () => {
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><CodeEntry /></QueryClientProvider>);
    const trigger = await screen.findByRole("combobox", { name: "切换代码仓库" });
    expect(trigger.closest('[data-slot="composer-code"] > [data-slot="combobox-trigger"]')).toBe(trigger);
    expect(screen.queryByText("项目代码上下文")).toBeNull();
    expect(screen.queryByText("会话代码上下文")).toBeNull();
  });
});
