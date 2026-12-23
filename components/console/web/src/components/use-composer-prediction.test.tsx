// @vitest-environment jsdom
import { StrictMode, type ReactNode } from "react";
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { predictComposer } from "../api/composer-prediction";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { useComposerPrediction } from "./use-composer-prediction";
import { ConsolePreferencesProvider, useConsolePreferences } from "./console-preferences";
vi.mock("../api/composer-prediction", () => ({ predictComposer: vi.fn() }));
let access = true, valid = true;
vi.mock("./console-state-provider", () => ({ useConsoleStateTopicMode: () => ({ enabled: access }), useConsoleStateGuard: () => () => { if (!valid) throw Error("revoked"); } }));
const base = { scope: "u:w", workspaceId: "w", conversationId: "c", turn: { id: "t", revision: 1, status: "succeeded" }, draft: "", enabled: true };
const result = { turnId: "t", revision: 1, text: "继续" };
let resolve: (value: typeof result) => void;
beforeEach(() => { localStorage.clear(); vi.useFakeTimers(); access = true; valid = true; vi.mocked(predictComposer).mockReset().mockImplementation(() => new Promise(r => { resolve = r; })); });
afterEach(() => { cleanup(); localStorage.clear(); vi.useRealTimers(); });
async function advance() { await act(async () => { await vi.advanceTimersByTimeAsync(300); }); }
it("同轮忽略后不重复请求", async () => {
  const hook = renderHook(props => useComposerPrediction(props), { initialProps: base });
  await advance(); await act(async () => resolve(result));
  expect(hook.result.current.text).toBe("继续");
  act(() => hook.result.current.dismiss()); hook.rerender({ ...base, draft: "a" }); hook.rerender(base); await advance();
  expect(hook.result.current.text).toBeUndefined(); expect(predictComposer).toHaveBeenCalledTimes(1);
});
it("延迟内输入或忽略后不请求", async () => {
  const hook = renderHook(props => useComposerPrediction(props), { initialProps: base });
  hook.rerender({ ...base, draft: "a" }); hook.rerender(base); await advance(); expect(predictComposer).not.toHaveBeenCalled();
  hook.rerender({ ...base, scope: "other" }); act(() => hook.result.current.dismiss()); await advance(); expect(predictComposer).not.toHaveBeenCalled();
});
it("切换 scope 取消旧请求并拒绝乱序响应", async () => {
  const hook = renderHook(props => useComposerPrediction(props), { initialProps: base });
  await advance(); const first = resolve, signal = vi.mocked(predictComposer).mock.calls[0][1];
  hook.rerender({ ...base, scope: "other" }); expect(signal.aborted).toBe(true); await advance();
  await act(async () => first(result)); expect(hook.result.current.text).toBeUndefined();
  await act(async () => resolve({ ...result, text: "新结果" })); expect(hook.result.current.text).toBe("新结果");
});
it("撤权取消请求，失败静默处理", async () => {
  const hook = renderHook(props => useComposerPrediction(props), { initialProps: base });
  await advance(); const signal = vi.mocked(predictComposer).mock.calls[0][1]; valid = false; access = false; hook.rerender(base);
  expect(signal.aborted).toBe(true); await act(async () => resolve(result)); expect(hook.result.current.text).toBeUndefined();
  access = true; valid = true; vi.mocked(predictComposer).mockRejectedValueOnce(Error("failure"));
  hook.rerender({ ...base, turn: { ...base.turn, revision: 2 } }); await advance(); expect(hook.result.current.text).toBeUndefined();
});
it("非成功轮次不请求且响应身份不匹配不会显示", async () => {
  const hook = renderHook(props => useComposerPrediction(props), { initialProps: { ...base, turn: { ...base.turn, status: "running" } } });
  await advance(); expect(predictComposer).not.toHaveBeenCalled();
  hook.rerender(base); await advance(); await act(async () => resolve({ ...result, revision: 2 }));
  expect(hook.result.current.text).toBeUndefined();
});

it("StrictMode 重放 effect 后仍只发一次请求并显示预测", async () => {
  const wrapper = ({ children }: { children: ReactNode }) => <StrictMode>{children}</StrictMode>;
  const hook = renderHook(() => useComposerPrediction(base), { wrapper });
  await advance();
  expect(predictComposer).toHaveBeenCalledTimes(1);
  await act(async () => resolve(result));
  expect(hook.result.current.text).toBe("继续");
});
it("延迟结束前访问失效时不发请求", async () => {
  renderHook(() => useComposerPrediction(base));
  valid = false;
  await advance();
  expect(predictComposer).not.toHaveBeenCalled();
});

function usePredictionWithPreference() {
  const preferences = useConsolePreferences();
  return { ...useComposerPrediction(base), setEnabled: preferences.setComposerPredictionsEnabled };
}

it("已保存关闭偏好时不请求预测", async () => {
  localStorage.setItem("fusion-composer-predictions", "false");
  const hook = renderHook(usePredictionWithPreference, { wrapper: ConsolePreferencesProvider });
  await advance();
  expect(predictComposer).not.toHaveBeenCalled();
  expect(hook.result.current.text).toBeUndefined();
});

