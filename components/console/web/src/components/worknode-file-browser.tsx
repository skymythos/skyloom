import { formatTranslatedError } from "../lib/i18n-errors";
import { type WorkflowFeedback, workflowMessage, workflowFailure, formatWorkflowFeedback } from "../lib/i18n/workflow-feedback";
import { useI18n } from "./use-i18n";
import { translate, type Translator } from "../lib/i18n";
import { useQuery } from "@tanstack/react-query";
import {
  ChevronLeft,
  ChevronRight,
  Download,
  File,
  FileCode2,
  FileJson2,
  Folder,
  FolderOpen,
  FolderTree,
  LoaderCircle,
  LockKeyhole,
  Maximize2,
  Minimize2,
  RotateCcw,
  Search,
  ShieldCheck,
} from "lucide-react";
import {
  lazy,
  Suspense,
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactNode,
} from "react";
import { listStageFiles, readStageFile } from "../lib/http-api";
import type { StageFile, StageFileScope } from "../lib/types";
import { formatBytes } from "../lib/utils";
import { cn } from "../lib/utils";
import { useConsolePreferences } from "./console-preferences";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
const treeIndent = ["pl-2", "pl-6", "pl-10", "pl-14", "pl-18", "pl-22", "pl-26", "pl-30"];
const browserClass =
  "grid size-full min-h-0 min-w-0 grid-rows-[auto_minmax(0,1fr)] gap-3 overflow-hidden";
const MonacoFileViewer = lazy(async () => {
  const module = await import("./monaco-file-viewer");
  return { default: module.MonacoFileViewer };
});
interface StageFileBrowserProps {
  workspaceId: string;
  taskId: string;
  workNodeId: string;
  scope: StageFileScope;
  initialPath?: string;
  onBack?: () => void;
  layout?: "standalone" | "panel";
}

type FileTreeNode =
  | { kind: "folder"; name: string; path: string; children: FileTreeNode[] }
  | { kind: "file"; name: string; path: string; file: StageFile };

type FileTreeRow = { node: FileTreeNode; depth: number; parentPath?: string };

