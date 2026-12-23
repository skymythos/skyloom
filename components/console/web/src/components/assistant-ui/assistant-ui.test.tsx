// @vitest-environment jsdom
import { useState } from "react";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { AssistantComposer } from "./assistant-composer";
import { AssistantMessage, AssistantMessages, AssistantThread } from "./assistant-thread";

type Item = { id: string; role: "user" | "assistant"; text: string };
const getMessage = (item: Item) => ({ id: item.id, role: item.role, content: item.text });
afterEach(cleanup);

function Stateful({ text }: { text: string }) {
  const [open, setOpen] = useState(false);
  return <button type="button" onClick={() => setOpen(!open)}>{text}{open ? " 已展开" : ""}</button>;
}

it("按原消息 id 逐条渲染，不合并相邻 assistant，流式更新保留子组件状态", () => {
  const first: Item[] = [{ id: "a", role: "assistant", text: "第一段" }, { id: "b", role: "assistant", text: "第二段" }];
  const view = render(<AssistantThread scope="one" items={first} getMessage={getMessage}><AssistantMessages<Item>>{(item) => <Stateful text={item.text} />}</AssistantMessages></AssistantThread>);
  expect(screen.getAllByRole("button")).toHaveLength(2);
  fireEvent.click(screen.getByRole("button", { name: "第一段" }));
  view.rerender(<AssistantThread scope="one" items={[{ ...first[0], text: "第一段续写" }, first[1]]} getMessage={getMessage}><AssistantMessages<Item>>{(item) => <Stateful text={item.text} />}</AssistantMessages></AssistantThread>);
  expect(screen.getByRole("button", { name: "第一段续写 已展开" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "第二段" })).toBeTruthy();
  view.rerender(<AssistantThread scope="two" items={first} getMessage={getMessage}><AssistantMessages<Item>>{(item) => <Stateful text={item.text} />}</AssistantMessages></AssistantThread>);
  expect(screen.getByRole("button", { name: "第一段" })).toBeTruthy();
});

it("一条消息 renderer 抛错只降级该消息，其他消息与真实输入草稿继续可用", async () => {
  const errors = vi.spyOn(console, "error").mockImplementation(() => undefined);
  const items: Item[] = [{ id: "bad", role: "assistant", text: "异常正文" }, { id: "good", role: "assistant", text: "正常正文" }];
  const send = vi.fn();
  try {
    const view = render(<><AssistantThread scope="isolated" items={items} getMessage={getMessage}><AssistantMessages<Item>>{item => {
      if (item.id === "bad") throw new Error("invalid content");
      return <Stateful text={item.text} />;
    }}</AssistantMessages></AssistantThread><ComposerHarness onSend={send} /></>);
    expect(screen.getByText("当前区域暂时无法显示")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "正常正文" }));
    expect(screen.getByRole("button", { name: "正常正文 已展开" })).toBeTruthy();
    fireEvent.change(screen.getByRole("textbox", { name: "草稿" }), { target: { value: "保留并发送" } });
    await act(async () => { fireEvent.submit(view.container.querySelector("form")!); });
    expect(send).toHaveBeenCalledExactlyOnceWith("保留并发送");
  } finally { errors.mockRestore(); }
});

it("虚拟单条按 id 绑定且流式更新保留局部状态", () => {
  const view = render(<AssistantThread scope="virtual" items={[{ id: "a", role: "assistant", text: "旧" }]} getMessage={getMessage}><AssistantMessage id="a"><Stateful text="旧" /></AssistantMessage></AssistantThread>);
  fireEvent.click(screen.getByRole("button", { name: "旧" }));
  view.rerender(<AssistantThread scope="virtual" items={[{ id: "a", role: "assistant", text: "新" }]} getMessage={getMessage}><AssistantMessage id="a"><Stateful text="新" /></AssistantMessage></AssistantThread>);
  expect(screen.getByRole("button", { name: "新 已展开" })).toBeTruthy();
});

