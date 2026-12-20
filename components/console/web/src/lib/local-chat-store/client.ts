import { createRequestId } from "../request-id";
import type { ChatConversationDetail } from "../types";
import { createDefaultBackend } from "./idb-backend";
import {
  type DirectoryKind,
  HYDRATE_TIMEOUT_MS,
  LOCAL_STORE_DB_PREFIX,
  type StoreBroadcastNotice,
  type StoredConversationSnapshot,
  type StoredOutboxMutation,
  type StoreWorkerOp,
  type StoreWorkerResponse,
} from "./protocol";
import { LocalChatStoreCore } from "./storage-core";
import { executeStoreWorkerOp } from "./store-worker";

function withTimeout<T>(promise: Promise<T>, timeoutMs: number, fallback: T): Promise<T> {
  return new Promise((resolve) => {
    let settled = false;
    const timer = setTimeout(() => {
      if (settled) return;
      settled = true;
      resolve(fallback);
    }, timeoutMs);
    void promise.then(
      (value) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        resolve(value);
      },
      () => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        resolve(fallback);
      },
    );
  });
}

function createSenderId(): string {
  return `tab-${createRequestId()}`;
}

export class LocalChatStoreClient {
  private accessEpoch = 0;
  private nextRequestId = 1;
  private worker: Worker | undefined;
  private workerDisabled = false;
  private fallbackCore: LocalChatStoreCore | undefined;
  private readonly pending = new Map<number, { resolve: (value: unknown) => void; reject: (reason?: unknown) => void }>();
  private readonly listeners = new Set<(notice: StoreBroadcastNotice) => void>();
  private readonly channel: BroadcastChannel | undefined;
  private readonly senderId = createSenderId();

  constructor(readonly userId: string, private readonly coreOverride?: LocalChatStoreCore) {
    if (typeof BroadcastChannel === "function" && userId && !coreOverride) {
      this.channel = new BroadcastChannel(`${LOCAL_STORE_DB_PREFIX}${userId}`);
      this.channel.addEventListener("message", (event: MessageEvent<StoreBroadcastNotice>) => {
        if (!event.data || event.data.senderId === this.senderId) return;
        for (const listener of this.listeners) listener(event.data);
      });
    }
  }

  get currentEpoch(): number {
    return this.accessEpoch;
  }