export function StageFileBrowser({
  workspaceId,
  taskId,
  workNodeId,
  scope,
  initialPath,
  onBack,
  layout = "standalone",
}: StageFileBrowserProps) {
  const { t } = useI18n();
  const rootRef = useRef<HTMLDivElement>(null);
  const { resolvedTheme: theme } = useConsolePreferences();
  const [filter, setFilter] = useState("");
  const [selectedPath, setSelectedPath] = useState<string>();
  const [extraChunks, setExtraChunks] = useState<Uint8Array[]>([]);
  const [nextOffset, setNextOffset] = useState(0);
  const [done, setDone] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [downloading, setDownloading] = useState(false);
  const [fullscreen, setFullscreen] = useState(false);
  const [actionError, setActionError] = useState<WorkflowFeedback>("");
  const [expandedPaths, setExpandedPaths] = useState<Set<string>>(
    () => new Set(),
  );
  const [focusedTreeKey, setFocusedTreeKey] = useState("");
  const treeRowRefs = useRef(new Map<string, HTMLButtonElement>());
  const filesQuery = useQuery({
    queryKey: ["stage-files", workspaceId, taskId, workNodeId, scope],
    queryFn: () => listStageFiles(workspaceId, taskId, workNodeId, scope),
    retry: false,
  });
  const files = filesQuery.data?.files ?? [];
  const tree = useMemo(() => buildFileTree(files), [files]);
  const normalizedFilter = filter.trim().toLowerCase();
  const filteredTree = useMemo(
    () => filterFileTree(tree, normalizedFilter),
    [tree, normalizedFilter],
  );
  const visibleTreeRows = useMemo(
    () =>
      flattenFileTree(filteredTree, expandedPaths, Boolean(normalizedFilter)),
    [expandedPaths, filteredTree, normalizedFilter],
  );
  const selectedTreeKey = selectedPath ? treeKey("file", selectedPath) : "";
  const effectiveFocusedTreeKey = visibleTreeRows.some(
    (row) => treeKey(row.node.kind, row.node.path) === focusedTreeKey,
  )
    ? focusedTreeKey
    : visibleTreeRows.some(
          (row) => treeKey(row.node.kind, row.node.path) === selectedTreeKey,
        )
      ? selectedTreeKey
      : visibleTreeRows[0]
        ? treeKey(visibleTreeRows[0].node.kind, visibleTreeRows[0].node.path)
        : "";
  useEffect(() => {
    const nextPath = files.some((file) => file.path === initialPath)
      ? initialPath
      : files[0]?.path;
    setSelectedPath(nextPath);
    setExpandedPaths(defaultExpandedPaths(files, nextPath));
    setFocusedTreeKey(nextPath ? treeKey("file", nextPath) : "");
  }, [workNodeId, scope, initialPath, filesQuery.dataUpdatedAt]);
  useEffect(() => {
    setExtraChunks([]);
    setNextOffset(0);
    setDone(false);
    setActionError("");
  }, [selectedPath]);
  const selected = files.find((file) => file.path === selectedPath);
  const fileQuery = useQuery({
    queryKey: ["stage-file", workspaceId, taskId, workNodeId, scope, selectedPath],
    queryFn: () =>
      readStageFile(workspaceId, taskId, workNodeId, scope, selectedPath!, 0),
    enabled: Boolean(selectedPath),
    retry: false,
  });
  useEffect(() => {
    if (!fileQuery.data) return;
    setNextOffset(fileQuery.data.nextOffset);
    setDone(fileQuery.data.done);
  }, [fileQuery.data]);
  useEffect(() => {
    const syncFullscreen = () =>
      setFullscreen(document.fullscreenElement === rootRef.current);
    document.addEventListener("fullscreenchange", syncFullscreen);
    return () =>
      document.removeEventListener("fullscreenchange", syncFullscreen);
  }, []);

  const summary = (
    <FileBrowserSummary
      scope={scope}
      revision={filesQuery.data?.revision}
      fileCount={files.length}
      loading={filesQuery.isLoading}
      unavailable={filesQuery.isError}
      onBack={onBack}
    />
  );

  if (filesQuery.isLoading)
    return (
      <div data-slot="worknode-file-browser" className={browserClass}>
        {summary}
        <FileState
          icon={<LoaderCircle className="animate-spin" size={18} />}
          title={t("workflow.worknodeFileBrowser.loadingWorknodeFiles")}
          detail={t("workflow.worknodeFileBrowser.loadingDirectoriesFromTheFrozenSandboxView")}
        />
      </div>
    );
  if (filesQuery.isError)
    return (
      <div data-slot="worknode-file-browser" className={browserClass}>
        {summary}
        <FileState
          icon={<RotateCcw size={18} />}
          title={
            scope === "code" ? t("workflow.worknodeFileBrowser.filesTemporarilyUnavailable") : t("workflow.worknodeFileBrowser.originalArtifactsAreTemporarilyUnavailable")
          }
          detail={friendlyError(filesQuery.error, t)}
          action={() => void filesQuery.refetch()}
        />
      </div>
    );
  if (!files.length)
    return (
      <div data-slot="worknode-file-browser" className={browserClass}>
        {summary}
        <FileState
          icon={<FolderTree size={18} />}
          title={scope === "code" ? t("workflow.worknodeFileBrowser.codeSnapshotIsEmpty") : t("workflow.worknodeFileBrowser.noArtifactsDeclaredYet")}
          detail={t("workflow.worknodeFileBrowser.shownAfterTheWorknodeCompletesAndPasses")}
        />
      </div>
    );

  const content = fileQuery.data?.text
    ? decodeText([decodeBytes(fileQuery.data.dataBase64), ...extraChunks], done)
    : "";
  const loadMore = async () => {
    if (!selected || done) return;
    setLoadingMore(true);
    setActionError("");
    try {
      const chunk = await readStageFile(
        workspaceId,
        taskId,
        workNodeId,
        scope,
        selected.path,
        nextOffset,
      );
      setExtraChunks((value) => [...value, decodeBytes(chunk.dataBase64)]);
      setNextOffset(chunk.nextOffset);
      setDone(chunk.done);
    } catch (reason) {
      setActionError(workflowFailure(reason, "workflow.worknodeFileBrowser.sandboxFileServiceUnavailable"));
    } finally {
      setLoadingMore(false);
    }
  };
  const download = async () => {
    if (!selected) return;
    setDownloading(true);
    setActionError("");
    try {
      const chunks: Uint8Array[] = [];
      let offset = 0;
      for (;;) {
        const chunk = await readStageFile(
          workspaceId,
          taskId,
          workNodeId,
          scope,
          selected.path,
          offset,
        );
        chunks.push(decodeBytes(chunk.dataBase64));
        if (chunk.done) break;
        offset = chunk.nextOffset;
      }
      const blob = new Blob(chunks as BlobPart[], { type: selected.mediaType });
      const url = URL.createObjectURL(blob);
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = selected.name;
      anchor.click();
      URL.revokeObjectURL(url);
    } catch (reason) {
      setActionError(workflowFailure(reason, "workflow.worknodeFileBrowser.sandboxFileServiceUnavailable"));
    } finally {
      setDownloading(false);
    }
  };
  const toggleFullscreen = async () => {
    setActionError("");
    try {
      if (document.fullscreenElement === rootRef.current) {
        await document.exitFullscreen();
      } else if (rootRef.current?.requestFullscreen) {
        await rootRef.current.requestFullscreen();
      } else {
        setActionError(workflowMessage("workflow.worknodeFileBrowser.thisBrowserDoesNotSupportFullscreen"));
      }
    } catch (reason) {
      setActionError(
        workflowFailure(reason, "workflow.worknodeFileBrowser.unableToToggleFullscreen"),
      );
    }
  };
  const toggleFolder = (path: string) => {
    if (normalizedFilter) return;
    setExpandedPaths((current) => {
      const next = new Set(current);
      if (next.has(path)) next.delete(path);
      else next.add(path);
      return next;
    });
  };
  const focusTreeRow = (row?: FileTreeRow) => {
    if (!row) return;
    const key = treeKey(row.node.kind, row.node.path);
    setFocusedTreeKey(key);
    treeRowRefs.current.get(key)?.focus();
  };
  const handleTreeKeyDown = (
    event: ReactKeyboardEvent<HTMLButtonElement>,
    row: FileTreeRow,
    index: number,
  ) => {
    const expanded =
      row.node.kind === "folder" &&
      (Boolean(normalizedFilter) || expandedPaths.has(row.node.path));
    if (event.key === "ArrowDown")
      focusTreeRow(
        visibleTreeRows[Math.min(index + 1, visibleTreeRows.length - 1)],
      );
    else if (event.key === "ArrowUp")
      focusTreeRow(visibleTreeRows[Math.max(index - 1, 0)]);
    else if (event.key === "Home") focusTreeRow(visibleTreeRows[0]);
    else if (event.key === "End") focusTreeRow(visibleTreeRows.at(-1));
    else if (event.key === "ArrowRight" && row.node.kind === "folder") {
      if (!expanded) toggleFolder(row.node.path);
      else if (visibleTreeRows[index + 1]?.parentPath === row.node.path)
        focusTreeRow(visibleTreeRows[index + 1]);
    } else if (event.key === "ArrowLeft") {
      if (row.node.kind === "folder" && expanded && !normalizedFilter)
        toggleFolder(row.node.path);
      else if (row.parentPath)
        focusTreeRow(
          visibleTreeRows.find(
            (candidate) =>
              candidate.node.kind === "folder" &&
              candidate.node.path === row.parentPath,
          ),
        );
    } else return;
    event.preventDefault();
  };

  return (
    <div
      ref={rootRef}
      data-slot="worknode-file-browser"
      className={cn(browserClass, "bg-surface-raised [&:fullscreen]:p-3")}
    >
      {summary}
      <div
        data-slot="file-browser-workspace"
        className={cn("grid h-full min-h-0 min-w-0 overflow-hidden rounded-xl border border-border bg-surface-raised grid-rows-1", layout === "panel" ? "grid-cols-[minmax(calc(var(--spacing)*32),30%)_minmax(0,1fr)]" : "grid-cols-[clamp(14.5rem,27%,20rem)_minmax(0,1fr)]")}
      >
        <aside
          data-slot="file-tree"
          className="grid min-h-0 min-w-0 grid-rows-[auto_minmax(0,1fr)] overflow-hidden border-border p-3 border-r border-b-0"
        >
          <label className="relative block">
            <Search
              className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted-foreground"
              size={14}
            />
            <Input
              className="h-8 min-h-8 rounded-lg pl-9 text-xs"
              aria-label={t("workflow.worknodeFileBrowser.filterFiles")}
              placeholder={t("workflow.worknodeFileBrowser.filterFiles")}
              value={filter}
              onChange={(event) => setFilter(event.target.value)}
            />
          </label>
          <div
            className="mt-2 min-h-0 overflow-auto overscroll-contain [scrollbar-width:thin]"
            role="tree"
            aria-label={t("workflow.worknodeFileBrowser.worknodeFileTree")}
          >
            {visibleTreeRows.map((row, index) => {
              const key = treeKey(row.node.kind, row.node.path);
              const expanded =
                row.node.kind === "folder" &&
                (Boolean(normalizedFilter) || expandedPaths.has(row.node.path));
              return (
                <Button
                  ref={(element) => {
                    if (element) treeRowRefs.current.set(key, element);
                    else treeRowRefs.current.delete(key);
                  }}
                  key={key}
                  type="button"
                  variant="ghost"
                  size="sm"
                  role="treeitem"
                  aria-expanded={
                    row.node.kind === "folder" ? expanded : undefined
                  }
                  aria-selected={
                    row.node.kind === "file"
                      ? row.node.path === selectedPath
                      : undefined
                  }
                  aria-level={row.depth}
                  data-state={
                    row.node.kind === "file" && row.node.path === selectedPath
                      ? "active"
                      : "inactive"
                  }
                  className={cn(
                    "flex h-auto min-h-7 w-full min-w-0 items-center justify-start gap-1.5 rounded-md px-2 py-1 text-left text-xs font-normal text-console-secondary outline-none hover:bg-surface-subtle focus-visible:ring-2 focus-visible:ring-focus-soft",
                    treeIndent[Math.min(Math.max(row.depth - 1, 0), treeIndent.length - 1)],
                    row.node.kind === "file" &&
                      row.node.path === selectedPath &&
                      "bg-surface-subtle font-semibold text-foreground",
                  )}
                  title={row.node.path}
                  tabIndex={key === effectiveFocusedTreeKey ? 0 : -1}
                  onFocus={() => setFocusedTreeKey(key)}
                  onKeyDown={(event) => handleTreeKeyDown(event, row, index)}
                  onClick={() => {
                    setFocusedTreeKey(key);
                    if (row.node.kind === "folder") toggleFolder(row.node.path);
                    else setSelectedPath(row.node.path);
                  }}
                >
                  {row.node.kind === "folder" ? (
                    <ChevronRight
                      className={cn(
                        "shrink-0 transition-transform",
                        expanded && "rotate-90",
                      )}
                      size={13}
                    />
                  ) : (
                    <span className="w-3.5 shrink-0" />
                  )}
                  {row.node.kind === "folder" ? (
                    expanded ? (
                      <FolderOpen size={14} />
                    ) : (
                      <Folder size={14} />
                    )
                  ) : (
                    fileIcon(row.node.file)
                  )}
                  <span className="min-w-0 truncate">{row.node.name}</span>
                </Button>
              );
            })}
            {visibleTreeRows.length === 0 && (
              <div className="grid min-h-24 place-content-center text-center text-xs text-muted-foreground">
                {t("workflow.worknodeFileBrowser.noMatchingFiles")}</div>
            )}
          </div>
        </aside>
        <section
          data-slot="file-reader"
          className="flex min-h-0 min-w-0 flex-col overflow-hidden"
        >
          {selected && (
            <header
              data-slot="file-reader-header"
              className="flex min-w-0 shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border-soft py-2 px-4"
            >
              <div className="min-w-0">
                <strong
                  className="block truncate font-mono text-xs font-semibold text-foreground"
                  title={selected.path}
                >
                  {selected.path}
                </strong>
                <span className="mt-0.5 block truncate text-3xs text-muted-foreground">
                  {formatBytes(selected.size)} · {selected.mediaType}
                </span>
              </div>
              <div className="flex shrink-0 items-center gap-1">
                <Button
                  variant="ghost"
                  size="sm"
                  className="rounded-lg"
                  aria-label={fullscreen ? t("workflow.worknodeFileBrowser.exitFullscreen") : t("workflow.worknodeFileBrowser.viewFilesInFullscreen")}
                  title={fullscreen ? t("workflow.worknodeFileBrowser.exitFullscreen") : t("workflow.worknodeFileBrowser.viewFilesInFullscreen")}
                  onClick={() => void toggleFullscreen()}
                >
                  {fullscreen ? (
                    <Minimize2 size={14} />
                  ) : (
                    <Maximize2 size={14} />
                  )}
                  <span className="">
                    {fullscreen ? t("workflow.worknodeFileBrowser.exitFullscreen") : t("workflow.worknodeFileBrowser.fullscreen")}
                  </span>
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  className="rounded-lg"
                  aria-label={t("workflow.worknodeFileBrowser.downloadOriginalFile")}
                  title={t("workflow.worknodeFileBrowser.downloadOriginalFile")}
                  disabled={downloading}
                  onClick={() => void download()}
                >
                  {downloading ? (
                    <LoaderCircle className="animate-spin" size={13} />
                  ) : (
                    <Download size={13} />
                  )}
                  <span className="">{t("workflow.worknodeFileBrowser.download")}</span>
                </Button>
              </div>
            </header>
          )}
          <div
            data-slot="file-integrity"
            className="flex min-w-0 shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border-soft bg-surface-subtle py-1.5 text-3xs text-muted-foreground px-4"
          >
            <span className="inline-flex min-w-0 items-center gap-1.5">
              <span>{selected?.digestAlgorithm}</span>
              <code
                className="min-w-0 truncate font-mono"
                title={selected?.digest}
              >
                {selected?.digest.slice(0, 12)}
              </code>
            </span>
            <span className="inline-flex shrink-0 items-center gap-1">
              <LockKeyhole size={11} />
              {t("workflow.worknodeFileBrowser.readOnly")}</span>
          </div>
          <div
            data-slot="file-viewer"
            className="relative min-h-0 min-w-0 flex-1 overflow-hidden"
          >
            {fileQuery.isLoading ? (
              <FileState
                icon={<LoaderCircle className="animate-spin" size={17} />}
                title={t("workflow.worknodeFileBrowser.loadingOriginalFile")}
                detail={t("workflow.worknodeFileBrowser.upTo64KibPerRead")}
              />
            ) : fileQuery.isError ? (
              <FileState
                icon={<RotateCcw size={17} />}
                title={t("workflow.worknodeFileBrowser.unableToLoadFile")}
                detail={friendlyError(fileQuery.error, t)}
                action={() => void fileQuery.refetch()}
              />
            ) : fileQuery.data && !fileQuery.data.text ? (
              <FileState
                icon={<File size={18} />}
                title={t("workflow.worknodeFileBrowser.binaryFile")}
                detail={t("workflow.worknodeFileBrowser.useDownloadToGetTheOriginalContent")}
              />
            ) : (
              <Suspense
                fallback={
                  <FileState
                    icon={<LoaderCircle className="animate-spin" size={17} />}
                    title={t("workflow.worknodeFileBrowser.loadingCodeViewer")}
                    detail={t("workflow.worknodeFileBrowser.loadsWhenOpeningATextFileFor")}
                  />
                }
              >
                <MonacoFileViewer
                  path={selected?.path ?? "untitled"}
                  language={monacoLanguageForFile(selected)}
                  value={content}
                  theme={theme}
                />
              </Suspense>
            )}
          </div>
          {fileQuery.data?.text && !done && (
            <Button
              variant="secondary"
              size="sm"
              className="m-2 shrink-0 self-center"
              disabled={loadingMore}
              onClick={() => void loadMore()}
            >
              {loadingMore && (
                <LoaderCircle className="animate-spin" size={12} />
              )}
              {t("workflow.worknodeFileBrowser.readMore")}{" "}{formatBytes(nextOffset)} /{" "}
              {formatBytes(selected?.size ?? 0)}
            </Button>
          )}
          {actionError && (
            <div
              className="shrink-0 border-t border-destructive bg-destructive-soft px-3 py-2 text-xs text-destructive"
              role="alert"
            >
              {formatWorkflowFeedback(t, actionError)}
            </div>
          )}
        </section>
      </div>
    </div>
  );
}

