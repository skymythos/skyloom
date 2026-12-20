// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { AgentACPReply } from "./agent-execution-detail";
import { ChatExecutionWorkspace } from "./chat-execution-details";
import { ConsolePreferencesProvider, useConsolePreferences } from "./console-preferences";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";

const event = (cursor: number, turnId: string, data: Record<string, unknown>): ChatConversationEvent => ({ cursor, sequence: cursor, turnId, type: "agent.acp", occurredAt: "2026-01-01T00:00:00Z", data });
afterEach(() => { cleanup(); localStorage.clear(); });
it("keeps interactions in the conversation and closes the selected turn before locating", async () => {
  localStorage.setItem("fusion-chat-detail-mode", "default");
  const locate = vi.fn();
  const permission = vi.fn();
  const events = [event(1, "one", { kind: "message", text: "Earlier" }), event(2, "one", { kind: "tool", toolId: "edit", title: "Edit", data: { kind: "diff", diffs: [{ path: "a.txt", oldText: "old", newText: "new" }] } }), event(3, "one", { kind: "message", text: "**Latest**" }), event(4, "one", { kind: "permission", permission: { id: "p", title: "Permission", options: [{ id: "yes", name: "Approve", kind: "allow_once" }] } }), event(5, "other", { kind: "message", text: "Other turn" }), event(6, "one", { kind: "tool", toolId: "edit2", data: { diffs: [{ path: "a.txt", oldText: "v2", newText: "v3" }, { path: "b.txt", oldText: "b", newText: "c" }] } })];
  const turns = [{ id: "one", status: "running" }, { id: "other", status: "running" }] as ChatConversationTurn[];
  render(<ConsolePreferencesProvider><ChatExecutionWorkspace scopeKey="scope"><AgentACPReply sourceKey="source" turnId="one" title="One" events={events} turns={turns} onPermission={permission} onLocate={locate} questions={[{ id: "q", turnId: "one", createdAt: "2026-01-01T00:00:00Z" }]} renderQuestion={() => <button>Answer question</button>} /></ChatExecutionWorkspace></ConsolePreferencesProvider>);
  expect(screen.queryByText("Earlier")).toBeNull();
  expect(await screen.findByText("Latest")).toBeTruthy();
  expect(screen.getByText("Answer question")).toBeTruthy();
  fireEvent.click(screen.getByText("Approve"));
  expect(permission).toHaveBeenCalledWith({ turnId: "one", requestId: "p", optionId: "yes" });
  fireEvent.click(screen.getByRole("button", { name: /执行详情/ }));
  const panel = await screen.findByRole("complementary", { name: "执行详情" });
  expect(await within(panel).findByText("Earlier")).toBeTruthy();
  expect(within(panel).queryByText("Other turn")).toBeNull();
  expect(within(panel).queryByText("Approve")).toBeNull();
  expect(within(panel).queryByRole("tab", { name: /变更/ })).toBeNull();
  await userEvent.click(within(panel).getByRole("tab", { name: /工具/ }));
  await userEvent.click(within(panel).getByRole("combobox", { name: "工具结果视图" }));
  await userEvent.click(screen.getByRole("option", { name: "文件变更 · 2" }));
  expect(within(panel).getAllByText("a.txt")).toHaveLength(2);
  expect(within(panel).getByText("b.txt")).toBeTruthy();
  fireEvent.click(within(panel).getAllByText("a.txt")[0]!);
  expect(within(panel).getByText("old")).toBeTruthy();
  expect(within(panel).getByText("new")).toBeTruthy();
  fireEvent.change(within(panel).getByRole("textbox", { name: /搜索当前/ }), { target: { value: "missing" } });
  expect(within(panel).getByText("没有匹配的记录")).toBeTruthy();
  fireEvent.change(within(panel).getByRole("textbox", { name: /搜索当前/ }), { target: { value: "" } });
  await userEvent.click(within(panel).getByRole("tab", { name: "全部" }));
  fireEvent.click(within(panel).getByText("回到会话处理"));
  await waitFor(() => expect(locate).toHaveBeenCalledOnce());
  expect(screen.queryByRole("complementary", { name: "执行详情" })).toBeNull();
});

function ModeSwitchHarness({ events, turns, presentation = "reply" }: { events: ChatConversationEvent[]; turns: ChatConversationTurn[]; presentation?: "reply" | "summary" }) {
  const { chatDetailMode, setChatDetailMode } = useConsolePreferences();
  return <ChatExecutionWorkspace scopeKey="mode-scope" suppressed={chatDetailMode === "verbose"}>
    <button type="button" onClick={() => setChatDetailMode(chatDetailMode === "default" ? "verbose" : "default")}>切换模式</button>
    <AgentACPReply sourceKey="source" turnId="one" title="Mode test" presentation={presentation} events={events} turns={turns} onPermission={vi.fn()}>
      {presentation === "summary" ? <p>最终总结正文</p> : undefined}
    </AgentACPReply>
  </ChatExecutionWorkspace>;
}

