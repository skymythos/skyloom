import "monaco-editor/esm/vs/base/browser/ui/codicons/codicon/codicon.css";
import { useEffect, useMemo, useRef } from "react";
import { useI18n } from "./use-i18n";
import Editor, { loader, type OnMount } from "@monaco-editor/react";
import "monaco-editor/esm/vs/editor/contrib/find/browser/findController";
import "monaco-editor/esm/vs/editor/contrib/folding/browser/folding";
import * as monaco from "monaco-editor/esm/vs/editor/editor.api";
import editorWorker from "monaco-editor/esm/vs/editor/editor.worker?worker";
import jsonWorker from "monaco-editor/esm/vs/language/json/json.worker?worker";
import { ensureMonacoLanguage } from "../lib/monaco-languages";
import type { ConsoleTheme } from "./console-preferences";

type MonacoWorkerEnvironment = typeof globalThis & {
  MonacoEnvironment?: {
    getWorker: (_moduleId: string, label: string) => Worker;
  };
};

const workerEnvironment = globalThis as MonacoWorkerEnvironment;
workerEnvironment.MonacoEnvironment = {
  getWorker: (_moduleId, label) => label === "json" ? new jsonWorker() : new editorWorker(),
};
loader.config({ monaco });

interface MonacoFileViewerProps {
  path: string;
  language: string;
  value: string;
  theme: ConsoleTheme;
  onChange?: (value: string) => void;
  ariaLabel?: string;
  wordWrap?: "off" | "on";
}

export function MonacoFileViewer({ path, language, value, theme, onChange, ariaLabel, wordWrap = "off" }: MonacoFileViewerProps) { const { t } = useI18n();
  const containerRef = useRef<HTMLDivElement>(null);
  const editorRef = useRef<monaco.editor.IStandaloneCodeEditor | null>(null);
  const readOnly = !onChange;
  const resolvedAriaLabel = ariaLabel ?? t(onChange ? "catalog.file.editable" : "catalog.file.readonly", { path });

  useEffect(() => {
    ensureMonacoLanguage(language);
  }, [language]);

  useEffect(() => {
    const node = containerRef.current;
    if (!node || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => {
      editorRef.current?.layout();
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, []);

  const options = useMemo<monaco.editor.IStandaloneEditorConstructionOptions>(() => ({
    ariaLabel: resolvedAriaLabel,
    automaticLayout: true,
    bracketPairColorization: { enabled: true },
    contextmenu: true,
    domReadOnly: readOnly,
    folding: true,
    fontFamily: '"JetBrains Mono", "SFMono-Regular", Consolas, monospace',
    fontSize: 13,
    glyphMargin: false,
    lineNumbersMinChars: 3,
    minimap: { enabled: false },
    padding: { top: 14, bottom: 18 },
    readOnly,
    renderLineHighlight: "line",
    scrollBeyondLastLine: false,
    smoothScrolling: true,
    stickyScroll: { enabled: true },
    tabSize: 2,
    wordWrap,
  }), [readOnly, resolvedAriaLabel, wordWrap]);

  const handleMount: OnMount = (instance) => {
    editorRef.current = instance;
    instance.layout();
    if (typeof requestAnimationFrame === "function") {
      requestAnimationFrame(() => instance.layout());
    }
  };

  return <div ref={containerRef} className="size-full min-h-48 min-w-0 flex-1 overflow-hidden bg-surface" data-slot="monaco-file-viewer" data-language={language}>
    <Editor
      height="100%"
      path={`stage-file://${path}`}
      language={language}
      value={value}
      onChange={next => onChange?.(next ?? "")}
      onMount={handleMount}
      theme={theme === "dark" ? "vs-dark" : "light"}
      options={options}
    />
  </div>;
}
