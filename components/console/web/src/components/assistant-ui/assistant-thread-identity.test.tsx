// @vitest-environment jsdom
import { useAuiState, type ThreadMessageLike } from "@assistant-ui/react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { AssistantMessages, AssistantThread } from "./assistant-thread";
import { assistantPartsLoader } from "./assistant-parts-loader";
import * as threadIndex from "./assistant-thread-index";

beforeAll(async () => { await assistantPartsLoader.load(); });

type Item = { id: string; text: string; sender: string; revision: number };
const identify = (item: Item) => `runtime:${item.id}`;
const convert = (item: Item): ThreadMessageLike => ({ id: identify(item), role: "assistant", content: item.text, metadata: { custom: { sender: item.sender, revision: item.revision } } });
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

it("真实Thread只在ID索引中跳过转换，runtime仍获得完整正文模型", () => {
  const items: Item[] = [{ id: "a", text: "完整正文甲", sender: "甲", revision: 1 }, { id: "b", text: "完整正文乙", sender: "乙", revision: 1 }];
  const actualIndex = threadIndex.indexAssistantThreadItems;
  let indexConversions = 0;
  function observeIndex<T>(source: readonly T[], project: (item: T) => { id?: string }, selector?: (item: T) => string) {
    return actualIndex(source, item => { indexConversions++; return project(item); }, selector);
  }
  vi.spyOn(threadIndex, "indexAssistantThreadItems").mockImplementation(observeIndex);
  const project = vi.fn(convert);
  const view = render(<AssistantThread scope="selected" items={items} getMessage={project} getMessageId={identify}>
    <AssistantMessages<Item> parts={{ hostCovers: [] }}>{() => null}</AssistantMessages>
  </AssistantThread>);
  expect(screen.getByText("完整正文甲")).toBeTruthy();
  expect(screen.getByText("完整正文乙")).toBeTruthy();
  expect(indexConversions).toBe(0);
  expect(project).toHaveBeenCalled(); // runtime 的合法转换不能与索引计数混为一谈。
  view.unmount();
  indexConversions = 0;
  render(<AssistantThread scope="fallback" items={items} getMessage={project}>
    <AssistantMessages<Item> parts={{ hostCovers: [] }}>{() => null}</AssistantMessages>
  </AssistantThread>);
  expect(screen.getByText("完整正文甲")).toBeTruthy();
  expect(indexConversions).toBe(items.length);
});

function StatefulMessage({ item }: { item: Item }) {
  const [expanded, setExpanded] = useState(false);
  const runtimeId = useAuiState(state => state.message.id);
  const metadata = useAuiState(state => state.message.metadata.custom);
  return <><button type="button" onClick={() => setExpanded(!expanded)}>{item.text}{expanded ? " 已展开" : ""}</button><output data-testid={runtimeId}>{JSON.stringify(metadata)}</output></>;
}

it("稳定selector保留消息关联和局部状态，元数据更新及scope切换不被ID缓存遮蔽", () => {
  const items: Item[] = [{ id: "a", text: "原正文", sender: "甲", revision: 1 }];
  const thread = (scope: string, source: Item[]) => <AssistantThread scope={scope} items={source} getMessage={convert} getMessageId={identify}>
    <AssistantMessages<Item>>{item => <StatefulMessage item={item} />}</AssistantMessages>
  </AssistantThread>;
  const view = render(thread("one", items));
  fireEvent.click(screen.getByRole("button", { name: "原正文" }));
  const changed = [{ ...items[0], text: "更新正文", sender: "乙" }];
  view.rerender(thread("one", changed));
  expect(screen.getByRole("button", { name: "更新正文 已展开" })).toBeTruthy();
  expect(screen.getByTestId("runtime:a").textContent).toBe(JSON.stringify({ sender: "乙", revision: 1 }));
  view.rerender(thread("two", items));
  expect(screen.getByRole("button", { name: "原正文" })).toBeTruthy();
  expect(screen.getByTestId("runtime:a").textContent).toBe(JSON.stringify({ sender: "甲", revision: 1 }));
});

it("相同items更换语言相关转换时，runtime正文仍刷新而ID保持", () => {
  const items: Item[] = [{ id: "a", text: "正文", sender: "甲", revision: 1 }];
  const thread = (language: string) => <AssistantThread scope="locale" items={items} getMessage={item => ({ ...convert(item), content: `${language}:${item.text}` })} getMessageId={identify}>
    <AssistantMessages<Item> parts={{ hostCovers: [] }}>{() => null}</AssistantMessages>
  </AssistantThread>;
  const view = render(thread("中文"));
  expect(screen.getByText("中文:正文")).toBeTruthy();
  view.rerender(thread("English"));
  expect(screen.getByText("English:正文")).toBeTruthy();
  expect(screen.queryByText("中文:正文")).toBeNull();
});

it("windowed消息仍通过投影ID关联宿主对象和完整runtime元数据", () => {
  const items: Item[] = [{ id: "a", text: "窗口正文甲", sender: "甲", revision: 1 }, { id: "b", text: "窗口正文乙", sender: "乙", revision: 2 }];
  render(<AssistantThread scope="windowed" items={items} getMessage={convert} getMessageId={identify}>
    <AssistantMessages<Item> windowed getAnchorId={item => item.id}>{item => <StatefulMessage item={item} />}</AssistantMessages>
  </AssistantThread>);
  expect(screen.getByRole("button", { name: "窗口正文甲" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "窗口正文乙" })).toBeTruthy();
  expect(screen.getByTestId("runtime:a").textContent).toBe(JSON.stringify({ sender: "甲", revision: 1 }));
  expect(screen.getByTestId("runtime:b").textContent).toBe(JSON.stringify({ sender: "乙", revision: 2 }));
});
