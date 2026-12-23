import { renderChatFeedback, type ChatFeedback } from "../lib/i18n/chat-feedback";
import { formatTranslatedError } from "../lib/i18n-errors";
import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { adaptivePollInterval } from "../lib/query-feedback";
import { ChevronDown, ChevronRight, Download, Folder, FolderOpen, FolderTree, RefreshCw, X, Save, FilePlus, FolderPlus, PanelLeftClose, Search, Maximize, Minimize, Map as MapIcon, MonitorPlay } from "lucide-react";
import { lazy, Suspense, useEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { listChatSessionFiles, readChatSessionFile, type listChatSessionRepositoryClones } from "../lib/http-api";
import type { SessionFileCommands, SessionFileIntent } from "../lib/session-file-commands";
import { useSessionFileCommands } from "./use-session-file-commands";
import type { RepositoryCloneJob } from "../lib/http-api";
import type { ConversationFile, ConversationFileScope } from "../lib/types";
import { isPreviewableImagePath } from "../lib/session-image-preview";
import { SessionImagePanelViewer } from "./session-image-panel-viewer";
import { cn } from "../lib/utils";
import { FileTypeIcon } from "./file-type-icon";
import { SessionFileUpload } from "./session-file-upload";
import { SessionFileAddMenu } from "./session-file-add-menu";
import { SessionFileActionButton } from "./session-file-action-button";
import { TooltipProvider, Tooltip, TooltipTrigger, TooltipContent } from "./ui/tooltip";
import { SessionRepositoryCloneDialog } from "./session-repository-clone-dialog";
import { SessionRepositoryChanges, type SessionRepositoryAccess } from "./session-repository-changes";
import { SessionRepositoryCloneJobs } from "./session-repository-clone-jobs";
import { ResizableSplitPane } from "./resizable-split-pane";
import { Button } from "./ui/button";
import { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem } from "./ui/dropdown-menu";
import { MoreHorizontal, GitCompare } from "lucide-react";
import { SessionFileContextMenu as FileContextMenu } from "./session-file-context-menu";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { Tabs, TabsList, TabsTrigger, TabsContent } from "./ui/tabs";
import { decodeText, documentKey, encodeText, useSessionEditor, type EditorDocument, type FileReference } from "./session-editor-state";
import type { CodeSelection } from "./session-editor-actions";

const CodeEditor = lazy(() => import("./session-code-editor").then((module) => ({ default: module.SessionCodeEditor })));
const ResultMarkdown = lazy(() => import("./result-markdown").then((module) => ({ default: module.ResultMarkdown })));
const scopes = (t: Translator = fallbackTranslator): Array<{ value: ConversationFileScope; label: string }> => ([
 { value: "project", label: t("chat.sessionFilesPanel.projectFiles") },
 { value: "inputs", label: t("chat.sessionFilesPanel.references") }, { value: "repositories", label: t("chat.sessionFilesPanel.code") }, { value: "artifacts", label: t("chat.sessionFilesPanel.artifacts") },
]);
const treeIndent = ["pl-2", "pl-5", "pl-8", "pl-11", "pl-14", "pl-17", "pl-20", "pl-23"];
export interface SessionFilesAccess {
 list: typeof listChatSessionFiles;
 read: typeof readChatSessionFile;
 commands: SessionFileCommands;
 repository?: SessionRepositoryAccess;
 cloneJobs?: typeof listChatSessionRepositoryClones;
}
export interface SessionFilesPanelProps {
 access?: SessionFilesAccess;
 readOnly?: boolean;
 embedded?: boolean;
 toolbarActions?: ReactNode;
 pollInterval?: number | false;
 disableCloneJobs?: boolean;

 workspaceId: string; conversationId: string; scope: ConversationFileScope; projectId?: string;
 onScopeChange?: (scope: ConversationFileScope) => void; onClose?: () => void; onOpenEnvironment?: () => void;
 onReference?: (reference: FileReference) => void; revealReference?: FileReference & { nonce: number }; className?: string;
 /** 每个新 nonce 打开仓库变更；受控 scope 由 onScopeChange 更新，fixedScope 调用方须传 repositories。 */
 revealChanges?: number;
 onPreviewFile?: (scope: ConversationFileScope, path: string) => void;
 selectedRepository?: string; onRepositoryChange?: (repository?: string) => void; active?: boolean; fixedScope?: boolean;
}
interface TreeNode { file: ConversationFile; children: TreeNode[] }
interface FileOperation { action: "create" | "mkdir" | "rename" | "delete"; file?: ConversationFile; scope: ConversationFileScope }

export function SessionFilesPanel(props: SessionFilesPanelProps) {
 return <SessionFilesPanelContent key={`${props.workspaceId}/${props.conversationId}`} {...props} />;
}
function usePageVisible() {
 const [visible, setVisible] = useState(() => typeof document === "undefined" || !document.hidden);
 useEffect(() => { const update = () => setVisible(!document.hidden); document.addEventListener("visibilitychange", update); return () => document.removeEventListener("visibilitychange", update); }, []);
 return visible;
}
function SessionFilesPanelContent({ workspaceId, conversationId, projectId, scope, onScopeChange, onClose, onOpenEnvironment, onReference, onPreviewFile, revealReference, revealChanges, className, selectedRepository, onRepositoryChange, active = true, fixedScope = false, access, readOnly = false, embedded = false, toolbarActions, pollInterval = 5_000, disableCloneJobs = false }: SessionFilesPanelProps) {
  const { t } = useI18n();
 const client = useQueryClient();
 const listFiles = access?.list ?? listChatSessionFiles;
 const readFile = access?.read ?? readChatSessionFile;
 const state = useSessionEditor(workspaceId, conversationId);
 const fileCommands = useSessionFileCommands(workspaceId, conversationId, active && !readOnly && pollInterval !== false, access?.commands);
 const current = readOnly && state.current ? { ...state.current, editable: false } : state.current;
 const readOnlyRef = useRef(readOnly); readOnlyRef.current = readOnly;
 const pendingFileCommand = fileCommands.pending && !["completed", "rejected"].includes(fileCommands.pending.phase) && !["matched", "not_applied", "adopted"].includes(fileCommands.pending.reconciliation ?? "");
 const currentRef = useRef(current); currentRef.current = current;
 const [cloneOpen, setCloneOpen] = useState(false);
 const [cloneRetry, setCloneRetry] = useState<RepositoryCloneJob["retryInput"]>();
 const [collapsed, setCollapsed] = useState<Set<string>>(new Set());
 const [target, setTarget] = useState<ConversationFile>();
 const [filter, setFilter] = useState("");
 const [treeVisible, setTreeVisible] = useState(true);
 const [compactTree, setCompactTree] = useState(false);
 const [diff, setDiff] = useState(false);
 const [repositoryView, setRepositoryView] = useState("files");
 const seenChanges = useRef<number | undefined>(undefined);
 useEffect(() => {
  if (revealChanges === undefined || seenChanges.current === revealChanges) return;
  seenChanges.current = revealChanges;
  setRepositoryView("changes");
  if (scope !== "repositories") onScopeChange?.("repositories");
 }, [revealChanges, scope, onScopeChange]);
 const [markdownView, setMarkdownView] = useState("source");
 const [minimap, setMinimap] = useState(true);
 const [fullscreen, setFullscreen] = useState(false);
 const editorPaneRef = useRef<HTMLDivElement>(null);
 const restoreTabFocus = useRef(false);
 useEffect(() => {
  const root = editorPaneRef.current;
  const selected = root?.querySelector<HTMLButtonElement>('[data-slot="file-tab"] [data-slot="tabs-trigger"][data-state="active"]');
  const list = selected?.closest<HTMLElement>('[data-slot="tabs-list"]');
  if (selected && list) {
   const tabBounds = selected.getBoundingClientRect();
   const listBounds = list.getBoundingClientRect();
   if (tabBounds.right > listBounds.right) list.scrollLeft += tabBounds.right - listBounds.right;
   else if (tabBounds.left < listBounds.left) list.scrollLeft -= listBounds.left - tabBounds.left;
  }
  if (!restoreTabFocus.current) return;
  restoreTabFocus.current = false;
  const fallback = root?.querySelector<HTMLButtonElement>('button') ?? root?.closest('section')?.querySelector<HTMLInputElement>('input');
  (selected ?? fallback)?.focus();
 }, [state.active, state.documents]);
 const fullscreenTriggerRef = useRef<HTMLButtonElement>(null);
 const markdown = Boolean(current?.file.text && /\.(md|markdown)$/i.test(current.file.path));
 const view = markdown && !diff ? markdownView : "source";
 useEffect(() => {
  const changed = () => {
   const active = document.fullscreenElement === editorPaneRef.current;
   setFullscreen(active);
   if (!active) fullscreenTriggerRef.current?.focus();
  };
  document.addEventListener("fullscreenchange", changed);
  return () => document.removeEventListener("fullscreenchange", changed);
 }, []);
 const toggleFullscreen = async () => {
  try {
   if (document.fullscreenElement === editorPaneRef.current) await document.exitFullscreen();
   else await editorPaneRef.current?.requestFullscreen();
  } catch { setNotice({ render: (currentT) => currentT("chat.sessionFilesPanel.unableToEnterFullScreenPleaseCheck") }); }
 };
 const [loading, setLoading] = useState("");
 const openRequest = useRef<object | undefined>(undefined);
 const opening = useRef(new Map<string, object>());
 const [notice, setNotice] = useState<ChatFeedback>("");
 const [operation, setOperation] = useState<FileOperation>();
 const [operationPath, setOperationPath] = useState("");
 const [operationError, setOperationError] = useState<ChatFeedback>("");
 const [busy, setBusy] = useState(false);
 const [closeKey, setCloseKey] = useState<string>();
 const pageVisible = usePageVisible();
 const files = useQuery({ queryKey: ["chat-session-files", workspaceId, conversationId, scope], queryFn: () => listFiles(workspaceId, conversationId, scope), enabled: active && pageVisible && Boolean(workspaceId && conversationId), retry: false, refetchInterval: adaptivePollInterval({ baseMs: typeof pollInterval === "number" ? pollInterval : 15_000, maxMs: 60_000, when: () => active && pageVisible && pollInterval !== false }) });
 const fileError = sessionFileErrorState(files.error, t);
 const visibleFiles = useMemo(() => scope === "repositories" && selectedRepository ? (files.data?.files ?? []).filter((file) => file.path === selectedRepository || file.path.startsWith(`${selectedRepository}/`)) : files.data?.files ?? [], [files.data?.files, scope, selectedRepository]);
 const tree = useMemo(() => buildTree(visibleFiles), [visibleFiles]);
 const visibleScopes = projectId ? scopes(t) : scopes(t).filter((item) => item.value !== "project");
 const rootLabel = scopes(t).find((item) => item.value === scope)!;
 const refreshFiles = (changedScope = scope) => client.invalidateQueries({ queryKey: ["chat-session-files", workspaceId, conversationId, changedScope] });
 const edit = (value: Omit<SessionFileIntent, "workspaceId" | "conversationId">) => readOnlyRef.current
  ? Promise.reject(new LocalizedError("chat.sessionFilesPanel.readOnlyPreview"))
  : fileCommands.commands.execute({ workspaceId, conversationId, ...value });
 const openFile = async (file: ConversationFile, fileScope = scope) => {
  setRepositoryView("files"); setTarget(file); setCompactTree(false); setDiff(false); setMarkdownView("source"); setNotice("");
  const key = documentKey(fileScope, file.path);
  const request = {};
  openRequest.current = request;
  opening.current.set(key, request);
  const cached = state.documents.find((doc) => doc.key === key);
  if (cached) {
   setLoading(""); state.update((s) => ({ ...s, active: key }));
   if (readOnlyRef.current) await checkDisk(cached);
   return;
  }
  setLoading(key);
  try {
   const chunk = await readFile(workspaceId, conversationId, fileScope, file.path, 0, 256 << 10);
   const text = chunk.file.text ? chunk.eof ? decodeText(chunk.contentBase64) : new TextDecoder().decode(decodeBase64(chunk.contentBase64)) : "";
   if (opening.current.get(key) !== request) return;
   const isImage = !chunk.file.text && isPreviewableImagePath(chunk.file.path, chunk.file.mediaType);
   const doc: EditorDocument = { instance: {}, key, scope: fileScope, file: chunk.file, text, base: text, revision: chunk.revision, editable: chunk.file.text && chunk.eof && Boolean(chunk.revision), initialChunk: isImage ? chunk : undefined };
   state.update((s) => ({ documents: s.documents.some((item) => item.key === key) ? s.documents : [...s.documents, doc], active: openRequest.current === request ? key : s.active }));
  } catch { if (openRequest.current === request) setNotice({ render: (currentT) => currentT("chat.sessionFilesPanel.unableToReadFilePleaseTryAgain") }); } finally { if (openRequest.current === request) setLoading(""); }
 };
 // 每次读取绑定文档实例和读取序号；晚到结果不能覆盖重新打开的文件或更新的核对。
 const checkDisk = async (doc: EditorDocument) => {
  const readToken = {};
  state.patch(doc.key, (latest) => latest.instance === doc.instance && latest.revision === doc.revision ? { ...latest, readToken } : latest);
  const patch = (fn: (latest: EditorDocument) => EditorDocument) => state.patch(doc.key, (latest) =>
   latest.instance === doc.instance && latest.revision === doc.revision && latest.readToken === readToken && !latest.saving ? fn(latest) : latest);
  try {
   const chunk = await readFile(workspaceId, conversationId, doc.scope, doc.file.path, 0, 256 << 10);
   if (!doc.file.text && !chunk.file.text && isPreviewableImagePath(doc.file.path, doc.file.mediaType) && isPreviewableImagePath(chunk.file.path, chunk.file.mediaType)) {
    patch((latest) => chunk.revision === latest.revision && !latest.diskUnavailable ? latest : { ...latest, base: "", text: "", revision: chunk.revision, file: chunk.file, initialChunk: chunk, editable: false, diskUnavailable: false, remote: undefined, error: undefined });
    return;
   }
   if (!chunk.eof || !chunk.file.text || (!chunk.revision && !readOnlyRef.current)) {
    patch((latest) => ({ ...latest, diskUnavailable: true, remote: undefined, error: t("chat.sessionFilesPanel.theDiskFileTypeOrSizeHas") })); return;
   }
   const text = decodeText(chunk.contentBase64);
   patch((latest) => {
    if (chunk.revision === latest.revision && text === latest.base && !latest.diskUnavailable) return latest;
    if ((!readOnlyRef.current && latest.diskUnavailable) || latest.text !== latest.base && latest.text !== text) return { ...latest, diskUnavailable: !chunk.revision, remote: chunk.revision ? { text, revision: chunk.revision } : undefined, error: t("chat.sessionFilesPanel.theDiskFileHasChangedPleaseCompare") };
    return { ...latest, base: text, text, revision: chunk.revision, file: chunk.file, editable: chunk.file.text && chunk.eof && Boolean(chunk.revision), diskUnavailable: false, remote: undefined, error: undefined };
   });
  } catch { patch((latest) => ({ ...latest, diskUnavailable: true, remote: undefined, error: t("chat.sessionFilesPanel.theDiskFileCannotBeRefreshedAnd") })); }
 };
 useEffect(() => {
  if (pollInterval === false || !active || !pageVisible || !current?.file.text || (!readOnly && !current.editable)) return;
  const timer = window.setInterval(() => { const doc = currentRef.current; if (doc && !doc.saving) void checkDisk(doc); }, pollInterval);
  return () => window.clearInterval(timer);
 }, [active, pageVisible, pollInterval, current?.key, current?.editable, current?.file.text, readOnly, readFile]);
 useEffect(() => { setDiff(false); setMarkdownView("source"); }, [current?.key]);
 useEffect(() => {
  if (!revealReference || revealReference.workspaceId !== workspaceId || revealReference.conversationId !== conversationId) return;
  const file = files.data?.files.find((item) => item.path === revealReference.path);
  void openFile(file ?? { path: revealReference.path, name: revealReference.path.split("/").pop()!, kind: "file", size: 0, modifiedAt: "", text: true }, revealReference.scope);
 }, [revealReference?.nonce]);
 const save = async (doc: EditorDocument) => {
  if (readOnlyRef.current || doc.saving || !doc.editable || doc.remote || doc.diskUnavailable || doc.text === doc.base) return;
  if (new TextEncoder().encode(doc.text).length > 256 << 10) { state.patch(doc.key, (d) => ({ ...d, error: t("chat.sessionFilesPanel.theTextExceedsThe256KBEditing") })); return; }
  state.patch(doc.key, (d) => ({ ...d, saving: true, error: undefined }));
  try {
   const result = await edit({ action: "write", scope: doc.scope, path: doc.file.path, revision: doc.revision, contentBase64: encodeText(doc.text) });
   state.patch(doc.key, (latest) => latest.instance !== doc.instance ? latest : { ...latest, base: doc.text, revision: result.revision, saving: false, remote: undefined });
   void refreshFiles(doc.scope);
  } catch {
   state.patch(doc.key, (d) => d.instance !== doc.instance ? d : { ...d, saving: false, error: t("chat.sessionFilesPanel.savingFailedTheLocalDraftHasBeen") });
   await checkDisk(doc);
  }
 };
 const reference = (doc: EditorDocument, selected?: CodeSelection) => {
  const content = selected?.text ?? doc.text;
  if (!doc.file.text || new TextEncoder().encode(content).length > 24 << 10) { setNotice({ render: (currentT) => currentT("chat.sessionFilesPanel.quotesCanBeUpTo24KB") }); return; }
  onReference?.({ workspaceId, conversationId, scope: doc.scope, path: doc.file.path, content, startLine: selected?.startLine, endLine: selected?.endLine, revision: doc.revision, unsaved: doc.text !== doc.base });
 };
 const removeTab = (key: string) => {
  restoreTabFocus.current = true;
  state.update((s) => {
   const index = s.documents.findIndex((doc) => doc.key === key);
   if (index < 0) return s;
   const documents = s.documents.filter((doc) => doc.key !== key);
   const neighbor = s.documents[index + 1]?.key ?? s.documents[index - 1]?.key ?? "";
   return { documents, active: s.active === key ? neighbor : s.active };
  });
  setCloseKey(undefined);
 };
 const closeTab = async (doc: EditorDocument) => {
  if (doc.saving) return;
  if ((doc.text !== doc.base || state.documents.length === 1) && document.fullscreenElement === editorPaneRef.current) await document.exitFullscreen();
  if (doc.text !== doc.base) setCloseKey(doc.key);
  else removeTab(doc.key);
 };
 const startOperation = (action: FileOperation["action"], file = target) => {
  if (readOnlyRef.current) return;
  setOperation({ action, file, scope }); setOperationError("");
  setOperationPath(action === "rename" ? file?.path ?? "" : file?.kind === "directory" ? `${file.path}/` : "");
 };
 const submitOperation = async () => {
  if (readOnlyRef.current || !operation || busy) return;
  const source = operation.file;
  const descendants = source ? state.documents.filter((doc) => doc.scope === operation.scope && (doc.file.path === source.path || doc.file.path.startsWith(`${source.path}/`))) : [];
  if ((operation.action === "rename" || operation.action === "delete") && descendants.some((doc) => doc.text !== doc.base || doc.saving)) { setOperationError({ render: (currentT) => currentT("chat.sessionFilesPanel.thereAreUnsavedContentsInThisFile") }); return; }
  setBusy(true);setOperationError("");
  try {
   let revision = source?.revision;
   if (source?.kind === "file" && ["rename", "delete"].includes(operation.action)) {
    const chunk = await readFile(workspaceId, conversationId, operation.scope, source.path, 0, 256 << 10);
    if (!chunk.eof || !chunk.revision) throw new LocalizedError("chat.sessionFilesPanel.pleaseUseTheFileToolInThe");
    revision = chunk.revision;
   }
   const result = await edit({ action: operation.action, scope: operation.scope, path: ["rename", "delete"].includes(operation.action) ? source!.path : operationPath.trim(), destination: operation.action === "rename" ? operationPath.trim() : undefined, revision, contentBase64: operation.action === "create" ? "" : undefined });
   if (operation.action === "rename" || operation.action === "delete") {
    state.update((s) => {
     const documents = s.documents.flatMap((doc) => {
      if (!descendants.some((item) => item.instance === doc.instance)) return [doc];
      if (doc.text === doc.base && !doc.saving) return [];
      return [{ ...doc, diskUnavailable: true, remote: undefined, error: t("chat.sessionFilesPanel.theDiskFileCannotBeRefreshedAnd") }];
     });
     return { documents, active: documents.some((doc) => doc.key === s.active) ? s.active : documents.at(-1)?.key ?? "" };
    });
   }
   await refreshFiles(operation.scope); setTarget(undefined);setOperation(undefined);
   if (operation.action === "create") await openFile({ path: result.path, name: result.path.split("/").pop()!, kind: "file", size: 0, modifiedAt: "", text: true }, operation.scope);
  } catch (error) { setOperationError({ render: (currentT) => formatTranslatedError(currentT, error, "chat.sessionFilesPanel.operationFailedTheFileMayHaveChanged") }); } finally { setBusy(false); }
 };
 const refreshUploadedFile = async (fileScope: "inputs" | "artifacts", path: string) => {
  await refreshFiles(fileScope);
  const key = documentKey(fileScope, path);
  const original = state.documents.find((doc) => doc.key === key);
  if (!original) return;
  const readToken = {};
  state.patch(key, (doc) => doc.instance === original.instance ? { ...doc, readToken } : doc);
  try {
   const chunk = await readFile(workspaceId, conversationId, fileScope, path, 0, 256 << 10);
   const text = chunk.file.text ? chunk.eof ? decodeText(chunk.contentBase64) : new TextDecoder().decode(decodeBase64(chunk.contentBase64)) : "";
   const isImage = !chunk.file.text && isPreviewableImagePath(chunk.file.path, chunk.file.mediaType);
   state.patch(key, (doc) => doc.instance !== original.instance || doc.readToken !== readToken || doc.revision !== original.revision || doc.saving || doc.text !== doc.base ? doc : { ...doc, file: chunk.file, text, base: text, revision: chunk.revision, initialChunk: isImage ? chunk : undefined, editable: chunk.file.text && chunk.eof && Boolean(chunk.revision), remote: undefined, error: undefined });
  } catch { setNotice({ render: (currentT) => currentT("chat.sessionFilesPanel.theDataHasBeenUploadedButThe") }); }
 };
 const downloadFile = async (fileScope: ConversationFileScope, file: Pick<ConversationFile, "path" | "name">) => {
  try {
   const parts: BlobPart[] = []; let offset = 0; let eof = false;
   while (!eof) { const chunk = await readFile(workspaceId, conversationId, fileScope, file.path, offset, 256 << 10); parts.push(decodeBase64(chunk.contentBase64)); if (!chunk.eof && chunk.nextOffset <= offset) throw new Error("invalid offset"); offset = chunk.nextOffset; eof = chunk.eof; if (offset > 64 << 20) throw new Error("too large"); }
   const href = URL.createObjectURL(new Blob(parts));const link = document.createElement("a");link.href = href;link.download = file.name;link.click();URL.revokeObjectURL(href);
  } catch { setNotice({ render: (currentT) => currentT("chat.sessionFilesPanel.fileDownloadFailedPleaseTryAgainLater") }); }
 };
 const download = (doc: EditorDocument) => downloadFile(doc.scope, doc.file);
 const toggle = (path: string) => setCollapsed((value) => { const next = new Set(value); if (next.has(path)) next.delete(path); else next.add(path); return next; });
 const closeClone = () => { setCloneOpen(false); setCloneRetry(undefined); };
 const uploadScope = scope === "inputs" || scope === "artifacts" ? scope : undefined;

 const repositoryNavigation = <Tabs value={repositoryView} onValueChange={setRepositoryView} className="shrink-0">
  <TabsList variant="workspace" className="h-9 min-h-9 gap-1" aria-label={t("chat.sessionFilesPanel.codeViewingMethod")}>
   <TabsTrigger variant="workspace" className="min-h-9 px-1.5" value="files" aria-label={t("chat.sessionFilesPanel.fileBrowsing")}>{t("chat.sessionFilesPanel.filesView")}</TabsTrigger>
   <TabsTrigger variant="workspace" className="min-h-9 px-1.5" value="changes" aria-label={t("chat.sessionFilesPanel.repositoryChanges")}>{t("chat.sessionFilesPanel.changesView")}</TabsTrigger>
  </TabsList>
  <TabsContent value="files" className="sr-only">{t(readOnly ? "chat.sessionFilesPanel.browseReadOnlySessionCodeFiles" : "chat.sessionFilesPanel.browseAndEditSessionCodeFiles")}</TabsContent>
  <TabsContent value="changes" className="sr-only">{t("chat.sessionFilesPanel.reviewGitChangesByRepository")}</TabsContent>
 </Tabs>;
 const treeToggle = scope === "repositories" && repositoryView === "changes" ? null : <Button variant="ghost" size="icon"  title={treeVisible ? t("chat.sessionFilesPanel.collapseFileTree") : t("chat.sessionFilesPanel.expandFileTree")} aria-label={treeVisible ? t("chat.sessionFilesPanel.collapseFileTree") : t("chat.sessionFilesPanel.expandFileTree")} onClick={() => { setTreeVisible((value) => !value);if (embedded) setCompactTree(true); }}><PanelLeftClose size={14} /></Button>;
 const fileTree = (controls?: { selectFile: () => void; selectFolder: () => void; selecting: boolean }) => <div className={cn("flex h-full min-h-0 min-w-0 flex-col", embedded ? "bg-surface-subtle" : "border-r border-border")} data-slot="explorer-sidebar">
  <TooltipProvider><div className="@container/workspace-tabs flex min-h-12 shrink-0 items-center gap-0.5 px-2 [&_[data-size=icon]]:size-7 [&_[data-size=icon]]:min-h-7 [&_[data-size=icon]]:p-0" data-slot="explorer-toolbar">
   {embedded && (scope === "repositories" ? repositoryNavigation : <span className="min-w-0 flex-1 px-1 text-xs font-medium text-muted-foreground">{rootLabel.label}</span>)}
   <span className="flex-1" />
   {!readOnly && <>{uploadScope && controls ? <SessionFileAddMenu disabled={!active || controls.selecting} showUpload={!toolbarActions} onUploadFile={controls.selectFile} onUploadFolder={controls.selectFolder} onCreateFile={() => startOperation("create")} onCreateFolder={() => startOperation("mkdir")} /> : <><SessionFileActionButton label={t("chat.sessionFilesPanel.createNewFile")} onClick={() => startOperation("create")}><FilePlus size={14} /></SessionFileActionButton><SessionFileActionButton label={t("chat.sessionFilesPanel.createNewFolder")} onClick={() => startOperation("mkdir")}><FolderPlus size={14} /></SessionFileActionButton></>}
   </>}
   <SessionFileActionButton label={t("chat.sessionFilesPanel.refreshSessionFile")} onClick={() => { void files.refetch();if (current) void checkDisk(current); }}><RefreshCw size={14} /></SessionFileActionButton>
   {embedded && treeVisible && treeToggle}
  </div></TooltipProvider>
  {embedded && (toolbarActions || onClose) && <div className="flex min-w-0 items-center gap-2 px-3 pb-2">{toolbarActions}{closeAction}</div>}
  <div className="relative px-3 pb-3 pt-1"><Search className="pointer-events-none absolute top-3.5 left-5 text-muted-foreground" size={14} /><Input className="h-8 min-h-8 rounded-md border-transparent bg-background/70 pl-7 text-xs shadow-none focus-visible:border-border" aria-label={t("chat.sessionFilesPanel.findByFileName")} placeholder={t("chat.sessionFilesPanel.findFile")} value={filter} onChange={(event) => setFilter(event.target.value)} /></div>
  <div className="min-h-0 flex-1 overflow-auto px-1 pb-2">
   {scope === "repositories" && !projectId && !disableCloneJobs && <SessionRepositoryCloneJobs workspaceId={workspaceId} conversationId={conversationId} list={access?.cloneJobs} onRetryClone={readOnly ? undefined : input => { setCloneRetry(input); setCloneOpen(true); }} />}
   {files.isPending ? <FileState title={t("chat.sessionFilesPanel.synchronizingDirectory")} /> : files.isError ? <FileState title={fileError.title} description={fileError.description} action={t("chat.sessionFilesPanel.retry")} onAction={() => void files.refetch()} secondaryAction={fileError.environmentRelated && onOpenEnvironment ? t("chat.sessionFilesPanel.viewDevelopmentMachine") : undefined} onSecondaryAction={onOpenEnvironment} /> : tree.length === 0 ? <FileState title={scope === "repositories" && selectedRepository ? t("chat.sessionFilesPanel.theSelectedRepositoryIsEmpty") : t("chat.sessionFilesPanel.directoryIsEmpty", { value1: rootLabel.label })} description={scope === "inputs" || scope === "artifacts" ? readOnly ? undefined : t("chat.sessionFilesPanel.addFilesFromMenuOrDrop", { value1: rootLabel.label }) : scope === "repositories" ? t(readOnly ? "chat.sessionFilesPanel.noRepositoryFilesToPreview" : "chat.sessionFilesPanel.pleaseSelectOrCloneTheRepositoryFrom") : t("chat.sessionFilesPanel.filesGeneratedByTheAgentWillBe")} /> : filter ? <div aria-label={t("chat.sessionFilesPanel.fileSearchResults")}>{visibleFiles.filter((file) => file.kind === "file" && file.path.toLowerCase().includes(filter.toLowerCase())).map((file) => <FileContextMenu key={file.path} name={file.name} onTarget={() => setTarget(file)} onDownload={() => void downloadFile(scope, file)} onOperation={readOnly ? undefined : (action) => startOperation(action, file)}><Button variant="ghost" className="w-full justify-start" onClick={() => void openFile(file)}><FileTypeIcon path={file.path} /><span className="min-w-0 truncate">{file.path}</span></Button></FileContextMenu>)}</div> : <div role="tree" onKeyDown={navigateFileTree} aria-label={t("chat.sessionFilesPanel.fileTree", { value1: rootLabel.label })}>{tree.map((node) => <TreeRow key={node.file.path} node={node} depth={0} onTarget={setTarget} onDownload={(file) => void downloadFile(scope, file)} onOperation={readOnly ? undefined : (action, file) => startOperation(action, file)} collapsed={collapsed} selectedPath={target?.path} onToggle={(path) => { setTarget(visibleFiles.find((file) => file.path === path));toggle(path); }} onSelect={(file) => void openFile(file)} />)}</div>}
  </div>
 </div>;
 const editorPane = <Tabs ref={editorPaneRef} data-slot="session-file-editor" value={state.active} onValueChange={(key) => { state.update((s) => ({ ...s, active: key }));setCompactTree(false); }} className="@container/editor flex h-full min-h-0 min-w-0 flex-col bg-surface-raised [&:fullscreen]:h-dvh [&:fullscreen]:w-screen">
  {state.documents.length > 0 && <div className="flex min-h-11 min-w-0 shrink-0 items-center gap-1 bg-surface-subtle/50 px-2" data-slot="explorer-editor-toolbar">
   <Button variant="ghost" size="icon" className={cn(treeVisible && "@2xl/workbench:hidden", fullscreen && "hidden")} aria-label={t("chat.sessionFilesPanel.expandFileTree")} title={t("chat.sessionFilesPanel.expandFileTree")} onClick={() => {setTreeVisible(true);setCompactTree(true);}}><FolderTree size={14} /></Button>
   <TooltipProvider delayDuration={250}><TabsList variant="workspace" className="h-11 min-h-11 min-w-0 flex-1 justify-start gap-0 overflow-x-auto" aria-label={t("chat.sessionFilesPanel.openFiles")}>{state.documents.map((doc) => <div key={doc.key} className="group/file-tab relative flex shrink-0 items-stretch" data-slot="file-tab">
    <TabsTrigger value={doc.key} variant="workspace" className="max-w-48 px-2 pr-8" title={doc.file.path}><FileTypeIcon path={doc.file.path} /><span className="truncate">{doc.file.name}{doc.text !== doc.base ? " ●" : ""}</span></TabsTrigger>
    <Tooltip><TooltipTrigger asChild><Button type="button" variant="ghost" size="icon" tabIndex={state.active === doc.key ? 0 : -1} aria-label={t("chat.sessionFilesPanel.closeFile", {value1: doc.file.name})} title={doc.file.path} disabled={doc.saving} className={cn("absolute top-1/2 right-1 size-6 min-h-6 -translate-y-1/2 p-0 opacity-0 group-hover/file-tab:opacity-100 group-focus-within/file-tab:opacity-100 focus-visible:opacity-100", state.active === doc.key && "opacity-100")} onClick={(event) => {event.stopPropagation();void closeTab(doc);}}><X size={13} /></Button></TooltipTrigger><TooltipContent>{t("chat.sessionFilesPanel.closeFile", {value1: doc.file.path})}</TooltipContent></Tooltip>
   </div>)}</TabsList></TooltipProvider>
   {current && <><TooltipProvider>{!readOnly && <SessionFileActionButton label={current.saving ? t("chat.sessionFilesPanel.saving") : t("chat.sessionFilesPanel.save")} disabledReason={!current.editable || current.saving || Boolean(current.remote) || current.diskUnavailable || current.text === current.base ? t("chat.sessionFilesPanel.noChangesToSave") : undefined} onClick={() => void save(current)}><Save size={14} /></SessionFileActionButton>}<SessionFileActionButton label={t("chat.sessionFilesPanel.downloadCurrentFile")} onClick={() => void download(current)}><Download size={14} /></SessionFileActionButton>{onPreviewFile && /\.html?$/i.test(current.file.path) && <SessionFileActionButton label={t("catalog.projectIdeWorkspace.previewHtmlFile")} hint={current.text !== current.base ? t("catalog.projectIdeWorkspace.htmlPreviewSavedVersion") : undefined} onClick={() => onPreviewFile(current.scope, current.file.path)}><MonitorPlay size={14} /></SessionFileActionButton>}</TooltipProvider>
    <DropdownMenu><DropdownMenuTrigger asChild><Button ref={fullscreenTriggerRef} variant="ghost" size="icon" aria-label={t("chat.sessionFilesPanel.fileActions")} title={t("chat.sessionFilesPanel.fileActions")}><MoreHorizontal size={15} /></Button></DropdownMenuTrigger><DropdownMenuContent align="end" container={fullscreen ? editorPaneRef.current : undefined}>
     <DropdownMenuItem disabled={!current.file.text} onSelect={() => setDiff(value => !value)}><GitCompare size={14} />{diff ? t("chat.sessionFilesPanel.continueEditing") : t("chat.sessionFilesPanel.draftChanges")}</DropdownMenuItem>
     <DropdownMenuItem disabled={view === "preview" || !current.file.text} onSelect={() => setMinimap(value => !value)}><MapIcon size={14} />{t(minimap ? "chat.sessionFilesPanel.hideMinimap" : "chat.sessionFilesPanel.showMinimap")}</DropdownMenuItem>
     <DropdownMenuItem onSelect={() => void toggleFullscreen()}>{fullscreen ? <Minimize size={14} /> : <Maximize size={14} />}{t(fullscreen ? "chat.sessionFilesPanel.exitFullScreen" : "chat.sessionFilesPanel.fullScreenEditor")}</DropdownMenuItem>
     <DropdownMenuItem onSelect={() => void download(current)}><Download size={14} />{t("chat.sessionFilesPanel.downloadCurrentFile")}</DropdownMenuItem>
    </DropdownMenuContent></DropdownMenu></>}
  </div>}
  <TabsContent value={state.active} className="flex min-h-0 flex-1 flex-col data-[state=inactive]:hidden">{current ? <>
   {current.error && <div role="alert" className="shrink-0 bg-warning-soft px-3 py-2 text-xs text-warning">{current.error}{current.remote && <div className="mt-2 flex flex-wrap gap-2"><Button variant="outline" size="sm" onClick={() => setDiff(true)}>{t("chat.sessionFilesPanel.compareDiskToDraft")}</Button><Button variant="outline" size="sm" onClick={() => { state.patch(current.key, (doc) => ({ ...doc, base: doc.remote!.text, revision: doc.remote!.revision, remote: undefined, diskUnavailable: false, error: undefined }));setDiff(false); }}>{t("chat.sessionFilesPanel.keepTheDraftAndUseTheNew")}</Button></div>}</div>}
   {!current.editable && current.file.text && <p className="m-0 shrink-0 px-3 py-2 text-xs text-muted-foreground">{t(readOnly ? "chat.sessionFilesPanel.readOnlyPreview" : "chat.sessionFilesPanel.currentlyAReadOnlyPreviewEditingSupports")}</p>}
   <Tabs value={view} onValueChange={setMarkdownView} className="flex min-h-0 flex-1 flex-col">
    {markdown && !diff && <div className="flex min-h-9 shrink-0 items-center px-3"><TabsList variant="workspace" className="h-9 min-h-9 gap-3" aria-label={t("chat.sessionFilesPanel.markdownDisplayMode")}><TabsTrigger variant="workspace" value="source">{t("chat.sessionFilesPanel.sourceCode")}</TabsTrigger><TabsTrigger variant="workspace" value="preview">{t("chat.sessionFilesPanel.preview")}</TabsTrigger><TabsTrigger variant="workspace" value="split">{t("chat.sessionFilesPanel.splitScreen")}</TabsTrigger></TabsList></div>}
    <TabsContent value={view} className={cn("grid min-h-0 min-w-0 flex-1 overflow-hidden data-[state=inactive]:hidden", view === "split" ? "grid-rows-2 @min-[800px]/editor:grid-cols-2 @min-[800px]/editor:grid-rows-1" : "grid-rows-1")}>
     <div className={cn("flex h-full min-h-64 min-w-0 flex-1 flex-col overflow-hidden", view === "preview" && "hidden")}>{current.file.text ? <Suspense fallback={<FileState title={t("chat.sessionFilesPanel.loadingEditor")} />}><CodeEditor minimap={minimap} key={current.key} path={`${workspaceId}/${conversationId}/${current.key}`} value={current.text} original={diff ? current.remote?.text ?? current.base : undefined} readOnly={!current.editable || Boolean(current.saving)} onChange={(text) => { if (!readOnlyRef.current) state.patch(current.key, (doc) => ({ ...doc, text })); }} onSave={() => void save(currentRef.current!)} referencePath={current.key} onError={setNotice} onAsk={onReference ? (selected) => reference(currentRef.current!, selected) : undefined} reveal={revealReference?.path === current.file.path && revealReference.startLine ? { startLine: revealReference.startLine, endLine: revealReference.endLine!, nonce: revealReference.nonce } : undefined} /></Suspense> : isPreviewableImagePath(current.file.path, current.file.mediaType) ? <SessionImagePanelViewer key={`${current.key}:${current.revision ?? ""}`} workspaceId={workspaceId} conversationId={conversationId} scope={current.scope} path={current.file.path} mediaType={current.file.mediaType} revision={current.revision} initialChunk={current.initialChunk} readFile={readFile} onDownload={() => void download(current)} /> : <FileState title={t("chat.sessionFilesPanel.thisFileDoesNotSupportTextPreview")} description={t("chat.sessionFilesPanel.itCanBeDownloadedAndOpenedUsing")} action={t("chat.sessionFilesPanel.downloadCurrentFile")} onAction={() => void download(current)} />}</div>
     {markdown && view !== "source" && <article aria-label={t("chat.sessionFilesPanel.markdownPreview")} className={cn("min-h-0 min-w-0 overflow-auto break-words p-4 text-sm leading-7 [overflow-wrap:anywhere]", view === "split" && "border-t border-border @min-[800px]/editor:border-t-0 @min-[800px]/editor:border-l")}><Suspense fallback={<FileState title={t("chat.sessionFilesPanel.loadingPreview")} />}><ResultMarkdown content={current.text} /></Suspense></article>}
    </TabsContent>
   </Tabs>
   <footer className="flex h-7 shrink-0 items-center justify-between gap-2 bg-surface-subtle/50 px-3 text-2xs text-muted-foreground"><span>{current.text !== current.base ? t("chat.sessionFilesPanel.notSaved") : t("chat.sessionFilesPanel.synced")}{!readOnly && " · Cmd/Ctrl+S"}</span></footer>
  </> : <>{!treeVisible && <div className="px-2 pt-2">{treeToggle}</div>}<FileState title={loading ? t("chat.sessionFilesPanel.loadingFile") : t(readOnly ? "chat.sessionFilesPanel.openFileToPreview" : "chat.sessionFilesPanel.openTheFileAndStartEditing")} description={t(readOnly ? "chat.sessionFilesPanel.selectFileToPreview" : "chat.sessionFilesPanel.selectAFileFromTheTreeSelect")} /></>}</TabsContent>
 </Tabs>;
 const closeAction = onClose && <Button variant="ghost" size="icon" aria-label={projectId ? t("chat.sessionFilesPanel.closeProjectFile") : t("chat.sessionFilesPanel.closeSessionFile")} onClick={onClose}><X size={14} /></Button>;
 return <section className={cn("@container/workbench flex h-full min-h-0 w-full min-w-0 flex-col bg-surface-raised", className)} aria-label={t("chat.sessionFilesPanel.sessionFile")}>
  {!embedded && <header className="flex min-w-0 shrink-0 items-center gap-2 border-b border-border px-3 py-2"><FolderTree size={15} /><h2 className="min-w-0 flex-1 truncate text-sm font-semibold">{projectId ? t("chat.sessionFilesPanel.projectFiles") : t("chat.sessionFilesPanel.sessionFile")}</h2>{treeToggle}{closeAction}</header>}
  {!fixedScope && <Tabs value={scope} onValueChange={(value) => { setTarget(undefined);setFilter("");setCompactTree(true);setTreeVisible(true);onScopeChange?.(value as ConversationFileScope); }} className="min-w-0 shrink-0"><TabsList variant="underline" className="w-full justify-start gap-4 overflow-x-auto px-3" aria-label={projectId ? t("chat.sessionFilesPanel.projectFileDirectory") : t("chat.sessionFilesPanel.sessionFileDirectory")}>{visibleScopes.map((item) => <TabsTrigger key={item.value} value={item.value} variant="underline">{item.label}</TabsTrigger>)}</TabsList>{visibleScopes.map((item) => <TabsContent key={item.value} value={item.value} className="sr-only">{t("chat.sessionFilesPanel.directory", { value1: item.label })}</TabsContent>)}</Tabs>}

  {!embedded && <>{scope === "repositories" ? <Tabs value={repositoryView} onValueChange={setRepositoryView} className="min-w-0 shrink-0 border-b border-border"><div className={cn("flex min-w-0 items-center gap-2 px-3", embedded ? "py-1.5" : "py-2")}><TabsList aria-label={t("chat.sessionFilesPanel.codeViewingMethod")}><TabsTrigger value="files">{t("chat.sessionFilesPanel.fileBrowsing")}</TabsTrigger><TabsTrigger value="changes">{t("chat.sessionFilesPanel.repositoryChanges")}</TabsTrigger></TabsList><div className="ml-auto flex min-w-0 items-center gap-2">{toolbarActions}{embedded && <>{treeToggle}{closeAction}</>}</div></div><TabsContent value="files" className="sr-only">{t(readOnly ? "chat.sessionFilesPanel.browseReadOnlySessionCodeFiles" : "chat.sessionFilesPanel.browseAndEditSessionCodeFiles")}</TabsContent><TabsContent value="changes" className="sr-only">{t("chat.sessionFilesPanel.reviewGitChangesByRepository")}</TabsContent></Tabs> : (toolbarActions || onClose) && <div className="flex min-h-10 min-w-0 shrink-0 items-center gap-2 border-b border-border px-3 py-1.5"><div className="flex min-w-0 flex-1 items-center gap-2">{toolbarActions}</div>{embedded && <>{treeToggle}{closeAction}</>}</div>}</>}
  {scope === "repositories" && repositoryView === "changes" && <div className="flex min-h-0 min-w-0 flex-1 flex-col">{embedded && <div className="@container/workspace-tabs flex min-h-12 shrink-0 items-center bg-surface-subtle px-2">{repositoryNavigation}{toolbarActions}{closeAction}</div>}<div className="min-h-0 flex-1"><SessionRepositoryChanges workspaceId={workspaceId} conversationId={conversationId} selectedRepository={selectedRepository} onRepositoryChange={onRepositoryChange} access={access?.repository} pollInterval={pollInterval === false ? false : Math.max(pollInterval, 15_000)} /></div></div>}
  {notice && <div role="alert" className="flex shrink-0 items-center gap-2 bg-warning-soft px-3 py-2 text-xs"><span className="min-w-0 flex-1">{renderChatFeedback(t, notice)}</span><Button variant="ghost" size="icon" aria-label={t("chat.sessionFilesPanel.closeFilePrompt")} onClick={() => setNotice("")}><X size={12} /></Button></div>}
  {!readOnly && !fileCommands.connected && <p role="status" className="m-0 shrink-0 px-3 py-2 text-xs text-muted-foreground">{t("chat.sessionFilesPanel.editOffline")}</p>}
  {!readOnly && pendingFileCommand && <div role="status" className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border px-3 py-2 text-xs"><span className="min-w-0 flex-1">{t(fileCommands.pending?.reconciliation === "conflict" ? "chat.sessionFilesPanel.editConflict" : "chat.sessionFilesPanel.editPending")}</span>{fileCommands.pending?.reconciliation === "conflict" && <Button variant="outline" size="sm" onClick={() => void fileCommands.commands.adoptCurrent().catch(() => setNotice({ render: (currentT) => currentT("chat.sessionFilesPanel.savingFailedTheLocalDraftHasBeen") }))}>{t("chat.sessionFilesPanel.adoptCurrent")}</Button>}</div>}
  <div hidden={scope === "repositories" && repositoryView === "changes"} className={cn("min-h-0 flex-1 [&>[data-slot=resizable-split-pane]]:grid-cols-1 [&>[data-slot=resizable-split-pane]>[data-slot=split-pane-divider]]:before:bg-transparent", scope === "repositories" && repositoryView === "changes" && "hidden", treeVisible ? "@2xl/workbench:[&>[data-slot=resizable-split-pane]]:grid-cols-[minmax(0,var(--split-left))_calc(var(--spacing)*2.5)_minmax(0,1fr)] @2xl/workbench:[&>[data-slot=resizable-split-pane]>[data-slot=split-pane-divider]]:block @2xl/workbench:[&>[data-slot=resizable-split-pane]>[data-slot=split-pane-left]]:flex @2xl/workbench:[&>[data-slot=resizable-split-pane]>[data-slot=split-pane-right]]:flex" : "[&>[data-slot=resizable-split-pane]>[data-slot=split-pane-left]]:hidden [&>[data-slot=resizable-split-pane]>[data-slot=split-pane-right]]:flex", current && !compactTree && treeVisible && "@max-2xl/workbench:[&>[data-slot=resizable-split-pane]>[data-slot=split-pane-left]]:hidden @max-2xl/workbench:[&>[data-slot=resizable-split-pane]>[data-slot=split-pane-right]]:flex")}>
   <ResizableSplitPane storageKey="session-editor-tree-width" defaultLeftPercent={28} minLeftPixels={embedded ? 260 : 180} minRightPixels={300} minLeftPercent={18} maxLeftPercent={50} label={t("chat.sessionFilesPanel.adjustFileTreeAndEditorWidth")} left={uploadScope ? <SessionFileUpload access={access} scope={uploadScope} enabled={!readOnly && active} showToolbar={false} workspaceId={workspaceId} conversationId={conversationId} onUploaded={(path) => refreshUploadedFile(uploadScope, path)} hasDraft={(path) => state.documents.some((doc) => doc.scope === uploadScope && doc.file.path === path && (doc.saving || doc.text !== doc.base))}>{(controls) => fileTree(controls)}</SessionFileUpload> : fileTree()} right={editorPane} />
  </div>
  {!readOnly && !projectId && cloneOpen && <SessionRepositoryCloneDialog workspaceId={workspaceId} conversationId={conversationId} retryInput={cloneRetry} onClose={closeClone} onStarted={closeClone} />}
  {!readOnly && operation && <Dialog open title={{ create: t("chat.sessionFilesPanel.createNewFile"), mkdir: t("chat.sessionFilesPanel.createNewFolder"), rename: t("chat.sessionFilesPanel.rename"), delete: t("chat.sessionFilesPanel.deleteFiles") }[operation.action]} layer="nested" busy={busy} closeDisabled={busy} onClose={() => setOperation(undefined)} footer={<><Button variant="ghost" disabled={busy} onClick={() => setOperation(undefined)}>{t("chat.sessionFilesPanel.cancel")}</Button><Button disabled={busy || (operation.action !== "delete" && !operationPath.trim())} onClick={() => void submitOperation()}>{busy ? t("chat.sessionFilesPanel.processing") : t("chat.sessionFilesPanel.confirm")}</Button></>}>
   {operation.action === "delete" ? <p className="break-all text-sm">{t("chat.sessionFilesPanel.deleteTheDirectoryMustBeEmptyDeletion", { value1: (operation.file?.path) ?? ""})}</p> : <label className="block text-sm">{t("chat.sessionFilesPanel.pathRelativeTo", { value1: operation.scope })}<Input className="mt-2" value={operationPath} onChange={(event) => setOperationPath(event.target.value)} /></label>}{operationError && <p role="alert" className="mt-3 text-xs text-destructive">{renderChatFeedback(t, operationError)}</p>}
  </Dialog>}
  {closeKey && <Dialog open title={t("chat.sessionFilesPanel.theFileHasNotBeenSavedYet")} layer="nested" onClose={() => setCloseKey(undefined)} footer={<><Button variant="ghost" onClick={() => setCloseKey(undefined)}>{t("chat.sessionFilesPanel.continueEditing")}</Button><Button variant="destructive" onClick={() => removeTab(closeKey)}>{t("chat.sessionFilesPanel.discardChangesAndClose")}</Button></>}><p className="text-sm">{t("chat.sessionFilesPanel.closingDiscardsUnsavedModificationsToThisFile")}</p></Dialog>}
 </section>;
}
function TreeRow({ node, depth, collapsed, onToggle, onSelect, selectedPath, onTarget, onDownload, onOperation }: { node: TreeNode; depth: number; collapsed: Set<string>; selectedPath?: string; onToggle: (path: string) => void; onSelect: (file: ConversationFile) => void; onTarget?: (file: ConversationFile) => void; onDownload?: (file: ConversationFile) => void; onOperation?: (action: "rename" | "delete", file: ConversationFile) => void }) {
  const { t } = useI18n();
  const directory = node.file.kind === "directory";
  const closed = collapsed.has(node.file.path);
  const FolderIcon = closed ? Folder : FolderOpen;
  return <div role="treeitem" aria-selected={selectedPath === node.file.path} aria-level={depth + 1} aria-expanded={directory ? !closed : undefined}>
    <FileContextMenu name={node.file.name} onTarget={() => onTarget?.(node.file)} onDownload={!directory && onDownload ? () => onDownload(node.file) : undefined} onOperation={onOperation ? (action) => onOperation(action, node.file) : undefined}><Button className={cn("h-8 min-h-8 w-full justify-start gap-1.5 rounded-lg pr-2 text-left text-xs font-normal", treeIndent[Math.min(depth, treeIndent.length - 1)])} variant={selectedPath === node.file.path ? "secondary" : "ghost"} size="sm" type="button" aria-label={directory ? t("chat.sessionFilesPanel.folder", { value1: closed ? t("chat.sessionFilesPanel.expand") : t("chat.sessionFilesPanel.collapse"), value2: node.file.name }) : t("chat.sessionFilesPanel.openFile", { value1: node.file.name })} onClick={() => directory ? onToggle(node.file.path) : onSelect(node.file)}>{directory ? closed ? <ChevronRight size={13} /> : <ChevronDown size={13} /> : <span className="w-3.5" />}{directory ? <FolderIcon className="shrink-0 text-warning" size={14} /> : <FileTypeIcon path={node.file.path} />}<span className="min-w-0 flex-1 truncate">{node.file.name}</span>{!directory && <span className="ml-auto font-mono text-3xs text-muted-foreground">{formatBytes(node.file.size)}</span>}</Button></FileContextMenu>
    {directory && !closed && <div role="group">{node.children.map((child) => <TreeRow key={child.file.path} node={child} depth={depth + 1} onTarget={onTarget} onDownload={onDownload} onOperation={onOperation} collapsed={collapsed} onToggle={onToggle} onSelect={onSelect} selectedPath={selectedPath} />)}</div>}
  </div>;
}

function FileState({ title, description, action, onAction, secondaryAction, onSecondaryAction }: { title: string; description?: string; action?: string; onAction?: () => void; secondaryAction?: string; onSecondaryAction?: () => void }) {
  return <div className="flex min-h-44 flex-col items-center justify-center px-5 text-center"><Folder className="mb-3 text-muted-foreground" size={24} /><strong className="text-xs font-semibold">{title}</strong>{description && <p className="mt-1.5 max-w-64 text-2xs leading-5 text-muted-foreground">{description}</p>}{action && onAction && <div className="mt-3 flex flex-wrap justify-center gap-2"><Button variant="outline" size="sm" type="button" onClick={onAction}>{action}</Button>{secondaryAction && onSecondaryAction && <Button variant="ghost" size="sm" type="button" onClick={onSecondaryAction}>{secondaryAction}</Button>}</div>}</div>;
}

function sessionFileErrorState(error: unknown, t: Translator = fallbackTranslator) {
  const code = typeof error === "object" && error !== null && "code" in error ? String(error.code) : "";
  if (code === "chat.session_files_forbidden") return { title: t("chat.sessionFilesPanel.noAccessToSessionFile"), description: t("chat.sessionFilesPanel.theCurrentAccountOrWorkspacePermissionsDo"), environmentRelated: false };
  if (code === "chat.session_files_not_found") return { title: t("chat.sessionFilesPanel.sessionDirectoryDoesNotExist"), description: t("chat.sessionFilesPanel.thePersistentWorkingDirectoryForThisSession"), environmentRelated: false };
  if (code === "chat.session_files_not_supported") return { title: t("chat.sessionFilesPanel.thisSessionDoesNotProvideAFile"), description: t("chat.sessionFilesPanel.onlyTheAgentSessionWillBeBound"), environmentRelated: false };
  if (code === "chat.session_files_unavailable") return { title: t("chat.sessionFilesPanel.developmentMachineFileServiceIsUnavailable"), description: t("chat.sessionFilesPanel.theDevelopmentMachineMayStillBeBooting"), environmentRelated: true };
  return { title: t("chat.sessionFilesPanel.unableToLoadSessionFile"), description: t("chat.sessionFilesPanel.theFileServiceReturnsAnExceptionPlease"), environmentRelated: false };
}

function buildTree(files: ConversationFile[]): TreeNode[] {
  const roots: TreeNode[] = [];
  const nodes = new Map<string, TreeNode>();
  for (const file of [...files].sort((left, right) => left.path.localeCompare(right.path))) {
    const node = { file, children: [] as TreeNode[] };
    nodes.set(file.path, node);
    const parentPath = file.path.includes("/") ? file.path.slice(0, file.path.lastIndexOf("/")) : "";
    const parent = nodes.get(parentPath);
    if (parent) parent.children.push(node); else roots.push(node);
  }
  const sort = (items: TreeNode[]) => items.sort((left, right) => left.file.kind === right.file.kind ? left.file.name.localeCompare(right.file.name) : left.file.kind === "directory" ? -1 : 1).forEach((item) => sort(item.children));
  sort(roots);
  return roots;
}

function decodeBase64(value: string): Uint8Array<ArrayBuffer> {
  const binary = window.atob(value);
  const bytes = new Uint8Array(new ArrayBuffer(binary.length));
  for (let index = 0; index < binary.length; index += 1) bytes[index] = binary.charCodeAt(index);
  return bytes;
}

function formatBytes(value: number): string { if (value < 1024) return `${value} B`; if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KB`; return `${(value / 1024 / 1024).toFixed(1)} MB`; }

function navigateFileTree(event: KeyboardEvent<HTMLDivElement>) {
 const buttons = [...event.currentTarget.querySelectorAll<HTMLButtonElement>("[role=treeitem] > button")];
 const current = event.target as HTMLButtonElement; const index = buttons.indexOf(current);
 if (index < 0) return;
 const item = current.closest("[role=treeitem]");
 let next: HTMLButtonElement | undefined;
 if (event.key === "ArrowDown") next = buttons[index + 1];
 if (event.key === "ArrowUp") next = buttons[index - 1];
 if (event.key === "Home") next = buttons[0];
 if (event.key === "End") next = buttons.at(-1);
 if (event.key === "ArrowRight") { if (item?.getAttribute("aria-expanded") === "false") current.click(); else next = buttons[index + 1]; }
 if (event.key === "ArrowLeft") { if (item?.getAttribute("aria-expanded") === "true") current.click(); else next = item?.parentElement?.closest("[role=treeitem]")?.querySelector<HTMLButtonElement>(":scope > button") ?? undefined; }
 if (["ArrowDown", "ArrowUp", "ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) { event.preventDefault(); next?.focus(); }
}