it("关闭取消在途预测并丢弃迟到结果，重新开启可取得本轮预测", async () => {
  const hook = renderHook(usePredictionWithPreference, { wrapper: ConsolePreferencesProvider });
  await advance();
  const late = resolve, signal = vi.mocked(predictComposer).mock.calls[0][1];
  act(() => hook.result.current.setEnabled(false));
  expect(signal.aborted).toBe(true);
  await act(async () => late(result));
  expect(hook.result.current.text).toBeUndefined();
  await advance();
  expect(predictComposer).toHaveBeenCalledTimes(1);
  act(() => hook.result.current.setEnabled(true));
  await advance();
  await act(async () => resolve(result));
  expect(predictComposer).toHaveBeenCalledTimes(2);
  expect(hook.result.current.text).toBe("继续");
});

it("关闭清除已显示的预测，另一个标签页关闭也取消在途调用", async () => {
  const hook = renderHook(usePredictionWithPreference, { wrapper: ConsolePreferencesProvider });
  await advance(); await act(async () => resolve(result));
  expect(hook.result.current.text).toBe("继续");
  act(() => hook.result.current.setEnabled(false));
  expect(hook.result.current.text).toBeUndefined();
  act(() => hook.result.current.setEnabled(true));
  await advance();
  const signal = vi.mocked(predictComposer).mock.calls[1][1], late = resolve;
  localStorage.setItem("fusion-composer-predictions", "false");
  act(() => window.dispatchEvent(new StorageEvent("storage", { key: "fusion-composer-predictions", newValue: "false" })));
  expect(signal.aborted).toBe(true);
  await act(async () => late(result));
  expect(hook.result.current.text).toBeUndefined();
});

it("在途请求被短暂禁用中断后恢复请求，并在生成后缓存跨切换展示", async () => {
  const hook = renderHook(props => useComposerPrediction(props), { initialProps: base });
  await advance();
  expect(predictComposer).toHaveBeenCalledTimes(1);
  const abortedSignal = vi.mocked(predictComposer).mock.calls[0][1];
  hook.rerender({ ...base, enabled: false });
  expect(abortedSignal.aborted).toBe(true);
  hook.rerender(base);
  await advance();
  expect(predictComposer).toHaveBeenCalledTimes(2);
  await act(async () => resolve(result));
  expect(hook.result.current.text).toBe("继续");

  hook.rerender({ ...base, enabled: false });
  expect(hook.result.current.text).toBeUndefined();
  hook.rerender(base);
  await advance();
  expect(hook.result.current.text).toBe("继续");
  expect(predictComposer).toHaveBeenCalledTimes(2);

  hook.rerender({ ...base, conversationId: "other-c", scope: "u:w:other-c" });
  expect(hook.result.current.text).toBeUndefined();
  await advance();
  expect(predictComposer).toHaveBeenCalledTimes(3);
  await act(async () => resolve({ ...result, text: "另一个会话的预测" }));
  expect(hook.result.current.text).toBe("另一个会话的预测");

  hook.rerender(base);
  expect(hook.result.current.text).toBe("继续");
  await advance();
  expect(predictComposer).toHaveBeenCalledTimes(3);
});

it("聊天内容或轮次变更时重新生成新预测，不受旧缓存影响", async () => {
  const hook = renderHook(props => useComposerPrediction(props), { initialProps: base });
  await advance();
  await act(async () => resolve(result));
  expect(hook.result.current.text).toBe("继续");

  hook.rerender({ ...base, turn: { id: "t", revision: 2, status: "succeeded" } });
  expect(hook.result.current.text).toBeUndefined();
  await advance();
  expect(predictComposer).toHaveBeenCalledTimes(2);
  await act(async () => resolve({ turnId: "t", revision: 2, text: "新一轮预测" }));
  expect(hook.result.current.text).toBe("新一轮预测");
});

it("同一作用域重挂载命中缓存，作用域清理后清空缓存", async () => {
  const draftScope = new ClientDraftScope("u", "w");
  const wrapper = ({ children }: { children: ReactNode }) => (
    <ClientDraftScopeContext.Provider value={draftScope}>{children}</ClientDraftScopeContext.Provider>
  );
  const first = renderHook(props => useComposerPrediction(props), { initialProps: base, wrapper });
  await advance();
  await act(async () => resolve(result));
  expect(first.result.current.text).toBe("继续");
  first.unmount();

  const second = renderHook(props => useComposerPrediction(props), { initialProps: base, wrapper });
  expect(second.result.current.text).toBe("继续");
  await advance();
  expect(predictComposer).toHaveBeenCalledTimes(1);

  act(() => draftScope.clear());
  expect(second.result.current.text).toBeUndefined();
  act(() => draftScope.activate());
  await advance();
  expect(predictComposer).toHaveBeenCalledTimes(2);
});
