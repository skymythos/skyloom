// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { type ReactNode, useState } from "react";
import { ChatWorkspaceLayout, WorkspaceDockHandle, type WorkspaceLayout } from "./chat-workspace-layout";

afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); localStorage.removeItem("test:formal-session-layout"); localStorage.removeItem("test:files-layout"); localStorage.removeItem("test:threads-layout"); });

function Fixture({ layout: initialLayout = "columns", inspectorOpen = true, sidecar = <DraftPane name="sidecar" />, inspector = <DraftPane name="inspector" />, secondaryPresentation, defaultMainPercent, storageKey, minMainPixels, minInspectorPixels }: { layout?: WorkspaceLayout; inspectorOpen?: boolean; sidecar?: ReactNode; inspector?: ReactNode; secondaryPresentation?: "split" | "overlay"; defaultMainPercent?: number; storageKey?: string; minMainPixels?: number; minInspectorPixels?: number }) {
  const [layout, setLayout] = useState<WorkspaceLayout>(initialLayout);
  return <ChatWorkspaceLayout layout={layout} onLayoutChange={setLayout} main={<><WorkspaceDockHandle /><DraftPane name="main" /></>} sidecar={sidecar} inspector={inspector} inspectorOpen={inspectorOpen} secondaryPresentation={secondaryPresentation} defaultMainPercent={defaultMainPercent} storageKey={storageKey} minMainPixels={minMainPixels} minInspectorPixels={minInspectorPixels} />;
}

function DraftPane({ name }: { name: string }) {
  const [draft, setDraft] = useState("");
  return <label className="flex min-h-0 min-w-0 flex-1 flex-col gap-2 p-2">{name}<input aria-label={`${name} draft`} value={draft} onChange={(event) => setDraft(event.target.value)} /></label>;
}