it("defaults to verbose inline expansion and supports switching to default execution details", async () => {
  const user = userEvent.setup();
  const events = [
    event(1, "one", { kind: "thought", text: "需要先核对周报参数" }),
    event(2, "one", { kind: "tool", toolId: "ok-tool", title: "list_weeks", status: "completed", data: { kind: "read" } }),
    event(3, "one", { kind: "tool", toolId: "mcp-fail", title: "mcp__selected-ef93__getUpstreamWeekly", status: "failed", data: { kind: "other", input: '{"view":"incidents"}', content: '{"error":"缺少周版本","status":400}' } }),
    event(4, "one", { kind: "tool", toolId: "edit-tool", title: "edit_report", status: "completed", data: { kind: "edit", diffs: [{ path: "report.md", oldText: "old-line", newText: "new-line" }] } }),
    event(5, "one", { kind: "message", text: "正在重试获取" }),
  ];
  const turns = [{ id: "one", status: "running" }] as ChatConversationTurn[];
  render(<ConsolePreferencesProvider><ModeSwitchHarness events={events} turns={turns} /></ConsolePreferencesProvider>);

  // 默认 verbose 模式：无执行详情按钮与面板，思考、全部工具与 Diff 直接内联展开
  expect(screen.queryByRole("complementary", { name: "执行详情" })).toBeNull();
  expect(screen.queryByRole("button", { name: "执行详情" })).toBeNull();
  expect(screen.getByText("推理过程")).toBeTruthy();
  const group = screen.getByRole("button", { name: "3 项工具执行 · 1 执行失败 · 2 已完成" });
  expect(group.getAttribute("aria-expanded")).toBe("true");
  await user.click(group);
  expect(screen.queryByRole("button", { name: "edit_report · 已完成" })).toBeNull();
  await user.click(group);
  await user.click(screen.getByRole("button", { name: "edit_report · 已完成" }));
  await user.click(screen.getByRole("button", { name: "report.md" }));
  expect(screen.getByText("old-line")).toBeTruthy();
  expect(screen.getByText("new-line")).toBeTruthy();

  // 切换到 default：成功工具隐藏，失败 MCP 工具在主对话流露出，底部摘要显示失败计数
  await user.click(screen.getByRole("button", { name: "切换模式" }));
  expect(screen.queryByRole("button", { name: /list_weeks/ })).toBeNull();
  expect(screen.getByText("1 项执行失败")).toBeTruthy();
  const inlineFailed = screen.getByRole("button", { name: "mcp__selected-ef93__getUpstreamWeekly · 执行失败" });
  expect(inlineFailed.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText('{"error":"缺少周版本","status":400}')).toBeTruthy();

  // 打开右侧执行详情时，左侧同名失败工具收起避免重复控件
  await user.click(screen.getByRole("button", { name: "执行详情" }));
  const panel = await screen.findByRole("complementary", { name: "执行详情" });
  expect(inlineFailed.isConnected).toBe(false);
  expect(within(panel).getByRole("button", { name: "3 项工具执行 · 1 执行失败 · 2 已完成" }).getAttribute("aria-expanded")).toBe("true");
  const panelFailed = within(panel).getByRole("button", { name: "mcp__selected-ef93__getUpstreamWeekly · 执行失败" });
  expect(screen.getAllByRole("button", { name: "mcp__selected-ef93__getUpstreamWeekly · 执行失败" })).toEqual([panelFailed]);

  // 切回 verbose：自动关闭执行详情抽屉并移除入口
  await user.click(screen.getByRole("button", { name: "切换模式" }));
  expect(screen.queryByRole("complementary", { name: "执行详情" })).toBeNull();
  expect(screen.queryByRole("button", { name: "执行详情" })).toBeNull();
});

it("does not show locate interaction or running status for superseded turns", async () => {
  localStorage.setItem("fusion-chat-detail-mode", "default");
  const locate = vi.fn();
  const events = [
    event(1, "old-turn", { kind: "tool", toolId: "t1", title: "bash", status: "completed", data: { kind: "execute" } }),
    event(2, "old-turn", { kind: "permission", permission: { id: "p-old", title: "Permission", options: [{ id: "yes", name: "Approve", kind: "allow_once" }] } }),
  ];
  const turns = [{ id: "old-turn", status: "running" }] as ChatConversationTurn[];
  render(
    <ConsolePreferencesProvider>
      <ChatExecutionWorkspace scopeKey="superseded-scope">
        <AgentACPReply
          sourceKey="source"
          turnId="old-turn"
          title="Old"
          superseded
          readOnlyInteractions
          events={events}
          turns={turns}
          onPermission={vi.fn()}
          onLocate={locate}
          questions={[{ id: "q-old", turnId: "old-turn", createdAt: "2026-01-01T00:00:00Z" }]}
          renderReadOnlyQuestion={() => <p>已过期的提问</p>}
        />
      </ChatExecutionWorkspace>
    </ConsolePreferencesProvider>,
  );
  expect(screen.queryByText("执行中")).toBeNull();
  expect(screen.queryByText("等待授权")).toBeNull();
  expect(screen.queryByText("回到会话处理")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: /执行详情/ }));
  const panel = await screen.findByRole("complementary", { name: "执行详情" });
  expect(within(panel).queryByText("回到会话处理")).toBeNull();
});
