// @vitest-environment jsdom
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import { LocalizedError } from "../lib/i18n-errors";
import { useOpenChatFile } from "./use-chat-file-navigation";

vi.mock("../lib/http-api", () => ({ listChatSessionFiles: vi.fn(), listSessionRepositories: vi.fn() }));
beforeEach(() => {
  vi.mocked(api.listChatSessionFiles).mockResolvedValue({ files: [] });
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [{ path: "app", name: "app", branch: "main", head: "abc" }], truncated: false });
});
afterEach(() => { cleanup(); vi.resetAllMocks(); });
const base = { workspaceId: "w", conversationId: "c", scopeKey: "user:cloud:c", enabled: true };

it("旧环境、旧会话、卸载及禁用后的成功或失败均不打开文件", async () => {
  for (const change of ["environment", "conversation", "unmount", "disabled"]) {
    for (const failed of [false, true]) {
      let finish!: (value: Awaited<ReturnType<typeof api.listSessionRepositories>>) => void;
      let fail!: (reason: Error) => void;
      vi.mocked(api.listSessionRepositories).mockReturnValueOnce(new Promise((resolve, reject) => { finish = resolve; fail = reject; }));
      const onOpen = vi.fn();
      const view = renderHook(props => useOpenChatFile({ ...props, onOpen }), { initialProps: base });
      let pending!: Promise<void>;
      act(() => { pending = view.result.current!({ path: "src/a.ts" }); });
      if (change === "unmount") view.unmount();
      else view.rerender({ ...base, scopeKey: change === "environment" ? "user:machine:c" : base.scopeKey, conversationId: change === "conversation" ? "next" : base.conversationId, enabled: change !== "disabled" });
      await act(async () => {
        if (failed) fail(new Error("old failure")); else finish({ repositories: [], truncated: false });
        await pending;
      });
      expect(onOpen).not.toHaveBeenCalled();
      view.unmount();
    }
  }
});

it("连续点击只使用最新目标，过期失败不覆盖新结果", async () => {
  let fail!: (error: Error) => void;
  vi.mocked(api.listSessionRepositories).mockReturnValueOnce(new Promise((_resolve, reject) => { fail = reject; }));
  const onOpen = vi.fn();
  const view = renderHook(() => useOpenChatFile({ ...base, onOpen }));
  const first = view.result.current!({ path: "first.md" });
  await act(async () => { await view.result.current!({ path: "next.md", startLine: 2, endLine: 2 }); });
  await act(async () => { fail(new Error("old failure")); await first; });
  expect(onOpen).toHaveBeenCalledTimes(1);
  expect(onOpen).toHaveBeenCalledWith(expect.objectContaining({ conversationId: "c", path: "app/next.md", scope: "repositories", startLine: 2, endLine: 2 }), expect.anything());
});

it("当前目录读取失败保留真实失败语义，未开启会话预览时不请求", async () => {
  const error = new Error("permission denied");
  vi.mocked(api.listChatSessionFiles).mockRejectedValue(error);
  const onOpen = vi.fn();
  const view = renderHook(props => useOpenChatFile({ ...props, onOpen }), { initialProps: base });
  await expect(view.result.current!({ path: "report.md" })).rejects.toBe(error);
  expect(onOpen).not.toHaveBeenCalled();
  view.rerender({ ...base, enabled: false });
  expect(view.result.current).toBeUndefined();
});

it("无关联仓库且不在可见目录时抛出未找到提示，在产物子目录时可正常打开", async () => {
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [], truncated: false });
  const onOpen = vi.fn();
  const view = renderHook(props => useOpenChatFile({ ...props, onOpen }), { initialProps: base });
  await expect(view.result.current!({ path: "outputs/q4-regression-summary.md" })).rejects.toMatchObject({
    messageKey: "chat.sessionFilesPanel.fileNotFoundInSessionDirectories",
  } satisfies Partial<LocalizedError>);
  expect(onOpen).not.toHaveBeenCalled();

  vi.mocked(api.listChatSessionFiles).mockImplementation(async (_w, _c, scope) => ({
    files: scope === "artifacts"
      ? [{ path: "outputs/q4-regression-summary.md", name: "q4-regression-summary.md", kind: "file", size: 10, modifiedAt: "", text: true }]
      : [],
  }));
  await act(async () => {
    await view.result.current!({ path: "outputs/q4-regression-summary.md" });
    await view.result.current!({ path: "artifacts/outputs/q4-regression-summary.md" });
    await view.result.current!({ path: "/workspace/artifacts/outputs/q4-regression-summary.md" });
    await view.result.current!({ path: "/sandbox/session-1/artifacts/outputs/q4-regression-summary.md" });
  });
  expect(onOpen).toHaveBeenCalledTimes(4);
  expect(onOpen).toHaveBeenNthCalledWith(1, expect.objectContaining({ scope: "artifacts", path: "outputs/q4-regression-summary.md" }), expect.anything());
  expect(onOpen).toHaveBeenNthCalledWith(2, expect.objectContaining({ scope: "artifacts", path: "outputs/q4-regression-summary.md" }), expect.anything());
  expect(onOpen).toHaveBeenNthCalledWith(3, expect.objectContaining({ scope: "artifacts", path: "outputs/q4-regression-summary.md" }), expect.anything());
  expect(onOpen).toHaveBeenNthCalledWith(4, expect.objectContaining({ scope: "artifacts", path: "outputs/q4-regression-summary.md" }), expect.anything());
});
