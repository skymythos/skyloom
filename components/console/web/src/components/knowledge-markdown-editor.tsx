import { useI18n } from "./use-i18n";
import { useEffect, useRef, useState } from "react";
import Editor, { type OnMount } from "@monaco-editor/react";
import { ensureMonacoLanguage } from "../lib/monaco-languages";
import "./monaco-file-viewer";
import { useConsolePreferences } from "./console-preferences";
import { LazyKnowledgeRichMarkdown as KnowledgeRichMarkdown } from "./lazy-markdown";
import { Tabs, TabsList, TabsTrigger, TabsContent } from "./ui/tabs";

/** 同一个 Monaco 实例跨显示模式保留撤销栈；预览和阅读共用渲染器。 */
export function KnowledgeMarkdownEditor({
  value,
  onChange,
  onSave,
  disabled = false,
  allowSplit = true,
  ariaLabel,
  hint,
}: {
  value: string;
  onChange: (value: string) => void;
  onSave: () => void;
  disabled?: boolean;
  allowSplit?: boolean;
  ariaLabel?: string;
  hint?: string;
}) {
  const { t } = useI18n();
  const { resolvedTheme } = useConsolePreferences();
  const [mode, setMode] = useState(allowSplit ? "split" : "edit");
  useEffect(() => { ensureMonacoLanguage("markdown"); }, []);
  const current = useRef({ onChange, onSave, disabled });
  current.current = { onChange, onSave, disabled };
  const mount: OnMount = (editor, monaco) => {
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, () => {
      if (!current.current.disabled) current.current.onSave();
    });
  };
  return (
    <Tabs
      value={mode}
      onValueChange={setMode}
      className="mt-4 flex min-h-0 min-w-0 flex-1 flex-col border-t border-border"
      aria-label={t("knowledge.knowledgeMarkdownEditor.markdownEditingWorkspace")}
    >
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border py-2">
        <TabsList aria-label={t("knowledge.knowledgeMarkdownEditor.markdownDisplayMode")}>
          <TabsTrigger value="edit">{t(allowSplit ? "knowledge.knowledgeMarkdownEditor.edit" : "knowledge.knowledgeMarkdownEditor.sourceCode")}</TabsTrigger>
          {allowSplit && <TabsTrigger value="split">
            {t("knowledge.knowledgeMarkdownEditor.splitView")}</TabsTrigger>}
          <TabsTrigger value="preview">{t("knowledge.knowledgeMarkdownEditor.preview")}</TabsTrigger>
        </TabsList>
        <span className="text-2xs text-muted-foreground">
          {hint ?? t("knowledge.knowledgeMarkdownEditor.markdownCtrlSSaveDraft")}</span>
      </div>
      <TabsContent
        value={mode}
        forceMount
        className="relative min-h-0 min-w-0 flex-1"
      >
        <div
          className={`absolute inset-0 grid min-h-0 min-w-0 ${mode === "split" ? "grid-cols-2" : "grid-cols-1"}`}
        >
          <section
            aria-label={t("knowledge.knowledgeMarkdownEditor.markdownSourceCodeArea")}
            className={
              mode === "preview"
                ? "hidden"
                : "flex min-h-0 min-w-0 flex-col overflow-hidden"
            }
          >
            {mode === "split" && (
              <div className="shrink-0 border-b border-border px-4 py-2 text-2xs text-muted-foreground">
                {t("knowledge.knowledgeMarkdownEditor.sourceCode")}</div>
            )}
            <div className="relative min-h-0 flex-1">
              <Editor
                height="100%"
                language="markdown"
                theme={resolvedTheme === "dark" ? "vs-dark" : "light"}
                value={value}
                onChange={(text) => current.current.onChange(text ?? "")}
                onMount={mount}
                options={{
                  automaticLayout: true,
                  ariaLabel: ariaLabel ?? t("knowledge.knowledgeMarkdownEditor.markdownText"),
                  readOnly: disabled,
                  fontSize: 13,
                  lineNumbersMinChars: 3,
                  minimap: { enabled: false },
                  scrollBeyondLastLine: false,
                  wordWrap: "on",
                  tabSize: 2,
                  padding: { top: 16, bottom: 16 },
                  stickyScroll: { enabled: false },
                }}
              />
            </div>
          </section>
          <section
            aria-label={t("knowledge.knowledgeMarkdownEditor.markdownRealTimePreview")}
            className={
              mode === "edit"
                ? "hidden"
                : `flex min-h-0 min-w-0 flex-col overflow-hidden ${mode === "split" ? "border-l border-border" : ""}`
            }
          >
            {mode === "split" && (
              <div className="shrink-0 border-b border-border px-5 py-2 text-2xs text-muted-foreground">
                {t("knowledge.knowledgeMarkdownEditor.livePreview")}</div>
            )}
            <div
              tabIndex={0}
              aria-label={t("knowledge.knowledgeMarkdownEditor.previewScrollArea")}
              className="min-h-0 flex-1 overflow-auto py-4 px-7"
            >
              <KnowledgeRichMarkdown content={value} />
            </div>
          </section>
        </div>
      </TabsContent>
    </Tabs>
  );
}
