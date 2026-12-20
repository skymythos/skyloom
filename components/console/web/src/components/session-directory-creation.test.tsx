// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import * as projects from "../api/chat-projects";
import { SessionCreationDialog } from "./session-creation-dialog";
import type { CreationScene } from "./session-creation-actions";

vi.mock("../lib/http-api", async original => ({ ...await original<typeof api>(), listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listWorkspaceConnectorDefinitions: vi.fn(), listGitRepositories: vi.fn(), getRoleIMIdentityStatus: vi.fn(), prepareChatConversation: vi.fn() }));
vi.mock("../api/chat-projects", async original => ({ ...await original<typeof projects>(), createChatProject: vi.fn() }));
const connector = { id: "github", name: "GitHub", provider: "github" as const, baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 };
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.listGitConnectors).mockResolvedValue([connector]);
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 1 }]);
  vi.mocked(api.listWorkspaceConnectorDefinitions).mockResolvedValue([]);
  vi.mocked(api.listGitRepositories).mockResolvedValue([{ connectorId: "github", provider: "github", fullName: "Owner/.github", cloneUrl: "https://github.com/Owner/.github.git", webUrl: "https://github.com/Owner/.github", defaultBranch: "main", private: false }]);
  vi.mocked(api.getRoleIMIdentityStatus).mockResolvedValue({ bound: false });
  vi.mocked(projects.createChatProject).mockResolvedValue({ id: "created" } as projects.ChatProject);
  vi.mocked(api.prepareChatConversation).mockResolvedValue({ conversation: { id: "prepared", type: "agent_session" }, messages: [] } as never);
});
afterEach(async () => { cleanup(); await new Promise(resolve => setTimeout(resolve, 0)); });
async function mount(scene: CreationScene = "single", url?: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter><SessionCreationDialog workspaceId="w" userId="u" projects={[]} initial={{ scene }} onClose={vi.fn()} onCreated={vi.fn()} /></MemoryRouter></QueryClientProvider>);
  const user = userEvent.setup();
  if (scene !== "single") await user.type(screen.getByRole("textbox", { name: scene === "project" ? "项目名称" : "工作区名称" }), "仓库目录测试");
  await waitFor(() => expect(screen.getByRole("button", { name: "添加仓库" })).toHaveProperty("disabled", false));
  await user.click(screen.getByRole("button", { name: "添加仓库" }));
  const repository = screen.getByRole("combobox", { name: "仓库 1" });
  if (url) await user.type(repository, url);
  else { await user.click(repository); await user.click(await screen.findByRole("option", { name: "Owner/.github" })); }
  return { user, submit: screen.getByRole("button", { name: scene === "project" ? "创建项目" : scene === "single" ? "创建会话" : "创建工作区并开始会话" }) };
}

it.each(["project", "single", "repositories"] as const)("%s 选择.github默认原名有效且不发送重写字段", async scene => {
  const { user, submit } = await mount(scene);
  expect(screen.getByText("默认目录：.github")).toBeTruthy();
  expect(screen.getByRole("checkbox", { name: "重写仓库目录名 1" }).getAttribute("aria-checked")).toBe("false");
  await waitFor(() => expect(submit).toHaveProperty("disabled", false)); await user.click(submit);
  const bindings = [{ connectorId: "github", repositoryUrl: "https://github.com/Owner/.github.git" }];
  if (scene === "single") await waitFor(() => expect(api.prepareChatConversation).toHaveBeenCalledWith("w", expect.any(String), undefined, undefined, { kind: "cloud" }, bindings));
  else await waitFor(() => expect(projects.createChatProject).toHaveBeenCalledWith(expect.objectContaining({ repositories: bindings })));
});
it.each(["project", "single"] as const)("%s 非法默认名阻止写入，显式重写后按原样传递别名", async scene => {
  const { user, submit } = await mount(scene, "https://github.com/Owner/.fusion.git");
  expect(screen.getByRole("alert").textContent).toContain("不能为");
  await waitFor(() => expect(submit).toHaveProperty("disabled", true));
  fireEvent.submit(screen.getByRole("combobox", { name: "仓库 1" }).closest("form")!);
  expect(api.prepareChatConversation).not.toHaveBeenCalled(); expect(projects.createChatProject).not.toHaveBeenCalled();
  await user.click(screen.getByRole("checkbox", { name: "重写仓库目录名 1" }));
  const input = screen.getByRole("textbox", { name: "仓库目录名 1" });
  for (const name of ["../escape", ".git", "bad name", " bad", "a".repeat(129), ""]) {
    fireEvent.change(input, { target: { value: name } });
    await waitFor(() => expect(submit).toHaveProperty("disabled", true));
    fireEvent.submit(input.closest("form")!);
    expect(api.prepareChatConversation).not.toHaveBeenCalled(); expect(projects.createChatProject).not.toHaveBeenCalled();
  }
  await user.type(input, "MyConfig"); await waitFor(() => expect(submit).toHaveProperty("disabled", false));
  await user.click(submit);
  const bindings = [{ connectorId: "github", repositoryUrl: "https://github.com/Owner/.fusion.git", directoryName: "MyConfig" }];
  if (scene === "single") await waitFor(() => expect(api.prepareChatConversation).toHaveBeenCalledWith("w", expect.any(String), undefined, undefined, { kind: "cloud" }, bindings));
  else await waitFor(() => expect(projects.createChatProject).toHaveBeenCalledWith(expect.objectContaining({ repositories: bindings })));
});
it("取消重写恢复原名，更换仓库清除旧别名", async () => {
  const { user, submit } = await mount();
  const toggle = screen.getByRole("checkbox", { name: "重写仓库目录名 1" });
  await user.click(toggle); await user.clear(screen.getByRole("textbox", { name: "仓库目录名 1" }));
  expect(submit).toHaveProperty("disabled", true);
  await user.click(toggle); await waitFor(() => expect(submit).toHaveProperty("disabled", false));
  expect(screen.getByText("默认目录：.github")).toBeTruthy();
  await user.click(toggle); await user.clear(screen.getByRole("textbox", { name: "仓库目录名 1" })); await user.type(screen.getByRole("textbox", { name: "仓库目录名 1" }), "Alias");
  const repository = screen.getByRole("combobox", { name: "仓库 1" });
  await user.clear(repository); await user.type(repository, "https://github.com/Owner/MaaS-SSO.git");
  expect(screen.getByRole("checkbox", { name: "重写仓库目录名 1" }).getAttribute("aria-checked")).toBe("false"); expect(screen.getByText("默认目录：MaaS-SSO")).toBeTruthy();
});
