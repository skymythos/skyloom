import { useI18n } from "./use-i18n";
import Editor, { DiffEditor, type DiffOnMount, type OnMount } from "@monaco-editor/react";
import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type ComponentProps } from "react";
import type * as Monaco from "monaco-editor";
import { ensureMonacoLanguage } from "../lib/monaco-languages";
import "./monaco-file-viewer";
import "monaco-editor/esm/vs/editor/contrib/contextmenu/browser/contextmenu";
import { registerSessionEditorActions, type SessionEditorActions } from "./session-editor-actions";
import { useConsolePreferences } from "./console-preferences";

interface Props extends SessionEditorActions {
 path: string; value: string; original?: string; readOnly: boolean;
 minimap?: boolean;
 reveal?: { startLine: number; endLine: number; nonce: number };
 onChange: (value: string) => void;
}
export function SessionCodeEditor(props: Props) {
  const { t } = useI18n();
 const { resolvedTheme } = useConsolePreferences();
 const viewId = useId();
 const containerRef = useRef<HTMLDivElement>(null);
 const editor = useRef<Monaco.editor.IStandaloneCodeEditor | null>(null);
 const diffEditor = useRef<Monaco.editor.IStandaloneDiffEditor | null>(null);
 const latest = useRef(props); latest.current = props;
 const disposables = useRef<Monaco.IDisposable[]>([]);
 const [editorEpoch, setEditorEpoch] = useState(0);
 const handleDiffInstance = useCallback((inst: Monaco.editor.IStandaloneDiffEditor | null) => {
  diffEditor.current = inst;
 }, []);
 const language = languageFor(props.path);
 const minimapEnabled = props.minimap ?? true;
 useEffect(() => { ensureMonacoLanguage(language); }, [language]);
 useEffect(() => () => { disposables.current.forEach((item) => item.dispose()); }, []);
 // React 19 <Activity mode="hidden"> 会执行 effect 清理销毁 Monaco，但保留 @monaco-editor/react 内部 ref/state；
 // 清理时递增 key，确保切回可见时总是挂载全新的 Editor/DiffEditor 实例。
 useLayoutEffect(() => () => {
  setEditorEpoch((value) => value + 1);
 }, []);
 useEffect(() => {
  const node = containerRef.current;
  if (!node || typeof ResizeObserver === "undefined") return;
  const observer = new ResizeObserver(() => {
   try {
    editor.current?.layout();
    diffEditor.current?.layout();
   } catch {
    // 编辑器刚进入销毁流程时忽略异步尺寸回调。
   }
  });
  observer.observe(node);
  return () => {
   observer.disconnect();
   diffEditor.current = null;
  };
 }, []);
 useEffect(() => {
  const target = props.reveal;
  if (target && editor.current) { editor.current.setSelection({ startLineNumber: target.startLine, startColumn: 1, endLineNumber: target.endLine, endColumn: 100000 }); editor.current.revealLineInCenter(target.startLine); editor.current.focus(); }
 }, [props.reveal]);
 const mount: OnMount = (instance, monaco) => {
  editor.current = instance;
  disposables.current.forEach((item) => item.dispose());
  let disposed = false;
  instance.layout();
  const frame = typeof requestAnimationFrame === "function" ? requestAnimationFrame(() => { if (!disposed) instance.layout(); }) : 0;
  const actions = registerSessionEditorActions(instance, () => latest.current, monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, t);
  disposables.current = [actions, { dispose: () => { disposed = true; if (frame && typeof cancelAnimationFrame === "function") cancelAnimationFrame(frame); } }, instance.onDidDispose(() => { disposed = true; actions.dispose(); if (editor.current === instance) editor.current = null; })];
 };
 const options = useMemo<Monaco.editor.IStandaloneEditorConstructionOptions>(() => ({
  contextmenu: true,
  automaticLayout: true,
  minimap: { enabled: minimapEnabled, maxColumn: 120, size: "fit" as const, showSlider: "always" as const },
  scrollBeyondLastLine: false,
  fontSize: 13,
  readOnly: props.readOnly,
  domReadOnly: props.readOnly,
  wordWrap: "off" as const,
  ariaLabel: t("chat.sessionCodeEditor.editFile", { value1: props.referencePath }),
 }), [minimapEnabled, props.readOnly, props.referencePath, t]);
 const diffOptions = useMemo<Monaco.editor.IDiffEditorConstructionOptions>(() => ({
  ...options,
  readOnly: true,
  domReadOnly: true,
  originalEditable: false,
  renderSideBySide: false,
  wordWrap: "on",
  diffWordWrap: "on",
 }), [options]);
  return <div ref={containerRef} className="size-full min-h-0 min-w-0">
  {props.original !== undefined
   ? <SessionDiffEditor key={editorEpoch} height="100%" original={props.original} modified={props.value} language={language} theme={resolvedTheme === "dark" ? "vs-dark" : "light"} options={diffOptions} onDiffInstance={handleDiffInstance} />
   : <Editor key={editorEpoch} height="100%" path={`session-editor:///${encodeURIComponent(viewId)}/${editorEpoch}/${props.path}`} value={props.value} language={language} theme={resolvedTheme === "dark" ? "vs-dark" : "light"} options={options} onChange={(value) => latest.current.onChange(value ?? "")} onMount={mount} />}
 </div>;
}
function disposeTextModelSafely(model: Monaco.editor.ITextModel | null | undefined) {
 if (!model) return;
 try {
  if (!model.isDisposed?.()) model.dispose();
 } catch {
  // 忽略上游 wrapper 提前释放后导致的重复清理异常。
 }
}
function SessionDiffEditor({ onDiffInstance, ...props }: ComponentProps<typeof DiffEditor> & { onDiffInstance?: (inst: Monaco.editor.IStandaloneDiffEditor | null) => void }) {
 const instance = useRef<Monaco.editor.IStandaloneDiffEditor | null>(null);
 const models = useRef<Monaco.editor.IDiffEditorModel | null>(null);
 const diffUpdates = useRef<Monaco.IDisposable | null>(null);
 const disposeListener = useRef<Monaco.IDisposable | null>(null);
 const frameRef = useRef(0);
 const onDiffInstanceRef = useRef(onDiffInstance);
 onDiffInstanceRef.current = onDiffInstance;
 // Detach models and dispose inside useLayoutEffect (while DOM nodes still live) so
 // parent re-renders never tear down Monaco mid-lifecycle and delayed wrapper cleanup
 // cannot throw InstantiationService/domNode errors into the page ErrorBoundary.
 useLayoutEffect(() => () => {
  if (frameRef.current && typeof cancelAnimationFrame === "function") {
   cancelAnimationFrame(frameRef.current);
   frameRef.current = 0;
  }
  diffUpdates.current?.dispose();
  diffUpdates.current = null;
  disposeListener.current?.dispose();
  disposeListener.current = null;
  const activeEditor = instance.current;
  const activeModels = models.current;
  instance.current = null;
  models.current = null;
  onDiffInstanceRef.current?.(null);
  try {
   activeEditor?.setModel(null);
  } catch {
   // 忽略已进入销毁状态的 diff editor 解绑异常。
  }
  if (typeof activeEditor?.dispose === "function") {
   try {
    activeEditor.dispose();
   } catch {
    // 忽略 Monaco 内部服务提前释放引起的销毁异常。
   }
  }
  disposeTextModelSafely(activeModels?.original);
  disposeTextModelSafely(activeModels?.modified);
 }, []);
 const mount: DiffOnMount = (editor) => {
  if (frameRef.current && typeof cancelAnimationFrame === "function") {
   cancelAnimationFrame(frameRef.current);
   frameRef.current = 0;
  }
  diffUpdates.current?.dispose();
  diffUpdates.current = null;
  disposeListener.current?.dispose();
  disposeListener.current = null;
  instance.current = editor;
  onDiffInstanceRef.current?.(editor);
  try {
   editor.layout?.();
  } catch {
   // 忽略初始化窗口尺寸竞态异常。
  }
  if (typeof requestAnimationFrame === "function") {
   frameRef.current = requestAnimationFrame(() => {
    frameRef.current = 0;
    if (instance.current !== editor) return;
    try {
     editor.layout?.();
    } catch {
     // 忽略卸载前触发的异步 layout 异常。
    }
   });
  }
  disposeListener.current = editor.onDidDispose?.(() => {
   if (instance.current === editor) {
    instance.current = null;
    onDiffInstanceRef.current?.(null);
   }
  }) ?? null;
  models.current = editor.getModel();
  let revealed = false;
  const revealFirstChange = () => {
   if (revealed || instance.current !== editor) return;
   const firstChange = editor.getLineChanges()?.[0];
   if (!firstChange) return;
   // 首次计算完成后只定位一次，后续更新保留用户的阅读位置。
   revealed = true;
   editor.getModifiedEditor().revealLineInCenter(Math.max(1, firstChange.modifiedStartLineNumber));
   diffUpdates.current?.dispose();
   diffUpdates.current = null;
  };
  diffUpdates.current = editor.onDidUpdateDiff(revealFirstChange);
  revealFirstChange();
 };
 return <DiffEditor {...props} keepCurrentOriginalModel keepCurrentModifiedModel onMount={mount} />;
}
function languageFor(path: string): string {
 const extension = path.split(".").pop()?.toLowerCase() ?? "";
 return ({ ts: "typescript", tsx: "typescript", js: "javascript", jsx: "javascript", json: "json", go: "go", py: "python", rs: "rust", md: "markdown", markdown: "markdown", yaml: "yaml", yml: "yaml", sh: "shell", html: "html", css: "css", java: "java", toml: "ini" } as Record<string, string>)[extension] ?? "plaintext";
}
