// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, expect, it } from "vitest";
import { MessageContentRenderer } from "./message-content-renderer";
import type { ChatContentPart } from "../../lib/chat-message-content";
import { readChatContent } from "../../lib/chat-message-content";
import { generativeRendererLoader } from "./generative-ui/renderer-loader";
import { generativePartLoader } from "./generative-ui/part-loader";

// 正文顺序与真实卡片渲染合同；未预载的加载分支有独立回归。
beforeAll(async () => { await Promise.all([generativePartLoader.load(), generativeRendererLoader.load()]); });

afterEach(cleanup);
const source = { workspaceId: "ws", scopeKey: "scope-a", conversationId: "chat", messageId: "message" };
const candidate = (text: string) => ({ schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "s", props: { title: "卡片", text } }] } });
const ui = (id: string, text: string): ChatContentPart => ({ type: "ui", id, format: "fusion.ui/1", candidate: candidate(text) });
const renderText = (text: string) => <p>{text}</p>;

it("按文本与多张 UI 的正文顺序渲染，并按 part ID 去重", () => {
  const content: ChatContentPart[] = [{ type: "text", text: "正文一" }, ui("one", "第一卡"), { type: "text", text: "正文二" }, ui("two", "第二卡"), ui("one", "重复卡")];
  const view = render(<article data-slot="chat-reply-content"><MessageContentRenderer content={content} text="旧文本" source={source} renderText={renderText} /></article>);
  expect(view.container.querySelector('[data-slot="chat-reply-content"]')?.textContent).toBe("正文一卡片第一卡正文二卡片第二卡");
  expect(screen.getAllByTestId("generative-ui-artifact")).toHaveLength(2);
  expect(screen.queryByText("旧文本")).toBeNull();
  expect(screen.queryByText("重复卡")).toBeNull();
});

it("支持仅 UI、空正文、旧文本回退及未知格式单项降级", () => {
  const view = render(<MessageContentRenderer content={[ui("only", "仅卡片"), { type: "ui", id: "future", format: "future/1", candidate: {} }]} text="旧文本" source={source} renderText={renderText} />);
  expect(screen.getByText("仅卡片")).toBeTruthy();
  expect(screen.getByTestId("generative-ui-fallback").getAttribute("data-diagnostic-code")).toBe("unsupported_schema");
  view.rerender(<MessageContentRenderer content={[]} text="旧文本" source={source} renderText={renderText} />);
  expect(view.container.textContent).toBe("");
  view.rerender(<MessageContentRenderer text="旧文本" source={source} renderText={renderText} />);
  expect(screen.getByText("旧文本")).toBeTruthy();
});

it("使用宿主绑定版本，范围切换不复用旧内容", () => {
  const first: ChatContentPart = { ...ui("one", "第一版"), revision: 2 } as ChatContentPart;
  const view = render(<MessageContentRenderer content={[first]} text="" contentRevision={9} source={source} renderText={renderText} />);
  expect(screen.getByTestId("generative-ui-artifact").getAttribute("data-content-revision")).toBe("2");
  view.rerender(<MessageContentRenderer content={[{ ...ui("one", "旧版"), revision: 1 } as ChatContentPart]} text="" contentRevision={9} source={source} renderText={renderText} />);
  expect(screen.getByText("第一版")).toBeTruthy();
  view.rerender(<MessageContentRenderer content={[{ type: "ui", id: "one", format: "fusion.ui/1", candidate: { schemaVersion: "bad" } }]} text="" source={{ ...source, scopeKey: "scope-b" }} renderText={renderText} />);
  expect(screen.queryByText("第一版")).toBeNull();
  expect(screen.getByTestId("generative-ui-fallback")).toBeTruthy();
});

it("未知和非法 Part 分别降级，不能吞掉前后正文", () => {
  const content = readChatContent([{ type: "text", text: "前" }, { type: "future", value: 1 }, { type: "ui", id: "bad", format: "fusion.ui/1" }, { type: "text", text: "后" }]);
  const view = render(<MessageContentRenderer content={content} text="旧正文" source={source} renderText={renderText} />);
  expect(screen.getAllByTestId("generative-ui-fallback")).toHaveLength(2);
  expect(view.container.textContent?.startsWith("前")).toBe(true);
  expect(view.container.textContent?.endsWith("后")).toBe(true);
  expect(screen.queryByText("旧正文")).toBeNull();
});

it("相同 ID 的新版本更新原位，重复 Part 不改变卡片顺序", () => {
  const card = (id: string, text: string, revision: number): ChatContentPart => ({ type: "ui", id, format: "fusion.ui/1", candidate: candidate(text), revision });
  const view = render(<MessageContentRenderer content={[card("a", "A1", 1), card("b", "B1", 1)]} text="" source={source} renderText={renderText} />);
  const firstNode = screen.getAllByTestId("generative-ui-artifact")[0];
  view.rerender(<MessageContentRenderer content={[card("a", "A1", 1), card("b", "B1", 1), card("a", "A2", 2)]} text="" source={source} renderText={renderText} />);
  const cards = screen.getAllByTestId("generative-ui-artifact");
  expect(cards.map(node => node.getAttribute("data-artifact-id"))).toEqual(["a", "b"]);
  expect(cards[0]).toBe(firstNode);
  expect(screen.getByText("A2")).toBeTruthy();
  expect(screen.queryByText("A1")).toBeNull();
});
