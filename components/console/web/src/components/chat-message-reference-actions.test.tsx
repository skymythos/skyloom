// @vitest-environment jsdom
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { ChatConversationEvent } from "../lib/types";
import { ChatMessageReferenceActions } from "./chat-message-reference-actions";

afterEach(() => { cleanup(); vi.restoreAllMocks(); });
const event: ChatConversationEvent = { cursor: 1, turnId: "turn", type: "turn.succeeded", sequence: 2, occurredAt: "2026-09-10T00:00:00Z", data: { presentation: { traceIds: ["trace-1", "trace-1", "trace-2"] } } };

it("按消息方向排列操作，并调用引用与编辑", async () => {
  const quote = vi.fn();
  const edit = vi.fn();
  const { rerender } = render(<div className="group/message" tabIndex={0}><ChatMessageReferenceActions text="原文" onQuote={quote} onEdit={edit} messageRole="user" /></div>);
  let group = screen.getByRole("group", { name: "消息操作" });
  expect(within(group).getAllByRole("button").map(button => button.getAttribute("aria-label"))).toEqual(["更多消息操作", "编辑并重发", "复制 Markdown", "引用消息"]);
  expect(group.className).toContain("group-has-[:focus-visible]/message:opacity-100");
  await userEvent.click(screen.getByRole("button", { name: "编辑并重发" }));
  expect(edit).toHaveBeenCalledOnce();
  await userEvent.click(screen.getByRole("button", { name: "引用消息" }));
  expect(quote).toHaveBeenCalledOnce();
  rerender(<div className="group/message" tabIndex={0}><ChatMessageReferenceActions text="原文" onQuote={quote} onEdit={edit} messageRole="assistant" /></div>);
  group = screen.getByRole("group", { name: "消息操作" });
  expect(within(group).getAllByRole("button").map(button => button.getAttribute("aria-label"))).toEqual(["引用消息", "复制 Markdown", "更多消息操作"]);
});

it("复制失败可重试，成功后报告状态，并支持底部一键复制与去重 Trace ID", async () => {
  const user = userEvent.setup();
  const write = vi.fn().mockRejectedValueOnce(new Error("denied")).mockResolvedValue(undefined);
  Object.defineProperty(navigator.clipboard, "writeText", { configurable: true, value: write });
  render(<div className="group/message" tabIndex={0}><ChatMessageReferenceActions text="**Markdown**" onQuote={vi.fn()} messageRole="assistant" events={[event]} turnId="turn" /></div>);
  const directCopy = screen.getByRole("button", { name: "复制 Markdown" });
  await user.click(directCopy);
  await waitFor(() => expect(screen.getByRole("status").textContent).toBe("复制失败，请重试"));
  await user.click(directCopy);
  await waitFor(() => expect(screen.getByRole("status").textContent).toBe("已复制"));
  expect(write).toHaveBeenNthCalledWith(1, "**Markdown**");
  expect(write).toHaveBeenNthCalledWith(2, "**Markdown**");
  const more = screen.getByRole("button", { name: "更多消息操作" });
  await user.click(more);
  expect(screen.getByRole("group", { name: "消息操作" }).getAttribute("data-menu-open")).toBe("true");
  await user.click(screen.getByRole("menuitem", { name: "复制 Trace ID" }));
  expect(write).toHaveBeenLastCalledWith("trace-1\ntrace-2");
});

it("键盘打开菜单并用 Escape 关闭后回焦", async () => {
  const user = userEvent.setup();
  render(<div className="group/message" tabIndex={0}><ChatMessageReferenceActions text="内容" onQuote={vi.fn()} messageRole="user" /></div>);
  await user.tab();
  await user.tab();
  const more = screen.getByRole("button", { name: "更多消息操作" });
  expect(document.activeElement).toBe(more);
  await user.keyboard("{Enter}");
  expect(await screen.findByRole("menuitem", { name: "复制 Markdown" })).toBeTruthy();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(more));
  expect(screen.queryByRole("menu")).toBeNull();
});
