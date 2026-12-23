import { useI18n } from "./use-i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { useEffect, useRef, useState, type DragEvent, type ReactNode } from "react";
import { listChatSessionFiles, readChatSessionFile } from "../lib/http-api";
import type { SessionFilesAccess } from "./session-files-panel";
import { editSessionWorkspaceFile } from "../lib/session-file-commands";
import { runWithCloudSandboxWake } from "../lib/seamless-sandbox-send";
import {
  formatSessionUploadError,
  uploadSingleSessionFile,
  validateUploadFile,
} from "../lib/session-file-upload-utils";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { FilePicker } from "./ui/file-upload";
import { Progress } from "./ui/progress";
import { CircleCheck, CircleX, Clock3, LoaderCircle } from "lucide-react";

type Item = { file: File; path: string; status: "pending" | "uploading" | "done" | "error" | "conflict" | "skipped"; error?: string; revision?: string };

export interface SessionFileUploadDialogProps {
 access?: SessionFilesAccess;
 enabled?: boolean;
 scope?: "inputs" | "artifacts";
 workspaceId: string;
 conversationId: string;
 files: File[];
 onUploaded: (path: string) => Promise<unknown>;
 hasDraft: (path: string) => boolean;
 onClose: () => void;
}

export function SessionFileUploadDialog({ workspaceId, conversationId, files, onUploaded, hasDraft, onClose, access, enabled = true, scope = "inputs" }: SessionFileUploadDialogProps) {
  const { t } = useI18n();
 const writable = useRef(enabled); writable.current = enabled;
 useEffect(() => { writable.current = enabled; return () => { writable.current = false; }; }, [enabled]);
 const listFiles: typeof listChatSessionFiles = (ws, conv, fileScope, environment) =>
  access
    ? access.list(ws, conv, fileScope, environment)
    : runWithCloudSandboxWake(() => listChatSessionFiles(ws, conv, fileScope, environment), { workspaceId });
 const readFile: typeof readChatSessionFile = (ws, conv, fileScope, path, offset, limit) =>
  access
    ? access.read(ws, conv, fileScope, path, offset, limit)
    : runWithCloudSandboxWake(() => readChatSessionFile(ws, conv, fileScope, path, offset, limit), { workspaceId });
 const editFile: typeof editSessionWorkspaceFile = (intent) => {
  if (!writable.current) return Promise.reject(new LocalizedError("chat.sessionFilesPanel.readOnlyPreview"));
  return access
    ? access.commands.execute(intent)
    : runWithCloudSandboxWake(() => editSessionWorkspaceFile(intent), { workspaceId });
 };
 const [items, setItems] = useState<Item[]>(() => files.map((file) => ({ file, path: file.webkitRelativePath || file.name, status: "pending" })));
 const [busy, setBusy] = useState(() => files.length > 0);
 const lock = useRef(false);
 const started = useRef(false);
 const patch = (item: Item, value: Partial<Item>) => { Object.assign(item, value); setItems((all) => [...all]); };
 const run = async (batch: Item[], overwrite = false) => {
  if (!writable.current || lock.current) return;
  lock.current = true; setBusy(true);
  try {
   for (const item of batch) {
    if (!writable.current) break;
    const validationError = validateUploadFile(item.file, item.path, t);
    if (validationError) { patch(item, { status: "error", error: validationError }); continue; }
    patch(item, { status: "uploading", error: undefined });
    try {
     const outcome = await uploadSingleSessionFile({
      workspaceId,
      conversationId,
      scope,
      file: item.file,
      path: item.path,
      overwrite,
      revision: item.revision,
      hasDraft,
      listFiles,
      readFile,
      editFile,
      isCancelled: () => !writable.current,
     });
     if (outcome.status === "cancelled" || !writable.current) break;
     if (outcome.status === "conflict") {
      patch(item, { status: "conflict", revision: outcome.revision });
      continue;
     }
     patch(item, { status: "done" });
     await onUploaded(item.path);
    } catch (error) { if (writable.current) patch(item, { status: "error", error: formatSessionUploadError(error, t, scope) }); }
   }
  } finally { lock.current = false; setBusy(false); }
 };
 useEffect(() => { if (enabled && !started.current) { started.current = true; void run(items); } }, [enabled]);
 const completed = items.filter((item) => item.status === "done" || item.status === "skipped").length;
 return <Dialog open={enabled} title={t(scope === "artifacts" ? "chat.sessionFileUpload.uploadArtifact" : "chat.sessionFileUpload.uploadInformation")} layer="nested" busy={busy} closeDisabled={busy} onClose={onClose} footer={<Button disabled={busy} onClick={onClose}>{t("chat.sessionFileUpload.complete")}</Button>}>
  <p role="status" className="text-sm">{t("chat.sessionFileUpload.maximumSingleFileSize8MiB", { value1: busy ? t("chat.sessionFileUpload.uploading") : t("chat.sessionFileUpload.uploadResults"), value2: completed, value3: items.length })}</p>
  <Progress aria-label={t("chat.sessionFileUpload.uploadFileList")} max={items.length || 1} value={completed} />
  {items.length === 0 && <p className="text-sm">{t("chat.sessionFileUpload.pleaseUseUploadFolderToSelectA")}</p>}
  <ol className="max-h-80 space-y-3 overflow-auto" aria-label={t("chat.sessionFileUpload.uploadFileList")}>{items.map((item, index) => <li key={index} aria-current={item.status === "uploading" ? "step" : undefined} className="min-w-0 border-b border-border py-2 text-sm">
   <div className="flex items-center gap-2">{item.status === "done" || item.status === "skipped" ? <CircleCheck size={16} className="shrink-0 text-success" /> : item.status === "error" || item.status === "conflict" ? <CircleX size={16} className="shrink-0 text-destructive" /> : item.status === "pending" ? <Clock3 size={16} className="shrink-0 text-muted-foreground" /> : <LoaderCircle size={16} className="shrink-0 animate-spin motion-reduce:animate-none" />}<p className="min-w-0 break-all">{item.path}</p></div>
   {!(item.status === "error" && item.error) && <p className="text-xs text-muted-foreground">{{ pending: t("chat.sessionFileUpload.waitingForUpload"), uploading: t("chat.sessionFileUpload.uploading_c5624e"), done: t("chat.sessionFileUpload.uploaded"), error: t("chat.sessionFileUpload.uploadFailed"), conflict: t("chat.sessionFileUpload.aFileWithTheSameNameAlready"), skipped: t("chat.sessionFileUpload.skipped") }[item.status]}</p>}
   {item.error && <p role="alert" className="break-words text-xs text-destructive">{item.error}</p>}
   {item.status === "conflict" && <div className="mt-2 flex gap-2"><Button variant="outline" size="sm" disabled={busy} onClick={() => void run([item], true)}>{t("chat.sessionFileUpload.overwrite")}</Button><Button variant="ghost" size="sm" disabled={busy} onClick={() => patch(item, { status: "skipped" })}>{t("chat.sessionFileUpload.skip")}</Button></div>}
   {item.status === "error" && <Button variant="outline" size="sm" disabled={busy} onClick={() => void run([item])}>{t("chat.sessionFileUpload.retry")}</Button>}
  </li>)}</ol>
 </Dialog>;
}

