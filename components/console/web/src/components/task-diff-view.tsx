import { ChevronRight, FileDiff } from "lucide-react";
import { type DiffFile, type DiffHunk, type DiffLine, parseUnifiedDiff } from "../lib/unified-diff";
import { cn } from "../lib/utils";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import { Table } from "./ui/table";
import { useI18n } from "./use-i18n";

/** 冻结补丁的只读文件列表；每个文件独立折叠，宽代码只在该文件内滚动。 */
export function TaskDiffView({ content }: { content: string }) {
  const { t } = useI18n();
  const files = parseUnifiedDiff(content);
  if (!content.trim()) return <p className="p-4 text-sm text-muted-foreground">{t("task.taskDiffDrawer.thisFrozenWorknodeHasNoCodeChanges")}</p>;
  if (!files.length) return <div className="p-4"><p className="mb-3 text-xs text-muted-foreground">{t("task.taskDiffDrawer.unrecognizedPatch")}</p><pre className="overflow-auto font-mono text-xs leading-5">{content}</pre></div>;
  return <div data-slot="task-diff-files" className="min-w-0 divide-y divide-border">
    {files.map((file, index) => <DiffFileView key={`${index}/${file.path}`} file={file} defaultOpen={false} />)}
  </div>;
}

function DiffFileView({ file, defaultOpen }: { file: DiffFile; defaultOpen: boolean }) {
  const { t } = useI18n();
  const label = {
    modified: t("task.taskDiffDrawer.modified"), added: t("task.taskDiffDrawer.added"),
    deleted: t("task.taskDiffDrawer.deleted"), renamed: t("task.taskDiffDrawer.renamed"),
  }[file.status];
  const fullPath = file.status === "renamed" ? `${file.oldPath} → ${file.path}` : file.path;
  return <DisclosureRoot className="group min-w-0" defaultOpen={defaultOpen} data-slot="task-diff-file">
    <DisclosureTrigger aria-label={`${fullPath} · ${label} · +${file.additions} -${file.deletions}`} className="flex min-h-12 w-full min-w-0 items-center gap-2 px-3 py-2 text-left outline-none hover:bg-surface-subtle focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring">
      <ChevronRight aria-hidden="true" size={14} className="shrink-0 text-muted-foreground transition-transform group-data-[state=open]:rotate-90" />
      <FileDiff aria-hidden="true" size={16} className="shrink-0 text-muted-foreground" />
      <span className="min-w-0 flex-1" title={fullPath}><DiffFilePath path={file.path} />{file.status === "renamed" && <span className="block truncate font-mono text-3xs text-muted-foreground">{file.oldPath} →</span>}</span>
      <span className="shrink-0 text-3xs text-muted-foreground">{label}</span>
      <span className="flex shrink-0 gap-2 font-mono text-xs tabular-nums"><span className="text-success">+{file.additions}</span><span className="text-destructive">-{file.deletions}</span></span>
    </DisclosureTrigger>
    <DisclosureContent className="min-w-0 border-t border-border" data-slot="task-diff-file-content">
      {file.binary ? <p className="px-4 py-3 text-xs text-muted-foreground">{t("task.taskDiffDrawer.binaryFile")}</p> : file.hunks.length ? <DiffHunks file={file} /> : <div className="px-4 py-3 text-xs text-muted-foreground"><p>{t("task.taskDiffDrawer.metadataOnly")}</p><pre className="mt-2 overflow-auto font-mono leading-5">{file.metadata.join("\n")}</pre></div>}
    </DisclosureContent>
  </DisclosureRoot>;
}

function DiffFilePath({ path }: { path: string }) {
  const basenameStart = path.lastIndexOf("/") + 1;
  return <span className="flex min-w-0 items-center font-mono text-xs">
    <span className="min-w-0 truncate text-muted-foreground">{path.slice(0, basenameStart)}</span>
    <span className="min-w-0 max-w-full shrink-0 truncate font-medium text-foreground">{path.slice(basenameStart)}</span>
  </span>;
}

function DiffHunks({ file }: { file: DiffFile }) {
  const { t } = useI18n();
  return <div tabIndex={0} role="region" aria-label={t("task.taskDiffDrawer.fileDiff", { path: file.path })} data-slot="task-diff-code" className="max-w-full overflow-x-auto outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring">
    <Table stickyColumns="none" containerClassName="overflow-visible" className="w-full border-collapse font-mono text-xs leading-5"><thead className="sr-only"><tr><th>{t("task.taskDiffDrawer.oldLine")}</th><th>{t("task.taskDiffDrawer.newLine")}</th><th>{t("task.taskDiffDrawer.lineChange")}</th><th>{t("task.taskDiffDrawer.lineContent")}</th></tr></thead><tbody>
      {file.hunks.map((hunk, index) => <DiffHunkRows key={`${index}/${hunk.header}`} hunk={hunk} previous={file.hunks[index - 1]} />)}
    </tbody></Table>
  </div>;
}

function DiffHunkRows({ hunk, previous }: { hunk: DiffHunk; previous?: DiffHunk }) {
  const { t } = useI18n();
  const oldEnd = previous?.lines.reduce((end, line) => line.oldLine ?? end, 0) ?? 0;
  const newEnd = previous?.lines.reduce((end, line) => line.newLine ?? end, 0) ?? 0;
  const omitted = Math.max(0, Math.min(hunk.oldStart - oldEnd - 1, hunk.newStart - newEnd - 1));
  return <>
    <tr className="bg-surface-subtle text-muted-foreground"><td colSpan={4} className="px-4 py-2" title={hunk.header}>{omitted > 0 ? t("task.taskDiffDrawer.omittedLines", { count: omitted }) : hunk.header}</td></tr>
    {hunk.lines.map((line, index) => <DiffLineRow key={index} line={line} />)}
  </>;
}

const lineStyles = {
  context: "bg-background", addition: "bg-success-soft", deletion: "bg-destructive-soft", note: "bg-surface-subtle text-muted-foreground",
};

function DiffLineRow({ line }: { line: DiffLine }) {
  const marker = { context: " ", addition: "+", deletion: "-", note: "\\" }[line.kind];
  const tone = line.kind === "addition" ? "text-success" : line.kind === "deletion" ? "text-destructive" : "text-muted-foreground";
  return <tr data-diff-kind={line.kind} className={cn(lineStyles[line.kind], "text-foreground")}>
    <td className={cn("w-10 min-w-10 select-none border-r border-border/50 px-2 text-right align-top tabular-nums", tone)}>{line.oldLine}</td>
    <td className={cn("w-10 min-w-10 select-none border-r border-border/50 px-2 text-right align-top tabular-nums", tone)}>{line.newLine}</td>
    <td className={cn("w-6 min-w-6 select-none px-1 text-center align-top", tone)}>{marker}</td>
    <td className="whitespace-pre py-0.5 pr-4 align-top">{line.text || " "}</td>
  </tr>;
}
