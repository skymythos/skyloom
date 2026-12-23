import { createRequestId } from "./request-id";
import {
  editChatSessionFile, getSessionFileEditControl,
  getSessionFileEditStatus, reconcileSessionFileEdit,
} from "./http-api";
import type { ChatSessionFileEditControl, ChatSessionFileEditRequest, ChatSessionFileEditResult } from "../api/generated/models";

export interface SessionFileTransport {
  getControl: typeof getSessionFileEditControl;
  edit: typeof editChatSessionFile;
  status: typeof getSessionFileEditStatus;
  reconcile: typeof reconcileSessionFileEdit;
}
const defaultTransport: SessionFileTransport = {
  getControl: value => getSessionFileEditControl(value),
  edit: value => editChatSessionFile(value), status: value => getSessionFileEditStatus(value), reconcile: value => reconcileSessionFileEdit(value),
};

export type SessionFileIntent = Omit<ChatSessionFileEditRequest, "clientId" | "requestId" | "grantId" | "fence" | "generation" | "sourceFence">;
type Pending = { requestId: string; scope: ChatSessionFileEditRequest["scope"]; signature: string; resourceId: string; sourceFence: string; generation: number };
type View = { control?: ChatSessionFileEditControl; pending?: ChatSessionFileEditResult; connected: boolean };
const clients = new Map<string, SessionFileCommands>();
const changed = new Set<() => void>();

export class FileCommandError extends Error {
  constructor(readonly code: string, readonly receipt?: ChatSessionFileEditResult) { super(code); }
}

function storageRead(key: string) { try { return window.sessionStorage.getItem(key); } catch { return null; } }
function storageWrite(key: string, value?: string) { try { if (value) window.sessionStorage.setItem(key, value); else window.sessionStorage.removeItem(key); } catch { /* 页面内的原命令仍可查询，禁止因存储失败重发。 */ } }
function isMissingReceipt(error: unknown) {
  if (typeof error !== "object" || !error) return false;
  if ("status" in error && error.status === 404) return true;
  return "code" in error && ["chat.session_files_not_found", "workspace.not_found", "task_workspace.not_found"].includes(String(error.code));
}
function clientIdentity() {
  const key = "fusion.workspace-edit-client";
  const existing = storageRead(key);
  if (existing) return existing;
  const value = createRequestId(); storageWrite(key, value); return value;
}

function fallbackContentHash(text: string): string {
  // 非 HTTPS 私有化环境缺少 crypto.subtle 时使用确定性 64 位 FNV-1a 双段摘要降级，避免上传直接崩溃。
  let h1 = 0x811c9dc5;
  let h2 = 0x811c9dc5 ^ text.length;
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    h1 = Math.imul(h1 ^ code, 0x01000193);
    h2 = Math.imul(h2 ^ ((code << 7) | (code >>> 1)), 0x01000193);
  }
  return `fnv:${text.length}:${(h1 >>> 0).toString(16).padStart(8, "0")}${(h2 >>> 0).toString(16).padStart(8, "0")}`;
}

async function intentSignature(intent: SessionFileIntent) {
  const { contentBase64, ...metadata } = intent;
  const payload = contentBase64 ?? "";
  let contentHash: string;
  if (typeof crypto !== "undefined" && crypto.subtle && typeof crypto.subtle.digest === "function") {
    const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(payload));
    contentHash = [...new Uint8Array(digest)].map((byte) => byte.toString(16).padStart(2, "0")).join("");
  } else {
    contentHash = fallbackContentHash(payload);
  }
  return JSON.stringify({ ...metadata, contentHash });
}

function isDefinitivePreExecutionHTTPRejection(error: unknown): boolean {
  if (typeof error !== "object" || error === null || !("status" in error) || typeof error.status !== "number") return false;
  return [400, 401, 403, 404, 413, 422].includes(error.status);
}

