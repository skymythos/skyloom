// @vitest-environment jsdom

import { useState } from "react";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ChatExecutionDetailPanel, ChatExecutionWorkspace, ExecutionDetailSummary, useChatExecutionDetails, useChatExecutionSource } from "./chat-execution-details";

afterEach(cleanup);

function Source({ source = "conversation-a", text = "原始流式记录" }: { source?: string; text?: string }) {
  const context = useChatExecutionSource(source);
  const [draft, setDraft] = useState("");
  return <div>
    <label>会话草稿<input value={draft} onChange={event => setDraft(event.target.value)} /></label>
    <button onClick={() => context?.setBlocked(true)}>阻断环境</button>
    <button onClick={() => context?.setBlocked(false)}>恢复环境</button>
    <ExecutionDetailSummary sourceKey={source} turnId="turn-a" status="running" toolCount={2} />
    <ChatExecutionDetailPanel sourceKey={source} turnId="turn-a" title={source} status="running" categories={[{ id: "all", label: "全部" }, { id: "tool", label: "工具" }]}>
      {(category, query) => <p>{query ? `${category}:${query}` : text}</p>}
    </ChatExecutionDetailPanel>
  </div>;
}
const panel = () => screen.getByRole("complementary", { name: "执行详情" });

describe("ChatExecutionWorkspace", () => {
  it("关闭、放大、实时数据更新及分类搜索不会重挂载草稿节点", async () => {
    const { rerender } = render(<ChatExecutionWorkspace scopeKey="workspace-a"><Source /></ChatExecutionWorkspace>);
    const draft = screen.getByRole("textbox", { name: "会话草稿" });
    fireEvent.change(draft, { target: { value: "未发送的草稿" } });
    const opener = screen.getByRole("button", { name: "执行详情" }); opener.focus(); fireEvent.click(opener);
    expect(within(panel()).getByText("原始流式记录")).toBeTruthy();
    fireEvent.click(within(panel()).getByRole("button", { name: "放大执行详情" }));
    expect(screen.getByRole("textbox", { name: "会话草稿", hidden: true })).toBe(draft);
    fireEvent.click(within(panel()).getByRole("button", { name: "还原详情宽度" }));
    rerender(<ChatExecutionWorkspace scopeKey="workspace-a"><Source text="后续消息已流入" /></ChatExecutionWorkspace>);
    expect(within(panel()).getByText("后续消息已流入")).toBeTruthy();
    fireEvent.mouseDown(within(panel()).getByRole("tab", { name: "工具" }), { button: 0, ctrlKey: false });
    fireEvent.change(within(panel()).getByRole("textbox", { name: "搜索当前回复的执行详情" }), { target: { value: "cargo" } });
    expect(within(panel()).getByText("tool:cargo")).toBeTruthy();
    fireEvent.click(within(panel()).getByRole("button", { name: "关闭执行详情" }));
    expect(screen.queryByRole("complementary", { name: "执行详情" })).toBeNull();
    expect(screen.getByRole("textbox", { name: "会话草稿" })).toBe(draft);
    expect((draft as HTMLInputElement).value).toBe("未发送的草稿");
    await waitFor(() => expect(document.activeElement).toBe(opener));
  });

  it("作用域切换立即隐藏旧记录，来源卸载清理选择", () => {
    const { rerender } = render(<ChatExecutionWorkspace scopeKey="workspace-a"><Source /></ChatExecutionWorkspace>);
    fireEvent.click(screen.getByRole("button", { name: "执行详情" }));
    expect(panel()).toBeTruthy();
    rerender(<ChatExecutionWorkspace scopeKey="workspace-b"><Source source="conversation-b" /></ChatExecutionWorkspace>);
    expect(screen.queryByRole("complementary", { name: "执行详情" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "执行详情" }));
    expect(within(panel()).getByText("conversation-b")).toBeTruthy();
    rerender(<ChatExecutionWorkspace scopeKey="workspace-b"><p>会话已关闭</p></ChatExecutionWorkspace>);
    expect(screen.queryByRole("complementary", { name: "执行详情" })).toBeNull();
  });

  it("环境阻断隐藏同一详情宿主，恢复后保留选择和草稿", () => {
    render(<ChatExecutionWorkspace scopeKey="workspace-a"><Source /></ChatExecutionWorkspace>);
    const draft = screen.getByRole("textbox", { name: "会话草稿" });
    fireEvent.change(draft, { target: { value: "恢复后再发送" } });
    fireEvent.click(screen.getByRole("button", { name: "执行详情" }));
    const detail = panel();
    fireEvent.click(screen.getByRole("button", { name: "阻断环境" }));
    // hidden 由宿主的 Tailwind 布局负责；选中数据和输入 DOM 均保留。
    expect(document.querySelector('[data-slot="split-pane-right"]')?.hasAttribute("hidden")).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "恢复环境" }));
    expect(panel()).toBe(detail); expect((draft as HTMLInputElement).value).toBe("恢复后再发送");
  });

  it("Escape 只在详情区域关闭，保留聊天焦点与草稿", async () => {
    render(<ChatExecutionWorkspace scopeKey="workspace-a"><Source /></ChatExecutionWorkspace>);
    const opener = screen.getByRole("button", { name: "执行详情" }); opener.focus(); fireEvent.click(opener);
    const draft = screen.getByRole("textbox", { name: "会话草稿" }); draft.focus();
    fireEvent.keyDown(draft, { key: "Escape" }); expect(panel()).toBeTruthy();
    const query = within(panel()).getByRole("textbox", { name: "搜索当前回复的执行详情" }); query.focus();
    fireEvent.keyDown(query, { key: "Escape" });
    expect(screen.queryByRole("complementary", { name: "执行详情" })).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(opener));
  });

  it("provider 外安全返回 null，不造独立数据状态", () => {
    function Probe() { return <p>{useChatExecutionDetails() === null ? "未绑定" : "已绑定"}</p>; }
    render(<Probe />); expect(screen.getByText("未绑定")).toBeTruthy();
  });
});