export interface SessionFileUploadControls { selectFile: () => void; selectFolder: () => void; selecting: boolean }
export function SessionFileUpload({ workspaceId, conversationId, onUploaded, hasDraft, enabled = true, showToolbar = true, children, access, scope = "inputs" }: { access?: SessionFilesAccess; workspaceId: string; conversationId: string; enabled?: boolean; showToolbar?: boolean; scope?: "inputs" | "artifacts"; onUploaded: (path: string) => Promise<unknown>; hasDraft: (path: string) => boolean; children: ReactNode | ((controls: SessionFileUploadControls) => ReactNode) }) {
  const { t } = useI18n();
 const [selection, setSelection] = useState<{ files: File[]; scope: "inputs" | "artifacts" }>();
 const fileInput = useRef<HTMLInputElement>(null);
 const folderInput = useRef<HTMLInputElement>(null);
 const [dragging, setDragging] = useState(false);
 useEffect(() => { if (!enabled || selection?.scope !== scope) { setSelection(undefined); setDragging(false); } }, [enabled, scope]);
 const select = (selected: File[]) => { if (enabled && selected.length > 0) setSelection({ files: selected, scope }); };
 const drop = (event: DragEvent<HTMLDivElement>) => {
  event.preventDefault(); setDragging(false);
  if (!enabled || selection) return;
  if (Array.from(event.dataTransfer.items ?? []).some((item) => item.webkitGetAsEntry?.()?.isDirectory)) { setSelection({ files: [], scope }); return; }
  select(Array.from(event.dataTransfer.files));
 };
 return <div className="flex h-full min-h-0 min-w-0 flex-col" onDragOver={(event) => { if (enabled && !selection && event.dataTransfer.types.includes("Files")) { event.preventDefault(); setDragging(true); } }} onDragLeave={(event) => { if (!event.currentTarget.contains(event.relatedTarget as Node)) setDragging(false); }} onDrop={drop}>
  {enabled && <>{showToolbar && <div className="flex shrink-0 flex-wrap gap-2 border-b border-border p-2"><FilePicker disabled={Boolean(selection)} onFiles={select} inputRef={fileInput} /><FilePicker directory disabled={Boolean(selection)} onFiles={select} inputRef={folderInput} /></div>}{!showToolbar && <><FilePicker showTrigger={false} disabled={Boolean(selection)} onFiles={select} inputRef={fileInput} /><FilePicker showTrigger={false} directory disabled={Boolean(selection)} onFiles={select} inputRef={folderInput} /></>}</>}
  {dragging && <p role="status" className="m-0 bg-accent p-3 text-xs">{t(scope === "artifacts" ? "chat.sessionFileUpload.releaseAndUploadToArtifactDirectory" : "chat.sessionFileUpload.releaseAndUploadToDataDirectory")}</p>}
  <div className="min-h-0 flex-1">{typeof children === "function" ? children({ selectFile: () => fileInput.current?.click(), selectFolder: () => folderInput.current?.click(), selecting: Boolean(selection) }) : children}</div>
  {selection && selection.scope === scope && <SessionFileUploadDialog key={selection.scope} scope={selection.scope} enabled={enabled} access={access} workspaceId={workspaceId} conversationId={conversationId} files={selection.files} onUploaded={onUploaded} hasDraft={hasDraft} onClose={() => setSelection(undefined)} />}
 </div>;
}
