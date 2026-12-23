// @vitest-environment jsdom
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { useChatModelSelection } from "./use-chat-model-selection";

const model = { gatewayId: "gateway", model: "deepseek" };
const prefix = (user = "user", workspace = "w") => `fusion:chat-model:${JSON.stringify([user, workspace])}:`;
const wrapper = (owner: ClientDraftScope) => ({ children }: { children: React.ReactNode }) => <ClientDraftScopeContext.Provider value={owner}>{children}</ClientDraftScopeContext.Provider>;
beforeEach(() => localStorage.clear());
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

it("关闭页面后新的用户作用域从本地存储恢复模型，只保存结构化身份", () => {
  const first = renderHook(() => useChatModelSelection("w", "conversation"), { wrapper: wrapper(new ClientDraftScope("user", "w")) });
  act(() => first.result.current.onChange({ ...model, apiKey: "must-not-persist" } as typeof model));
  first.unmount();
  const restored = renderHook(() => useChatModelSelection("w", "conversation"), { wrapper: wrapper(new ClientDraftScope("user", "w")) });
  expect(restored.result.current.model).toEqual(model);
  expect(JSON.parse(localStorage.getItem(prefix() + "conversation")!)).toEqual(model);
  expect(localStorage.getItem(prefix() + "conversation")).not.toContain("must-not-persist");
});

it("不同用户、工作区和会话配置作用域不继承选择，切回时恢复", () => {
  const first = renderHook(({ scope }) => useChatModelSelection("w", scope), { initialProps: { scope: "first" }, wrapper: wrapper(new ClientDraftScope("user", "w")) });
  act(() => first.result.current.onChange(model));
  first.rerender({ scope: "other" });
  expect(first.result.current.model).toBeUndefined();
  first.rerender({ scope: "first" });
  expect(first.result.current.model).toEqual(model);
  const otherUser = renderHook(() => useChatModelSelection("w", "first"), { wrapper: wrapper(new ClientDraftScope("other", "w")) });
  expect(otherUser.result.current.model).toBeUndefined();
  const otherWorkspace = renderHook(() => useChatModelSelection("other", "first"), { wrapper: wrapper(new ClientDraftScope("user", "other")) });
  expect(otherWorkspace.result.current.model).toBeUndefined();
  const mismatched = renderHook(() => useChatModelSelection("other", "first"), { wrapper: wrapper(new ClientDraftScope("user", "w")) });
  act(() => mismatched.result.current.onChange(model));
  expect(mismatched.result.current.model).toBeUndefined();
});

it("卸载后退出仍清理未打开会话，撤权和迟到回调不能复活选择", () => {
  const owner = new ClientDraftScope("user", "w");
  const first = renderHook(() => useChatModelSelection("w", "first"), { wrapper: wrapper(owner) });
  act(() => first.result.current.onChange(model));
  const late = first.result.current.onChange;
  first.unmount();
  localStorage.setItem(prefix() + "unopened", JSON.stringify(model));
  localStorage.setItem(prefix("other") + "unopened", JSON.stringify(model));
  act(() => owner.clear());
  act(() => late(model));
  expect(localStorage.getItem(prefix() + "first")).toBeNull();
  expect(localStorage.getItem(prefix() + "unopened")).toBeNull();
  expect(localStorage.getItem(prefix("other") + "unopened")).not.toBeNull();
  const inactive = renderHook(() => useChatModelSelection("w", "first"), { wrapper: wrapper(owner) });
  act(() => inactive.result.current.onChange(model));
  expect(inactive.result.current.model).toBeUndefined();
  act(() => owner.activate());
  expect(inactive.result.current.model).toBeUndefined();
});

it.each(["broken", "null", "[]", '{"gatewayId":"gateway","model":""}', '{"gatewayId":"","model":"deepseek"}', '{"gatewayId":4,"model":"deepseek"}'])("损坏或不完整的持久化选择不覆盖历史：%s", value => {
  localStorage.setItem(prefix() + "conversation", value);
  const view = renderHook(() => useChatModelSelection("w", "conversation"), { wrapper: wrapper(new ClientDraftScope("user", "w")) });
  expect(view.result.current.model).toBeUndefined();
});

it("浏览器禁止存储时页面内选择仍可使用，清理不会抛错", () => {
  vi.spyOn(localStorage, "getItem").mockImplementation(() => { throw new Error("blocked"); });
  vi.spyOn(localStorage, "setItem").mockImplementation(() => { throw new Error("blocked"); });
  vi.spyOn(localStorage, "removeItem").mockImplementation(() => { throw new Error("blocked"); });
  const owner = new ClientDraftScope("user", "w");
  const view = renderHook(() => useChatModelSelection("w", "first"), { wrapper: wrapper(owner) });
  act(() => view.result.current.onChange(model));
  expect(view.result.current.model).toEqual(model);
  act(() => owner.clear());
  expect(view.result.current.model).toBeUndefined();
});
