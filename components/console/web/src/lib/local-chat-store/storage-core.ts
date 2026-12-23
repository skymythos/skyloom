import { healCachedConversationDetail, mergeChatSnapshot, mergeMonotonicTurns } from "../chat-event-projection";
import type { ChatConversationDetail } from "../types";
import { compactSnapshotForStorage, isValidConversationDetail, isValidDirectoryPayload } from "./compaction";
import type { LocalStoreBackend } from "./idb-backend";
import {
  buildDirectoryKey,
  buildSnapshotKey,
  type DirectoryKind,
  MAX_CACHED_CONVERSATIONS,
  PROJECTION_SCHEMA_VERSION,
  STORE_CONVERSATION_SNAPSHOTS,
  STORE_DIRECTORIES,
  STORE_OUTBOX,
  STORE_SYNC_SCOPES,
  type StoredConversationSnapshot,
  type StoredDirectory,
  type StoredOutboxMutation,
  type StoredSyncScope,
} from "./protocol";

function isQuotaError(error: unknown): boolean {
  if (!error || typeof error !== "object") return false;
  const name = (error as { name?: string }).name ?? "";
  return name === "QuotaExceededError" || name === "NS_ERROR_DOM_QUOTA_REACHED";
}

export class LocalChatStoreCore {
  private schemaVerified = false;
  private readonly locks = new Map<string, Promise<unknown>>();

  constructor(private readonly backend: LocalStoreBackend, private readonly now: () => number = Date.now) {}

  private withLock<T>(key: string, fn: () => Promise<T>): Promise<T> {
    const nav = typeof navigator !== "undefined" ? navigator : undefined;
    if (nav?.locks?.request) {
      return nav.locks.request(`fusion-skybot-lock:${key}`, fn);
    }
    const previous = this.locks.get(key) ?? Promise.resolve();
    const next = previous.then(fn, fn);
    const tracked = next.catch(() => undefined);
    this.locks.set(key, tracked);
    return next.finally(() => {
      if (this.locks.get(key) === tracked) this.locks.delete(key);
    });
  }

  private async ensureSchemaVersion(): Promise<void> {
    if (this.schemaVerified) return;
    const scopes = await this.backend.getAll<StoredSyncScope>(STORE_SYNC_SCOPES);
    const mismatch = scopes.some((item) => item.projectionSchemaVersion !== PROJECTION_SCHEMA_VERSION);
    if (mismatch) {
      await Promise.all([
        this.backend.clear(STORE_SYNC_SCOPES),
        this.backend.clear(STORE_DIRECTORIES),
        this.backend.clear(STORE_CONVERSATION_SNAPSHOTS),
      ]);
    }
    this.schemaVerified = true;
  }

  private async clearScopeProjections(scopeKey: string): Promise<void> {
    const [snapshots, directories] = await Promise.all([
      this.backend.getAll<StoredConversationSnapshot>(STORE_CONVERSATION_SNAPSHOTS),
      this.backend.getAll<StoredDirectory>(STORE_DIRECTORIES),
    ]);
    await Promise.all([
      ...snapshots.filter((item) => item.scopeKey === scopeKey).map((item) => this.backend.delete(STORE_CONVERSATION_SNAPSHOTS, item.snapshotKey)),
      ...directories.filter((item) => item.scopeKey === scopeKey).map((item) => this.backend.delete(STORE_DIRECTORIES, item.directoryKey)),
    ]);
  }

  private async ensureScopeEpoch(
    scopeKey: string,
    workspaceId: string,
    environmentKey: string,
    sourceEpoch?: string,
    environmentId?: string,
  ): Promise<boolean> {
    const current = await this.backend.get<StoredSyncScope>(STORE_SYNC_SCOPES, scopeKey);
    const epochChanged = Boolean(
      (current?.sourceEpoch && sourceEpoch && current.sourceEpoch !== sourceEpoch) ||
      (current?.environmentId && environmentId && current.environmentId !== environmentId),
    );
    if (epochChanged) {
      await this.clearScopeProjections(scopeKey);
    }
    const next: StoredSyncScope = {
      scopeKey,
      workspaceId,
      environmentKey,
      projectionSchemaVersion: PROJECTION_SCHEMA_VERSION,
      sourceEpoch: sourceEpoch ?? (epochChanged ? undefined : current?.sourceEpoch),
      environmentId: environmentId ?? (epochChanged ? undefined : current?.environmentId),
      updatedAt: this.now(),
    };
    await this.backend.put(STORE_SYNC_SCOPES, next);
    return epochChanged;
  }

