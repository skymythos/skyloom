// @vitest-environment jsdom
import { cleanup, render } from "@testing-library/react";
import { Activity } from "react";
import { afterEach, expect, it, vi } from "vitest";

const captured = vi.hoisted(() => ({
 editor: [] as Array<Record<string, unknown>>,
 diff: [] as Array<Record<string, unknown>>,
 disposedReuse: [] as string[],
}));

vi.mock("@monaco-editor/react", async () => {
 const React = await import("react");
 let nextSeq = 1;
 const wrap = (kind: "editor" | "diff") => (props: Record<string, unknown>) => {
  const idRef = React.useRef(0);
  if (!idRef.current) idRef.current = nextSeq++;
  const cleanedRef = React.useRef(false);
  captured[kind].push({ ...props, __instanceId: idRef.current });
  React.useEffect(() => {
   if (cleanedRef.current) captured.disposedReuse.push(`${kind}:${idRef.current}`);
   return () => { cleanedRef.current = true; };
  }, []);
  return <div data-testid={kind === "diff" ? "diff-editor" : "editor"} />;
 };
 return { default: wrap("editor"), DiffEditor: wrap("diff") };
});
vi.mock("./monaco-file-viewer", () => ({}));
vi.mock("./console-preferences", () => ({ useConsolePreferences: () => ({ resolvedTheme: "light", language: "zh-CN" }) }));
vi.mock("./session-editor-actions", () => ({ registerSessionEditorActions: () => ({ dispose: () => {} }) }));

import { SessionCodeEditor } from "./session-code-editor";

const actions = { referencePath: "repositories/demo.ts", onSave: vi.fn(), onError: vi.fn() };

afterEach(() => { cleanup(); captured.editor.length = 0; captured.diff.length = 0; captured.disposedReuse.length = 0; });

it("默认开启可点击的原生 minimap，并限制缩略图宽度", () => {
 render(<SessionCodeEditor {...actions} path="repositories/demo.ts" value="const answer = 42;" readOnly={false} onChange={vi.fn()} />);
 const props = captured.editor.at(-1)!;
 expect(props.language).toBe("typescript");
 expect(props.options).toMatchObject({
  automaticLayout: true,
  minimap: { enabled: true, maxColumn: 120, size: "fit", showSlider: "always" },
  readOnly: false,
  domReadOnly: false,
  wordWrap: "off",
 });
 const layout = vi.fn();
 (props.onMount as (instance: unknown, monaco: unknown) => void)({ layout, onDidDispose: () => ({ dispose: () => {} }), addAction: () => ({ dispose: () => {} }) }, { KeyMod: { CtrlCmd: 2048 }, KeyCode: { KeyS: 49 } });
 expect(layout).toHaveBeenCalled();
});

it("允许调用方关闭 minimap，并识别 .markdown 文件", () => {
 render(<SessionCodeEditor {...actions} path="notes/README.markdown" value="# 文档" readOnly={false} minimap={false} onChange={vi.fn()} />);
 const props = captured.editor.at(-1)!;
 expect(props.language).toBe("markdown");
 expect(props.options).toMatchObject({ minimap: { enabled: false, maxColumn: 120, size: "fit", showSlider: "always" } });
});

it("同一文件的并存视图各自拥有模型，切换diff不能释放其他视图的模型", () => {
 render(<><SessionCodeEditor {...actions} path="shared.ts" value="draft" readOnly={false} onChange={vi.fn()} /><SessionCodeEditor {...actions} path="shared.ts" value="draft" readOnly={false} onChange={vi.fn()} /></>);
 const [first, second] = captured.editor;
 expect(first.path).not.toBe(second.path);
 expect(first.options).toMatchObject({ ariaLabel: "编辑文件 repositories/demo.ts" });
 expect(second.options).toMatchObject({ ariaLabel: "编辑文件 repositories/demo.ts" });
});

it("差异查看器始终以只读模式加载，并保留 minimap 配置", () => {
 render(<SessionCodeEditor {...actions} path="notes/changes.markdown" value="# 新版本" original="# 旧版本" readOnly={false} onChange={vi.fn()} />);
 const props = captured.diff.at(-1)!;
 expect(props.language).toBe("markdown");
 expect(props.options).toMatchObject({
  readOnly: true,
  domReadOnly: true,
  originalEditable: false,
  renderSideBySide: false,
  wordWrap: "on",
  diffWordWrap: "on",
  minimap: { enabled: true, maxColumn: 120, size: "fit", showSlider: "always" },
 });
});

