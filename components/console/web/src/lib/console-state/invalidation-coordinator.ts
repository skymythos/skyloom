import { CancelledError, type InvalidateQueryFilters, type QueryClient, type QueryKey } from "@tanstack/react-query";
import { AUTH_ME_QUERY_KEY } from "../auth-api";
import type { AuthIdentity } from "../types";
import { isInboxQuery, matchesScope, personalEnvironmentKey, queryTopic, userScopedTopic, type StateScope, type StateTopic } from "./query-registry";

type PullState = { dirty: number; clean: number; started: number; timer?: ReturnType<typeof setTimeout>; recovering?: boolean };

function environmentHealthDeadline(data: unknown, updatedAt: number): number | undefined {
  const environment = Array.isArray(data) ? data[0] : undefined;
  if (!environment?.ready || environment.desiredState === "stopped") return;
  const services: { id?: string; health?: { checkedAt?: string } }[] = Array.isArray(environment.managedServices) ? environment.managedServices : [];
  const checkedAt = Date.parse(services.find(service => service.id === "workspace-api")?.health?.checkedAt ?? "");
  // 服务端每 15 秒探测；提前 15 秒补快照，保持 readiness 的 45 秒有效期。
  return Number.isFinite(checkedAt) ? checkedAt + 30_000 : updatedAt + 15_000;
}