  async hydrateConversation(
    scopeKey: string,
    workspaceId: string,
    conversationId: string,
  ): Promise<StoredConversationSnapshot | undefined> {
    await this.ensureSchemaVersion();
    const key = buildSnapshotKey(scopeKey, conversationId);
    const stored = await this.backend.get<StoredConversationSnapshot>(STORE_CONVERSATION_SNAPSHOTS, key);
    if (!stored) return undefined;
    if (
      stored.projectionSchemaVersion !== PROJECTION_SCHEMA_VERSION ||
      !isValidConversationDetail(stored.detail, workspaceId, conversationId)
    ) {
      await this.backend.delete(STORE_CONVERSATION_SNAPSHOTS, key);
      return undefined;
    }
    const detail = healCachedConversationDetail(stored.detail);
    const touched = { ...stored, detail, lastAccessedAt: this.now() };
    void this.backend.put(STORE_CONVERSATION_SNAPSHOTS, touched).catch(() => undefined);
    return touched;
  }

  async saveConversationSnapshot(
    scopeKey: string,
    detail: ChatConversationDetail,
    environmentId?: string,
  ): Promise<StoredConversationSnapshot> {
    const snapshotKey = buildSnapshotKey(scopeKey, detail.conversation.id);
    return this.withLock(snapshotKey, async () => {
      await this.ensureSchemaVersion();
      const [workspaceId, environmentKey = "cloud"] = scopeKey.split("\0");
      const sourceEpoch = detail.history?.sourceEpoch;
      const epochReset = await this.ensureScopeEpoch(scopeKey, workspaceId, environmentKey, sourceEpoch, environmentId);
      const existing = epochReset
        ? undefined
        : await this.backend.get<StoredConversationSnapshot>(STORE_CONVERSATION_SNAPSHOTS, snapshotKey);

      let merged: ChatConversationDetail;
      if (existing && isValidConversationDetail(existing.detail, detail.conversation.workspaceId, detail.conversation.id)) {
        merged = mergeChatSnapshot(existing.detail, detail);
        merged = { ...merged, turns: mergeMonotonicTurns(existing.detail.turns, merged.turns) };
      } else {
        merged = mergeChatSnapshot(undefined, detail);
      }

      const compacted = compactSnapshotForStorage(merged);
      const record: StoredConversationSnapshot = {
        snapshotKey,
        scopeKey,
        workspaceId: detail.conversation.workspaceId,
        environmentKey,
        conversationId: detail.conversation.id,
        projectionSchemaVersion: PROJECTION_SCHEMA_VERSION,
        sourceEpoch: sourceEpoch ?? existing?.sourceEpoch,
        environmentId: environmentId ?? existing?.environmentId,
        watermarkCursor: compacted.watermarkCursor,
        detail: compacted.detail,
        approxBytes: compacted.approxBytes,
        lastAccessedAt: this.now(),
        updatedAt: this.now(),
      };
      await this.putSnapshotWithEviction(scopeKey, record);
      return record;
    });
  }

  private async putSnapshotWithEviction(scopeKey: string, record: StoredConversationSnapshot): Promise<void> {
    try {
      await this.backend.put(STORE_CONVERSATION_SNAPSHOTS, record);
    } catch (error) {
      if (!isQuotaError(error)) throw error;
      await this.evictLRU(scopeKey, Math.floor(MAX_CACHED_CONVERSATIONS / 2), record.conversationId);
      await this.backend.put(STORE_CONVERSATION_SNAPSHOTS, record);
    }
    await this.evictLRU(scopeKey, MAX_CACHED_CONVERSATIONS, record.conversationId);
  }

