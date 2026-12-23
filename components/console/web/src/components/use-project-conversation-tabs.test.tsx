// @vitest-environment jsdom
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useProjectConversationTabs } from "./use-project-conversation-tabs";

const initial = { scopeKey: "user:workspace:cloud:project:main", mainId: "main", requestedThreadId: undefined as string | undefined };
beforeEach(() => sessionStorage.clear());
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

it("主会话首位常驻；显式打开去重并保持顺序，激活仍以 URL 为准", () => {
  const hook = renderHook(props => useProjectConversationTabs(props), { initialProps: initial });
  expect(hook.result.current.activeId).toBe("main");
  act(() => { hook.result.current.open("a"); hook.result.current.open("b"); hook.result.current.open("a"); hook.result.current.open("main"); });
  expect(hook.result.current.threadIds).toEqual(["a", "b"]);
  expect(hook.result.current.activeId).toBe("main");
  hook.rerender({ ...initial, requestedThreadId: "b" });
  expect(hook.result.current.activeId).toBe("b");
  expect(hook.result.current.threadIds).toEqual(["a", "b"]);
});

it("深链与浏览器前后导航打开对应 Thread，普通渲染不会重新打开刚关闭的标签", () => {
  const deepLink: typeof initial = { ...initial, requestedThreadId: "a" };
  const hook = renderHook(props => useProjectConversationTabs(props), { initialProps: deepLink });
  expect(hook.result.current.threadIds).toEqual(["a"]);
  act(() => { hook.result.current.open("b"); });
  let next: string | undefined;
  act(() => { next = hook.result.current.close("a"); });
  expect(next).toBe("b");
  hook.rerender({ ...initial, requestedThreadId: "a" });
  expect(hook.result.current.threadIds).toEqual(["b"]);
  hook.rerender({ ...initial, requestedThreadId: "b" });
  hook.rerender(initial);
  expect(hook.result.current.activeId).toBe("main");
  hook.rerender({ ...initial, requestedThreadId: "a" });
  expect(hook.result.current.activeId).toBe("a");
  expect(hook.result.current.threadIds).toEqual(["b", "a"]);
});

it("关闭活动标签优先选择右邻，其次左邻，最后主会话；关闭后台标签不改变当前选择", () => {
  const hook = renderHook(props => useProjectConversationTabs(props), { initialProps: initial });
  act(() => { hook.result.current.open("a"); hook.result.current.open("b"); hook.result.current.open("c"); });
  hook.rerender({ ...initial, requestedThreadId: "b" });
  let next: string | undefined;
  act(() => { next = hook.result.current.close("a"); });
  expect(next).toBe("b");
  act(() => { next = hook.result.current.close("b"); });
  expect(next).toBe("c");
  hook.rerender({ ...initial, requestedThreadId: "c" });
  act(() => { hook.result.current.open("d"); });
  hook.rerender({ ...initial, requestedThreadId: "d" });
  act(() => { next = hook.result.current.close("d"); });
  expect(next).toBe("c");
  hook.rerender({ ...initial, requestedThreadId: "c" });
  act(() => { next = hook.result.current.close("c"); });
  expect(next).toBe("main");
  expect(hook.result.current.threadIds).toEqual([]);
});

it("主会话和未知标签不能关闭，同一事件内的打开/关闭也不丢更新", () => {
  const hook = renderHook(() => useProjectConversationTabs(initial));
  let result: string | undefined;
  act(() => {
    hook.result.current.open("a");
    result = hook.result.current.close("a");
    hook.result.current.open("b");
  });
  expect(result).toBe("main");
  expect(hook.result.current.threadIds).toEqual(["b"]);
  expect(hook.result.current.close("main")).toBeUndefined();
  expect(hook.result.current.close("unknown")).toBeUndefined();
  expect(hook.result.current.threadIds).toEqual(["b"]);
});

it("刷新仅恢复打开的 ID，不恢复旧活动标签，也不存正文和标题", () => {
  const first = renderHook(() => useProjectConversationTabs({ ...initial, requestedThreadId: "a" }));
  act(() => { first.result.current.open("b"); });
  expect(Object.values(sessionStorage).map(value => JSON.parse(value))).toEqual([["a", "b"]]);
  first.unmount();
  const second = renderHook(() => useProjectConversationTabs(initial));
  expect(second.result.current.threadIds).toEqual(["a", "b"]);
  expect(second.result.current.activeId).toBe("main");
});

it.each(["user", "workspace", "environment", "project", "main"])("%s 变化隔离标签，旧回调不写入新作用域", key => {
  const hook = renderHook(props => useProjectConversationTabs(props), { initialProps: initial });
  act(() => { hook.result.current.open("a"); });
  const oldOpen = hook.result.current.open;
  const oldClose = hook.result.current.close;
  hook.rerender({ ...initial, scopeKey: `other-${key}` });
  expect(hook.result.current.threadIds).toEqual([]);
  act(() => { hook.result.current.open("b"); oldOpen("stale"); });
  expect(oldClose("b")).toBeUndefined();
  expect(hook.result.current.threadIds).toEqual(["b"]);
  hook.rerender(initial);
  expect(hook.result.current.threadIds).toEqual(["a"]);
});

it("主会话身份改变时即使 scopeKey 未变也不继承旧标签", () => {
  const hook = renderHook(props => useProjectConversationTabs(props), { initialProps: initial });
  act(() => { hook.result.current.open("a"); });
  hook.rerender({ ...initial, mainId: "replacement" });
  expect(hook.result.current.activeId).toBe("replacement");
  expect(hook.result.current.threadIds).toEqual([]);
});

it.each(["not-json", '{"text":"not-tab-metadata"}', '["main","a","a",null,4,"","bad\\u0000id"]'])("损坏或不可信存储 %s 不破坏主会话", value => {
  const first = renderHook(() => useProjectConversationTabs(initial));
  first.unmount();
  sessionStorage.setItem(Object.keys(sessionStorage)[0], value);
  const second = renderHook(() => useProjectConversationTabs(initial));
  expect(second.result.current.activeId).toBe("main");
  expect(second.result.current.threadIds).toEqual(value.startsWith("[") ? ["a"] : []);
});

it("存储读写被拒绝时仍能在当前页面切换和关闭", () => {
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("unavailable"); });
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("unavailable"); });
  const hook = renderHook(props => useProjectConversationTabs(props), { initialProps: initial });
  act(() => { hook.result.current.open("a"); });
  hook.rerender({ ...initial, requestedThreadId: "a" });
  expect(hook.result.current.activeId).toBe("a");
  act(() => { hook.result.current.close("a"); });
  expect(hook.result.current.threadIds).toEqual([]);
});
