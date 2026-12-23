import { useEffect, useMemo, useSyncExternalStore } from "react";
import { useClientDraftScope, type ClientDraftScope } from "../lib/client-draft-scope";

export type RepositoryAddDraft = {
  id: string;
  url: string;
  connectorId?: string;
  directory: string;
  rewriteDirectory?: boolean;
  branch: string;
  advanced?: boolean;
  status: "draft" | "submitting" | "error";
  errorCode?: string;
  unknownResult?: boolean;
  command?: { fingerprint: string; requestId: string };
};
type AddState = {
  open: boolean;
  mode: "catalog" | "url";
  connectorId: string;
  urls: string;
  drafts: RepositoryAddDraft[];
  acceptedURLs: string[];
  submitting: boolean;
};
const initialState = (): AddState => ({ open: false, mode: "catalog", connectorId: "", urls: "", drafts: [], acceptedURLs: [], submitting: false });

/** 请求身份与草稿共用登录作用域；关闭弹窗不会丢失未知结果的重试身份。 */
class RepositoryAddDraftStore {
  private value = initialState();
  private listeners = new Set<() => void>();
  private detach: () => void;
  private active = true;
  readonly isCurrent: () => boolean;
  constructor(scope: ClientDraftScope, persistent = true) {
    const valid = scope.capture();
    this.isCurrent = () => this.active && valid();
    this.detach = persistent ? scope.onClear(() => { this.active = false; this.value = initialState(); this.listeners.forEach(listener => listener()); }) : () => {};
  }
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener); }; };
  snapshot = () => this.value;
  resume = () => { this.active = true; };
  dispose = () => { this.active = false; this.detach(); };
  update = (change: (current: AddState) => AddState) => {
    if (!this.isCurrent()) return;
    this.value = change(this.value);
    this.listeners.forEach(listener => listener());
  };
}
const stores = new WeakMap<ClientDraftScope, Map<string, RepositoryAddDraftStore>>();
function scopedStore(scope: ClientDraftScope, key: string) {
  let partition = stores.get(scope);
  if (!partition) {
    partition = new Map();
    stores.set(scope, partition);
    scope.onClear(() => stores.delete(scope));
  }
  let store = partition.get(key);
  if (!store || !store.isCurrent()) {
    store?.dispose();
    store = new RepositoryAddDraftStore(scope);
    partition.set(key, store);
  }
  return store;
}
export function useRepositoryAddDraft(workspaceId: string, userId: string | undefined, projectId: string, environmentKey: string) {
  const scope = useClientDraftScope(workspaceId);
  const ownerId = userId || scope.userId;
  const key = JSON.stringify([ownerId, workspaceId, projectId, environmentKey]);
  const epoch = scope.getSnapshot();
  // 独立组件没有登录 owner，只保留当前挂载的草稿，不扩大为匿名全局缓存。
  const store = useMemo(() => scope.userId === "standalone" ? new RepositoryAddDraftStore(scope, false) : scopedStore(scope, key), [scope, key, epoch]);
  useEffect(() => {
    if (scope.userId !== "standalone") return;
    store.resume();
    return store.dispose;
  }, [scope, store]);
  const state = useSyncExternalStore(store.subscribe, store.snapshot);
  return { state, store, ownerId };
}