  private async evictLRU(scopeKey: string, maxItems: number, keepConversationId: string): Promise<void> {
    const allSnapshots = await this.backend.getAll<StoredConversationSnapshot>(STORE_CONVERSATION_SNAPSHOTS);
    const scoped = allSnapshots.filter((item) => item.scopeKey === scopeKey);
    if (scoped.length <= maxItems) return;

    const outbox = await this.backend.getAll<StoredOutboxMutation>(STORE_OUTBOX);
    const protectedIds = new Set(
      outbox.filter((item) => item.scopeKey === scopeKey).map((item) => item.conversationId),
    );
    protectedIds.add(keepConversationId);

    const evictable = scoped
      .filter((item) => !protectedIds.has(item.conversationId))
      .sort((a, b) => a.lastAccessedAt - b.lastAccessedAt);

    let remaining = scoped.length;
    for (const candidate of evictable) {
      if (remaining <= maxItems) break;
      await this.backend.delete(STORE_CONVERSATION_SNAPSHOTS, candidate.snapshotKey);
      remaining--;
    }
  }

  async hydrateDirectory<T>(scopeKey: string, kind: DirectoryKind, projectId?: string): Promise<T | undefined> {
    await this.ensureSchemaVersion();
    const key = buildDirectoryKey(scopeKey, kind, projectId);
    const stored = await this.backend.get<StoredDirectory>(STORE_DIRECTORIES, key);
    if (!stored) return undefined;
    if (stored.projectionSchemaVersion !== PROJECTION_SCHEMA_VERSION || !isValidDirectoryPayload(kind, stored.payload)) {
      await this.backend.delete(STORE_DIRECTORIES, key);
      return undefined;
    }
    return stored.payload as T;
  }

  async saveDirectory(scopeKey: string, kind: DirectoryKind, payload: unknown, projectId?: string): Promise<void> {
    if (!isValidDirectoryPayload(kind, payload)) return;
    await this.ensureSchemaVersion();
    const directoryKey = buildDirectoryKey(scopeKey, kind, projectId);
    const entry: StoredDirectory = {
      directoryKey,
      scopeKey,
      kind,
      ...(projectId ? { projectId } : {}),
      projectionSchemaVersion: PROJECTION_SCHEMA_VERSION,
      payload,
      updatedAt: this.now(),
    };
    await this.backend.put(STORE_DIRECTORIES, entry);
  }

  async listOutbox(scopeKey: string, conversationId?: string): Promise<StoredOutboxMutation[]> {
    const all = await this.backend.getAll<StoredOutboxMutation>(STORE_OUTBOX);
    return all
      .filter((item) => item.scopeKey === scopeKey && (!conversationId || item.conversationId === conversationId))
      .sort((a, b) => a.createdAt - b.createdAt || a.idempotencyKey.localeCompare(b.idempotencyKey));
  }

  async putOutbox(item: StoredOutboxMutation): Promise<void> {
    await this.backend.put(STORE_OUTBOX, item);
  }

  async ackOutbox(keys: string[]): Promise<void> {
    await Promise.all(keys.map((key) => this.backend.delete(STORE_OUTBOX, key)));
  }

  async removeOutbox(idempotencyKey: string): Promise<void> {
    await this.backend.delete(STORE_OUTBOX, idempotencyKey);
  }

  async failWakingOutboxOnStopped(scopeKey: string, code: string, message: string): Promise<StoredOutboxMutation[]> {
    const items = await this.listOutbox(scopeKey);
    const updated: StoredOutboxMutation[] = [];
    for (const item of items) {
      if (item.status !== "server_waking") continue;
      const failed: StoredOutboxMutation = {
        ...item,
        status: "failed",
        failureCode: code,
        failureMessage: message,
        optimisticTurn: { ...item.optimisticTurn, status: "failed", failureCode: code, failureMessage: message },
        updatedAt: this.now(),
      };
      await this.backend.put(STORE_OUTBOX, failed);
      updated.push(failed);
    }
    return updated;
  }

  async destroy(): Promise<void> {
    await this.backend.destroy();
  }
}