  subscribe(listener: (notice: StoreBroadcastNotice) => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  private emit(notice: Omit<StoreBroadcastNotice, "senderId">): void {
    const full: StoreBroadcastNotice = { ...notice, senderId: this.senderId };
    this.channel?.postMessage(full);
    if (notice.kind === "purged") {
      for (const listener of this.listeners) listener(full);
    }
  }

  private getFallbackCore(): LocalChatStoreCore {
    if (this.coreOverride) return this.coreOverride;
    if (!this.fallbackCore) {
      this.fallbackCore = new LocalChatStoreCore(createDefaultBackend(this.userId));
    }
    return this.fallbackCore;
  }

  private ensureWorker(): Worker | undefined {
    if (this.coreOverride || this.workerDisabled || typeof Worker !== "function") return undefined;
    if (this.worker) return this.worker;
    try {
      const worker = new Worker(new URL("./store-worker.ts", import.meta.url), { type: "module" });
      worker.addEventListener("message", (event: MessageEvent<StoreWorkerResponse>) => {
        const entry = this.pending.get(event.data.id);
        if (!entry) return;
        this.pending.delete(event.data.id);
        if (event.data.ok) entry.resolve(event.data.data);
        else entry.reject(new Error(event.data.error ?? "Worker store error"));
      });
      worker.addEventListener("error", () => {
        this.disableWorker();
      });
      this.worker = worker;
      return worker;
    } catch {
      this.workerDisabled = true;
      return undefined;
    }
  }

  private disableWorker(): void {
    this.workerDisabled = true;
    this.worker?.terminate();
    this.worker = undefined;
    for (const entry of this.pending.values()) entry.reject(new Error("Worker unavailable"));
    this.pending.clear();
  }

  private dispatch<T>(op: StoreWorkerOp): Promise<T> {
    const worker = this.ensureWorker();
    if (!worker) {
      return executeStoreWorkerOp(
        op,
        () => this.getFallbackCore(),
        async () => {
          const core = this.getFallbackCore();
          this.fallbackCore = undefined;
          await core.destroy();
        },
      ) as Promise<T>;
    }
    const id = this.nextRequestId++;
    return new Promise<T>((resolve, reject) => {
      this.pending.set(id, {
        resolve: (value) => resolve(value as T),
        reject,
      });
      worker.postMessage({ id, op });
    }).catch(() => {
      this.disableWorker();
      return this.dispatch<T>(op);
    });
  }

  private canReadDirectOnMainThread(): boolean {
    return Boolean(this.coreOverride) || typeof indexedDB !== "undefined";
  }

  async hydrateConversation(
    scopeKey: string,
    workspaceId: string,
    conversationId: string,
  ): Promise<StoredConversationSnapshot | undefined> {
    if (!this.userId || !workspaceId || !conversationId) return undefined;
    const epoch = this.accessEpoch;
    const task = this.canReadDirectOnMainThread()
      ? this.getFallbackCore().hydrateConversation(scopeKey, workspaceId, conversationId)
      : this.dispatch<StoredConversationSnapshot | undefined>({
          type: "hydrateConversation",
          userId: this.userId,
          scopeKey,
          workspaceId,
          conversationId,
        });
    const result = await withTimeout(task, HYDRATE_TIMEOUT_MS, undefined);
    return epoch === this.accessEpoch ? result : undefined;
  }

  async saveConversationSnapshot(
    scopeKey: string,
    detail: ChatConversationDetail,
    environmentId?: string,
    expectedEpoch = this.accessEpoch,
  ): Promise<void> {
    if (!this.userId || expectedEpoch !== this.accessEpoch) return;
    await this.dispatch({
      type: "saveConversationSnapshot",
      userId: this.userId,
      scopeKey,
      detail,
      environmentId,
    }).catch(() => undefined);
    if (expectedEpoch === this.accessEpoch) {
      this.emit({ kind: "snapshot", scopeKey, conversationId: detail.conversation.id });
    }
  }

  async hydrateDirectory<T>(scopeKey: string, kind: DirectoryKind, projectId?: string): Promise<T | undefined> {
    if (!this.userId) return undefined;
    const epoch = this.accessEpoch;
    const task = this.canReadDirectOnMainThread()
      ? this.getFallbackCore().hydrateDirectory<T>(scopeKey, kind, projectId)
      : this.dispatch<T | undefined>({
          type: "hydrateDirectory",
          userId: this.userId,
          scopeKey,
          kind,
          projectId,
        });
    const result = await withTimeout(task, HYDRATE_TIMEOUT_MS, undefined);
    return epoch === this.accessEpoch ? result : undefined;
  }

  async saveDirectory(
    scopeKey: string,
    kind: DirectoryKind,
    payload: unknown,
    projectId?: string,
    expectedEpoch = this.accessEpoch,
  ): Promise<void> {
    if (!this.userId || expectedEpoch !== this.accessEpoch) return;
    await this.dispatch({
      type: "saveDirectory",
      userId: this.userId,
      scopeKey,
      kind,
      payload,
      projectId,
    }).catch(() => undefined);
    if (expectedEpoch === this.accessEpoch) {
      this.emit({ kind: "directory", scopeKey, directoryKind: kind, projectId });
    }
  }

  async listOutbox(scopeKey: string, conversationId?: string): Promise<StoredOutboxMutation[]> {
    if (!this.userId) return [];
    const epoch = this.accessEpoch;
    const items = await this.dispatch<StoredOutboxMutation[]>({
      type: "listOutbox",
      userId: this.userId,
      scopeKey,
      conversationId,
    }).catch(() => []);
    return epoch === this.accessEpoch ? items : [];
  }

  async putOutbox(item: StoredOutboxMutation, expectedEpoch = this.accessEpoch): Promise<void> {
    if (!this.userId || expectedEpoch !== this.accessEpoch) return;
    await this.dispatch({ type: "putOutbox", userId: this.userId, item }).catch(() => undefined);
    if (expectedEpoch === this.accessEpoch) {
      this.emit({ kind: "outbox", scopeKey: item.scopeKey, conversationId: item.conversationId });
    }
  }

  async ackOutbox(scopeKey: string, conversationId: string, keys: string[]): Promise<void> {
    if (!this.userId || !keys.length) return;
    await this.dispatch({ type: "ackOutbox", userId: this.userId, keys }).catch(() => undefined);
    this.emit({ kind: "outbox", scopeKey, conversationId });
  }

  async removeOutbox(scopeKey: string, conversationId: string, idempotencyKey: string): Promise<void> {
    if (!this.userId) return;
    await this.dispatch({ type: "removeOutbox", userId: this.userId, idempotencyKey }).catch(() => undefined);
    this.emit({ kind: "outbox", scopeKey, conversationId });
  }

  async failWakingOutbox(scopeKey: string, code: string, message: string): Promise<void> {
    if (!this.userId) return;
    await this.dispatch({ type: "failWakingOutbox", userId: this.userId, scopeKey, code, message }).catch(() => undefined);
    this.emit({ kind: "outbox", scopeKey });
  }

  async purgeOnUnauthorized(): Promise<void> {
    this.accessEpoch++;
    this.disableWorker();
    if (!this.userId) return;
    this.emit({ kind: "purged", scopeKey: "" });
    await this.dispatch({ type: "destroyUser", userId: this.userId }).catch(() => undefined);
    this.channel?.close();
  }
}

const clients = new Map<string, LocalChatStoreClient>();

export function getLocalChatStore(userId: string | undefined): LocalChatStoreClient | undefined {
  if (!userId) return undefined;
  let client = clients.get(userId);
  if (!client) {
    client = new LocalChatStoreClient(userId);
    clients.set(userId, client);
  }
  return client;
}

export async function purgeLocalChatStore(userId: string | undefined): Promise<void> {
  if (!userId) return;
  const client = clients.get(userId) ?? new LocalChatStoreClient(userId);
  clients.delete(userId);
  await client.purgeOnUnauthorized();
}
