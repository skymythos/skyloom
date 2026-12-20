import {
  LOCAL_STORE_DB_PREFIX,
  STORE_CONVERSATION_SNAPSHOTS,
  STORE_DIRECTORIES,
  STORE_OUTBOX,
  STORE_SYNC_SCOPES,
} from "./protocol";

export type StoreName =
  | typeof STORE_SYNC_SCOPES
  | typeof STORE_DIRECTORIES
  | typeof STORE_CONVERSATION_SNAPSHOTS
  | typeof STORE_OUTBOX;

export interface LocalStoreBackend {
  get<T>(store: StoreName, key: string): Promise<T | undefined>;
  getAll<T>(store: StoreName): Promise<T[]>;
  put<T>(store: StoreName, value: T): Promise<void>;
  delete(store: StoreName, key: string): Promise<void>;
  clear(store: StoreName): Promise<void>;
  destroy(): Promise<void>;
}

const DB_VERSION = 1;

function requestToPromise<T>(request: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error ?? new Error("IndexedDB request failed"));
  });
}

function transactionDone(tx: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => {
    tx.oncomplete = () => resolve();
    tx.onerror = () => reject(tx.error ?? new Error("IndexedDB transaction failed"));
    tx.onabort = () => reject(tx.error ?? new Error("IndexedDB transaction aborted"));
  });
}

function createSchema(db: IDBDatabase): void {
  if (!db.objectStoreNames.contains(STORE_SYNC_SCOPES)) {
    db.createObjectStore(STORE_SYNC_SCOPES, { keyPath: "scopeKey" });
  }
  if (!db.objectStoreNames.contains(STORE_DIRECTORIES)) {
    const dirs = db.createObjectStore(STORE_DIRECTORIES, { keyPath: "directoryKey" });
    dirs.createIndex("byScope", "scopeKey", { unique: false });
  }
  if (!db.objectStoreNames.contains(STORE_CONVERSATION_SNAPSHOTS)) {
    const snaps = db.createObjectStore(STORE_CONVERSATION_SNAPSHOTS, { keyPath: "snapshotKey" });
    snaps.createIndex("byScope", "scopeKey", { unique: false });
    snaps.createIndex("byLRU", ["scopeKey", "lastAccessedAt"], { unique: false });
  }
  if (!db.objectStoreNames.contains(STORE_OUTBOX)) {
    const outbox = db.createObjectStore(STORE_OUTBOX, { keyPath: "idempotencyKey" });
    outbox.createIndex("byConversation", ["scopeKey", "conversationId", "createdAt"], { unique: false });
    outbox.createIndex("byStatus", ["scopeKey", "status", "nextRetryAt"], { unique: false });
  }
}

class IndexedDBBackend implements LocalStoreBackend {
  private readonly dbName: string;
  private dbPromise: Promise<IDBDatabase> | undefined;

  constructor(userId: string, private readonly factory: IDBFactory) {
    this.dbName = `${LOCAL_STORE_DB_PREFIX}${userId}`;
  }

  private open(): Promise<IDBDatabase> {
    if (this.dbPromise) return this.dbPromise;
    this.dbPromise = new Promise((resolve, reject) => {
      const req = this.factory.open(this.dbName, DB_VERSION);
      req.onupgradeneeded = () => createSchema(req.result);
      req.onsuccess = () => {
        const db = req.result;
        db.onversionchange = () => {
          db.close();
          this.dbPromise = undefined;
        };
        resolve(db);
      };
      req.onerror = () => {
        this.dbPromise = undefined;
        reject(req.error ?? new Error("Failed to open IndexedDB"));
      };
    });
    return this.dbPromise;
  }

  async get<T>(store: StoreName, key: string): Promise<T | undefined> {
    const db = await this.open();
    const tx = db.transaction(store, "readonly");
    return requestToPromise<T | undefined>(tx.objectStore(store).get(key));
  }

  async getAll<T>(store: StoreName): Promise<T[]> {
    const db = await this.open();
    const tx = db.transaction(store, "readonly");
    return requestToPromise<T[]>(tx.objectStore(store).getAll());
  }

  async put<T>(store: StoreName, value: T): Promise<void> {
    const db = await this.open();
    const tx = db.transaction(store, "readwrite");
    tx.objectStore(store).put(value);
    await transactionDone(tx);
  }

  async delete(store: StoreName, key: string): Promise<void> {
    const db = await this.open();
    const tx = db.transaction(store, "readwrite");
    tx.objectStore(store).delete(key);
    await transactionDone(tx);
  }

  async clear(store: StoreName): Promise<void> {
    const db = await this.open();
    const tx = db.transaction(store, "readwrite");
    tx.objectStore(store).clear();
    await transactionDone(tx);
  }

  async destroy(): Promise<void> {
    const pending = this.dbPromise;
    this.dbPromise = undefined;
    if (pending) {
      const db = await pending.catch(() => undefined);
      db?.close();
    }
    await new Promise<void>((resolve) => {
      const req = this.factory.deleteDatabase(this.dbName);
      req.onsuccess = () => resolve();
      req.onerror = () => resolve();
      req.onblocked = () => resolve();
    });
  }
}

export class MemoryStoreBackend implements LocalStoreBackend {
  private readonly tables = new Map<StoreName, Map<string, unknown>>([
    [STORE_SYNC_SCOPES, new Map()],
    [STORE_DIRECTORIES, new Map()],
    [STORE_CONVERSATION_SNAPSHOTS, new Map()],
    [STORE_OUTBOX, new Map()],
  ]);

  private keyOf(store: StoreName, value: unknown): string {
    const row = value as Record<string, string>;
    switch (store) {
      case STORE_SYNC_SCOPES: return row.scopeKey;
      case STORE_DIRECTORIES: return row.directoryKey;
      case STORE_CONVERSATION_SNAPSHOTS: return row.snapshotKey;
      case STORE_OUTBOX: return row.idempotencyKey;
    }
  }

  async get<T>(store: StoreName, key: string): Promise<T | undefined> {
    return this.tables.get(store)?.get(key) as T | undefined;
  }

  async getAll<T>(store: StoreName): Promise<T[]> {
    return [...(this.tables.get(store)?.values() ?? [])] as T[];
  }

  async put<T>(store: StoreName, value: T): Promise<void> {
    this.tables.get(store)?.set(this.keyOf(store, value), structuredClone(value));
  }

  async delete(store: StoreName, key: string): Promise<void> {
    this.tables.get(store)?.delete(key);
  }

  async clear(store: StoreName): Promise<void> {
    this.tables.get(store)?.clear();
  }

  async destroy(): Promise<void> {
    for (const table of this.tables.values()) table.clear();
  }
}

export function createDefaultBackend(userId: string): LocalStoreBackend {
  const factory = typeof globalThis !== "undefined" && "indexedDB" in globalThis ? globalThis.indexedDB : undefined;
  if (!factory) return new MemoryStoreBackend();
  return new IndexedDBBackend(userId, factory);
}
