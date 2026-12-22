import { readModes, readStateStream, StateProtocolError, type StateFrame } from "./stream";
import { httpClient } from "../../api/client";
import { ApiClientError, type ApiEnvelope } from "../../api/errors";
import { getConsoleStateEventsUrl } from "../../api/generated/console-state/console-state";
import { getAuthMeGetUrl } from "../../api/generated/identity/identity";
import { notifySessionUnauthorized } from "../session-expiration";
import type { AuthIdentity } from "../types";
import { stateTopics, type StateMode, type StateTopic } from "./query-registry";
import { InvalidationCoordinator } from "./invalidation-coordinator";

export type StateStatus = "connecting" | "live" | "reconnecting" | "degraded" | "legacy" | "suspended" | "offline" | "unauthorized" | "incompatible";
export type InboxIdentityStatus = "verified" | "checking" | "unavailable";
export type StateSnapshot = { status: StateStatus; modes: Partial<Record<StateTopic, StateMode>>; inboxIdentity: InboxIdentityStatus };
const dynamicTopics: StateTopic[] = ["environment.personal", "chat.conversations", "chat.threads", "chat.roles", "tasks.summary"];

/** 每个认证 Shell 一条连接；模式租期绑定 fetch 发起时间，同连接帧不能续租。 */
export class ConsoleStateConnection {
  snapshot: StateSnapshot = { status: "connecting", modes: {}, inboxIdentity: "verified" };
  private listeners = new Set<() => void>();
  private controller?: AbortController;
  private timer?: ReturnType<typeof setTimeout>;
  private rotation?: ReturnType<typeof setTimeout>;
  private expiry?: ReturnType<typeof setTimeout>;
  private heartbeat?: ReturnType<typeof setTimeout>;
  private hidden?: ReturnType<typeof setTimeout>;
  private fallback?: ReturnType<typeof setInterval>;
  private degradation?: ReturnType<typeof setTimeout>;
  private checkpoint?: string;
  private versions: Record<string, unknown> = {};
  private stateEpoch?: string;
  private leaseExpiresAt = 0;
  private leaseExpired = false;
  private failures = 0;
  private stopped = false;
  private sequence = 0;
  private inboxObservers = 0;
  private inboxIdentityRequest?: AbortController;
  private inboxIdentityRetry?: ReturnType<typeof setTimeout>;
  private pollingStatus?: "legacy" | "incompatible";
  private revokedModes = new Set<StateTopic>();
  private configEpoch?: string;
  private retiredConfigEpochs = new Set<string>();
  private acceptedModes: Partial<Record<StateTopic, StateMode>> = {};
  constructor(readonly coordinator: InvalidationCoordinator) {
    coordinator.onAccessRevoked = () => {
      this.stopped = true; this.sequence++; this.clearConnection();
      this.clearInboxIdentityRequest();
      this.pollingStatus = undefined;
      clearTimeout(this.timer); clearTimeout(this.degradation); clearInterval(this.fallback); this.fallback = undefined;
      this.publish("unauthorized", {});
    };
  }
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener); }; };
  getSnapshot = () => this.snapshot;
  covered(topic: StateTopic) { return this.acceptedModes[topic] === "notification"; }
  private publish(status: StateStatus, modes = this.snapshot.modes, inboxIdentity = this.snapshot.inboxIdentity) {
    this.snapshot = { status, modes, inboxIdentity };
    this.coordinator.setHealthRevalidationEnabled(this.covered("environment.personal") && !["legacy", "incompatible", "suspended", "offline", "unauthorized"].includes(status));
    for (const listener of this.listeners) listener();
  }
  start() {
    this.stopped = false;
    this.coordinator.activate();
    // 个人页允许没有 Workspace；User 查询继续 legacy 读取，不建立无作用域的通知流。
    if (!this.coordinator.scope.workspaceId) { this.publish("legacy", {}); return; }
    window.addEventListener("online", this.resume);
    window.addEventListener("offline", this.offline);
    window.addEventListener("pageshow", this.resume);
    document.addEventListener("visibilitychange", this.visibility);
    if (navigator.onLine === false) this.offline(); else void this.connect();
    this.visibility();
  }
  /** 显式重新鉴权会建立新连接；不重挂载页面，也不复用撤权前的快照或游标。 */
  recheckAccess = () => {
    if (this.snapshot.status !== "unauthorized") return;
    this.stop(false, false);
    this.degradation = undefined;
    this.checkpoint = undefined; this.versions = {}; this.stateEpoch = undefined;
    this.acceptedModes = {}; this.leaseExpiresAt = 0; this.leaseExpired = false; this.failures = 0;
    this.publish("connecting", {}, "checking");
    this.start();
    this.coordinator.blockInbox();
  };
  observeInbox() {
    this.inboxObservers++;
    this.recheckInboxIdentity();
    return () => { this.inboxObservers--; };
  }
  recheckInboxIdentity = () => {
    const { status, inboxIdentity } = this.snapshot;
    if (!this.inboxObservers || this.inboxIdentityRequest || inboxIdentity === "verified" || !this.coordinator.isActive || this.coordinator.paused ||
      document.visibilityState === "hidden" || navigator.onLine === false || !["live", "legacy", "incompatible", "degraded"].includes(status)) return;
    clearTimeout(this.inboxIdentityRetry);
    const request = new AbortController();
    this.inboxIdentityRequest = request;
    if (inboxIdentity !== "checking") this.publish(status, this.snapshot.modes, "checking");
    void this.verifyInboxIdentity(request);
  };
  private async verifyInboxIdentity(request: AbortController) {
    try {
      const { data } = await httpClient<ApiEnvelope<AuthIdentity>>(getAuthMeGetUrl(), { method: "GET", cache: "no-store", signal: request.signal });
      if (this.inboxIdentityRequest !== request) return;
      if (typeof data?.userId !== "string" || !data.userId) throw new Error("Missing current identity");
      if (this.coordinator.confirmInboxIdentity(data)) this.publish(this.snapshot.status, this.snapshot.modes, "verified");
    } catch (error) {
      if (this.inboxIdentityRequest !== request) return;
      if (error instanceof ApiClientError && [401, 403].includes(error.status)) {
        this.coordinator.revoke();
        if (error.status === 401) notifySessionUnauthorized();
      } else {
        this.publish(this.snapshot.status, this.snapshot.modes, "unavailable");
        this.inboxIdentityRetry = setTimeout(this.recheckInboxIdentity, 5_000);
      }
    } finally {
      if (this.inboxIdentityRequest === request) this.inboxIdentityRequest = undefined;
    }
  }
  private clearInboxIdentityRequest() {
    this.inboxIdentityRequest?.abort();
    this.inboxIdentityRequest = undefined;
    clearTimeout(this.inboxIdentityRetry);
  }
  private blockInbox() {
    this.clearInboxIdentityRequest();
    this.coordinator.blockInbox();
  }
  private visibility = () => {
    clearTimeout(this.hidden);
    if (document.visibilityState === "hidden") this.hidden = setTimeout(() => this.suspend("suspended"), 30_000);
    else if (this.coordinator.paused) this.resume();
    else this.recheckInboxIdentity();
    this.coordinator.refreshHealthRevalidation();
  };
  private offline = () => this.suspend("offline");
  private suspend(status: "suspended" | "offline") {
    if (this.stopped && !this.pollingStatus) return;
    this.sequence++; this.clearConnection(); clearTimeout(this.timer); clearInterval(this.fallback); this.fallback = undefined; clearTimeout(this.degradation); this.degradation = undefined;
    this.blockInbox();
    this.coordinator.paused = true;
    this.publish(status, {}, "checking");
  }
  private resume = () => {
    if (navigator.onLine === false || document.visibilityState === "hidden") return;
    if (this.pollingStatus && this.coordinator.paused) {
      this.coordinator.resume();
      this.publish(this.pollingStatus, {});
      this.recheckInboxIdentity();
      return;
    }
    if (this.stopped) return;
    this.sequence++; this.clearConnection(); clearTimeout(this.timer); clearInterval(this.fallback); this.fallback = undefined; clearTimeout(this.degradation); this.degradation = undefined;
    this.coordinator.resume(); this.publish("connecting", {}); void this.connect();
  };
  private clearConnection() {
    this.controller?.abort(); clearTimeout(this.rotation); clearTimeout(this.heartbeat);
  }
  private enablePolling(status: "legacy" | "incompatible") {
    this.pollingStatus = status;
    this.stopped = true;
    this.clearConnection(); clearTimeout(this.expiry); clearTimeout(this.degradation); this.degradation = undefined;
    clearInterval(this.fallback); this.fallback = undefined;
    this.publish(status, {});
    this.recheckInboxIdentity();
  }
  private applyModes(frame: StateFrame, started: number) {
    if (performance.now() >= started + 60_000) return;
    const epoch = typeof frame.payload.configEpoch === "string" ? frame.payload.configEpoch : undefined;
    if (epoch && epoch !== this.configEpoch) {
      if (this.retiredConfigEpochs.has(epoch)) return;
      if (this.configEpoch) this.retiredConfigEpochs.add(this.configEpoch);
      this.configEpoch = epoch;
      this.revokedModes.clear();
    }
    const modes = readModes(frame.payload.modes);
    // 同连接撤销后，延迟 mode 不能恢复旧能力；新连接重新验证共享配置。
    for (const topic of stateTopics) {
      if (modes[topic] === "legacy") this.revokedModes.add(topic);
      if (this.revokedModes.has(topic)) modes[topic] = "legacy";
    }
    this.coordinator.revalidateTopics(stateTopics.filter(topic => modes[topic] === "notification" && this.acceptedModes[topic] !== "notification"));
    this.acceptedModes = { ...this.acceptedModes, ...modes };
    if (stateTopics.some(topic => this.covered(topic))) {
      this.leaseExpired = false;
      this.leaseExpiresAt = started + 60_000;
      clearTimeout(this.expiry);
      this.expiry = setTimeout(() => this.expireLease(), Math.max(0, this.leaseExpiresAt - performance.now()));
    } else { clearTimeout(this.expiry); this.leaseExpiresAt = 0; this.leaseExpired = false; }
    this.publish(this.snapshot.status, { ...this.snapshot.modes, ...modes });
  }
  private accept(frame: StateFrame, started: number) {
    if (frame.type === "state.access-revoked") {
      const workspaceOnly = frame.payload.scope === "workspace";
      this.coordinator.revoke(workspaceOnly); this.publish("unauthorized", {}); this.stopped = true; this.clearConnection();
      if (!workspaceOnly) notifySessionUnauthorized("/api/v1/console/state-events");
      return;
    }
    if (frame.type === "state.ready") {
      const next = frame.payload.versions as Record<string, unknown>;
      const epoch = typeof frame.payload.epoch === "string" ? frame.payload.epoch : undefined;
      const epochChanged = epoch !== undefined && this.stateEpoch !== undefined && epoch !== this.stateEpoch;
      this.applyModes(frame, started);
      // 服务端 topics 包含 scope/epoch 重置造成的失效，版本值相同也不能省略。
      const topics = new Set<StateTopic>(Array.isArray(frame.payload.topics) ? frame.payload.topics as StateTopic[] : []);
      if (!Array.isArray(frame.payload.topics)) {
        for (const topic of stateTopics) if (next[topic] !== undefined && next[topic] !== this.versions[topic]) topics.add(topic);
      }
      if (epochChanged) for (const topic of stateTopics) if (this.covered(topic)) topics.add(topic);
      this.coordinator.changed([...topics], epochChanged);
      this.stateEpoch = epoch; this.versions = next;
      clearInterval(this.fallback); this.fallback = undefined; clearTimeout(this.degradation); this.degradation = undefined;
      this.publish("live"); this.coordinator.resume();
      this.recheckInboxIdentity();
    } else if (frame.type === "state.mode") this.applyModes(frame, started);
    else {
      if (typeof frame.payload.workspaceId === "string" && frame.payload.workspaceId !== this.coordinator.scope.workspaceId) throw new StateProtocolError("State scope mismatch");
      // resync/changed 同时携带能力快照，撤销生产者覆盖必须与业务失效一起生效。
      if (frame.payload.modes !== undefined) this.applyModes(frame, started);
      const epoch = typeof frame.payload.epoch === "string" ? frame.payload.epoch : undefined;
      const epochChanged = frame.type === "state.resync" && epoch !== undefined && this.stateEpoch !== undefined && epoch !== this.stateEpoch;
      const rawTopics = Array.isArray(frame.payload.topics) ? frame.payload.topics : [frame.payload.topic];
      if (rawTopics.includes("auth.permissions")) {
        this.coordinator.invalidateAuthIdentity();
      }
      const topics = rawTopics.filter((topic): topic is StateTopic => typeof topic === "string" && (stateTopics as readonly string[]).includes(topic));
      this.coordinator.changed(topics, epochChanged);
      if (epoch !== undefined) this.stateEpoch = epoch;
      if (frame.payload.versions && typeof frame.payload.versions === "object") this.versions = frame.payload.versions as Record<string, unknown>;
      else if (typeof frame.payload.topic === "string") this.versions[frame.payload.topic] = frame.revision;
    }
    if (frame.id) this.checkpoint = frame.id;
  }
  private async connect() {
    if (this.stopped) return;
    const sequence = ++this.sequence;
    this.clearConnection(); this.revokedModes.clear(); this.configEpoch = undefined; this.retiredConfigEpochs.clear();
    const nextStatus = this.snapshot.status === "degraded" || this.leaseExpired ? "degraded" : this.snapshot.status === "reconnecting" ? "reconnecting" : "connecting";
    const preservedModes = !this.leaseExpired && Object.keys(this.acceptedModes).length > 0 ? this.acceptedModes : {};
    this.publish(nextStatus, preservedModes);
    if (this.leaseExpired) this.enterDegraded();
    if (stateTopics.some(topic => this.covered(topic))) this.ensureDegradation();
    const controller = new AbortController(); this.controller = controller;
    const started = performance.now();
    let normalRotation = false;
    const isCurrent = () => sequence === this.sequence && !this.stopped;
    const activity = () => {
      if (!isCurrent()) return;
      clearTimeout(this.heartbeat); this.heartbeat = setTimeout(() => controller.abort(), 45_000);
      if (performance.now() - started >= 30_000) this.failures = 0;
    };
    this.rotation = setTimeout(() => { normalRotation = true; controller.abort(); }, 45_000 + Math.random() * 10_000);
    activity();
    let retryAfter = 0;
    try {
      const headers: Record<string, string> = { Accept: "text/event-stream" };
      if (this.checkpoint) headers["Last-Event-ID"] = this.checkpoint;
      const response = await fetch(getConsoleStateEventsUrl({ workspaceId: this.coordinator.scope.workspaceId }), { headers, credentials: "same-origin", signal: controller.signal });
      if (!isCurrent()) return;
      if (response.status === 401 || response.status === 403) {
        this.coordinator.revoke(); this.publish("unauthorized", {}); this.stopped = true;
        if (response.status === 401) notifySessionUnauthorized("/api/v1/console/state-events");
        return;
      }
      if (response.status === 404) { this.enablePolling("legacy"); return; }
      if (response.status === 429) {
        const value = response.headers.get("Retry-After") ?? "";
        retryAfter = /^\d+$/.test(value) ? Number(value) * 1000 : Math.max(0, Date.parse(value) - Date.now());
      }
      if (!response.ok) throw new Error(`State stream HTTP ${response.status}`);
      if (!response.headers.get("Content-Type")?.includes("text/event-stream") || !response.body) throw new StateProtocolError("Unsupported state stream");
      await readStateStream(response.body, controller.signal, frame => { if (isCurrent() && !controller.signal.aborted) this.accept(frame, started); }, activity);
    } catch (error) {
      if ((error instanceof StateProtocolError || error instanceof SyntaxError) && isCurrent()) this.enablePolling("incompatible");
    } finally {
      if (isCurrent()) {
        clearTimeout(this.rotation); clearTimeout(this.heartbeat);
        if (normalRotation) void this.connect(); else this.retry(retryAfter);
      }
    }
  }
  private retry(retryAfter: number) {
    if (this.stopped) return;
    this.blockInbox();
    this.publish(this.snapshot.status === "degraded" ? "degraded" : "reconnecting", this.snapshot.modes, "checking");
    this.recheckInboxIdentity();
    this.ensureDegradation();
    const delay = Math.max(retryAfter || 0, Math.min(30_000, 1000 * 2 ** Math.min(this.failures++, 5)) * (0.8 + Math.random() * 0.4));
    this.timer = setTimeout(() => { void this.connect(); }, delay);
  }
  private ensureDegradation() {
    if (!this.degradation && this.snapshot.status !== "degraded") this.degradation = setTimeout(() => {
      this.degradation = undefined; this.enterDegraded();
    }, 30_000);
  }
  private enterDegraded() {
    this.publish("degraded", {});
    this.recheckInboxIdentity();
    if (!this.fallback) this.fallback = setInterval(() => {
      if (document.visibilityState === "hidden" || navigator.onLine === false) return;
      this.coordinator.revalidateTopics(dynamicTopics.filter(topic => this.covered(topic)));
    }, 30_000);
  }
  private expireLease() {
    if (this.stopped || performance.now() < this.leaseExpiresAt) return;
    this.leaseExpired = true;
    // 配置目录也在租约到期时补一次快照；之后只恢复动态资源，不做目录定时轮询。
    this.coordinator.revalidateTopics(stateTopics.filter(topic => this.covered(topic) && (!this.fallback || !dynamicTopics.includes(topic))));
    if (!["suspended", "offline"].includes(this.snapshot.status)) this.enterDegraded();
  }
  stop(workspaceOnly = false, clearScope = true) {
    this.stopped = true; this.sequence++;
    this.clearInboxIdentityRequest();
    this.snapshot = { ...this.snapshot, inboxIdentity: "verified" };
    this.pollingStatus = undefined;
    this.clearConnection(); clearTimeout(this.expiry); clearTimeout(this.timer); clearTimeout(this.hidden); clearTimeout(this.degradation); clearInterval(this.fallback); this.fallback = undefined;
    window.removeEventListener("online", this.resume); window.removeEventListener("offline", this.offline); window.removeEventListener("pageshow", this.resume); document.removeEventListener("visibilitychange", this.visibility);
    this.coordinator.dispose(workspaceOnly, clearScope);
  }
}
