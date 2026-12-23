import { lazy, Suspense, useState } from "react";
import { cn } from "../lib/utils";
import { useConsolePreferences } from "./console-preferences";
import { LazyKnowledgeRichMarkdown as KnowledgeRichMarkdown } from "./lazy-markdown";
import { SkillFileTree, type FileEntry } from "./skill-file-tree";
import { Input } from "./ui/input";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { useI18n } from "./use-i18n";

export { SkillFileTree } from "./skill-file-tree";

const MonacoFileViewer = lazy(() => import("./monaco-file-viewer").then((module) => ({ default: module.MonacoFileViewer })));

function skillFileLanguage(path: string) {
  const extension = path.split(".").at(-1)?.toLowerCase();
  return ({
    md: "markdown", markdown: "markdown", sh: "shell", bash: "shell", py: "python",
    js: "javascript", ts: "typescript", json: "json", yaml: "yaml", yml: "yaml",
    go: "go", rs: "rust", sql: "sql",
  } as Record<string, string>)[extension || ""] || "plaintext";
}

export function SkillFileContent({ file, resourceId = "skill", onChange }: { file: FileEntry; resourceId?: string; onChange?: (content: string) => void }) {
  const { t } = useI18n();
  const [mode, setMode] = useState("preview");
  const { resolvedTheme } = useConsolePreferences();
  const markdown = skillFileLanguage(file.path) === "markdown";
  return (
    <section className="flex min-h-0 min-w-0 flex-1 flex-col" aria-label={t("skill.skillFileBrowser.fileContent")}>
      <header className="flex min-h-12 flex-wrap items-center justify-between gap-2 border-b border-border px-3">
        <code className="min-w-0 break-all text-xs">{file.path}</code>
        {markdown && (
          <Tabs value={mode} onValueChange={setMode}>
            <TabsList variant="underline" aria-label={t("skill.skillFileBrowser.markdownView")}>
              <TabsTrigger variant="underline" value="preview">{t("skill.skillFileBrowser.preview")}</TabsTrigger>
              <TabsTrigger variant="underline" value="source">{t("skill.skillFileBrowser.source")}</TabsTrigger>
            </TabsList>
          </Tabs>
        )}
      </header>
      <div className={cn("min-h-0 min-w-0 flex-1", file.kind === "binary" || file.text === false || (markdown && mode === "preview") ? "overflow-auto" : "flex h-128 min-h-96 flex-col overflow-hidden")}>
        {file.kind === "binary" || file.text === false ? (
          <p className="p-6 text-sm text-muted-foreground">{t("catalog.sentences.skill_file_browser.binary8", { value0: file.size ?? 0 })}</p>
        ) : markdown && mode === "preview" ? (
          <article className="min-w-0 p-5 text-sm [&_pre]:max-w-full [&_pre]:overflow-auto">
            <KnowledgeRichMarkdown content={file.content ?? ""} />
          </article>
        ) : (
          <Suspense fallback={<p role="status" className="p-4 text-xs text-muted-foreground">{t("skill.skillFileBrowser.loadingSource")}</p>}>
            <MonacoFileViewer path={`${resourceId}/${file.path}`} language={skillFileLanguage(file.path)} value={file.content ?? ""} theme={resolvedTheme} onChange={onChange} />
          </Suspense>
        )}
      </div>
      <footer className="flex justify-between border-t border-border px-3 py-2 text-3xs text-muted-foreground">
        <span>{skillFileLanguage(file.path)} · UTF-8</span>
        <span>{t("catalog.sentences.skill_file_browser.value9", { value0: onChange ? t("skill.skillFileBrowser.editable") : t("skill.skillFileBrowser.readOnly"), value1: (file.content ?? "").split("\n").length })}</span>
      </footer>
    </section>
  );
}

export function SkillFileBrowser({ files, resourceId }: { files: FileEntry[]; resourceId: string }) {
  const { t } = useI18n();
  const [selected, setSelected] = useState("SKILL.md");
  const [filterQuery, setFilterQuery] = useState("");
  const file = files.find((item) => item.path === selected && item.kind !== "directory") ?? files.find((item) => item.kind !== "directory");
  return (
    <div className="grid min-h-112 flex-1 grid-cols-[minmax(13rem,16rem)_minmax(0,1fr)] border-t border-border">
      <aside className="flex min-h-0 flex-col border-r border-border bg-muted/20">
        <header className="border-b border-border px-3 py-3 text-xs">
          {t("skill.skillFileBrowser.fileExplorer")}
          <span className="ml-2 text-muted-foreground">{t("catalog.sentences.skill_file_browser.value10", { value0: files.length })}</span>
        </header>
        <div className="border-b border-border p-2">
          <Input
            className="h-7 text-xs"
            aria-label={t("skill.skillFileBrowser.filterFiles")}
            placeholder={t("skill.skillFileBrowser.filterFilesPlaceholder")}
            value={filterQuery}
            onChange={(event) => setFilterQuery(event.target.value)}
          />
        </div>
        <div className="min-h-0 flex-1 overflow-auto">
          <SkillFileTree files={files} selected={file?.path} onSelect={setSelected} filterQuery={filterQuery} />
        </div>
      </aside>
      {file ? <SkillFileContent key={file.path} file={file} resourceId={resourceId} /> : <p className="p-5 text-xs text-muted-foreground">{t("skill.skillFileBrowser.thisVersionHasNoFilesToDisplay")}</p>}
    </div>
  );
}