it("切换差异文件时先解绑模型，再释放两侧文本", () => {
 const calls: string[] = [];
 const view = render(<SessionCodeEditor {...actions} path="one.ts" value="after" original="before" readOnly onChange={vi.fn()} />);
 const props = captured.diff.at(-1)!;
 expect(props.keepCurrentOriginalModel).toBe(true);
 expect(props.keepCurrentModifiedModel).toBe(true);
 const model = { original: { dispose: () => calls.push("original") }, modified: { dispose: () => calls.push("modified") } };
 (props.onMount as (instance: unknown) => void)({ getModel: () => model, getLineChanges: () => null, onDidUpdateDiff: () => ({ dispose: () => calls.push("unsubscribe") }), setModel: (value: unknown) => { expect(value).toBeNull(); calls.push("detach"); } });
 view.unmount();
 expect(calls).toEqual(["unsubscribe", "detach", "original", "modified"]);
});

function mountDiff(initialChanges: Array<{ modifiedStartLineNumber: number }> | null = null) {
 const view = render(<SessionCodeEditor {...actions} path="changes.ts" value="after" original="before" readOnly onChange={vi.fn()} />);
 let changes = initialChanges;
 let onUpdate = () => {};
 const revealLineInCenter = vi.fn();
 const dispose = vi.fn();
 const model = { original: { dispose: vi.fn() }, modified: { dispose: vi.fn() } };
 const instance = {
  getModel: () => model,
  setModel: vi.fn(),
  getLineChanges: () => changes,
  getModifiedEditor: () => ({ revealLineInCenter }),
  onDidUpdateDiff: (listener: () => void) => { onUpdate = listener; return { dispose }; },
 };
 (captured.diff.at(-1)!.onMount as (instance: unknown) => void)(instance);
 return { view, revealLineInCenter, dispose, instance, model, update: (next: typeof changes) => { changes = next; onUpdate(); } };
}

it("等待差异计算，首次有变化时定位首个修改行并停止跟随", () => {
 const diff = mountDiff();
 expect(diff.revealLineInCenter).not.toHaveBeenCalled();
 diff.update([]);
 expect(diff.revealLineInCenter).not.toHaveBeenCalled();
 expect(diff.dispose).not.toHaveBeenCalled();
 diff.update([{ modifiedStartLineNumber: 75 }, { modifiedStartLineNumber: 90 }]);
 expect(diff.revealLineInCenter).toHaveBeenCalledExactlyOnceWith(75);
 expect(diff.dispose).toHaveBeenCalledTimes(1);
 diff.update([{ modifiedStartLineNumber: 120 }]);
 expect(diff.revealLineInCenter).toHaveBeenCalledTimes(1);
 diff.view.unmount();
 expect(diff.dispose).toHaveBeenCalledTimes(1);
});

it("挂载时差异已完成也会定位，文件开头删除映射到有效首行", () => {
 const diff = mountDiff([{ modifiedStartLineNumber: 0 }]);
 expect(diff.revealLineInCenter).toHaveBeenCalledExactlyOnceWith(1);
 expect(diff.dispose).toHaveBeenCalledTimes(1);
});

it("差异仍未完成时卸载会清理订阅并释放独立模型", () => {
 const diff = mountDiff();
 diff.view.unmount();
 expect(diff.dispose).toHaveBeenCalledTimes(1);
 expect(diff.instance.setModel).toHaveBeenCalledExactlyOnceWith(null);
 expect(diff.model.original.dispose).toHaveBeenCalledTimes(1);
 expect(diff.model.modified.dispose).toHaveBeenCalledTimes(1);
 expect(diff.revealLineInCenter).not.toHaveBeenCalled();
});

it("Diff 视图在父组件重渲染时不会提前解绑或释放模型", () => {
 const diff = mountDiff();
 diff.view.rerender(<SessionCodeEditor {...actions} path="changes.ts" value="after-updated" original="before" readOnly minimap={false} onChange={vi.fn()} />);
 expect(diff.instance.setModel).not.toHaveBeenCalled();
 expect(diff.model.original.dispose).not.toHaveBeenCalled();
 expect(diff.model.modified.dispose).not.toHaveBeenCalled();
 expect(diff.dispose).not.toHaveBeenCalled();
 diff.view.unmount();
 expect(diff.instance.setModel).toHaveBeenCalledExactlyOnceWith(null);
 expect(diff.model.original.dispose).toHaveBeenCalledTimes(1);
 expect(diff.model.modified.dispose).toHaveBeenCalledTimes(1);
});

