// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiClientError } from "../api/errors";
import { controlRoleRun, getRoleRuns, type RoleRun } from "../api/role-runs";
import { RoleRunsDialog } from "./role-runs-panel";
vi.mock("../api/role-runs", () => ({ controlRoleRun: vi.fn(), getRoleRuns: vi.fn() }));
let client: QueryClient;
const run: RoleRun = { id: "root", state: "active", revision: 4, coordinatorId: "role", budgetMode: "none", activeCount: 1, admittedCount: 2, continuationCount: 1, unknownCount: 1, waitingInputCount: 0, updatedAt: "2026-09-30T00:00:00Z", delegations: [{ id: "delegate", agentId: "child", sessionId: "session", executionId: "execution", targetId: "machine", targetKind: "personal_machine", state: "unknown", reason: "lookup_unavailable", updatedAt: "2026-09-30T00:00:00Z" }], events: [] };
beforeEach(() => { vi.resetAllMocks(); client = new QueryClient({ defaultOptions: { queries: { retry: false } } }); vi.mocked(getRoleRuns).mockResolvedValue([run]); vi.mocked(controlRoleRun).mockResolvedValue([run]); });
afterEach(() => { cleanup(); client.clear(); });
async function setup() {
  const view = render(<QueryClientProvider client={client}><RoleRunsDialog viewerId="alice" workspaceId="ws" conversationId="conv" /></QueryClientProvider>);
  const user = userEvent.setup(); const trigger = screen.getByRole("button", { name: "自动协作状态" }); trigger.focus(); await user.keyboard("{Enter}"); await screen.findByRole("button", { name: "暂停后续派发" }); return { ...view, user, trigger };
}
it("用原根和 revision 控制，失败不伪造暂停；诊断使用键盘可展开，关闭回焦", async () => {
  const { user, trigger } = await setup();
  vi.mocked(controlRoleRun).mockRejectedValueOnce(new ApiClientError(409, "role_run.conflict", "secret-provider-error", {}));
  await user.click(screen.getByRole("button", { name: "暂停后续派发" }));
  await screen.findByRole("alert");
  expect(controlRoleRun).toHaveBeenCalledWith({ workspaceId: "ws", conversationId: "conv", rootId: "root", revision: 4, action: "pause" }, expect.any(AbortSignal));
  expect(screen.queryByText("已暂停后续派发")).toBeNull(); expect(document.body.textContent).not.toContain("secret-provider-error");
  const diagnostics = screen.getByRole("button", { name: "成员与诊断定位" }); diagnostics.focus(); await user.keyboard(" "); expect(diagnostics.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText("诊断代码：lookup_unavailable")).toBeTruthy();
  await user.keyboard("{Escape}"); await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull()); expect(document.activeElement).toBe(trigger);
  expect(client.getQueryCache().getAll()).toHaveLength(0);
});
it("取消等待真实终态；暂停、恢复和取消按服务端状态呈现", async () => {
  const { user } = await setup();
  vi.mocked(getRoleRuns).mockResolvedValue([{ ...run, state: "paused", revision: 5 }]);
  await user.click(screen.getByRole("button", { name: "暂停后续派发" }));
  await screen.findByRole("button", { name: "复核并恢复" });
  vi.mocked(getRoleRuns).mockResolvedValue([{ ...run, revision: 6 }]);
  await user.click(screen.getByRole("button", { name: "复核并恢复" }));
  expect(controlRoleRun).toHaveBeenLastCalledWith(expect.objectContaining({ revision: 5, action: "resume" }), expect.any(AbortSignal));
  await screen.findByRole("button", { name: "暂停后续派发" });
  vi.mocked(getRoleRuns).mockResolvedValue([{ ...run, state: "cancelling", revision: 7 }]);
  await user.click(screen.getByRole("button", { name: "取消任务" }));
  await screen.findByText("取消中，等待原目标退出"); expect(screen.queryByText("已取消")).toBeNull(); expect(screen.queryByRole("button", { name: "复核并恢复" })).toBeNull();
});
