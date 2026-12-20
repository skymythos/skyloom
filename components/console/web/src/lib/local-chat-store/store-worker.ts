import { createDefaultBackend } from "./idb-backend";
import type { StoreWorkerOp, StoreWorkerRequest, StoreWorkerResponse } from "./protocol";
import { LocalChatStoreCore } from "./storage-core";
import type { ChatConversationDetail } from "../types";
import type { StoredOutboxMutation } from "./protocol";

export interface WorkerMessageEndpoint {
  addEventListener(type: "message", listener: (event: MessageEvent<StoreWorkerRequest>) => void): void;
  postMessage(message: StoreWorkerResponse): void;
}

export async function executeStoreWorkerOp(
  op: StoreWorkerOp,
  getCore: (userId: string) => LocalChatStoreCore,
  destroyCore: (userId: string) => Promise<void>,
): Promise<unknown> {
  if (op.type === "destroyUser") {
    await destroyCore(op.userId);
    return undefined;
  }
  const core = getCore(op.userId);
  switch (op.type) {
    case "hydrateConversation":
      return core.hydrateConversation(op.scopeKey, op.workspaceId, op.conversationId);
    case "saveConversationSnapshot":
      return core.saveConversationSnapshot(op.scopeKey, op.detail as ChatConversationDetail, op.environmentId);
    case "hydrateDirectory":
      return core.hydrateDirectory(op.scopeKey, op.kind, op.projectId);
    case "saveDirectory":
      return core.saveDirectory(op.scopeKey, op.kind, op.payload, op.projectId);
    case "listOutbox":
      return core.listOutbox(op.scopeKey, op.conversationId);
    case "putOutbox":
      return core.putOutbox(op.item as StoredOutboxMutation);
    case "ackOutbox":
      return core.ackOutbox(op.keys);
    case "removeOutbox":
      return core.removeOutbox(op.idempotencyKey);
    case "failWakingOutbox":
      return core.failWakingOutboxOnStopped(op.scopeKey, op.code, op.message);
  }
}

export function attachLocalStoreWorker(scope: WorkerMessageEndpoint): void {
  const cores = new Map<string, LocalChatStoreCore>();
  const getCore = (userId: string) => {
    let core = cores.get(userId);
    if (!core) {
      core = new LocalChatStoreCore(createDefaultBackend(userId));
      cores.set(userId, core);
    }
    return core;
  };
  const destroyCore = async (userId: string) => {
    const core = cores.get(userId) ?? new LocalChatStoreCore(createDefaultBackend(userId));
    cores.delete(userId);
    await core.destroy();
  };

  scope.addEventListener("message", (event) => {
    const req = event.data;
    if (!req || typeof req.id !== "number" || !req.op) return;
    void executeStoreWorkerOp(req.op, getCore, destroyCore)
      .then((data) => {
        scope.postMessage({ id: req.id, ok: true, data });
      })
      .catch((error: unknown) => {
        scope.postMessage({
          id: req.id,
          ok: false,
          error: error instanceof Error ? error.message : String(error),
        });
      });
  });
}

const isWorkerGlobal =
  typeof window === "undefined" &&
  typeof globalThis !== "undefined" &&
  typeof (globalThis as { addEventListener?: unknown }).addEventListener === "function" &&
  typeof (globalThis as { postMessage?: unknown }).postMessage === "function";

if (isWorkerGlobal) {
  attachLocalStoreWorker(globalThis as unknown as WorkerMessageEndpoint);
}
