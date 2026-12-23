// @vitest-environment jsdom
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { translate } from "./i18n";
import { createQueryClient } from "./query-feedback";
import { useSettingsMutation } from "./settings-mutation";

afterEach(cleanup);

function setup() {
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  return { notify, client, wrapper };
}

describe("useSettingsMutation", () => {
  it("请求未完成不报成功；表单卸载后完成仍只通知一次", async () => {
    const { notify, wrapper } = setup();
    let finish!: (value: number) => void;
    const request = new Promise<number>(resolve => { finish = resolve; });
    const saved = vi.fn();
    const { result, unmount } = renderHook(() => useSettingsMutation<number>({ mutationFn: () => request, onSuccess: saved }), { wrapper });
    act(() => result.current.mutate());
    await waitFor(() => expect(result.current.isPending).toBe(true));
    expect(notify.success).not.toHaveBeenCalled();
    unmount();
    await act(async () => { finish(2); await request; });
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
    expect(saved).toHaveBeenCalled();
  });

  it("失败不报成功，默认提供错误反馈并可重试", async () => {
    const { notify, wrapper } = setup();
    const request = vi.fn().mockRejectedValueOnce(new Error("failed")).mockResolvedValueOnce("ok");
    const { result } = renderHook(() => useSettingsMutation<string>({ mutationFn: request }), { wrapper });
    await act(async () => { await expect(result.current.mutateAsync()).rejects.toThrow("failed"); });
    expect(notify.success).not.toHaveBeenCalled();
    expect(notify.error).toHaveBeenCalledTimes(1);
    await act(async () => { await result.current.mutateAsync(); });
    expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存");
  });

  it("保留原位错误和自定义成功文案，避免重复错误提示", async () => {
    const { notify, wrapper } = setup();
    const request = vi.fn().mockRejectedValueOnce(new Error("conflict")).mockResolvedValueOnce("ok");
    const { result } = renderHook(() => useSettingsMutation<string>({ mutationFn: request, meta: { feedback: { error: "inline", success: "workspaceSettings.saved" } } }), { wrapper });
    await act(async () => { await expect(result.current.mutateAsync()).rejects.toThrow("conflict"); });
    expect(notify.error).not.toHaveBeenCalled();
    await act(async () => { await result.current.mutateAsync(); });
    expect(notify.success).toHaveBeenCalledTimes(1);
    expect(notify.success).toHaveBeenCalledWith(translate("zh-CN", "workspaceSettings.saved"));
  });
});