// 一个会话的所有面板与上传共用此客户端。持久存储只含原请求定位信息，不保存文件内容。
export class SessionFileCommands {
  private readonly clientId = clientIdentity();
  private readonly storageKey: string;
  private readonly target: { workspaceId: string; conversationId: string; clientId: string };
  private pending?: Pending;
  private value: View = { connected: true };
  private serial: Promise<unknown> = Promise.resolve();
  private epoch = 0;
  private timer?: ReturnType<typeof setInterval>;
  private users = 0;
  private retired = false;
  private settled?: { signature: string; result: ChatSessionFileEditResult };
  private readonly submitting = new Map<string, Promise<ChatSessionFileEditResult>>();
  private readonly reconnect = () => { if (navigator.onLine) void this.refresh().catch(() => undefined); else { this.epoch++; this.publish({ connected: false }); } };

  constructor(workspaceId: string, conversationId: string, private readonly transport: SessionFileTransport = defaultTransport) {
    this.target = { workspaceId, conversationId, clientId: this.clientId };
    this.storageKey = `fusion.file-command:${workspaceId}/${conversationId}`;
    try { this.pending = JSON.parse(storageRead(this.storageKey) ?? "null") ?? undefined; } catch { this.pending = undefined; }
  }

  snapshot = () => this.value;
  subscribe = (listener: () => void) => { changed.add(listener); return () => changed.delete(listener); };
  private publish(update: Partial<View>) { this.value = { ...this.value, ...update }; changed.forEach((listener) => listener()); }
  private queue<T>(operation: () => Promise<T>): Promise<T> { const next = this.serial.then(operation, operation); this.serial = next.catch(() => undefined); return next; }
  private remember(pending?: Pending) { this.pending = pending; storageWrite(this.storageKey, pending ? JSON.stringify(pending) : undefined); }

  attach() {
    this.users++;
    if (!this.timer) {
      window.addEventListener("online", this.reconnect); window.addEventListener("offline", this.reconnect);
      this.timer = setInterval(() => {
        if (typeof document !== "undefined" && document.visibilityState === "hidden") return;
        if (!this.pending) return;
        void this.refresh().catch(() => undefined);
      }, 10_000);
      if (this.pending) void this.refresh().catch(() => undefined);
    }
    return () => {
      this.users--;
      if (this.users <= 0 && this.timer) {
        clearInterval(this.timer); this.timer = undefined;
        window.removeEventListener("online", this.reconnect); window.removeEventListener("offline", this.reconnect);
        if (!this.pending) {
          const key = `${this.target.workspaceId}/${this.target.conversationId}`;
          if (clients.get(key) === this) clients.delete(key);
        }
      }
    };
  }

  private retireStale(error: unknown) {
    if (!error || typeof error !== "object" || !("code" in error) || error.code !== "task_workspace.stale_scope") return false;
    this.retired = true;
    this.publish({ connected: false, control: this.value.control && { ...this.value.control, state: "unavailable", reason: "source_changed" },
      pending: this.pending ? { requestId: this.pending.requestId, resourceId: this.pending.resourceId, phase: "unknown", path: "", code: "source_changed", updatedAt: new Date().toISOString() } : this.value.pending });
    return true;
  }

  private async control() {
    if (!navigator.onLine) { this.publish({ connected: false }); throw new FileCommandError("workspace.offline"); }
    const epoch = this.epoch;
    let control;
    try { control = await this.transport.getControl(this.target); }
    catch (error) { this.retireStale(error); throw error; }
    if (epoch !== this.epoch) throw new FileCommandError("workspace.edit_cancelled");
    this.publish({ control, connected: true });
    return control;
  }

  private async recover(): Promise<ChatSessionFileEditResult | undefined> {
    const pending = this.pending;
    if (!pending) return undefined;
    const status = { ...this.target, requestId: pending.requestId, scope: pending.scope };
    const target = { ...status, resourceId: pending.resourceId, sourceFence: pending.sourceFence, generation: pending.generation };
    let result: ChatSessionFileEditResult;
    try { result = await this.transport.status(status); }
    catch (error) {
      if (!isMissingReceipt(error)) throw error;
      // 404 不能证明原请求未执行。服务端排他封存后，迟到的同 ID POST 也不能触盘。
      result = await this.transport.reconcile(target);
    }
    if (["reserved", "applying", "applied", "unknown"].includes(result.phase)) result = await this.transport.reconcile(target);
    this.publish({ pending: result, connected: true });
    if (result.phase === "completed" || result.phase === "rejected" || ["matched", "not_applied", "adopted"].includes(result.reconciliation ?? "")) { this.settled = { signature: pending.signature, result }; this.remember(); }
    return result;
  }