describe("ChatWorkspaceLayout", () => {
  it("uses the full workspace for an overlay secondary pane without remounting the main draft", () => {
    const props = { secondaryPresentation: "overlay" as const };
    const view = render(<Fixture {...props} sidecar={null} inspectorOpen={false} />);
    const grid = view.container.querySelector('[data-slot="chat-workspace-grid"]') as HTMLDivElement;
    const main = view.container.querySelector('[data-slot="chat-workspace-main"]') as HTMLDivElement;
    const sidecar = view.container.querySelector('[data-slot="chat-workspace-sidecar"]') as HTMLDivElement;
    const inspector = view.container.querySelector('[data-slot="chat-workspace-inspector"]') as HTMLDivElement;
    const mainDraft = screen.getByLabelText("main draft") as HTMLInputElement;
    fireEvent.change(mainDraft, { target: { value: "未发送的草稿" } });
    expect(grid.className).toContain("grid-cols-1 grid-rows-1");
    expect(main.className).toContain("flex");

    view.rerender(<Fixture {...props} inspectorOpen={false} />);
    expect(main.className).toContain("hidden");
    expect(sidecar.className).toContain("col-start-1 row-start-1");
    expect(sidecar.className).toContain("flex");
    expect(screen.queryByRole("separator")).toBeNull();
    expect(view.container.querySelectorAll('[data-slot$="-separator"]:not(.hidden)')).toHaveLength(0);

    view.rerender(<Fixture {...props} inspectorOpen />);
    expect(sidecar.className).toContain("hidden");
    expect(inspector.className).toContain("col-start-1 row-start-1");
    expect(inspector.className).toContain("flex");
    expect(screen.queryByRole("separator")).toBeNull();

    view.rerender(<Fixture {...props} inspectorOpen={false} />);
    expect(sidecar.className).toContain("flex");
    view.rerender(<Fixture {...props} sidecar={null} inspectorOpen={false} />);
    expect(main.className).toContain("flex");
    expect(view.container.querySelector('[data-slot="chat-workspace-main"]')).toBe(main);
    expect(view.container.querySelector('[data-slot="chat-workspace-sidecar"]')).toBe(sidecar);
    expect(view.container.querySelector('[data-slot="chat-workspace-inspector"]')).toBe(inspector);
    expect(screen.getByLabelText("main draft")).toBe(mainDraft);
    expect(mainDraft.value).toBe("未发送的草稿");
    expect(view.container.querySelector('[data-slot="chat-workspace-layout"]')?.getAttribute("data-secondary-presentation")).toBe("overlay");
  });

  it("keeps all three slot nodes and child instances mounted while the desktop layout changes", () => {
    const view = render(<Fixture />);
    const main = view.container.querySelector('[data-slot="chat-workspace-main"]');
    const sidecar = view.container.querySelector('[data-slot="chat-workspace-sidecar"]');
    const inspector = view.container.querySelector('[data-slot="chat-workspace-inspector"]');
    fireEvent.change(screen.getByLabelText("main draft"), { target: { value: "主会话草稿" } });
    fireEvent.change(screen.getByLabelText("sidecar draft"), { target: { value: "侧聊草稿" } });
    fireEvent.change(screen.getByLabelText("inspector draft"), { target: { value: "文件注释" } });

    fireEvent.pointerDown(screen.getByRole("button", { name: "拖动切换工作区布局" }), { button: 0, pointerId: 1, clientX: 10, clientY: 10 });
    const grid = view.container.querySelector('[data-slot="chat-workspace-grid"]') as HTMLDivElement;
    grid.getBoundingClientRect = () => ({ x: 0, y: 0, left: 0, top: 0, right: 900, bottom: 600, width: 900, height: 600, toJSON: () => ({}) });
    fireEvent.pointerMove(window, { pointerId: 1, clientX: 600, clientY: 500 });
    expect(screen.getByText("释放切换为右侧堆叠")).toBeTruthy();
    fireEvent.pointerUp(window, { pointerId: 1, clientX: 600, clientY: 500 });

    expect(view.container.querySelector('[data-slot="chat-workspace-layout"]')?.getAttribute("data-layout")).toBe("stacked");
    expect(view.container.querySelector('[data-slot="chat-workspace-main"]')).toBe(main);
    expect(view.container.querySelector('[data-slot="chat-workspace-sidecar"]')).toBe(sidecar);
    expect(view.container.querySelector('[data-slot="chat-workspace-inspector"]')).toBe(inspector);
    expect((screen.getByLabelText("main draft") as HTMLInputElement).value).toBe("主会话草稿");
    expect((screen.getByLabelText("sidecar draft") as HTMLInputElement).value).toBe("侧聊草稿");
    expect((screen.getByLabelText("inspector draft") as HTMLInputElement).value).toBe("文件注释");
  });

  it("cancels a dock drag on Escape and changes layout only after a thresholded target drop", () => {
    const view = render(<Fixture />);
    const handle = screen.getByRole("button", { name: "拖动切换工作区布局" });
    const grid = view.container.querySelector('[data-slot="chat-workspace-grid"]') as HTMLDivElement;
    grid.getBoundingClientRect = () => ({ x: 0, y: 0, left: 0, top: 0, right: 900, bottom: 600, width: 900, height: 600, toJSON: () => ({}) });
    fireEvent.pointerDown(handle, { button: 0, pointerId: 1, clientX: 10, clientY: 10 });
    fireEvent.pointerMove(window, { pointerId: 1, clientX: 14, clientY: 14 });
    fireEvent.pointerUp(window, { pointerId: 1, clientX: 14, clientY: 14 });
    expect(view.container.querySelector('[data-slot="chat-workspace-layout"]')?.getAttribute("data-layout")).toBe("columns");
    fireEvent.pointerDown(handle, { button: 0, pointerId: 2, clientX: 10, clientY: 10 });
    fireEvent.pointerMove(window, { pointerId: 2, clientX: 600, clientY: 500 });
    fireEvent.keyDown(window, { key: "Escape" });
    fireEvent.pointerUp(window, { pointerId: 2, clientX: 600, clientY: 500 });
    expect(view.container.querySelector('[data-slot="chat-workspace-layout"]')?.getAttribute("data-layout")).toBe("columns");
  });

  it("resizes with pointer and keyboard, clamps values, and resets on double click", () => {
    const view = render(<Fixture />);
    const grid = view.container.querySelector('[data-slot="chat-workspace-grid"]') as HTMLDivElement;
    grid.getBoundingClientRect = () => ({ x: 0, y: 0, left: 0, top: 0, right: 1000, bottom: 600, width: 1000, height: 600, toJSON: () => ({}) });
    const separator = screen.getByRole("separator", { name: "调整主会话宽度" });
    fireEvent.pointerDown(separator, { button: 0, pointerId: 1, clientX: 800, clientY: 50 });
    fireEvent.pointerMove(window, { pointerId: 1, clientX: 900, clientY: 50 });
    fireEvent.pointerUp(window, { pointerId: 1, clientX: 900, clientY: 50 });
    expect(separator.getAttribute("aria-valuenow")).toBe("47");
    fireEvent.keyDown(separator, { key: "ArrowLeft" });
    expect(separator.getAttribute("aria-valuenow")).toBe("45");
    fireEvent.keyDown(separator, { key: "Home" });
    expect(separator.getAttribute("aria-valuenow")).toBe("25");
    fireEvent.keyDown(separator, { key: "End" });
    expect(separator.getAttribute("aria-valuenow")).toBe("47");
    fireEvent.doubleClick(separator);
    expect(separator.getAttribute("aria-valuenow")).toBe("32");
  });

  it("keeps all available panes visible without viewport navigation", () => {
    const view = render(<Fixture />);
    fireEvent.change(screen.getByLabelText("sidecar draft"), { target: { value: "仍在编辑" } });
    expect(screen.queryByRole("tablist", { name: "对话工作区面板" })).toBeNull();
    expect(view.container.querySelector('[data-slot="chat-workspace-main"]')?.className).toContain("flex");
    expect(view.container.querySelector('[data-slot="chat-workspace-sidecar"]')?.className).toContain("flex");
    expect(view.container.querySelector('[data-slot="chat-workspace-inspector"]')?.className).toContain("flex");
    expect(view.container.querySelector('[data-slot="chat-workspace-grid"]')?.className).toContain("grid-cols-[minmax(0,var(--workspace-main))_9px_minmax(0,var(--workspace-sidecar))_9px_minmax(0,var(--workspace-inspector))]");
    expect((screen.getByLabelText("sidecar draft") as HTMLInputElement).value).toBe("仍在编辑");
  });

  it("keeps a closed inspector mounted but out of the layout", () => {
    const view = render(<Fixture inspectorOpen={false} />);
    const inspector = view.container.querySelector('[data-slot="chat-workspace-inspector"]');
    expect(inspector).toBeTruthy();
    expect(inspector?.className).toContain("hidden");
    expect((view.container.querySelector('[data-slot="chat-workspace-grid"]') as HTMLDivElement).style.getPropertyValue("--workspace-main")).toBe("50fr");
    expect((view.container.querySelector('[data-slot="chat-workspace-grid"]') as HTMLDivElement).style.getPropertyValue("--workspace-sidecar")).toBe("50fr");
  });

  it("offers a horizontal inspector separator in stacked layout with keyboard resizing", () => {
    render(<Fixture layout="stacked" />);
    const separator = screen.getByRole("separator", { name: "调整会话详情高度" });
    expect(separator.getAttribute("aria-orientation")).toBe("horizontal");
    fireEvent.keyDown(separator, { key: "ArrowDown" });
    expect(separator.getAttribute("aria-valuenow")).toBe("52");
    fireEvent.keyDown(separator, { key: "Home" });
    expect(separator.getAttribute("aria-valuenow")).toBe("25");
    fireEvent.doubleClick(separator);
    expect(separator.getAttribute("aria-valuenow")).toBe("50");
  });

  it("remembers the formal session split after remount while closing and reopening details keeps drafts", () => {
    const props = { sidecar: null, defaultMainPercent: 70, storageKey: "test:formal-session-layout", minMainPixels: 460, minInspectorPixels: 288 };
    const view = render(<Fixture {...props} />);
    const separator = screen.getByRole("separator", { name: "调整主会话宽度" });
    expect(separator.getAttribute("aria-valuenow")).toBe("70");
    expect((view.container.querySelector('[data-slot="chat-workspace-grid"]') as HTMLDivElement).style.getPropertyValue("--workspace-main")).toBe("70fr");
    fireEvent.change(screen.getByLabelText("main draft"), { target: { value: "未发送的会话草稿" } });
    fireEvent.keyDown(separator, { key: "ArrowLeft" });
    expect(separator.getAttribute("aria-valuenow")).toBe("68");
    expect(JSON.parse(localStorage.getItem(props.storageKey) ?? "null").singleMain).toBe(68);
    view.rerender(<Fixture {...props} inspectorOpen={false} />);
    expect((screen.getByLabelText("main draft") as HTMLInputElement).value).toBe("未发送的会话草稿");
    expect(view.container.querySelector('[data-slot="chat-workspace-inspector"]')?.className).toContain("hidden");
    view.rerender(<Fixture {...props} inspectorOpen />);
    expect((screen.getByLabelText("main draft") as HTMLInputElement).value).toBe("未发送的会话草稿");
    view.unmount();
    render(<Fixture {...props} />);
    expect(screen.getByRole("separator", { name: "调整主会话宽度" }).getAttribute("aria-valuenow")).toBe("68");
  });

  it("falls back to the requested split for invalid stored sizes", () => {
    localStorage.setItem("test:formal-session-layout", JSON.stringify({ singleMain: Infinity }));
    render(<Fixture sidecar={null} defaultMainPercent={70} storageKey="test:formal-session-layout" />);
    expect(screen.getByRole("separator", { name: "调整主会话宽度" }).getAttribute("aria-valuenow")).toBe("70");
  });

  it("storageKey 在 files 与 threads 间切换时恢复各自宽度且保留三个面板草稿", () => {
    const savedSizes = { main: 32, singleMain: 50, stackedMain: 70, sidecar: 28, inspectorTop: 50 };
    localStorage.setItem("test:files-layout", JSON.stringify(savedSizes));
    localStorage.setItem("test:threads-layout", JSON.stringify({ ...savedSizes, singleMain: 60 }));
    const files = { storageKey: "test:files-layout", inspectorOpen: false, defaultMainPercent: 70 };
    const threads = { ...files, storageKey: "test:threads-layout" };
    const view = render(<Fixture {...files} />);
    const main = view.container.querySelector('[data-slot="chat-workspace-main"]');
    const sidecar = view.container.querySelector('[data-slot="chat-workspace-sidecar"]');
    const inspector = view.container.querySelector('[data-slot="chat-workspace-inspector"]');
    fireEvent.change(screen.getByLabelText("main draft"), { target: { value: "未发送正文" } });
    fireEvent.change(screen.getByLabelText("sidecar draft"), { target: { value: "侧聊草稿" } });
    fireEvent.change(screen.getByLabelText("inspector draft"), { target: { value: "详情草稿" } });
    expect(screen.getByRole("separator", { name: "调整主会话宽度" }).getAttribute("aria-valuenow")).toBe("50");

    view.rerender(<Fixture {...threads} />);
    expect(screen.getByRole("separator", { name: "调整主会话宽度" }).getAttribute("aria-valuenow")).toBe("60");
    expect(JSON.parse(localStorage.getItem(files.storageKey) ?? "null").singleMain).toBe(50);
    expect((screen.getByLabelText("main draft") as HTMLInputElement).value).toBe("未发送正文");
    expect((screen.getByLabelText("sidecar draft") as HTMLInputElement).value).toBe("侧聊草稿");
    expect((screen.getByLabelText("inspector draft") as HTMLInputElement).value).toBe("详情草稿");
    expect(view.container.querySelector('[data-slot="chat-workspace-main"]')).toBe(main);
    expect(view.container.querySelector('[data-slot="chat-workspace-sidecar"]')).toBe(sidecar);
    expect(view.container.querySelector('[data-slot="chat-workspace-inspector"]')).toBe(inspector);

    view.rerender(<Fixture {...files} />);
    expect(screen.getByRole("separator", { name: "调整主会话宽度" }).getAttribute("aria-valuenow")).toBe("50");
    expect(JSON.parse(localStorage.getItem(threads.storageKey) ?? "null").singleMain).toBe(60);
    expect((screen.getByLabelText("main draft") as HTMLInputElement).value).toBe("未发送正文");
    expect((screen.getByLabelText("sidecar draft") as HTMLInputElement).value).toBe("侧聊草稿");
    expect((screen.getByLabelText("inspector draft") as HTMLInputElement).value).toBe("详情草稿");
  });

  it("clamps the two-panel separator from measured width and updates keyboard bounds after resize", () => {
    let notifyResize = () => {};
    vi.stubGlobal("ResizeObserver", class {
      constructor(callback: ResizeObserverCallback) { notifyResize = () => callback([], this as unknown as ResizeObserver); }
      observe() {}
      disconnect() {}
    });
    let width = 1000;
    const view = render(<Fixture sidecar={null} defaultMainPercent={70} minMainPixels={460} minInspectorPixels={288} />);
    const grid = view.container.querySelector('[data-slot="chat-workspace-grid"]') as HTMLDivElement;
    grid.getBoundingClientRect = () => ({ x: 0, y: 0, left: 0, top: 0, right: width, bottom: 600, width, height: 600, toJSON: () => ({}) });
    act(() => notifyResize());
    const separator = screen.getByRole("separator", { name: "调整主会话宽度" });
    fireEvent.keyDown(separator, { key: "Home" });
    expect(separator.getAttribute("aria-valuenow")).toBe("46");
    fireEvent.keyDown(separator, { key: "End" });
    expect(separator.getAttribute("aria-valuenow")).toBe("71");
    fireEvent.doubleClick(separator);
    expect(separator.getAttribute("aria-valuenow")).toBe("70");
    width = 1200;
    act(() => notifyResize());
    fireEvent.keyDown(separator, { key: "Home" });
    expect(separator.getAttribute("aria-valuenow")).toBe("39");
    fireEvent.keyDown(separator, { key: "End" });
    expect(separator.getAttribute("aria-valuenow")).toBe("75");
  });
});