it("卸载时取消挂起的布局帧，且底层 dispose 抛异常时不会阻断模型释放", () => {
 const rafCallbacks = new Map<number, FrameRequestCallback>();
 const cancelled: number[] = [];
 let nextId = 10;
 const rafSpy = vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => {
  const id = nextId++;
  rafCallbacks.set(id, cb);
  return id;
 });
 const cafSpy = vi.spyOn(window, "cancelAnimationFrame").mockImplementation((id) => {
  cancelled.push(id);
  rafCallbacks.delete(id);
 });
 try {
  const view = render(<SessionCodeEditor {...actions} path="crash-safe.ts" value="after" original="before" readOnly onChange={vi.fn()} />);
  const calls: string[] = [];
  const model = { original: { dispose: () => calls.push("original") }, modified: { dispose: () => calls.push("modified") } };
  const layout = vi.fn();
  const instance = {
   getModel: () => model,
   setModel: (val: unknown) => { expect(val).toBeNull(); calls.push("detach"); },
   dispose: () => { calls.push("editor-dispose"); throw new Error("InstantiationService has been disposed"); },
   getLineChanges: () => null,
   onDidUpdateDiff: () => ({ dispose: () => calls.push("unsubscribe") }),
   layout,
  };
  (captured.diff.at(-1)!.onMount as (instance: unknown) => void)(instance);
  expect(layout).toHaveBeenCalledTimes(1);
  expect(() => view.unmount()).not.toThrow();
  expect(cancelled).toEqual([10]);
  expect(calls).toEqual(["unsubscribe", "detach", "editor-dispose", "original", "modified"]);
 } finally {
  rafSpy.mockRestore();
  cafSpy.mockRestore();
 }
});

it("React Activity 从隐藏切回可见时重新挂载全新的 DiffEditor，不复用已销毁实例", () => {
 const view = render(
  <Activity mode="visible">
   <SessionCodeEditor {...actions} path="changes.ts" value="after" original="before" readOnly onChange={vi.fn()} />
  </Activity>,
 );
 const calls: string[] = [];
 const firstProps = captured.diff.at(-1)!;
 const firstId = firstProps.__instanceId;
 const model = { original: { dispose: () => calls.push("original") }, modified: { dispose: () => calls.push("modified") } };
 const instance = {
  getModel: () => model,
  setModel: (value: unknown) => { if (value === null) calls.push("detach"); },
  dispose: () => calls.push("editor-dispose"),
  getLineChanges: () => null,
  onDidUpdateDiff: () => ({ dispose: () => calls.push("unsubscribe") }),
  layout: vi.fn(),
 };
 (firstProps.onMount as (inst: unknown) => void)(instance);
 view.rerender(
  <Activity mode="hidden">
   <SessionCodeEditor {...actions} path="changes.ts" value="after" original="before" readOnly onChange={vi.fn()} />
  </Activity>,
 );
 expect(calls).toEqual(["unsubscribe", "detach", "editor-dispose", "original", "modified"]);
 view.rerender(
  <Activity mode="visible">
   <SessionCodeEditor {...actions} path="changes.ts" value="after" original="before" readOnly onChange={vi.fn()} />
  </Activity>,
 );
 const secondProps = captured.diff.at(-1)!;
 expect(secondProps.__instanceId).not.toBe(firstId);
 expect(captured.disposedReuse).toEqual([]);
});

it("React Activity 从隐藏切回可见时重新挂载全新的普通 Editor 并递增 path 纪元", () => {
 const view = render(
  <Activity mode="visible">
   <SessionCodeEditor {...actions} path="app.ts" value="const x = 1;" readOnly={false} onChange={vi.fn()} />
  </Activity>,
 );
 const firstProps = captured.editor.at(-1)!;
 view.rerender(
  <Activity mode="hidden">
   <SessionCodeEditor {...actions} path="app.ts" value="const x = 1;" readOnly={false} onChange={vi.fn()} />
  </Activity>,
 );
 view.rerender(
  <Activity mode="visible">
   <SessionCodeEditor {...actions} path="app.ts" value="const x = 1;" readOnly={false} onChange={vi.fn()} />
  </Activity>,
 );
 const secondProps = captured.editor.at(-1)!;
 expect(secondProps.__instanceId).not.toBe(firstProps.__instanceId);
 expect(secondProps.path).not.toBe(firstProps.path);
 expect(captured.disposedReuse).toEqual([]);
});