  refresh() { return this.queue(async () => {
    try {
      await this.recover();
      await this.control();
    } catch (error) { this.publish({ connected: false }); throw error; }
  }); }

  execute(intent: SessionFileIntent): Promise<ChatSessionFileEditResult> {
    const key = JSON.stringify(intent);
    const existing = this.submitting.get(key);
    if (existing) return existing;
    const operation = this.submit(intent);
    this.submitting.set(key, operation);
    void operation.finally(() => this.submitting.delete(key)).catch(() => undefined);
    return operation;
  }

  private submit(intent: SessionFileIntent): Promise<ChatSessionFileEditResult> { return this.queue(async () => {
    if (this.retired) throw new FileCommandError("workspace.source_changed");
    const signature = await intentSignature(intent);
    if (this.settled?.signature === signature) { const result = this.settled.result; this.settled = undefined; return this.confirm(result); }
    this.settled = undefined;
    if (this.pending) {
      const same = this.pending.signature === signature;
      const previous = await this.recover();
      if (same && previous) { this.settled = undefined; return this.confirm(previous); }
      if (this.pending) throw new FileCommandError("workspace.file_command_pending", previous);
    }
    const control = await this.control();
    if (control.state !== "ready") throw new FileCommandError(`workspace.${control.reason ?? control.state}`);
    const requestId = createRequestId();
    this.remember({ requestId, scope: intent.scope, signature, resourceId: control.resourceId, sourceFence: control.sourceFence, generation: control.generation });
    try {
      const result = await this.transport.edit({ ...intent, clientId: this.clientId, requestId, generation: control.generation, sourceFence: control.sourceFence });
      this.publish({ pending: result });
      if (result.phase === "completed" || result.phase === "rejected") this.remember();
      return this.confirm(result);
    } catch (error) {
      if (error instanceof FileCommandError) throw error;
      if (isDefinitivePreExecutionHTTPRejection(error)) {
        // 明确在网关或参数校验层被拒收（如 413/400/403），不可能已触盘；清理 pending 锁并透传原始错误供前端精准提示。
        this.remember();
        throw error;
      }
      // 原 POST 可能已触盘；只查询原 ID，绝不重新执行文件意图。
      const recovered = await this.recover().catch(() => undefined);
      if (recovered) { this.settled = undefined; return this.confirm(recovered); }
      if (typeof error === "object" && error !== null && "status" in error && typeof error.status === "number" && [502, 503, 504].includes(error.status)) {
        throw error;
      }
      throw new FileCommandError("workspace.file_command_pending");
    }
  }); }

  private confirm(result: ChatSessionFileEditResult) {
    if (result.phase !== "completed" && result.reconciliation !== "matched") throw new FileCommandError(`workspace.${result.code ?? result.reconciliation ?? result.phase}`, result);
    return result;
  }

  adoptCurrent() { return this.queue(async () => {
    if (!this.pending) return;
    const result = await this.transport.reconcile({ ...this.target, requestId: this.pending.requestId, scope: this.pending.scope, resolution: "adopt_current" });
    if (result.reconciliation === "adopted") this.remember();
    this.publish({ pending: result });
  }); }
}

export function sessionFileCommands(workspaceId: string, conversationId: string) {
  const key = `${workspaceId}/${conversationId}`;
  let client = clients.get(key);
  if (!client) { client = new SessionFileCommands(workspaceId, conversationId); clients.set(key, client); }
  return client;
}
export function editSessionWorkspaceFile(value: SessionFileIntent) { return sessionFileCommands(value.workspaceId, value.conversationId).execute(value); }
