import { getMaterializedFileBytes } from "./clipboard-files";
import { retryOnSleepingCloudSandboxError } from "./cloud-sandbox-wake";
import { fallbackTranslator, type Translator } from "./i18n";
import { LocalizedError, formatTranslatedError } from "./i18n-errors";
import type { listChatSessionFiles, readChatSessionFile } from "./http-api";
import type { editSessionWorkspaceFile } from "./session-file-commands";

const MAX_SESSION_UPLOAD_BYTES = 8 * 1024 * 1024;

function formatUploadSize(bytes: number): string {
  return bytes < 1024
    ? `${bytes} B`
    : bytes < 1024 * 1024
      ? `${(bytes / 1024).toFixed(1)} KiB`
      : `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
}

function isValidUploadPath(path: string): boolean {
  return !path.startsWith("/") && path.split("/").every((part) => part && ![".", "..", ".git", ".fusion"].includes(part) && !/[\\\x00]/.test(part));
}

/** 在入队阶段立刻校验文件路径和单文件体积上限，非法文件无需等待唤醒。 */
export function validateUploadFile(
  file: File,
  path: string,
  t: Translator = fallbackTranslator,
): string | undefined {
  if (!isValidUploadPath(path)) {
    return t("chat.sessionFileUpload.filePathIsNotSupported");
  }
  if (file.size > MAX_SESSION_UPLOAD_BYTES) {
    return t("chat.sessionFileUpload.exceeded8MiBLimitPerFile", { size: formatUploadSize(file.size) });
  }
  return undefined;
}

export function formatSessionUploadError(
  error: unknown,
  t: Translator = fallbackTranslator,
  scope: "inputs" | "artifacts" = "inputs",
): string {
  const status = typeof error === "object" && error !== null && "status" in error && typeof error.status === "number" ? error.status : 0;
  if (status === 413) return t("chat.sessionFileUpload.requestTooLarge");
  const code = typeof error === "object" && error !== null && "code" in error ? String(error.code) : "";
  const messages: Record<string, string> = {
    "chat.session_files_forbidden": t("chat.sessionFileUpload.youDonTHavePermissionToUpload"),
    "chat.session_files_not_found": t("chat.sessionFileUpload.theSessionDirectoryOrTargetFileNo"),
    "chat.session_files_unavailable": t("chat.sessionFileUpload.theDevelopmentMachineFileServiceIsUnavailable"),
    "chat.sandbox_waking": t("chat.sandboxWaking.description"),
    "chat.sandbox_recovery_required": t("chat.sandboxWaking.recoveryDescription"),
    "chat.session_file_conflict": t("chat.sessionFileUpload.theFileHasChangedOrTheTarget"),
    "chat.session_files_not_supported": t(scope === "artifacts" ? "chat.sessionFileUpload.thisSessionDoesNotSupportArtifactUpload" : "chat.sessionFileUpload.thisSessionDoesNotSupportDataUpload"),
    "chat.session_files_failed": t("chat.sessionFileUpload.fileServiceProcessingFailedPleaseTryAgain"),
    "workspace.offline": t("chat.sessionFileUpload.networkOfflinePleaseTryAgain"),
    "workspace.read_only": t("chat.sessionFileUpload.workspaceReadOnlyPleaseTryAgain"),
    "workspace.unavailable": t("chat.sessionFileUpload.theDevelopmentMachineFileServiceIsUnavailable"),
    "workspace.file_command_pending": t("chat.sessionFileUpload.previousUploadStillPendingPleaseTryAgain"),
    "workspace.source_changed": t("chat.sessionFileUpload.theSessionDirectoryOrTargetFileNo"),
  };
  if (messages[code]) return messages[code];
  if (status === 502 || status === 503 || status === 504) {
    return t("chat.sessionFileUpload.gatewayUnavailable", { status });
  }
  return formatTranslatedError(t, error, "chat.sessionFileUpload.uploadFailedPleaseTryAgain");
}

function arrayBufferToBase64(buffer: ArrayBuffer): string {
  const bytes = new Uint8Array(buffer);
  let binary = "";
  const chunkSize = 0x8000;
  for (let offset = 0; offset < bytes.length; offset += chunkSize) {
    binary += String.fromCharCode(...bytes.subarray(offset, offset + chunkSize));
  }
  return btoa(binary);
}

async function readFileAsBase64(file: File): Promise<string> {
  const materialized = getMaterializedFileBytes(file);
  if (materialized) {
    try {
      const buffer = await materialized;
      if (buffer.byteLength > 0) return arrayBufferToBase64(buffer);
    } catch {
      /* 回退到常规 FileReader 读取，不掩盖后续错误 */
    }
  }
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(new LocalizedError("chat.sessionFileUpload.unableToReadLocalFile"));
    reader.onload = () => resolve(String(reader.result).split(",")[1] ?? "");
    reader.readAsDataURL(file);
  });
}

export type SingleSessionFileUploadOutcome =
  | { status: "done" }
  | { status: "conflict"; revision: string }
  | { status: "cancelled" };

export async function uploadSingleSessionFile({
  workspaceId,
  conversationId,
  scope,
  file,
  path,
  overwrite = false,
  revision,
  hasDraft,
  listFiles,
  readFile,
  editFile,
  isCancelled,
  autoWakeOnSleeping = false,
}: {
  workspaceId: string;
  conversationId: string;
  scope: "inputs" | "artifacts";
  file: File;
  path: string;
  overwrite?: boolean;
  revision?: string;
  hasDraft: (path: string) => boolean;
  listFiles: typeof listChatSessionFiles;
  readFile: typeof readChatSessionFile;
  editFile: typeof editSessionWorkspaceFile;
  isCancelled?: () => boolean;
  autoWakeOnSleeping?: boolean;
}): Promise<SingleSessionFileUploadOutcome> {
  const callReadStep = <T,>(run: () => Promise<T>): Promise<T> =>
    autoWakeOnSleeping ? retryOnSleepingCloudSandboxError(run) : run();

  if (isCancelled?.()) return { status: "cancelled" };
  const listing = await callReadStep(() => listFiles(workspaceId, conversationId, scope));
  if (isCancelled?.()) return { status: "cancelled" };

  const existing = listing.files.find((entry) => entry.path === path);
  if (existing && !overwrite) {
    if (existing.kind !== "file") {
      throw new LocalizedError("chat.sessionFileUpload.theTargetPathIsAFolderPlease");
    }
    const chunk = await callReadStep(() => readFile(workspaceId, conversationId, scope, path, 0, 1));
    if (isCancelled?.()) return { status: "cancelled" };
    if (!chunk.revision) {
      throw new LocalizedError("chat.sessionFileUpload.unableToObtainTheFileVersionPlease");
    }
    return { status: "conflict", revision: chunk.revision };
  }

  if (overwrite && hasDraft(path)) {
    throw new LocalizedError("chat.sessionFileUpload.thisFileHasUnsavedEditsPleaseSave");
  }

  const parts = path.split("/");
  for (let i = 1; i < parts.length; i++) {
    const dirPath = parts.slice(0, i).join("/");
    if (isCancelled?.()) return { status: "cancelled" };
    if (listing.files.some((entry) => entry.path === dirPath && entry.kind === "directory")) continue;
    try {
      await callReadStep(() => editFile({ workspaceId, conversationId, scope, action: "mkdir", path: dirPath }));
    } catch (error) {
      if (isCancelled?.()) return { status: "cancelled" };
      const fresh = await callReadStep(() => listFiles(workspaceId, conversationId, scope));
      if (!fresh.files.some((entry) => entry.path === dirPath && entry.kind === "directory")) throw error;
    }
  }

  if (isCancelled?.()) return { status: "cancelled" };
  const contentBase64 = await readFileAsBase64(file);
  if (isCancelled?.()) return { status: "cancelled" };

  await editFile({
    workspaceId,
    conversationId,
    scope,
    action: "upload",
    path,
    contentBase64,
    revision: overwrite ? revision : undefined,
  });

  return isCancelled?.() ? { status: "cancelled" } : { status: "done" };
}
