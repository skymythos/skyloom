// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { WorkspaceMemberInvitation } from "./workspace-member-invitation";
import { SkillSourceAuthorization, WorkspaceSyncAuthorization } from "./skill-source-authorization";
import { listSkillSources, saveSkillSource } from "../lib/http-api";
import { inviteWorkspaceMember } from "../lib/workspace-access";
import type { SkillSourceView } from "../lib/types";

vi.mock("../lib/http-api", () => ({ listSkillSources: vi.fn(), saveSkillSource: vi.fn() }));
vi.mock("../lib/workspace-access", () => ({ inviteWorkspaceMember: vi.fn() }));
const source: SkillSourceView = { id: "legacy", type: "git", gitServiceId: "github", workspaceId: "workspace", scope: "workspace_private", repository: "org/private", ref: "main", discoveryRoot: "skills", includePaths: ["review/*"], excludePatterns: ["archive/*"], pollInterval: 900_000_000_000, paused: true, revision: 4, owner: "Team", status: "authorization_required", statusLabel: "需要重新授权" };
beforeEach(() => { vi.clearAllMocks(); vi.mocked(listSkillSources).mockResolvedValue([source]); });
async function cleanupAuthorizationViews() {
  // FocusScope 延迟派发卸载聚焦事件；等待真实回调完成后 Vitest 才能释放当前 jsdom。
  const unmounted = screen.queryAllByRole("dialog").map(dialog => new Promise<void>(resolve => {
    dialog.addEventListener("focusScope.autoFocusOnUnmount", () => resolve(), { once: true });
  }));
  cleanup();
  await Promise.all(unmounted);
}
afterEach(cleanupAuthorizationViews);
function view(component: React.ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<MemoryRouter><QueryClientProvider client={client}>{component}</QueryClientProvider></MemoryRouter>);
  return client;
}

it("旧同步源保留仓库与过滤配置，仅显式恢复当前工作区授权", async () => {
  vi.mocked(listSkillSources).mockResolvedValue([source, { ...source, capabilityId: "duplicate" }, { ...source, id: "other", workspaceId: "other", repository: "other/private" }, { ...source, id: "public", scope: "public", repository: "public/source" }]);
  vi.mocked(saveSkillSource).mockResolvedValue({ id: source.id });
  const user = userEvent.setup();
  view(<WorkspaceSyncAuthorization workspaceId="workspace" />);
  await user.click(await screen.findByRole("button", { name: "重新确认同步授权" }));
  expect(screen.queryByText("other/private")).toBeNull();
  expect(screen.queryByText("public/source")).toBeNull();
  const dialog = within(screen.getByRole("dialog"));
  await user.click(dialog.getByRole("combobox", { name: "同步授权来源" }));
  await user.click(screen.getByRole("option", { name: "本工作区的共享 Git 授权" }));
  await user.click(dialog.getByRole("button", { name: "授权并恢复只读同步" }));
  await waitFor(() => expect(saveSkillSource).toHaveBeenCalledWith({ id: "legacy", workspaceId: "workspace", scope: "workspace_private", serviceId: "github", repository: "org/private", ref: "main", discoveryRoot: "skills", includePaths: ["review/*"], excludePatterns: ["archive/*"], scheduleMinutes: 15, owner: "Team", credentialSource: "workspace", expectedRevision: 4, paused: false }));
});

it.each(["public", "workspace_private"] as const)("%s 来源在其他工作区查看时仍使用来源工作区重新授权", async scope => {
  vi.mocked(saveSkillSource).mockResolvedValue({ id: source.id });
  const user = userEvent.setup();
  view(<SkillSourceAuthorization workspaceId="viewer-workspace" source={{ ...source, scope, workspaceId: "source-workspace" }} />);
  await user.click(screen.getByRole("button", { name: "重新确认同步授权" }));
  await user.click(screen.getByRole("button", { name: "授权并恢复只读同步" }));
  await waitFor(() => expect(saveSkillSource).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "source-workspace", scope, expectedRevision: 4 })));
});

it("没有来源工作区的旧公开来源不能隐式绑定浏览工作区", async () => {
  const user = userEvent.setup();
  view(<SkillSourceAuthorization workspaceId="viewer-workspace" source={{ ...source, scope: "public", workspaceId: undefined }} />);
  const review = screen.getByRole("button", { name: "重新确认同步授权" });
  expect(review).toHaveProperty("disabled", true);
  expect(screen.getByText("缺少同步源配置")).toBeTruthy();
  await user.click(review);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(saveSkillSource).not.toHaveBeenCalled();
});

