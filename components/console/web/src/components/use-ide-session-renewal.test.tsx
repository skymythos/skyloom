// @vitest-environment jsdom
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useIDESessionRenewal } from "./use-ide-session-renewal";

const session = () => ({ url: "/ide", expiresAt: Date.now() + 300_000 });
beforeEach(() => vi.useFakeTimers());
afterEach(() => { cleanup(); vi.useRealTimers(); });

it("uses actual browser expiry and renews twice across two five-minute boundaries", async () => {
  const renew = vi.fn(async () => session());
  renderHook(() => useIDESessionRenewal(session(), renew));
  await act(() => vi.advanceTimersByTimeAsync(269_999));
  expect(renew).not.toHaveBeenCalled();
  await act(() => vi.advanceTimersByTimeAsync(1));
  expect(renew).toHaveBeenCalledTimes(1);
  await act(() => vi.advanceTimersByTimeAsync(270_000));
  expect(renew).toHaveBeenCalledTimes(2);
});

it("reports failure and retries without discarding the existing session", async () => {
  const current = session();
  const renew = vi.fn().mockRejectedValueOnce(new Error("offline")).mockImplementation(async () => session());
  const result = renderHook(() => useIDESessionRenewal(current, renew));
  await act(() => vi.advanceTimersByTimeAsync(270_000));
  expect(result.result.current).toBe(true);
  await act(() => vi.advanceTimersByTimeAsync(5_000));
  expect(result.result.current).toBe(false);
  expect(renew).toHaveBeenCalledTimes(2);
});

it("refreshes overdue access on focus and prevents concurrent refreshes", async () => {
  const current = session();
  const renew = vi.fn((_signal: AbortSignal) => new Promise<ReturnType<typeof session>>(() => {}));
  const result = renderHook(() => useIDESessionRenewal(current, renew));
  vi.setSystemTime(current.expiresAt + 1);
  await act(async () => { window.dispatchEvent(new Event("focus")); document.dispatchEvent(new Event("visibilitychange")); });
  expect(renew).toHaveBeenCalledTimes(1);
  const signal = renew.mock.calls[0]?.[0] as AbortSignal | undefined;
  result.unmount();
  expect(signal?.aborted).toBe(true);
});

it("cancels the old attempt timer on scope change and unmount", async () => {
  const renew = vi.fn(async () => session());
  const result = renderHook(({ access }) => useIDESessionRenewal(access, renew), { initialProps: { access: session() } });
  await act(() => vi.advanceTimersByTimeAsync(200_000));
  result.rerender({ access: session() });
  await act(() => vi.advanceTimersByTimeAsync(70_000));
  expect(renew).not.toHaveBeenCalled();
  result.unmount();
  await act(() => vi.advanceTimersByTimeAsync(300_000));
  expect(renew).not.toHaveBeenCalled();
});