function ComposerHarness({ onSend, disabled = false, isSendDisabled = false }: { onSend: (text: string) => void | Promise<void>; disabled?: boolean; isSendDisabled?: boolean }) {
  const [value, setValue] = useState("草稿");
  return <AssistantComposer scope="test" value={value} onSend={onSend} disabled={disabled} isSendDisabled={isSendDisabled}>
    <input aria-label="草稿" value={value} onChange={(event) => setValue(event.target.value)} />
    <button type="submit">发送</button>
  </AssistantComposer>;
}

it("表单通过库发送；同步重复提交只派发一次，调用完成后原草稿可再次发送", async () => {
  const onSend = vi.fn();
  const view = render(<ComposerHarness onSend={onSend} />);
  const form = view.container.querySelector("form")!;
  await act(async () => { fireEvent.submit(form); fireEvent.submit(form); });
  expect(onSend).toHaveBeenCalledTimes(1);
  expect(onSend).toHaveBeenCalledWith("草稿");
  await act(async () => { fireEvent.submit(form); });
  expect(onSend).toHaveBeenCalledTimes(2);
  expect(onSend).toHaveBeenLastCalledWith("草稿");
  fireEvent.change(screen.getByRole("textbox", { name: "草稿" }), { target: { value: "新草稿" } });
  await act(async () => { fireEvent.submit(form); });
  expect(onSend).toHaveBeenCalledWith("新草稿");
});

it("宿主捕获失败后正常 resolve，保留的相同草稿仍可重试", async () => {
  const onSend = vi.fn(async () => { /* 宿主展示失败反馈并保留草稿 */ });
  const view = render(<ComposerHarness onSend={onSend} />);
  const form = view.container.querySelector("form")!;
  await act(async () => { fireEvent.submit(form); });
  expect(screen.getByRole("textbox", { name: "草稿" })).toHaveProperty("value", "草稿");
  await act(async () => { fireEvent.submit(form); });
  expect(onSend).toHaveBeenCalledTimes(2);
  expect(onSend).toHaveBeenNthCalledWith(2, "草稿");
});

it("disabled 与 isSendDisabled 均禁止发送，异步失败允许原草稿重试", async () => {
  const onSend = vi.fn().mockRejectedValueOnce(new Error("network")).mockResolvedValue(undefined);
  const view = render(<ComposerHarness onSend={onSend} disabled />);
  await act(async () => { fireEvent.submit(view.container.querySelector("form")!); });
  expect(onSend).not.toHaveBeenCalled();
  view.rerender(<ComposerHarness onSend={onSend} isSendDisabled />);
  await act(async () => { fireEvent.submit(view.container.querySelector("form")!); });
  expect(onSend).not.toHaveBeenCalled();
  view.rerender(<ComposerHarness onSend={onSend} />);
  const form = view.container.querySelector("form")!;
  await act(async () => { fireEvent.submit(form); });
  expect(onSend).toHaveBeenCalledTimes(1);
  await act(async () => { fireEvent.submit(form); });
  expect(onSend).toHaveBeenCalledTimes(2);
});

it("异步发送期间写入的新草稿不被迟到完成清除", async () => {
  let resolve!: () => void;
  const onSend = vi.fn().mockImplementationOnce(() => new Promise<void>((done) => { resolve = done; })).mockResolvedValue(undefined);
  const view = render(<ComposerHarness onSend={onSend} />);
  const form = view.container.querySelector("form")!;
  await act(async () => { fireEvent.submit(form); });
  fireEvent.change(screen.getByRole("textbox", { name: "草稿" }), { target: { value: "晚到草稿" } });
  await act(async () => { resolve(); });
  expect(screen.getByRole("textbox", { name: "草稿" })).toHaveProperty("value", "晚到草稿");
  await act(async () => { fireEvent.submit(form); });
  expect(onSend).toHaveBeenLastCalledWith("晚到草稿");
});
