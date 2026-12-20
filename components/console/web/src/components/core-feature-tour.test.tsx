// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ComponentProps, KeyboardEvent, ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { CoreFeatureTour } from "./core-feature-tour";

const api = vi.hoisted(() => ({ get: vi.fn(), save: vi.fn() }));
const overlay = vi.hoisted(() => ({
  closeAutoFocus: undefined as ((event: { preventDefault: () => void }) => void) | undefined,
  focusOutside: undefined as ((event: { preventDefault: () => void }) => void) | undefined,
}));
vi.mock("../lib/onboarding-api", () => ({
  onboardingKey: (userId: string) => ["onboarding", userId],
  getOnboardingState: api.get,
  saveOnboardingState: api.save,
}));
vi.mock("./use-i18n", () => ({ useI18n: () => ({ t: (key: string, values?: Record<string, string | number>) => values ? Object.entries(values).reduce((text, [name, value]) => text.replace(`{${name}}`, String(value)), key) : key }) }));
vi.mock("./ui/popover", async () => {
  const React = await import("react");
  type ContentProps = ComponentProps<"div"> & {
    onEscapeKeyDown?: (event: KeyboardEvent<HTMLDivElement>) => void;
    onCloseAutoFocus?: (event: { preventDefault: () => void }) => void;
    onFocusOutside?: (event: { preventDefault: () => void }) => void;
  };
  return {
    Popover: ({ children }: { children: ReactNode }) => <>{children}</>,
    PopoverAnchor: () => null,
    PopoverContent: React.forwardRef<HTMLDivElement, ContentProps>((contentProps, ref) => {
      const [portalMounted, setPortalMounted] = React.useState(false);
      React.useEffect(() => {
        const timer = window.setTimeout(() => setPortalMounted(true), 0);
        return () => window.clearTimeout(timer);
      }, []);
      if (!portalMounted) return null;
      const { children, onEscapeKeyDown, onCloseAutoFocus, onFocusOutside, ...props } = contentProps;
      overlay.closeAutoFocus = onCloseAutoFocus;
      overlay.focusOutside = onFocusOutside;
      return <div data-radix-popper-content-wrapper className="duration-300"><div {...props} ref={ref} onKeyDown={(event) => { if (event.key === "Escape") onEscapeKeyDown?.(event); }}>{children}</div></div>;
    }),
  };
});

const initialState = { version: 1 as const, revision: 1, setupCompleted: true, tourCompleted: false, tourDismissed: false };
const doneState = { ...initialState, revision: 2, tourCompleted: true };

beforeEach(() => {
  overlay.closeAutoFocus = undefined;
  overlay.focusOutside = undefined;
  api.get.mockResolvedValue(initialState);
  api.save.mockResolvedValue(doneState);
  window.matchMedia = vi.fn().mockReturnValue({ matches: false, addListener: vi.fn(), removeListener: vi.fn() });
  HTMLElement.prototype.scrollIntoView = vi.fn();
});
afterEach(() => { cleanup(); vi.clearAllMocks(); vi.restoreAllMocks(); vi.useRealTimers(); });

function renderTour(userId = "user-1", workspaceId = "workspace-1", includeTargets = true) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={queryClient}>{includeTargets && <><button type="button" data-tour="assistant" className="ring-2">助手</button><button type="button" data-tour="knowledge">知识库</button><button type="button" data-tour="marketplace">市场</button><button type="button" data-tour="connectors">连接器</button><button type="button" data-tour="sandbox">开发机</button></>}<CoreFeatureTour userId={userId} workspaceId={workspaceId} /></QueryClientProvider>);
}

