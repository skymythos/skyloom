// @vitest-environment jsdom
import { afterEach, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { AgentACPReply } from "./agent-execution-detail";
import { ChatExecutionWorkspace } from "./chat-execution-details";
import { ConsolePreferencesProvider } from "./console-preferences";
import { ACP_TOOL_KINDS, acpToolKind } from "./agent-execution-tools";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";

const event = (cursor: number, data: Record<string, unknown>, turnId = "one"): ChatConversationEvent => ({ cursor, sequence: cursor, turnId, type: "agent.acp", occurredAt: "2026-11-01T00:00:00Z", data });
const turns = [{ id: "one", status: "succeeded" }, { id: "two", status: "running" }] as ChatConversationTurn[];
const plan = (content: string, status = "pending") => ({ content, priority: "high", status });
function Harness({ events, turnId = "one" }: { events: ChatConversationEvent[]; turnId?: string }) {
  localStorage.setItem("fusion-chat-detail-mode", "default");
  return <ConsolePreferencesProvider><ChatExecutionWorkspace scopeKey="review"><AgentACPReply sourceKey="source" title="Review" turnId={turnId} events={events} turns={turns} onPermission={() => undefined} /></ChatExecutionWorkspace></ConsolePreferencesProvider>;
}
async function openDetail(events: ChatConversationEvent[]) {
  const result = render(<Harness events={events} />);
  await userEvent.click(screen.getByRole("button", { name: "执行详情" }));
  const panel = await screen.findByRole("complementary", { name: "执行详情" });
  return { ...result, panel };
}
async function choose(panel: HTMLElement, name: string, option: string) {
  await userEvent.click(within(panel).getByRole("combobox", { name }));
  await userEvent.click(screen.getByRole("option", { name: option }));
}
afterEach(() => { cleanup(); localStorage.clear(); });

it("uses protocol message categories and preserves streamed messages and unique tool calls", async () => {
  const events = [event(1, { kind: "message", text: "Start " }), event(2, { kind: "message", text: "review" }), event(3, { kind: "tool", toolId: "check", title: "Protocol check", data: { kind: "execute" }, status: "pending" }), event(4, { kind: "tool", toolId: "check", status: "completed" }), event(5, { kind: "message", text: "Finished" }), event(6, { kind: "thought", text: "Check carefully" }), event(7, { kind: "message", text: "Other turn" }, "two")];
  const { panel } = await openDetail(events);
  expect(within(panel).getAllByRole("tab").map(tab => tab.textContent)).toEqual(["全部", "消息", "思考", "工具1", "计划"]);
  expect(await within(panel).findAllByText("Start review")).toHaveLength(1);
  expect(within(panel).queryByText("Other turn")).toBeNull();
  const content = within(panel).getByRole("tabpanel");
  expect(content.textContent!.indexOf("Start review")).toBeLessThan(content.textContent!.indexOf("Protocol check"));
  expect(content.textContent!.indexOf("Protocol check")).toBeLessThan(content.textContent!.indexOf("Finished"));
  await userEvent.click(within(panel).getByRole("tab", { name: "消息" }));
  expect(within(panel).getByText("Start review")).toBeTruthy();
  expect(within(panel).getByText("Finished")).toBeTruthy();
  expect(within(panel).queryByText("Check carefully")).toBeNull();
  await userEvent.click(within(panel).getByRole("tab", { name: "思考" }));
  expect(within(panel).getByText("Check carefully")).toBeTruthy();
  const search = within(panel).getByRole("textbox", { name: "搜索当前回复的执行详情" });
  fireEvent.change(search, { target: { value: "carefully" } });
  expect(within(panel).getByText("Check carefully")).toBeTruthy();
  fireEvent.change(search, { target: { value: "missing" } });
  expect(within(panel).getByText("没有匹配的记录")).toBeTruthy();
});

it("classifies all standard tool kinds and keeps missing and extension kinds under Other without guessing", async () => {
  const kinds = ["read", "edit", "delete", "move", "search", "execute", "think", "fetch", "switch_mode", "other"];
  expect(ACP_TOOL_KINDS).toEqual(kinds);
  const events = [...kinds, "subagent", "shell", "future_kind", undefined].map((kind, index) => event(index + 1, { kind: "tool", toolId: `tool-${index}`, title: `Unique tool ${index}`, status: "completed", data: { kind } }));
  events.push(event(20, { kind: "tool", toolId: "tool-5", status: "completed" }));
  const { panel } = await openDetail(events);
  await userEvent.click(within(panel).getByRole("tab", { name: /^工具\s*14$/ }));
  await userEvent.click(within(panel).getByRole("combobox", { name: "工具类型" }));
  expect(screen.getAllByRole("option").map(option => option.textContent)).toEqual(["全部工具 · 14", "读取 · 1", "编辑 · 1", "删除 · 1", "移动 · 1", "搜索 · 1", "执行 · 1", "推理工具 · 1", "获取 · 1", "切换模式 · 1", "其他 · 5"]);
  await userEvent.click(screen.getByRole("option", { name: "执行 · 1" }));
  expect(within(panel).getByText("Unique tool 5")).toBeTruthy();
  expect(within(panel).queryByText("Unique tool 11")).toBeNull();
  await choose(panel, "工具类型", "其他 · 5");
  for (const index of [9, 10, 11, 12, 13]) expect(within(panel).getByText(`Unique tool ${index}`)).toBeTruthy();
  expect(within(panel).queryByText("Unique tool 5")).toBeNull();
  expect(acpToolKind("Execute")).toBe("other");
  expect(acpToolKind()).toBe("other");
  expect(acpToolKind("subagent")).toBe("other");
});

it("keeps tool search and reported file diffs scoped to the selected protocol kind", async () => {
  const events = [
    event(1, { kind: "tool", toolId: "edit", title: "Edit file", data: { kind: "edit", diffs: [{ path: "src/review.ts", oldText: "before", newText: "after" }, { path: "src/review.ts", oldText: "after", newText: "final" }] } }),
    event(2, { kind: "tool", toolId: "execute", title: "Run check", data: { kind: "execute", input: "pnpm check", locations: [{ path: "src/check.ts" }] } }),
  ];
  const { panel } = await openDetail(events);
  await userEvent.click(within(panel).getByRole("tab", { name: /^工具\s*2$/ }));
  const search = within(panel).getByRole("textbox", { name: "搜索当前回复的执行详情" });
  fireEvent.change(search, { target: { value: "check.ts" } });
  expect(within(panel).getByText("Run check")).toBeTruthy();
  expect(within(panel).queryByText("Edit file")).toBeNull();
  fireEvent.change(search, { target: { value: "missing" } });
  expect(within(panel).getByText("没有匹配的记录")).toBeTruthy();
  fireEvent.change(search, { target: { value: "" } });
  await choose(panel, "工具结果视图", "文件变更 · 1");
  expect(within(panel).getAllByRole("button", { name: "src/review.ts" })).toHaveLength(2);
  await userEvent.click(within(panel).getAllByRole("button", { name: "src/review.ts" })[0]!);
  expect(within(panel).getByText("before", { exact: true })).toBeTruthy();
  expect(within(panel).getByText("after", { exact: true })).toBeTruthy();
  await choose(panel, "工具类型", "执行 · 1");
  expect(within(panel).getByText("没有已上报的文件差异；这不代表没有文件被修改。")).toBeTruthy();
  expect(within(panel).getByRole("combobox", { name: "工具结果视图" }).textContent).toContain("文件变更 · 0");
  fireEvent.change(search, { target: { value: "src/review.ts" } });
  expect(within(panel).getByText("没有匹配的记录")).toBeTruthy();
});

it("reuses the latest plan snapshot for the selected historical turn and respects explicit clearing", async () => {
  const events = [event(1, { kind: "plan", data: { entries: [plan("Old step")] } }), event(2, { kind: "plan", data: { entries: [plan("Inspect source", "completed"), plan("Validate result", "in_progress")] } }), event(3, { kind: "plan", data: { entries: [plan("Other turn plan")] } }, "two")];
  const { panel, rerender } = await openDetail(events);
  await userEvent.click(within(panel).getByRole("tab", { name: "计划" }));
  expect(within(panel).getByText("Inspect source")).toBeTruthy();
  expect(within(panel).getByText("Validate result")).toBeTruthy();
  expect(within(panel).getByRole("listitem", { current: "step" }).textContent).toContain("Validate result");
  expect(within(panel).queryByText("Old step")).toBeNull();
  expect(within(panel).queryByText("Other turn plan")).toBeNull();
  const search = within(panel).getByRole("textbox", { name: "搜索当前回复的执行详情" });
  fireEvent.change(search, { target: { value: "validate" } });
  expect(within(panel).getAllByRole("listitem")).toHaveLength(2);
  fireEvent.change(search, { target: { value: "missing" } });
  expect(within(panel).getByText("没有匹配的记录")).toBeTruthy();
  fireEvent.change(search, { target: { value: "" } });
  rerender(<Harness events={[...events, event(4, { kind: "plan", data: { entries: [] } })]} />);
  expect(within(panel).getByText("没有匹配的记录")).toBeTruthy();
  expect(within(panel).queryByText("Inspect source")).toBeNull();
});

it("renders English categories and filters through the same real component combination", async () => {
  localStorage.setItem("fusion-language", "en");
  render(<Harness events={[event(1, { kind: "thought", text: "Review reasoning" }), event(2, { kind: "tool", toolId: "read", title: "Read source", data: { kind: "read" } })]} />);
  await userEvent.click(screen.getByRole("button", { name: "View execution" }));
  const panel = await screen.findByRole("complementary", { name: "Execution details" });
  expect(within(panel).getAllByRole("tab").map(tab => tab.textContent)).toEqual(["All", "Messages", "Thoughts", "Tools1", "Plan"]);
  await userEvent.click(within(panel).getByRole("tab", { name: /^Tools\s*1$/ }));
  await choose(panel, "Tool kind", "Read · 1");
  expect(within(panel).getByText("Read source")).toBeTruthy();
  await choose(panel, "Tool result view", "File changes · 0");
  expect(within(panel).getByText("No file diffs were reported. This does not mean no files were modified.")).toBeTruthy();
});

it("resets tool filters when switching selected replies instead of leaking the previous turn", async () => {
  const events = [event(1, { kind: "tool", toolId: "read", title: "Read first", data: { kind: "read" } }), event(2, { kind: "tool", toolId: "edit", title: "Edit second", data: { kind: "edit" } }, "two")];
  const { panel, rerender } = await openDetail(events);
  await userEvent.click(within(panel).getByRole("tab", { name: /^工具\s*1$/ }));
  await choose(panel, "工具类型", "读取 · 1");
  await choose(panel, "工具结果视图", "文件变更 · 0");
  rerender(<Harness events={events} turnId="two" />);
  expect(screen.queryByRole("complementary", { name: "执行详情" })).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "执行详情" }));
  const second = await screen.findByRole("complementary", { name: "执行详情" });
  await userEvent.click(within(second).getByRole("tab", { name: /^工具\s*1$/ }));
  expect(within(second).getByRole("combobox", { name: "工具类型" }).textContent).toBe("全部工具 · 1");
  expect(within(second).getByRole("combobox", { name: "工具结果视图" }).textContent).toBe("调用记录");
  expect(within(second).getByText("Edit second")).toBeTruthy();
});
