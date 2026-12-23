// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import { useComposerFiles } from "./composer-files";

vi.mock("../lib/http-api", () => ({ listSessionRepositories: vi.fn(), listChatSessionRepositoryClones: vi.fn(), startChatSessionRepositoryClone: vi.fn(), listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listGitRepositories: vi.fn() }));
afterEach(() => { cleanup(); vi.clearAllMocks(); });

function RecoveryComposer() {
  const files = useComposerFiles({ workspaceId: "w", conversationId: "c", enabled: true, disabled: false, onPrepared: vi.fn() });
  return <>{files.repositoryControl}{files.panel}</>;
}

it("Composer 使用真实任务与恢复弹窗，保留原绑定并启动新尝试", async () => {
  const retryInput = { url: "https://github.com/team/project.git", directory: "repo-901ef", connectorId: "github" };
  const old = { id: "failed-old", path: `repositories/${retryInput.directory}`, state: "failed" as const, createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z", retryInput };
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [], truncated: false });
  vi.mocked(api.listGitConnectors).mockResolvedValue([]);
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(api.listChatSessionRepositoryClones).mockResolvedValue({ jobs: [old] });
  vi.mocked(api.startChatSessionRepositoryClone).mockImplementation(async () => {
    const queued = { ...old, id: "retry-new", state: "queued" as const, createdAt: new Date().toISOString(), updatedAt: new Date().toISOString() };
    vi.mocked(api.listChatSessionRepositoryClones).mockResolvedValue({ jobs: [old, queued] });
    return queued;
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><RecoveryComposer /></QueryClientProvider>);
  await userEvent.click(await screen.findByRole("button", { name: "重新填写并克隆" }));
  expect(await screen.findByLabelText("Git URL")).toHaveProperty("value", retryInput.url);
  expect(screen.getByLabelText("目录名（可选）")).toHaveProperty("value", retryInput.directory);
  await userEvent.click(screen.getByRole("button", { name: "开始克隆" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(api.startChatSessionRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "w", conversationId: "c", ...retryInput, requestId: expect.any(String) }));
  expect(vi.mocked(api.startChatSessionRepositoryClone).mock.calls[0][0].requestId).not.toBe(old.id);
  await waitFor(() => expect(screen.queryByRole("button", { name: "重新填写并克隆" })).toBeNull());
  client.clear();
});
