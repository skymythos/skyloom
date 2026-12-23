import { useSyncExternalStore } from "react";
import { useClientDraftScope, type ClientDraftScope } from "./client-draft-scope";
import type { EnvironmentVariableDraft } from "./environment-config-api";

type PersonalEnvironmentDrafts = Record<string, EnvironmentVariableDraft>;

/** 个人值只在当前访问生命周期内共享；切页不丢输入，退出或撤权立即清除。 */
class PersonalEnvironmentDraftStore {
  private drafts: PersonalEnvironmentDrafts = {};
  private listeners = new Set<() => void>();
  constructor(private readonly scope: ClientDraftScope) { scope.onClear(() => this.clear()); }
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener); }; };
  snapshot = () => this.drafts;
  update(key: string, draft?: EnvironmentVariableDraft) {
    if (!this.scope.isActive) return;
    const next = { ...this.drafts };
    if (draft) next[key] = draft;
    else delete next[key];
    this.drafts = next;
    this.listeners.forEach(listener => listener());
  }
  submitted(submitted: PersonalEnvironmentDrafts) {
    for (const [key, draft] of Object.entries(submitted)) if (this.drafts[key] === draft) this.update(key);
  }
  private clear() { this.drafts = {}; this.listeners.forEach(listener => listener()); }
}

const stores = new WeakMap<ClientDraftScope, Map<string, PersonalEnvironmentDraftStore>>();
export function personalEnvironmentDraftStore(scope: ClientDraftScope, userId: string, environmentId: string) {
  let owned = stores.get(scope);
  if (!owned) { owned = new Map(); stores.set(scope, owned); scope.onClear(() => stores.delete(scope)); }
  const key = JSON.stringify([userId, environmentId]);
  let store = owned.get(key);
  if (!store) { store = new PersonalEnvironmentDraftStore(scope); owned.set(key, store); }
  return store;
}

export function usePersonalEnvironmentDrafts(workspaceId: string, userId: string, environmentId: string) {
  const scope = useClientDraftScope(workspaceId);
  const store = personalEnvironmentDraftStore(scope, userId, environmentId);
  const drafts = useSyncExternalStore(store.subscribe, store.snapshot);
  return { drafts, store, scope };
}