/** QueryClient 负责同 key 去重；本协调器额外保留请求期间收到的新 dirty，成功后执行尾拉。 */
export class InvalidationCoordinator {
  private entries = new Map<string, PullState>();
  private epoch = 0;
  private disposed = false;
  private revoked = false;
  private activated = false;
  private pausedValue = false;
  private inboxBlocked = false;
  private inboxAwaitingRead = new WeakSet<object>();
  private healthRefreshEnabled = false;
  private healthTimer?: ReturnType<typeof setTimeout>;
  private healthRetryAt = 0;
  private unsubscribeCache?: () => void;
  onAccessRevoked?: () => void;
  constructor(private client: QueryClient, readonly scope: StateScope) {}
  private entry(key: QueryKey) {
    const hash = JSON.stringify(key);
    let entry = this.entries.get(hash);
    if (!entry) { entry = { dirty: 0, clean: 0, started: -Infinity }; this.entries.set(hash, entry); }
    return entry;
  }
  activate() {
    this.activated = true; this.disposed = false; this.revoked = false; this.paused = false;
    this.inboxBlocked = false;
    this.unsubscribeCache ??= this.client.getQueryCache().subscribe((event) => {
      if (event.type === "updated" && event.action.type === "success" && !event.action.manual && !this.inboxBlocked) {
        this.inboxAwaitingRead.delete(event.query);
      }
      if (!event?.query || queryTopic(event.query.queryKey) === "environment.personal") {
        this.refreshHealthRevalidation();
      }
    });
  }
  get paused() { return this.pausedValue; }
  set paused(value: boolean) { this.pausedValue = value; this.refreshHealthRevalidation(); }
  get isActive() { return this.activated && !this.disposed && !this.revoked; }
  get accessEpoch() { return this.epoch; }
  setHealthRevalidationEnabled(enabled: boolean) {
    this.healthRefreshEnabled = enabled;
    this.refreshHealthRevalidation();
  }
  /** 通知不携带探测心跳；同 User 的所有 observer 共用一个健康快照到期计时器。 */
  refreshHealthRevalidation() {
    clearTimeout(this.healthTimer); this.healthTimer = undefined;
    if (!this.healthRefreshEnabled || !this.isActive || this.paused || document.visibilityState === "hidden" || navigator.onLine === false) return;
    const key = personalEnvironmentKey(this.scope.userId);
    const query = this.client.getQueryCache().find({ queryKey: key, exact: true });
    if (!query?.isActive() || query.state.fetchStatus !== "idle") return;
    const deadline = environmentHealthDeadline(query.state.data, query.state.dataUpdatedAt);
    if (deadline === undefined) return;
    this.healthTimer = setTimeout(() => {
      this.healthTimer = undefined;
      this.healthRetryAt = Date.now() + 15_000;
      this.invalidate({ queryKey: key, exact: true });
    }, Math.max(0, deadline - Date.now(), this.healthRetryAt - Date.now()));
  }
  assertCurrent(epoch: number) {
    if (this.disposed || this.revoked || epoch !== this.epoch) throw new CancelledError({ silent: true });
  }
  blockInbox() {
    this.inboxBlocked = true;
    const filters = { predicate: ({ queryKey }: { queryKey: QueryKey }) => isInboxQuery(queryKey) && matchesScope(queryKey, this.scope) };
    for (const query of this.client.getQueryCache().findAll(filters)) this.inboxAwaitingRead.add(query);
    void this.client.cancelQueries(filters);
  }
  hasCurrentInboxData(key: QueryKey) {
    if (this.inboxBlocked || !matchesScope(key, this.scope)) return false;
    const query = this.client.getQueryCache().find({ queryKey: key, exact: true });
    return !query || !this.inboxAwaitingRead.has(query);
  }
  confirmInboxIdentity(identity: AuthIdentity) {
    const currentUserId = this.client.getQueryData<AuthIdentity>(AUTH_ME_QUERY_KEY)?.userId;
    if (currentUserId && currentUserId !== this.scope.userId) {
      this.revoke();
      return false;
    }
    if (identity.userId !== this.scope.userId) {
      void this.client.cancelQueries({ queryKey: AUTH_ME_QUERY_KEY, exact: true });
      this.revoke();
      this.client.setQueryData(AUTH_ME_QUERY_KEY, identity);
      return false;
    }
    this.inboxBlocked = false;
    this.revalidateTopics([], true);
    return true;
  }
  async read<T>(key: QueryKey, read: () => Promise<T>, signal?: AbortSignal): Promise<T> {
    const access = this.epoch;
    this.assertCurrent(access);
    if (isInboxQuery(key) && (this.inboxBlocked || !matchesScope(key, this.scope))) {
      void this.client.cancelQueries({ queryKey: key, exact: true });
      throw new CancelledError({ revert: true });
    }
    signal?.throwIfAborted();
    const entry = this.entry(key), dirty = entry.dirty;
    entry.started = performance.now();
    if (this.healthRefreshEnabled && queryTopic(key) === "environment.personal") this.healthRetryAt = Date.now() + 15_000;
    let result: T;
    try { result = await read(); }
    catch (error) {
      this.assertCurrent(access);
      signal?.throwIfAborted();
      if (error && typeof error === "object" && "status" in error && [401, 403].includes(Number(error.status))) this.revoke();
      throw error;
    }
    this.assertCurrent(access);
    signal?.throwIfAborted();
    entry.clean = dirty;
    // 让 React Query 先提交本次结果，再发起尾部读取，避免复用刚结束的 Promise。
    if (entry.dirty > dirty) this.schedule(key, entry);
    return result;
  }
  changed(topics: StateTopic | readonly StateTopic[], inboxNeedsRevalidation = false) {
    const changedTopics = typeof topics === "string" ? [topics] : topics;
    this.revalidateTopics(changedTopics, inboxNeedsRevalidation || changedTopics.includes("tasks.summary") || changedTopics.includes("chat.conversations"));
  }
  revalidateTopics(topics: readonly StateTopic[], includeInbox = false) {
    if (!topics.length && !includeInbox) return;
    this.invalidate({ predicate: ({ queryKey }) => {
      if (includeInbox && isInboxQuery(queryKey)) return true;
      const topic = queryTopic(queryKey);
      return topic !== undefined && topics.includes(topic);
    } });
  }
  invalidateAuthIdentity() {
    if (!this.isActive || this.paused) return;
    void this.client.invalidateQueries({ queryKey: AUTH_ME_QUERY_KEY, exact: true });
  }
  invalidate(filters: InvalidateQueryFilters = {}) {
    for (const query of this.client.getQueryCache().findAll(filters)) {
      if (!matchesScope(query.queryKey, this.scope)) continue;
      const entry = this.entry(query.queryKey);
      entry.dirty++;
      void this.client.invalidateQueries({ queryKey: query.queryKey, exact: true, refetchType: "none" });
      if (filters.refetchType !== "none") this.schedule(query.queryKey, entry);
    }
  }
  private schedule(key: QueryKey, entry: PullState, recovering = false) {
    if (this.disposed || (entry.timer && (!entry.recovering || recovering))) return;
    // 真正的状态通知可提前恢复退避；保留普通通知的合并窗口。
    clearTimeout(entry.timer);
    entry.recovering = recovering;
    entry.timer = setTimeout(() => {
      entry.timer = undefined;
      if (this.paused || this.disposed || this.revoked || (this.inboxBlocked && isInboxQuery(key)) || entry.dirty <= entry.clean) return;
      const query = this.client.getQueryCache().find({ queryKey: key, exact: true });
      if (!query?.isActive()) return;
      if (query.state.fetchStatus === "fetching") return;
      void this.client.refetchQueries({ queryKey: key, exact: true, type: "active" }, { cancelRefetch: false });
    }, Math.max(200, 1000 - (performance.now() - entry.started), recovering && queryTopic(key) === "environment.personal" ? this.healthRetryAt - Date.now() : 0));
  }
  resume() {
    this.paused = false;
    for (const query of this.client.getQueryCache().findAll({ predicate: query => matchesScope(query.queryKey, this.scope) })) {
      const entry = this.entry(query.queryKey);
      if (entry.dirty > entry.clean) this.schedule(query.queryKey, entry, true);
    }
  }
  revoke(workspaceOnly = false, notify = true) {
    this.epoch++;
    this.revoked = true;
    this.refreshHealthRevalidation();
    if (workspaceOnly) {
      const userQueries = this.client.getQueryCache().findAll({ predicate: query => {
        const topic = queryTopic(query.queryKey);
        return query.state.fetchStatus === "fetching" && matchesScope(query.queryKey, this.scope) && Boolean(topic && userScopedTopic(topic));
      } });
      // User 快照跨 Workspace 保留，但在途读取仍由旧协调器拥有；取消并回退成功值，再交给新 scope 读取。
      for (const query of userQueries) {
        void this.client.cancelQueries({ queryKey: query.queryKey, exact: true });
        void this.client.invalidateQueries({ queryKey: query.queryKey, exact: true, refetchType: "none" });
      }
    }
    const predicate = (query: { queryKey: QueryKey }) => {
      if (!workspaceOnly) return !(query.queryKey[0] === "auth" && query.queryKey[1] === "me");
      if (isInboxQuery(query.queryKey)) return matchesScope(query.queryKey, this.scope);
      return Boolean(this.scope.workspaceId && query.queryKey.includes(this.scope.workspaceId)) && !["environment.personal"].includes(queryTopic(query.queryKey) ?? "");
    };
    void this.client.cancelQueries({ predicate });
    this.client.removeQueries({ predicate });
    if (notify) this.onAccessRevoked?.();
  }
  dispose(workspaceOnly = false, clearScope = true) {
    this.disposed = true;
    this.unsubscribeCache?.(); this.unsubscribeCache = undefined;
    this.refreshHealthRevalidation();
    for (const entry of this.entries.values()) { clearTimeout(entry.timer); entry.timer = undefined; }
    if (clearScope) this.revoke(workspaceOnly, false);
    else { this.epoch++; this.revoked = true; }
  }
}