export function monacoLanguageForFile(file?: StageFile) {
  if (!file) return "plaintext";
  const name = file.name.toLowerCase();
  const extension = name.includes(".") ? name.slice(name.lastIndexOf(".")) : "";
  const languages: Record<string, string> = {
    ".bash": "shell",
    ".c": "c",
    ".cc": "cpp",
    ".cpp": "cpp",
    ".cs": "csharp",
    ".css": "css",
    ".go": "go",
    ".h": "c",
    ".hpp": "cpp",
    ".htm": "html",
    ".html": "html",
    ".java": "java",
    ".js": "javascript",
    ".jsx": "javascript",
    ".json": "json",
    ".less": "less",
    ".md": "markdown",
    ".mjs": "javascript",
    ".cjs": "javascript",
    ".php": "php",
    ".py": "python",
    ".rb": "ruby",
    ".rs": "rust",
    ".scss": "scss",
    ".sh": "shell",
    ".sql": "sql",
    ".toml": "ini",
    ".ts": "typescript",
    ".tsx": "typescript",
    ".xml": "xml",
    ".yaml": "yaml",
    ".yml": "yaml",
  };
  if (name === "dockerfile" || name.startsWith("dockerfile."))
    return "dockerfile";
  if (languages[extension]) return languages[extension];
  if (file.mediaType.includes("json")) return "json";
  if (file.mediaType.includes("markdown")) return "markdown";
  if (file.mediaType.includes("yaml")) return "yaml";
  if (file.mediaType.includes("xml")) return "xml";
  return "plaintext";
}

