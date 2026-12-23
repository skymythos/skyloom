// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, renderHook, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as projectApi from "../api/chat-project-repositories";
import * as gitApi from "../lib/http-api";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { useRepositoryAddDraft } from "./project-repository-add-draft";
import { ProjectRepositoryAddPanel } from "./project-repository-add-panel";

vi.mock("../api/chat-project-repositories", () => ({ startProjectRepositoryClone: vi.fn() }));
vi.mock("../lib/http-api", () => ({ listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listGitRepositories: vi.fn() }));

const url = "https://github.com/team/frontend.git";
const accepted = { id: "clone-current-epoch", path: "repositories/frontend", state: "queued" as const, createdAt: "2026-11-15T00:00:00Z", updatedAt: "2026-11-15T00:00:00Z" };

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(gitApi.listGitConnectors).mockResolvedValue([]);
  vi.mocked(gitApi.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(gitApi.listGitRepositories).mockResolvedValue([]);
  vi.mocked(projectApi.startProjectRepositoryClone).mockResolvedValue(accepted);
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

describe("添加仓库草稿的登录生命周期", () => {
  it("真实面板经历 inactive 渲染后重新授权，可创建新草稿并使用新的请求身份", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const scope = new ClientDraftScope("owner", "workspace");
    vi.mocked(projectApi.startProjectRepositoryClone).mockRejectedValueOnce(new Error("response lost")).mockResolvedValueOnce(accepted);
    render(<QueryClientProvider client={client}><ClientDraftScopeContext value={scope}><ProjectRepositoryAddPanel workspaceId="workspace" userId="owner" projectId="project" environmentKey="cloud" existingDirectories={[]} onBusyChange={() => {}} /></ClientDraftScopeContext></QueryClientProvider>);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "添加仓库" }));
    await user.click(screen.getByRole("tab", { name: "输入 URL" }));
    await user.type(screen.getByRole("textbox", { name: /Git 仓库地址/ }), url);
    await user.click(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await screen.findByText(/提交结果未确认/);
    const oldRequestId = vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[0][0].requestId;

    act(() => scope.clear());
    expect(scope.isActive).toBe(false);
    expect(screen.queryByRole("region", { name: "待添加仓库" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "添加仓库" }));
    expect(screen.queryByRole("tab", { name: "输入 URL" })).toBeNull();

    act(() => scope.activate());
    await user.click(screen.getByRole("button", { name: "添加仓库" }));
    await user.click(screen.getByRole("tab", { name: "输入 URL" }));
    expect(screen.getByRole("textbox", { name: /Git 仓库地址/ })).toHaveProperty("value", "");
    expect(screen.queryByText(/提交结果未确认/)).toBeNull();
    await user.type(screen.getByRole("textbox", { name: /Git 仓库地址/ }), url);
    await user.click(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await screen.findByRole("button", { name: "添加仓库" });
    expect(projectApi.startProjectRepositoryClone).toHaveBeenCalledTimes(2);
    expect(vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[1][0].requestId).not.toBe(oldRequestId);
    expect(client.getQueryData(["project-repository-clones", "workspace", "cloud", "project"])).toEqual({ jobs: [accepted] });
  });

  it("替换 inactive epoch 的 store 时释放旧注册，旧回调不能写回新草稿", () => {
    const scope = new ClientDraftScope("owner", "workspace");
    const wrapper = ({ children }: { children: ReactNode }) => <ClientDraftScopeContext value={scope}>{children}</ClientDraftScopeContext>;
    const { result } = renderHook(() => useRepositoryAddDraft("workspace", "owner", "project", "cloud"), { wrapper });
    const oldStore = result.current.store;
    act(() => oldStore.update(current => ({ ...current, urls: "private draft" })));
    act(() => scope.clear());
    const inactiveStore = result.current.store;
    expect(inactiveStore.isCurrent()).toBe(false);
    const dispose = vi.spyOn(inactiveStore, "dispose");

    act(() => scope.activate());
    expect(dispose).toHaveBeenCalledOnce();
    expect(result.current.store).not.toBe(inactiveStore);
    expect(result.current.store.isCurrent()).toBe(true);
    act(() => {
      oldStore.update(current => ({ ...current, urls: "late old draft" }));
      inactiveStore.update(current => ({ ...current, urls: "late inactive draft" }));
    });
    expect(result.current.state.urls).toBe("");
    act(() => result.current.store.update(current => ({ ...current, urls: "current draft" })));
    expect(result.current.state.urls).toBe("current draft");
  });

  it("standalone 卸载后失效旧回调，重新挂载保持独立的空草稿", () => {
    const { result, unmount } = renderHook(() => useRepositoryAddDraft("standalone-add-draft", undefined, "project", "cloud"));
    const previous = result.current.store;
    act(() => previous.update(current => ({ ...current, urls: "standalone private draft" })));
    unmount();
    expect(previous.isCurrent()).toBe(false);
    const next = renderHook(() => useRepositoryAddDraft("standalone-add-draft", undefined, "project", "cloud"));
    act(() => previous.update(current => ({ ...current, urls: "late standalone draft" })));
    expect(next.result.current.store).not.toBe(previous);
    expect(next.result.current.state.urls).toBe("");
  });
});
