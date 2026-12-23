import type { ChatActionProposal } from "./types";
import type { ClientDraftScope } from "./client-draft-scope";
import { editResourceDraft, receiveResourceCandidate, resourceCandidate, restoreResourceDrafts, resultResourceDraft, reviewResourceCandidate, type CandidateSourceNormalizer, type PlatformResourceDraft, type PlatformResourceResult, type PlatformResourceScope } from "./platform-resource-draft";

type Snapshot = { drafts: PlatformResourceDraft[]; activeId?: string; contextId?: string; busy: string[]; storageFailed: boolean };
const prefix = "fusion-platform-resource:";
const stores = new WeakMap<ClientDraftScope, Map<string, PlatformResourceStore>>();

function storageKey(userId: string, workspaceId: string, conversationId: string) {
  return `${prefix}${encodeURIComponent(userId)}:${encodeURIComponent(workspaceId)}:${encodeURIComponent(conversationId)}`;
}

/** 同标签恢复未保存表单；访问失效会同步清空，服务端 proposal 才能确认完成状态。 */
export class PlatformResourceStore {
  private listeners = new Set<() => void>();
  private snapshot: Snapshot;
  private valid: () => boolean;
  private busyChannels = new Map<string, Set<string>>();
  constructor(private scope: ClientDraftScope, private key: string, private storage?: Storage) {
    this.valid = scope.capture();
    let drafts: PlatformResourceDraft[] = [];
    let storageFailed = false;
    try {
      drafts = restoreResourceDrafts(JSON.parse(storage?.getItem(key) ?? "[]"))
        .map(item => item.status === "complete" ? { ...item, status: "receipt_pending" } : item);
    } catch { storageFailed = true; }
    this.snapshot = { drafts, busy: [], storageFailed };
    scope.onClear(() => {
      try {
        const ownerPrefix = key.slice(0, key.lastIndexOf(":") + 1);
        const keys = Array.from({ length: storage?.length ?? 0 }, (_, index) => storage?.key(index));
        keys.filter((value): value is string => !!value?.startsWith(ownerPrefix)).forEach(value => storage?.removeItem(value));
      } catch { /* 清理失败不能恢复旧访问。 */ }
      this.snapshot = { drafts: [], busy: [], storageFailed: false };
      this.listeners.forEach(listener => listener());
    });
  }
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener); }; };
  getSnapshot = () => this.snapshot;
  private set(next: Snapshot) {
    if (!this.valid() || next === this.snapshot) return;
    if (next.drafts !== this.snapshot.drafts) {
      try { this.storage?.setItem(this.key, JSON.stringify(next.drafts)); }
      catch { next = { ...next, storageFailed: true }; }
    }
    this.snapshot = next;
    this.listeners.forEach(listener => listener());
  }
  sync(proposals: ChatActionProposal[], normalize?: CandidateSourceNormalizer) {
    let next = this.snapshot;
    const ordered = [...proposals].sort((a, b) => Number(b.payload.draftId === b.id) - Number(a.payload.draftId === a.id) || Date.parse(a.createdAt) - Date.parse(b.createdAt));
    for (const proposal of ordered) {
      const candidate = resourceCandidate(proposal.payload, normalize);
      if (proposal.kind !== "resource.create" || !candidate || next.busy.includes(candidate.draftId) && proposal.status !== "applied" || proposal.status === "rejected") continue;
      let drafts = receiveResourceCandidate(next.drafts, proposal.id, proposal.revision, candidate);
      if (drafts !== next.drafts) {
        drafts = drafts.map(item => item.draftId === candidate.draftId && !item.summary ? { ...item, summary: proposal.summary } : item);
        next = { ...next, drafts, activeId: candidate.draftId, contextId: candidate.draftId };
      }
      const origin = drafts.find(item => item.originProposalId === proposal.id);
      if (!origin) continue;
      const result = proposal.result;
      if (proposal.status === "applied" && result?.resourceKind === origin.resourceKind) {
        if (origin.status === "complete" && origin.result?.resourceId === result.resourceId) continue;
        drafts = drafts.map(item => item === origin ? { ...item, status: "complete", result: { ...result, receipt: { ...origin.result?.receipt, ...result.receipt } } as PlatformResourceResult, pending: undefined } : item);
        next = { ...next, drafts, contextId: next.contextId === origin.draftId ? undefined : next.contextId };
      } else if (origin.originRevision !== proposal.revision) {
        next = { ...next, drafts: drafts.map(item => item === origin ? { ...item, originRevision: proposal.revision } : item) };
      }
    }
    this.set(next);
  }
  open(id: string) { if (this.snapshot.busy.includes(this.snapshot.activeId ?? "")) return; this.set({ ...this.snapshot, activeId: id, contextId: this.snapshot.drafts.find(item => item.draftId === id)?.status === "editing" ? id : undefined }); }
  close() { if (this.snapshot.busy.includes(this.snapshot.activeId ?? "")) return; this.set({ ...this.snapshot, activeId: undefined }); }
  detach() { this.set({ ...this.snapshot, contextId: undefined }); }
  busy(id: string, busy: boolean, channel = "form") {
    const channels = this.busyChannels.get(id) ?? new Set<string>();
    if (busy) channels.add(channel); else channels.delete(channel);
    this.busyChannels.set(id, channels);
    const ids = [...this.busyChannels].filter(([, values]) => values.size).map(([key]) => key);
    if (ids.join("\0") !== this.snapshot.busy.join("\0")) this.set({ ...this.snapshot, busy: ids });
  }
  edit(id: string, source: string, scope?: PlatformResourceScope) {
    if (!this.snapshot.busy.includes(id)) this.set({ ...this.snapshot, drafts: editResourceDraft(this.snapshot.drafts, id, source, scope) });
  }
  review(id: string, accept: boolean) {
    if (!this.snapshot.busy.includes(id)) this.set({ ...this.snapshot, drafts: reviewResourceCandidate(this.snapshot.drafts, id, accept) });
  }
  created(id: string, result: PlatformResourceResult) { this.set({ ...this.snapshot, drafts: resultResourceDraft(this.snapshot.drafts, id, result), contextId: undefined }); }
}

export function platformResourceStore(scope: ClientDraftScope, userId: string, conversationId: string) {
  let scoped = stores.get(scope);
  if (!scoped) { scoped = new Map(); stores.set(scope, scoped); }
  const storageId = storageKey(userId, scope.workspaceId, conversationId);
  const key = `${scope.getSnapshot()}:${storageId}`;
  let store = scoped.get(key);
  if (!store) {
    let storage: Storage | undefined;
    try { if (typeof window !== "undefined" && userId && conversationId) storage = window.sessionStorage; } catch { /* 私密模式保留内存草稿。 */ }
    store = new PlatformResourceStore(scope, storageId, storage);
    scoped.set(key, store);
  }
  return store;
}
