const CATEGORIES = {
  "System prompt": "system_prompt",
  "System tools": "tools",
  "MCP tools": "mcp_tools",
  "Memory files": "rules",
  Skills: "skills",
  "Custom agents": "agents",
  Messages: "messages",
};

// summary 使用 SDK 本地估算。只计窗口内的 used 行；未知 used 行保留为 other，
// 不把 free、压缩预留或延迟加载的工具摊入已使用上下文。
function contextSegments(usage, used) {
  const totals = new Map();
  for (const row of activeContextRows(usage)) {
    const category = CATEGORIES[row.name] ?? "other";
    totals.set(category, (totals.get(category) ?? 0) + row.tokens);
  }
  const total = [...totals.values()].reduce((sum, tokens) => sum + tokens, 0);
  if (!total || !Number.isSafeInteger(used) || used <= 0) return [];
  const scaled = [...totals].map(([category, tokens]) => {
    const exact = tokens * used / total;
    return { category, tokens: Math.floor(exact), fraction: exact % 1 };
  });
  let remainder = used - scaled.reduce((sum, row) => sum + row.tokens, 0);
  for (const row of [...scaled].sort((a, b) => b.fraction - a.fraction)) {
    if (remainder-- <= 0) break;
    row.tokens++;
  }
  return scaled.filter((row) => row.tokens > 0).map(({ category, tokens }) => ({ category, tokens }));
}

function activeContextRows(usage) {
  return (usage?.categories ?? []).filter((row) => row.kind === "used" && !row.isDeferred && Number.isFinite(row.tokens) && row.tokens > 0);
}

// 一个 reporter 属于一个 SDK 会话。明细保留采集时的总量与时间，后续仅总量
// 更新不会清除它；模型变化、SDK 压缩/重置事件会失效旧归因。
// 估算与供应商总量校正也会下降，不能单凭总量下降推断压缩。
// single-flight 在展示超时后仍保留，避免向串行 SDK 堆积控制请求。
class ClaudeContextReporter {
  constructor({ onChange, onError = () => {}, now = () => new Date(), timeoutMs = 3000, intervalMs = 1000 }) {
    this.onChange = onChange;
    this.onError = onError;
    this.now = now;
    this.timeoutMs = timeoutMs;
    this.intervalMs = intervalMs;
    this.epoch = 0;
    this.used = 0;
    this.reason = "pending";
  }

  observe(used, model, measurement) {
    if (!Number.isSafeInteger(used) || used < 0) return false;
    if (this.needsReset(model)) this.reset();
    const changed = used !== this.used || model !== this.model || measurement !== this.measurement;
    if (changed || !this.usageObservedAt) this.usageObservedAt = this.now().toISOString();
    this.used = used;
    this.model = model;
    this.measurement = measurement;
    return changed && used > 0;
  }

  needsReset(model) {
    return this.model !== undefined && model !== this.model;
  }

  metadata() {
    const snapshot = this.snapshot;
    const current = snapshot && snapshot.usedTokens === this.used && snapshot.measurement === this.measurement;
    return {
      schemaVersion: 1,
      usageObservedAt: this.usageObservedAt,
      status: snapshot ? current ? "available" : "stale" : "unavailable",
      reason: current ? undefined : this.reason,
      estimated: true,
      ...(snapshot && { observedAt: snapshot.observedAt, usedTokens: snapshot.usedTokens, segments: snapshot.segments }),
    };
  }

  // 不等待模型网络请求：summary 只读本地状态。超时仍发可见失败状态；
  // 晚到的成功响应允许恢复，但 reset 前发出的结果永远不能复活旧明细。
  refresh(query, force = false) {
    if (this.closed || this.used <= 0) return Promise.resolve();
    if (this.pending) return this.pending.wait;
    if (!force && this.lastAttempt && this.now().getTime() - this.lastAttempt < this.intervalMs) return Promise.resolve();
    if (typeof query.getContextUsage !== "function") {
      this.reason = "unsupported";
      return this.publish();
    }
    this.lastAttempt = this.now().getTime();
    this.reason = "pending";
    const sample = { usedTokens: this.used, measurement: this.measurement, observedAt: this.now().toISOString(), epoch: this.epoch };
    let release;
    const request = { wait: new Promise((resolve) => { release = resolve; }), release };
    request.timer = setTimeout(() => {
      if (sample.epoch === this.epoch && !this.closed) {
        this.reason = "timeout";
        void this.publish();
      }
      request.release();
    }, this.timeoutMs);
    this.pending = request;
    Promise.resolve().then(() => query.getContextUsage({ detail: "summary" }))
      .then((usage) => this.accept(usage, sample), () => this.fail(sample))
      .finally(() => {
        clearTimeout(request.timer);
        if (this.pending === request) this.pending = undefined;
        request.release();
      });
    return request.wait;
  }

  async accept(usage, sample) {
    if (this.closed || sample.epoch !== this.epoch) return;
    const segments = contextSegments(usage, sample.usedTokens);
    if (segments.length) this.snapshot = { ...sample, segments };
    this.reason = segments.length ? "pending" : "empty";
    await this.publish();
  }

  async fail(sample) {
    if (this.closed || sample.epoch !== this.epoch) return;
    this.reason = "error";
    await this.publish();
  }

  async publish() {
    if (this.closed) return;
    try {
      await this.onChange();
    } catch (error) {
      this.onError(error);
    }
  }

  reset() {
    this.epoch++;
    this.snapshot = undefined;
    this.reason = "pending";
    this.lastAttempt = undefined;
  }

  close() {
    this.closed = true;
    if (this.pending) {
      clearTimeout(this.pending.timer);
      this.pending.release();
    }
  }
}

module.exports = { ClaudeContextReporter, contextSegments };
