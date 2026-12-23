import {
  getLocalConnectorGitChanges,
  getLocalConnectorGitDiff,
  listLocalConnectorFiles,
  mutateLocalConnectorFile,
  readLocalConnectorFile,
} from "./local-connector-api";
import { SessionFileCommands, type SessionFileTransport } from "./session-file-commands";
import type { SessionFilesAccess } from "../components/session-files-panel";
import type { SessionRepositoryAccess } from "../components/session-repository-changes";
import type { ChatSessionFileEditResult } from "../api/generated/models";
import type { ConversationFile, ConversationFileChunk } from "./types";

interface CompanionAccessOptions {
  workspaceId: string;
  conversationId: string;
  directoryId?: string;
  directoryLabel?: string;
  onMutated?: () => void;
}

function fileBasename(filePath: string): string {
  const parts = filePath.split("/");
  return parts.at(-1) || filePath;
}

function completedReceipt(
  requestId: string,
  resourceId: string,
  path: string,
  updatedAt?: string,
): ChatSessionFileEditResult {
  const stamp = updatedAt || new Date().toISOString();
  return {
    requestId,
    resourceId,
    phase: "completed",
    path,
    revision: updatedAt || stamp,
    updatedAt: stamp,
  };
}

function createCompanionTransport(
  directoryId: string,
  onMutated?: () => void,
): SessionFileTransport {
  const resourceId = directoryId || "default";
  return {
    async getControl() {
      return {
        resourceId,
        generation: 1,
        sourceFence: resourceId,
        state: "ready",
        fence: 0,
      };
    },
    async edit(request) {
      const actionMap = {
        create: "write",
        write: "write",
        upload: "write",
        mkdir: "mkdir",
        rename: "rename",
        delete: "delete",
      } as const;
      const action = actionMap[request.action];
      const result = await mutateLocalConnectorFile({
        directoryId: directoryId || undefined,
        action,
        path: request.path,
        targetPath: action === "rename" ? request.destination : undefined,
        contentBase64: action === "write" ? (request.contentBase64 ?? "") : undefined,
        overwrite: true,
      });
      onMutated?.();
      return completedReceipt(request.requestId, resourceId, result.path, result.updatedAt);
    },
    async status(params) {
      return completedReceipt(params.requestId, resourceId, "");
    },
    async reconcile(params) {
      return {
        ...completedReceipt(params.requestId, resourceId, ""),
        reconciliation: "matched",
      };
    },
  };
}

/** 创建通过本机 local-connector RPC 直连的会话文件与 Git 变更访问器（不经云沙箱存储）。 */
export function createCompanionFilesAccess({
  workspaceId,
  conversationId,
  directoryId = "",
  directoryLabel = "",
  onMutated,
}: CompanionAccessOptions): SessionFilesAccess {
  const effectiveId = directoryId || "default";
  const commands = new SessionFileCommands(
    workspaceId,
    conversationId,
    createCompanionTransport(directoryId, onMutated),
  );

  const list: SessionFilesAccess["list"] = async () => {
    const res = await listLocalConnectorFiles(directoryId || undefined);
    const files: ConversationFile[] = res.files.map((item) => ({
      path: item.path,
      name: item.name || fileBasename(item.path),
      kind: item.kind,
      size: item.size,
      modifiedAt: item.updatedAt ?? "",
      text: item.kind === "file",
      revision: item.updatedAt || "1",
    }));
    return { files };
  };

  const read: SessionFilesAccess["read"] = async (_wsId, _convId, _scope, path) => {
    const res = await readLocalConnectorFile(path, directoryId || undefined);
    const revision = res.updatedAt || "1";
    const chunk: ConversationFileChunk = {
      revision,
      file: {
        path: res.path,
        name: fileBasename(res.path),
        kind: "file",
        size: res.size,
        modifiedAt: res.updatedAt ?? "",
        text: !res.binary,
        revision,
      },
      contentBase64: res.contentBase64,
      nextOffset: res.size,
      eof: true,
    };
    return chunk;
  };

  const repository: SessionRepositoryAccess = {
    cacheScope: `companion:${directoryId || "default"}`,
    async list() {
      const changes = await getLocalConnectorGitChanges(directoryId || undefined);
      if (!changes.isGitRepository) {
        return { repositories: [], truncated: false };
      }
      return {
        repositories: [
          {
            path: directoryLabel || effectiveId,
            name: directoryLabel || effectiveId,
            branch: changes.branch || "HEAD",
            head: changes.head || "",
          },
        ],
        truncated: false,
      };
    },
    async changes() {
      const res = await getLocalConnectorGitChanges(directoryId || undefined);
      return {
        repository: {
          path: directoryLabel || effectiveId,
          name: directoryLabel || effectiveId,
          branch: res.branch || "HEAD",
          head: res.head || "",
        },
        files: res.files.map((item) => ({
          path: item.path,
          oldPath: item.oldPath,
          status: item.status,
        })),
        truncated: res.truncated,
      };
    },
    async diff(_wsId, _convId, _repoPath, path) {
      const res = await getLocalConnectorGitDiff(path, directoryId || undefined);
      return {
        path: res.path,
        oldPath: res.oldPath,
        status: res.status,
        original: res.original,
        modified: res.modified,
        binary: res.binary,
        truncated: res.truncated,
      };
    },
  };

  return {
    list,
    read,
    commands,
    repository,
  };
}
