import { createContext, useContext, useSyncExternalStore } from "react";
import { CancelledError } from "@tanstack/react-query";

/** 私有草稿与 Query 使用同一访问生命周期；清空内容同时使旧异步回调失效。 */
export class ClientDraftScope {
  private epoch = 0;
  private active: boolean;
  private listeners = new Set<() => void>();
  private cleanups = new Set<() => void>();
  constructor(readonly userId: string, readonly workspaceId: string) { this.active = Boolean(userId); }
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener); }; };
  getSnapshot = () => this.epoch;
  get isActive() { return this.active; }
  capture() {
    const epoch = this.epoch;
    return () => this.active && epoch === this.epoch;
  }
  assertCurrent(valid: () => boolean) { if (!valid()) throw new CancelledError({ silent: true }); }
  onClear(cleanup: () => void) { this.cleanups.add(cleanup); return () => { this.cleanups.delete(cleanup); }; }
  activate() {
    if (this.active) return;
    this.active = true;
    this.epoch++;
    this.listeners.forEach(listener => listener());
  }
  clear() {
    if (!this.active) return;
    this.active = false;
    this.epoch++;
    const cleanups = [...this.cleanups];
    this.cleanups.clear();
    cleanups.forEach(cleanup => cleanup());
    this.listeners.forEach(listener => listener());
  }
}

export const ClientDraftScopeContext = createContext<ClientDraftScope | undefined>(undefined);
const scopes = new Map<string, ClientDraftScope>();

/** 保留已失效 scope 作为屏障，卸载后的迟到操作不能回退到无身份草稿。 */
export function registerClientDraftScope(scope: ClientDraftScope) {
  if (scopes.get(scope.workspaceId) !== scope) scopes.get(scope.workspaceId)?.clear();
  scopes.set(scope.workspaceId, scope);
  if (scope.userId) scope.activate();
}

export function currentClientDraftScope(workspaceId: string) {
  let scope = scopes.get(workspaceId);
  if (!scope) { scope = new ClientDraftScope("standalone", workspaceId); scopes.set(workspaceId, scope); }
  return scope;
}

/** 独立页面/fixture 沿用内存合同；正式 Shell 始终提供显式 owner。 */
export function useClientDraftScope(workspaceId: string) {
  const context = useContext(ClientDraftScopeContext);
  const scope = context ?? currentClientDraftScope(workspaceId);
  useSyncExternalStore(scope.subscribe, scope.getSnapshot);
  return scope;
}