describe("CoreFeatureTour", () => {
  it("只在已完成初始设置且导览尚未完成或跳过时自动显示", async () => {
    renderTour();
    expect(await screen.findByRole("dialog")).toBeTruthy();
    cleanup();
    api.get.mockResolvedValueOnce({ ...initialState, setupCompleted: false });
    renderTour();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    cleanup();
    api.get.mockResolvedValueOnce({ ...initialState, tourDismissed: true });
    renderTour();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    cleanup();
    renderTour("");
    expect(api.get).toHaveBeenCalledTimes(3);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("支持五步前进与返回，并在完成时按 revision 保存", async () => {
    renderTour();
    expect(await screen.findByRole("heading", { name: "shell.coreFeatureTour.assistantTitle" })).toBeTruthy();
    await waitFor(() => expect(HTMLElement.prototype.scrollIntoView).toHaveBeenCalledWith({ behavior: "smooth", block: "nearest", inline: "nearest" }));
    for (const title of ["knowledgeTitle", "marketplaceTitle", "connectorsTitle", "sandboxTitle"]) {
      fireEvent.click(screen.getByRole("button", { name: "shell.coreFeatureTour.next" }));
      expect(await screen.findByRole("heading", { name: `shell.coreFeatureTour.${title}` })).toBeTruthy();
    }
    fireEvent.click(screen.getByRole("button", { name: "shell.coreFeatureTour.previous" }));
    expect(screen.getByRole("heading", { name: "shell.coreFeatureTour.connectorsTitle" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "shell.coreFeatureTour.next" }));
    fireEvent.click(screen.getByRole("button", { name: "shell.coreFeatureTour.complete" }));
    await waitFor(() => expect(api.save).toHaveBeenCalledWith("complete-tour", 1));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("跳过与 Escape 都持久化为跳过", async () => {
    const { unmount } = renderTour();
    const dialog = await screen.findByRole("dialog");
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => expect(api.save).toHaveBeenCalledWith("dismiss-tour", 1));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    unmount();
    api.get.mockResolvedValueOnce(initialState);
    renderTour();
    fireEvent.click(await screen.findByRole("button", { name: "shell.coreFeatureTour.skip" }));
    await waitFor(() => expect(api.save).toHaveBeenCalledWith("dismiss-tour", 1));
  });

  it("保存失败时保留导览，CAS 冲突读取新 revision 后可重试", async () => {
    api.get.mockResolvedValueOnce(initialState).mockResolvedValueOnce({ ...initialState, revision: 4 });
    api.save.mockRejectedValueOnce(Object.assign(new Error("conflict"), { status: 409 })).mockResolvedValueOnce({ ...doneState, revision: 5 });
    renderTour();
    fireEvent.click(await screen.findByRole("button", { name: "shell.coreFeatureTour.skip" }));
    expect(await screen.findByText("shell.coreFeatureTour.revisionChanged")).toBeTruthy();
    await waitFor(() => expect(api.get).toHaveBeenCalledTimes(2));
    fireEvent.click(screen.getByRole("button", { name: "shell.coreFeatureTour.retry" }));
    await waitFor(() => expect(api.save).toHaveBeenLastCalledWith("dismiss-tour", 4));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("普通保存失败时保留当前步骤并允许重试", async () => {
    api.save.mockRejectedValueOnce(new Error("temporarily unavailable")).mockResolvedValueOnce(doneState);
    renderTour();
    fireEvent.click(await screen.findByRole("button", { name: "shell.coreFeatureTour.skip" }));
    expect(await screen.findByText("shell.coreFeatureTour.saveFailed")).toBeTruthy();
    expect(screen.getByRole("dialog")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "shell.coreFeatureTour.retry" }));
    await waitFor(() => expect(api.save).toHaveBeenLastCalledWith("dismiss-tour", 1));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it.each([{ tourCompleted: true }, { tourDismissed: true }])("旧重开事件不能覆盖已完成或跳过的状态 %o", async state => {
    api.get.mockResolvedValue({ ...initialState, ...state });
    renderTour();
    await waitFor(() => expect(api.get).toHaveBeenCalledOnce());
    await act(async () => { window.dispatchEvent(new Event("fusion:restart-tour")); });
    await act(async () => { await new Promise(resolve => window.setTimeout(resolve, 0)); });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.save).not.toHaveBeenCalled();
  });

  it("首次导览清理自己添加的高亮且尊重减少动态偏好", async () => {
    window.matchMedia = vi.fn().mockReturnValue({ matches: true, addListener: vi.fn(), removeListener: vi.fn() });
    const view = renderTour();
    expect(await screen.findByRole("dialog")).toBeTruthy();
    expect(HTMLElement.prototype.scrollIntoView).toHaveBeenCalledWith({ behavior: "auto", block: "nearest", inline: "nearest" });
    const target = view.container.querySelector<HTMLElement>('[data-tour="assistant"]')!;
    expect(target.classList.contains("ring-2")).toBe(true);
    expect(target.classList.contains("ring-ring")).toBe(true);
    expect(target.classList.contains("ring-inset")).toBe(true);
    view.unmount();
    expect(target.classList.contains("ring-2")).toBe(true);
    expect(target.classList.contains("ring-ring")).toBe(false);
    expect(target.classList.contains("ring-inset")).toBe(false);
  });

  it("打开时忽略一次原页面焦点转移，关闭时把焦点交还锚点", async () => {
    // 明确保持在首个动画帧前，不能让主机调度决定是否仍处于打开保护窗口。
    vi.spyOn(window, "requestAnimationFrame").mockImplementation(() => 1);
    vi.spyOn(window, "cancelAnimationFrame").mockImplementation(() => undefined);
    renderTour();
    const dialog = await screen.findByRole("dialog");
    const focusOutside = { preventDefault: vi.fn() };
    overlay.focusOutside?.(focusOutside);
    expect(focusOutside.preventDefault).toHaveBeenCalledOnce();
    const nextFocusOutside = { preventDefault: vi.fn() };
    overlay.focusOutside?.(nextFocusOutside);
    expect(nextFocusOutside.preventDefault).not.toHaveBeenCalled();
    expect(screen.getByRole("dialog")).toBe(dialog);
    fireEvent.click(screen.getByRole("button", { name: "shell.coreFeatureTour.skip" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const closeAutoFocus = { preventDefault: vi.fn() };
    act(() => overlay.closeAutoFocus?.(closeAutoFocus));
    expect(closeAutoFocus.preventDefault).toHaveBeenCalledOnce();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "助手" }));
  });

  it("步骤切换保留弹层节点并给定位 wrapper 添加 reduced-motion transform transition", async () => {
    const view = renderTour();
    const dialog = await screen.findByRole("dialog");
    const wrapper = dialog.parentElement!;
    await waitFor(() => expect(wrapper.classList.contains("transition-transform")).toBe(true));
    expect(wrapper.classList.contains("duration-300")).toBe(true);
    expect(wrapper.classList.contains("ease-out")).toBe(true);
    expect(wrapper.classList.contains("motion-reduce:transition-none")).toBe(true);
    expect(dialog.classList.contains("motion-reduce:transition-none")).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "shell.coreFeatureTour.next" }));
    expect(await screen.findByRole("heading", { name: "shell.coreFeatureTour.knowledgeTitle" })).toBeTruthy();
    expect(screen.getByRole("dialog")).toBe(dialog);
    view.unmount();
    expect(wrapper.classList.contains("duration-300")).toBe(true);
    expect(wrapper.classList.contains("transition-transform")).toBe(false);
    expect(wrapper.classList.contains("ease-out")).toBe(false);
  });

  it("初始定位稳定两帧后才启用 wrapper transition", async () => {
    const frames: FrameRequestCallback[] = [];
    vi.spyOn(window, "requestAnimationFrame").mockImplementation((callback) => { frames.push(callback); return frames.length; });
    vi.spyOn(window, "cancelAnimationFrame").mockImplementation(() => undefined);
    renderTour();
    const dialog = await screen.findByRole("dialog");
    const wrapper = dialog.parentElement!;
    expect(wrapper.classList.contains("transition-transform")).toBe(false);
    act(() => frames.shift()?.(16));
    expect(wrapper.classList.contains("transition-transform")).toBe(false);
    act(() => frames.shift()?.(32));
    expect(wrapper.classList.contains("transition-transform")).toBe(false);
    act(() => frames.shift()?.(48));
    expect(wrapper.classList.contains("transition-transform")).toBe(true);
  });

  it("目标暂不可见时在有界等待后保留导览并显示安全提示", async () => {
    vi.useFakeTimers();
    renderTour("user-1", "workspace-1", false);
    await act(async () => { await Promise.resolve(); await Promise.resolve(); });
    await act(async () => { await vi.advanceTimersByTimeAsync(1200); });
    expect(screen.getByRole("dialog")).toBeTruthy();
    expect(screen.getByRole("status").textContent).toBe("shell.coreFeatureTour.targetUnavailable");
  });
});