function FileBrowserSummary({
  scope,
  revision,
  fileCount,
  loading,
  unavailable,
  onBack,
}: {
  scope: StageFileScope;
  revision?: string;
  fileCount: number;
  loading: boolean;
  unavailable: boolean;
  onBack?: () => void;
}) {
  const { t } = useI18n();
  const summary = loading
    ? "Loading"
    : unavailable
      ? "Unavailable"
      : (revision?.slice(0, 10) ?? `${fileCount} files`);
  return (
    <div
      data-slot="file-browser-summary"
      className="flex min-h-8 min-w-0 shrink-0 items-center justify-between gap-3 px-1 text-3xs text-muted-foreground"
    >
      <div className="flex min-w-0 items-center gap-2">
        {onBack && (
          <Button
            variant="ghost"
            size="sm"
            className="h-7 min-h-7 rounded-lg px-2"
            onClick={onBack}
          >
            <ChevronLeft size={14} />
            {t("workflow.worknodeFileBrowser.returnToOverview")}</Button>
        )}
        <span className="inline-flex min-w-0 items-center gap-1.5">
          <ShieldCheck className="shrink-0" size={13} />
          {scope === "code" ? t("workflow.detail.frozenRevision") : t("workflow.detail.contractFiles")}
        </span>
      </div>
      <code className="shrink-0 font-mono text-3xs text-console-secondary">
        {summary}
      </code>
    </div>
  );
}

