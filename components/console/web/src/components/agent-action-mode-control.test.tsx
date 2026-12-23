// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AgentActionModeSelector } from "./agent-action-mode-control";
import { getChatActionModeSettings, updateChatActionMode } from "../lib/http-api";
import type { AgentActionMode, AgentActionModeSettings } from "../lib/types";

vi.mock("../lib/http-api", () => ({ getChatActionModeSettings: vi.fn(), updateChatActionMode: vi.fn() }));
const settings = (): AgentActionModeSettings => ({ userDefault: { mode: "smart_approval", revision: 0 }, workspaceMaximum: { mode: "automatic", revision: 0 }, requestedMode: "smart_approval", effectiveMode: "smart_approval", limitedByWorkspace: false, policyRevision: "agent-action-policy.v1" });
beforeEach(() => { vi.clearAllMocks(); vi.mocked(getChatActionModeSettings).mockResolvedValue(settings()); });
afterEach(cleanup);

function Harness({ agentSession = true, conversationId }: { agentSession?: boolean; conversationId?: string }) {
  const [mode, setMode] = useState<AgentActionMode>("smart_approval");
  return <AgentActionModeSelector workspaceId="workspace-a" conversationId={conversationId} agentSession={agentSession} value={mode} onValueChange={setMode} />;
}
function mount(props: { agentSession?: boolean; conversationId?: string } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return { ...render(<QueryClientProvider client={client}><Harness {...props} /></QueryClientProvider>), client };
}

it("未保存偏好的新 Agent 默认全自动，用户可切回智能审批或确认并展示对应说明", async () => {
  const user = userEvent.setup();
  mount();
  await user.click(await screen.findByRole("button", { name: "操作授权：全自动" }));
  expect(screen.getByText("随下一条消息提交，用于当前会话；仍受工作区策略限制。")).toBeTruthy();
  expect(screen.getByText(/全自动：本地工具不逐次确认/)).toBeTruthy();
  await user.click(screen.getByRole("radio", { name: /智能审批/ }));
  expect(screen.getByRole("button", { name: "操作授权：智能审批" })).toBeTruthy();
  expect(screen.getByText(/智能审批：只读查询自动执行，本地文件修改与命令由模型结合当前任务评估风险/)).toBeTruthy();
  await user.click(screen.getByRole("radio", { name: /每次确认/ }));
  expect(screen.getByRole("button", { name: "操作授权：每次确认" })).toBeTruthy();
  expect(screen.getByText(/只读和默认模式会等待运行时的原生权限请求/)).toBeTruthy();
  expect(updateChatActionMode).not.toHaveBeenCalled();
});

it("保留用户明确保存的智能审批偏好", async () => {
  vi.mocked(getChatActionModeSettings).mockResolvedValue({ ...settings(), userDefault: { mode: "smart_approval", revision: 3 } });
  mount();
  await waitFor(() => expect(screen.getByRole("button", { name: "操作授权：智能审批" }).hasAttribute("disabled")).toBe(false));
  expect(screen.queryByRole("button", { name: "操作授权：全自动" })).toBeNull();
});

it("已有会话不被新的全自动默认值覆盖", async () => {
  vi.mocked(getChatActionModeSettings).mockResolvedValue({ ...settings(), conversation: { mode: "confirm_each", revision: 2 }, requestedMode: "confirm_each", effectiveMode: "confirm_each" });
  mount({ conversationId: "chat-a" });
  expect(await screen.findByRole("button", { name: "操作授权：每次确认" })).toBeTruthy();
  expect(updateChatActionMode).not.toHaveBeenCalled();
});

it.each([true, false])("已有会话切换授权仅修改草稿，不立即写入（Agent=%s）", async agentSession => {
  const user = userEvent.setup();
  vi.mocked(getChatActionModeSettings).mockResolvedValue({ ...settings(), conversation: { mode: "smart_approval", revision: 2 } });
  const { client } = mount({ agentSession, conversationId: "chat-a" });
  await user.click(await screen.findByRole("button", { name: "操作授权：智能审批" }));
  await user.click(screen.getByRole("radio", { name: /每次确认/ }));
  await user.click(screen.getByRole("radio", { name: /^(全自动|自动执行)/ }));
  await user.click(screen.getByRole("radio", { name: /每次确认/ }));
  expect(screen.getByRole("button", { name: "操作授权：每次确认" })).toBeTruthy();
  expect(updateChatActionMode).not.toHaveBeenCalled();
  await client.invalidateQueries({ queryKey: ["chat-action-mode"] });
  expect(screen.getByRole("button", { name: "操作授权：每次确认" })).toBeTruthy();
  expect(updateChatActionMode).not.toHaveBeenCalled();
  await user.keyboard("{Escape}");
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "操作授权：每次确认" }));
});

it("切换会话时从目标会话初始化，不携带上一会话未发送的授权", async () => {
  const user = userEvent.setup();
  vi.mocked(getChatActionModeSettings).mockImplementation(async (_workspaceId, id) => ({ ...settings(), conversation: { mode: id === "chat-b" ? "confirm_each" : "smart_approval", revision: 2 }, requestedMode: id === "chat-b" ? "confirm_each" : "smart_approval" }));
  const view = mount({ conversationId: "chat-a" });
  await user.click(await screen.findByRole("button", { name: "操作授权：智能审批" }));
  await user.click(screen.getByRole("radio", { name: /全自动/ }));
  await user.keyboard("{Escape}");
  view.rerender(<QueryClientProvider client={view.client}><Harness conversationId="chat-b" /></QueryClientProvider>);
  expect(await screen.findByRole("button", { name: "操作授权：每次确认" })).toBeTruthy();
  expect(updateChatActionMode).not.toHaveBeenCalled();
});

it("Workspace 上限生效，点击禁用选项的文字也不能选择全自动", async () => {
  const user = userEvent.setup();
  vi.mocked(getChatActionModeSettings).mockResolvedValue({ ...settings(), workspaceMaximum: { mode: "confirm_each", revision: 1 }, effectiveMode: "confirm_each", limitedByWorkspace: true });
  mount();
  await user.click(await screen.findByRole("button", { name: "操作授权：每次确认" }));
  await user.click(screen.getByText("全自动", { exact: true }));
  expect(screen.getByRole("button", { name: "操作授权：每次确认" })).toBeTruthy();
  expect(updateChatActionMode).not.toHaveBeenCalled();
});

it("同 Workspace 新建 Assistant 与 Agent 切换时分别初始化默认值", async () => {
  const view = mount({ agentSession: false });
  await waitFor(() => expect(screen.getByRole("button", { name: "操作授权：智能审批" }).hasAttribute("disabled")).toBe(false));
  view.rerender(<QueryClientProvider client={view.client}><Harness agentSession /></QueryClientProvider>);
  expect(await screen.findByRole("button", { name: "操作授权：全自动" })).toBeTruthy();
  view.rerender(<QueryClientProvider client={view.client}><Harness agentSession={false} /></QueryClientProvider>);
  expect(await screen.findByRole("button", { name: "操作授权：智能审批" })).toBeTruthy();
});

it("Workspace 上限低于 requestedMode 时展示被限制后的有效授权模式", async () => {
  vi.mocked(getChatActionModeSettings).mockResolvedValue({
    ...settings(),
    workspaceMaximum: { mode: "smart_approval", revision: 2 },
    requestedMode: "automatic",
    effectiveMode: "smart_approval",
    limitedByWorkspace: true,
  });
  mount();
  expect(await screen.findByRole("button", { name: "操作授权：智能审批" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "操作授权：全自动" })).toBeNull();
});
