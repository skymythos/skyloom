// @vitest-environment jsdom
import type * as Monaco from "monaco-editor";
import { afterEach, expect, it, vi } from "vitest";
import { readCodeSelection, registerSessionEditorActions, type SessionEditorActions } from "./session-editor-actions";

function fixture() {
 let range: Monaco.Selection | null = null;
 let text = "selected";
 const actions = new Map<string, Monaco.editor.IActionDescriptor>();
 let changed = () => {};
 const instance = {
  getSelection: () => range,
  getModel: () => ({ getValueInRange: () => text }),
  addAction: (action: Monaco.editor.IActionDescriptor) => { actions.set(action.id, action); return { dispose: () => actions.delete(action.id) }; },
  onDidChangeCursorSelection: (listener: () => void) => { changed = listener; return { dispose: () => { changed = () => {}; } }; },
 } as unknown as Monaco.editor.IStandaloneCodeEditor;
 let props: SessionEditorActions = { referencePath: "repositories/app/main.ts", onAsk: vi.fn(), onSave: vi.fn(), onError: vi.fn() };
 return {
  instance, actions, props,
  register: () => registerSessionEditorActions(instance, () => props, 2048),
  update: (next: SessionEditorActions) => { props = next; },
  select: (start = 12, end = 13, column = 5, value = "selected") => { text = value; range = { startLineNumber: start, startColumn: 1, endLineNumber: end, endColumn: column, isEmpty: () => start === end && column === 1 } as Monaco.Selection; changed(); },
  run: (id: string) => actions.get(id)!.run(instance),
 };
}
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });
it("无选区时引用整个文件；选区动作显示当前行号并传递原始文本", () => {
 const f = fixture(); f.register();
 expect(f.actions.has("session.referenceSelection")).toBe(false);
 f.run("session.referenceFile"); expect(f.props.onAsk).toHaveBeenLastCalledWith();
 f.select(1012, 1013, 5, "line12\nline13");
 expect(f.actions.get("session.referenceSelection")?.label).toBe("引用选区 1012–1013");
 f.run("session.referenceSelection");
 expect(f.props.onAsk).toHaveBeenLastCalledWith({ startLine: 1012, endLine: 1013, text: "line12\nline13" });
 f.select(2, 2, 1); expect(f.actions.has("session.referenceSelection")).toBe(false);
});
it("结束在下一行行首时不多算一行，文本保留换行", () => {
 const f = fixture(); f.select(12, 14, 1, "a\nb\n");
 expect(readCodeSelection(f.instance)).toEqual({ startLine: 12, endLine: 13, text: "a\nb\n" });
});
it("相同行号内变更选区、重渲染与保存均读取最新回调", () => {
 const f = fixture(); f.register(); f.select(1, 1, 4, "old");
 const next = { ...f.props, onAsk: vi.fn(), onSave: vi.fn() }; f.update(next);
 f.select(1, 1, 7, "latest"); f.run("session.referenceSelection"); f.run("session.save");
 expect(next.onAsk).toHaveBeenCalledWith(expect.objectContaining({ text: "latest" }));
 expect(next.onSave).toHaveBeenCalledOnce(); expect(f.props.onAsk).not.toHaveBeenCalled();
});
it("复制选区与当前范围路径，剪贴板拒绝时报告失败", async () => {
 const writeText = vi.fn().mockResolvedValue(undefined);
 vi.stubGlobal("navigator", { clipboard: { writeText } });
 const f = fixture(); f.register(); f.select(1, 1, 4, "code");
 await f.run("session.copy"); expect(writeText).toHaveBeenLastCalledWith("code");
 f.update({ ...f.props, referencePath: "inputs/next.md" });
 await f.run("session.copyPath"); expect(writeText).toHaveBeenLastCalledWith("inputs/next.md");
 writeText.mockRejectedValueOnce(new Error("denied")); await f.run("session.copyPath");
 expect(f.props.onError).toHaveBeenCalledWith(expect.stringContaining("复制失败"));
});
it("没有引用消费者时不注册引用菜单，销毁后清理动作与监听器", () => {
 const f = fixture(); f.update({ ...f.props, onAsk: undefined }); const binding = f.register(); f.select();
 expect(f.actions.has("session.referenceFile")).toBe(false); expect(f.actions.has("session.referenceSelection")).toBe(false);
 binding.dispose(); f.select(); expect(f.actions.size).toBe(0);
});