function FileState({
  icon,
  title,
  detail,
  action,
}: {
  icon: ReactNode;
  title: string;
  detail: string;
  action?: () => void;
}) {
  const { t } = useI18n();
  return (
    <div className="grid size-full min-h-40 place-content-center justify-items-center gap-2 p-6 text-center text-muted-foreground">
      {icon}
      <strong className="text-sm font-semibold text-console-secondary">
        {title}
      </strong>
      <span className="text-xs">{detail}</span>
      {action && (
        <Button variant="outline" size="sm" className="mt-1" onClick={action}>
          {t("task.taskUserQuestions.retry")}</Button>
      )}
    </div>
  );
}
function fileIcon(file: StageFile) {
  return file.mediaType.includes("json") ? (
    <FileJson2 size={13} />
  ) : file.text ? (
    <FileCode2 size={13} />
  ) : (
    <File size={13} />
  );
}
function treeKey(kind: FileTreeNode["kind"], path: string) {
  return `${kind}:${path}`;
}
function buildFileTree(files: StageFile[]): FileTreeNode[] {
  type MutableFolder = {
    name: string;
    path: string;
    folders: Map<string, MutableFolder>;
    files: Map<string, StageFile>;
  };
  const root: MutableFolder = {
    name: "",
    path: "",
    folders: new Map(),
    files: new Map(),
  };
  for (const file of files) {
    const parts = file.path.split("/").filter(Boolean);
    if (!parts.length) continue;
    let parent = root;
    for (let index = 0; index < parts.length - 1; index++) {
      const name = parts[index];
      const path = parts.slice(0, index + 1).join("/");
      let folder = parent.folders.get(name);
      if (!folder) {
        folder = { name, path, folders: new Map(), files: new Map() };
        parent.folders.set(name, folder);
      }
      parent = folder;
    }
    parent.files.set(file.path, file);
  }
  const materialize = (folder: MutableFolder): FileTreeNode[] =>
    [
      ...[...folder.folders.values()].map((child): FileTreeNode => ({
        kind: "folder",
        name: child.name,
        path: child.path,
        children: materialize(child),
      })),
      ...[...folder.files.values()].map((file): FileTreeNode => ({
        kind: "file",
        name: file.path.split("/").at(-1) ?? file.name,
        path: file.path,
        file,
      })),
    ].sort(compareTreeNodes);
  return materialize(root);
}
function compareTreeNodes(left: FileTreeNode, right: FileTreeNode) {
  if (left.kind !== right.kind) return left.kind === "folder" ? -1 : 1;
  return left.name.localeCompare(right.name, "en", {
    numeric: true,
    sensitivity: "base",
  });
}
function filterFileTree(nodes: FileTreeNode[], query: string): FileTreeNode[] {
  if (!query) return nodes;
  const result: FileTreeNode[] = [];
  for (const node of nodes) {
    if (node.kind === "file") {
      if (node.path.toLowerCase().includes(query)) result.push(node);
      continue;
    }
    const children = filterFileTree(node.children, query);
    if (children.length) result.push({ ...node, children });
  }
  return result;
}
function flattenFileTree(
  nodes: FileTreeNode[],
  expandedPaths: Set<string>,
  forceExpanded: boolean,
  depth = 1,
  parentPath?: string,
): FileTreeRow[] {
  const rows: FileTreeRow[] = [];
  for (const node of nodes) {
    rows.push({ node, depth, parentPath });
    if (
      node.kind === "folder" &&
      (forceExpanded || expandedPaths.has(node.path))
    )
      rows.push(
        ...flattenFileTree(
          node.children,
          expandedPaths,
          forceExpanded,
          depth + 1,
          node.path,
        ),
      );
  }
  return rows;
}
function defaultExpandedPaths(files: StageFile[], selectedPath?: string) {
  const expanded = new Set<string>();
  for (const file of files) {
    const parts = file.path.split("/");
    if (parts.length > 1) expanded.add(parts[0]);
  }
  if (selectedPath) {
    const parts = selectedPath.split("/");
    for (let index = 1; index < parts.length; index++)
      expanded.add(parts.slice(0, index).join("/"));
  }
  return expanded;
}
function decodeBytes(value: string) {
  const raw = atob(value);
  return Uint8Array.from(raw, (character) => character.charCodeAt(0));
}
function decodeText(chunks: Uint8Array[], done: boolean) {
  const length = chunks.reduce((total, chunk) => total + chunk.byteLength, 0);
  const bytes = new Uint8Array(length);
  let offset = 0;
  for (const chunk of chunks) {
    bytes.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return new TextDecoder().decode(bytes, { stream: !done });
}
function friendlyError(reason: unknown, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  return formatTranslatedError(t, reason, "workflow.worknodeFileBrowser.sandboxFileServiceUnavailable");
}
