const assert = require("node:assert/strict");
const test = require("node:test");
const { ClaudeContextReporter, contextSegments } = require("./claude-context.cjs");

const summary = { categories: [
  { name: "System prompt", tokens: 20, kind: "used" },
  { name: "Skills", tokens: 30, kind: "used" },
  { name: "MCP tools", tokens: 50, kind: "used" },
] };
function deferred() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

test("只计算窗口内分类，未知 used 分类保留，分段之和严格等于采样总量", () => {
  const segments = contextSegments({ categories: [...summary.categories,
    { name: "MCP tools", tokens: 99999, kind: "deferred" },
    { name: "Skills", tokens: 99999, kind: "buffer" },
    { name: "Messages", tokens: 99999, kind: "free" },
    { name: "New used category", tokens: 1, kind: "used" },
  ] }, 101);
  assert.deepEqual(segments, [...summary.categories.map((row) => ({ category: row.name === "Skills" ? "skills" : row.name === "MCP tools" ? "mcp_tools" : "system_prompt", tokens: row.tokens })), { category: "other", tokens: 1 }]);
  assert.deepEqual(contextSegments(summary, 0), []);
  assert.deepEqual(contextSegments({}, 100), []);
  assert.equal(contextSegments(summary, 13).reduce((sum, row) => sum + row.tokens, 0), 13);
});

test("仅总量更新保留旧归因、独立时点和分母；下一次成功恢复当前明细", async () => {
  let now = new Date("2026-10-10T16:00:00Z");
  const changes = [];
  const reporter = new ClaudeContextReporter({ now: () => now, onChange: () => changes.push(reporter.metadata()) });
  reporter.observe(100, "claude", "message-1");
  await reporter.refresh({ getContextUsage: async () => summary });
  assert.equal(reporter.metadata().status, "available");
  now = new Date("2026-10-10T16:01:00Z");
  reporter.observe(120, "claude", "message-2");
  const previous = reporter.metadata();
  assert.equal(previous.status, "stale");
  assert.equal(previous.usedTokens, 100);
  assert.equal(previous.observedAt, "2026-10-10T16:00:00.000Z");
  assert.equal(previous.usageObservedAt, now.toISOString());
  assert.equal(previous.segments.reduce((sum, row) => sum + row.tokens, 0), 100);
  await reporter.refresh({ getContextUsage: async () => summary }, true);
  assert.equal(reporter.metadata().status, "available");
  assert.equal(reporter.metadata().usedTokens, 120);
  assert.equal(changes.length, 2);
  reporter.close();
});

test("展示超时不堆积控制请求，晚到成功仍可恢复", async () => {
  const response = deferred();
  let calls = 0, changes = 0;
  const reporter = new ClaudeContextReporter({ timeoutMs: 5, onChange: () => changes++ });
  const query = { getContextUsage: () => { calls++; return response.promise; } };
  reporter.observe(100, "claude", "m1");
  await reporter.refresh(query);
  assert.equal(reporter.metadata().reason, "timeout");
  await reporter.refresh(query, true);
  assert.equal(calls, 1);
  response.resolve(summary);
  await new Promise(setImmediate);
  assert.equal(reporter.metadata().status, "available");
  assert.equal(changes, 2);
  reporter.close();
});

test("真实会话的估算与供应商总量交替校正时保留上次明细", async () => {
  const reporter = new ClaudeContextReporter({ onChange: () => {} });
  reporter.observe(42163, "deepseek-v4-pro", "m1");
  await reporter.refresh({ getContextUsage: async () => summary });
  for (const used of [21587, 42251, 21736]) {
    reporter.observe(used, "deepseek-v4-pro", "m2");
    const metadata = reporter.metadata();
    assert.equal(metadata.status, "stale");
    assert.equal(metadata.usedTokens, 42163);
    assert.equal(metadata.segments.reduce((sum, row) => sum + row.tokens, 0), 42163);
  }
  await reporter.refresh({ getContextUsage: async () => summary }, true);
  assert.equal(reporter.metadata().status, "available");
  assert.equal(reporter.metadata().usedTokens, 21736);
  reporter.close();
});

test("换模型和 SDK 压缩/重置事件均清除旧归因，忽略 reset 前的异步响应", async () => {
  const response = deferred();
  const reporter = new ClaudeContextReporter({ onChange: () => {} });
  reporter.observe(100, "a", "m1");
  const waiting = reporter.refresh({ getContextUsage: () => response.promise });
  reporter.observe(100, "b", "m2");
  response.resolve(summary);
  await waiting;
  assert.equal(reporter.metadata().status, "unavailable");
  await reporter.refresh({ getContextUsage: async () => summary }, true);
  reporter.observe(90, "b", "m3");
  assert.equal(reporter.metadata().status, "stale");
  reporter.reset();
  assert.equal(reporter.metadata().segments, undefined);
  await reporter.refresh({ getContextUsage: async () => summary }, true);
  reporter.reset();
  assert.equal(reporter.metadata().status, "unavailable");
  reporter.close();
});

test("相同 Token 数的新模型调用仍标明旧快照，错误和不支持具有可见状态", async () => {
  const reporter = new ClaudeContextReporter({ onChange: () => {} });
  reporter.observe(100, "claude", "m1");
  await reporter.refresh({ getContextUsage: async () => summary });
  reporter.observe(100, "claude", "m2");
  assert.equal(reporter.metadata().status, "stale");
  await reporter.refresh({ getContextUsage: async () => { throw new Error("unavailable"); } }, true);
  assert.equal(reporter.metadata().reason, "error");
  assert.equal(reporter.metadata().usedTokens, 100);
  reporter.reset();
  await reporter.refresh({});
  assert.equal(reporter.metadata().reason, "unsupported");
  await reporter.refresh({ getContextUsage: async () => ({ categories: [] }) }, true);
  assert.equal(reporter.metadata().reason, "empty");
  assert.equal(reporter.observe(-1, "claude", "m3"), false);
  reporter.close();
});

test("会话关闭后不发布异步结果；通知失败由拥有者记录", async () => {
  const response = deferred();
  let changes = 0, errors = 0;
  const reporter = new ClaudeContextReporter({ onChange: () => { changes++; throw new Error("delivery"); }, onError: () => errors++ });
  reporter.observe(100, "claude", "m1");
  await reporter.refresh({ getContextUsage: async () => summary });
  assert.equal(errors, 1);
  const waiting = reporter.refresh({ getContextUsage: () => response.promise }, true);
  reporter.close();
  await waiting;
  response.resolve(summary);
  await new Promise(setImmediate);
  assert.equal(changes, 1);
  await reporter.refresh({});
});