it("同步授权保存等待期间展示忙碌保存按钮", async () => {
  let finish!: (value: { id: string }) => void;
  vi.mocked(saveSkillSource).mockReturnValue(new Promise(resolve => { finish = resolve; }));
  const user = userEvent.setup();
  view(<SkillSourceAuthorization workspaceId="workspace" source={source} />);
  await user.click(screen.getByRole("button", { name: "重新确认同步授权" }));
  const dialog = within(screen.getByRole("dialog"));
  await user.click(dialog.getByRole("button", { name: "授权并恢复只读同步" }));
  const saving = await dialog.findByRole("button", { name: "正在保存…" });
  expect(saving.getAttribute("aria-busy")).toBe("true");
  expect(saving).toHaveProperty("disabled", true);
  finish({ id: source.id });
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

it("恢复授权的 CAS 冲突保留选择，刷新失败不丢失旧版本", async () => {
  vi.mocked(saveSkillSource).mockRejectedValueOnce(new Error("conflict")).mockResolvedValueOnce({ id: source.id });
  vi.mocked(listSkillSources).mockResolvedValueOnce([source]).mockRejectedValueOnce(new Error("offline")).mockResolvedValue([ { ...source, revision: 5 } ]);
  const user = userEvent.setup();
  view(<WorkspaceSyncAuthorization workspaceId="workspace" />);
  await user.click(await screen.findByRole("button", { name: "重新确认同步授权" }));
  const dialog = within(screen.getByRole("dialog"));
  await user.click(dialog.getByRole("button", { name: "授权并恢复只读同步" }));
  await dialog.findByRole("alert");
  await user.click(dialog.getByRole("button", { name: "刷新状态" }));
  await dialog.findByText("刷新失败，草稿已保留。请稍后重试。");
  expect(dialog.getByRole("button", { name: "授权并恢复只读同步" })).toHaveProperty("disabled", true);
  await user.click(dialog.getByRole("button", { name: "刷新状态" }));
  await waitFor(() => expect(dialog.getByRole("button", { name: "授权并恢复只读同步" })).toHaveProperty("disabled", false));
  await user.click(dialog.getByRole("button", { name: "授权并恢复只读同步" }));
  await waitFor(() => expect(saveSkillSource).toHaveBeenLastCalledWith(expect.objectContaining({ expectedRevision: 5, credentialSource: "anonymous" })));
});

it("邀请失败保留邮箱，成功产生可分享链接且不写入查询缓存", async () => {
  vi.mocked(inviteWorkspaceMember).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ token: "test-invite", invitation: { id: "invite", workspaceId: "workspace", email: "invitee@example.test", role: "workspace_member", createdAt: "", expiresAt: "" } });
  const user = userEvent.setup();
  const client = view(<WorkspaceMemberInvitation workspaceId="workspace" />);
  await user.click(screen.getByRole("button", { name: "邀请成员" }));
  await user.type(screen.getByRole("textbox", { name: "账号邮箱" }), "invitee@example.test");
  await user.click(screen.getByRole("button", { name: "生成邀请" }));
  await screen.findByRole("alert");
  expect(screen.getByRole("textbox", { name: "账号邮箱" })).toHaveProperty("value", "invitee@example.test");
  await user.click(screen.getByRole("button", { name: "生成邀请" }));
  const link = await screen.findByRole("textbox", { name: "邀请链接" });
  expect(link).toHaveProperty("value", `${window.location.origin}/invite/test-invite`);
  expect(inviteWorkspaceMember).toHaveBeenLastCalledWith("workspace", "invitee@example.test", "workspace_member");
  expect(JSON.stringify(client.getQueryCache().getAll().map(query => query.state.data))).not.toContain("test-invite");
});

it("授权测试卸载后等待真实浮层焦点清理再释放当前文档", async () => {
  const user = userEvent.setup();
  view(<WorkspaceMemberInvitation workspaceId="workspace" />);
  await user.click(screen.getByRole("button", { name: "邀请成员" }));
  const dialog = screen.getByRole("dialog");
  let unmountEvent: Event | undefined;
  const unmounted = new Promise<void>(resolve => {
    dialog.addEventListener("focusScope.autoFocusOnUnmount", event => {
      unmountEvent = event;
      resolve();
    }, { once: true });
  });
  try {
    await cleanupAuthorizationViews();
    expect(unmountEvent).toBeInstanceOf(window.CustomEvent);
    expect(dialog.isConnected).toBe(false);
    expect(dialog.ownerDocument.defaultView).toBe(window);
  } finally {
    // 回归失败时也让真实卸载回调完成，避免本用例遗留跨文档事件。
    await unmounted;
  }
});
