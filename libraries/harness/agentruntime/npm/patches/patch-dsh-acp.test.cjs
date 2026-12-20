const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const vm = require("node:vm");
const { test } = require("node:test");
const { patchDeepSeekACP } = require("./patch-dsh-acp.cjs");

const resumeSource = `class AcpSession {
  constructor(ctx, agent) { this.agent = agent; this.ctx = ctx; this.outputTail = Promise.resolve(); this.notify = async () => {}; }
  drainUpdates() { return this.outputTail; }
\tstatic async resume(ctx, options) {
\t\treturn new AcpSession(ctx, await ctx.agents.resume({
\t\t\tresumeSessionId: options.sessionId,
\t\t\tagentOptions: options.agentOptions,
\t\t\tsignal: options.signal,
\t\t\tsetup: (agentCtx) => composeAgent(agentCtx, options)
\t\t}), options.notify);
\t}
\tonSessionEvent(session, event) {
\t\tif (event.type === "turn/start" && this.inflight?.turn !== void 0) {
\t\t\tthis.inflight.turn = event.data.turn;
\t\t\tthis.inflight.endReason = void 0;
\t\t}
\t\ttry {
\t\t\tif (event.type === "assistant/message") {
\t\t\t\tconst inflight = this.inflight?.turn === event.data.turn ? this.inflight : void 0;
\t\t\t\tconst delivery = this.outputTail.then(async () => {
\t\t\t\t\tfor (const update of await assistantUpdates(this.ctx, session, event)) await this.notify({
\t\t\t\t\t\tsessionId: this.agent.session.id,
\t\t\t\t\t\tupdate
\t\t\t\t\t});
\t\t\t\t});
\t\t\t\tthis.outputTail = delivery.catch((error) => {
\t\t\t\t\tconst failure = error;
\t\t\t\t\tif (inflight !== void 0) inflight.outputError ??= failure;
\t\t\t\t\tthis.ctx.logger.warn(\`acp: assistant output conversion failed: \${errorChain(error)}\`);
\t\t\t\t});
\t\t\t} else if (event.type === "tool/call") {
\t\t\t\tconst previous = this.outputTail;
\t\t\t\tthis.outputTail = previous.then(() => this.notify({
\t\t\t\t\tsessionId: this.agent.session.id,
\t\t\t\t\tupdate: toolCallUpdate(event)
\t\t\t\t})).catch((error) => {
\t\t\t\t\tthis.ctx.logger.warn(\`acp: tool-call update delivery failed: \${errorChain(error)}\`);
\t\t\t\t});
\t\t\t} else if (event.type === "tool/result") {
\t\t\t\tconst previous = this.outputTail;
\t\t\t\tthis.outputTail = previous.then(async () => this.notify({
\t\t\t\t\tsessionId: this.agent.session.id,
\t\t\t\t\tupdate: await toolResultUpdate(this.ctx, event)
\t\t\t\t})).catch((error) => {
\t\t\t\t\tthis.ctx.logger.warn(\`acp: tool-result update delivery failed: \${errorChain(error)}\`);
\t\t\t\t});
\t\t\t}
\t\t} finally {
\t\t\tconst inflight = this.inflight;
\t\t\tif (inflight !== void 0 && event.type === "turn/end" && inflight.turn === event.data.turn) {
\t\t\t\tinflight.endReason = event.data.reason;
\t\t\t\tinflight.agentError = void 0;
\t\t\t}
\t\t}
\t}
}
function registerApproval(ctx, ownedRecord, conn, methods) {
\tctx.on("approval/request", (request, next) => {
\t\tconst record = ownedRecord(request.agent);
\t\tif (record === void 0 || request.callId === void 0) return next();
\t\tconst callId = request.callId;
\t\treturn record.drainUpdates().then(() => {
\t\t\tconst params = {
\t\t\t\tsessionId: record.agent.session.id,
\t\t\t\ttoolCall: { toolCallId: callId },
\t\t\t\toptions: [{
\t\t\t\t\toptionId: "allow-once",
\t\t\t\t\tname: "Allow once",
\t\t\t\t\tkind: "allow_once"
\t\t\t\t}, {
\t\t\t\t\toptionId: "reject-once",
\t\t\t\t\tname: "Reject",
\t\t\t\t\tkind: "reject_once"
\t\t\t\t}]
\t\t\t};
\t\t\treturn conn.request(methods.client.session.requestPermission, params);
\t\t}).then(({ outcome }) => {
\t\t\tif (outcome.outcome === "cancelled") return "cancelled";
\t\t\treturn outcome.optionId === "allow-once" ? "allowed-once" : "rejected";
\t\t});
\t});
}
async function resumeRequest(ctx, params) {
  let record;
  record = await AcpSession.resume(ctx, {
    sessionId: params.sessionId, agentOptions: params.config, signal: params.signal,
  });
  return record;
}`;

const source = `function usageUpdate(ctx, session, event) {
  if (event.data.usage === undefined) return undefined;
  const size = session.requestContext()?.contextWindow;
  const meter = ctx.get("tokenMeter");
  if (size === undefined || meter === undefined) return undefined;
  return {
\t\tsessionUpdate: "usage_update",
\t\tused: meter.measure(session).totalTokens,
\t\tsize
  };
}
function toolCallUpdate(event) {
  return {
\t\ttitle: event.data.name,
\t\tkind: "other",
  };
}
function httpMcpConfig(serverName, server) {
  const headers = server.headers;
  return {
    config: {
\t\t\t\t\ttransport: "streamable-http",
\t\t\t\t\tserverName,
\t\t\t\t\turl: server.url,
\t\t\t\t\theaders,
\t\t\t\t\tfailOnStartupError: true
    },
  };
}\n${resumeSource}`;

function fixture(t, version = "0.2.2-rc.5", content = source) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-dsh-patch-"));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  fs.mkdirSync(path.join(root, "lib"));
  fs.writeFileSync(path.join(root, "package.json"), JSON.stringify({ version }));
  fs.writeFileSync(path.join(root, "lib/index.js"), content);
  return root;
}

test("committed model usage stays distinct from estimated context; patch is idempotent", t => {
  const root = fixture(t);
  patchDeepSeekACP(root);
  const file = path.join(root, "lib/index.js");
  const patched = fs.readFileSync(file, "utf8");
  patchDeepSeekACP(root);
  assert.equal(fs.readFileSync(file, "utf8"), patched);
  const context = {
    ctx: { get: () => ({ measure: () => ({ totalTokens: 650 }) }) },
    session: { requestContext: () => ({ contextWindow: 128000 }) },
    event: { data: { usage: { inputTokens: 12, outputTokens: 7, cacheReadTokens: 5 } } },
  };
  const result = JSON.parse(JSON.stringify(vm.runInNewContext(patched + ";usageUpdate(ctx, session, event)", context)));
  assert.equal(result.used, 650);
  assert.equal(result.size, 128000);
  assert.deepEqual(result._meta["fusion/usage"], {
    schemaVersion: 1, scope: "model_call", inputTokens: 12, outputTokens: 7,
    cacheReadTokens: 5, cacheWriteTokens: 0, reasoningTokens: 0, reasoningIncludedInOutput: true,
  });
  context.event.data = { name: "mcp__notes__search" };
  const tool = vm.runInNewContext(patched + ";toolCallUpdate(event)", { ...context });
  assert.equal(tool._meta["fusion/dsh-tool"].name, "mcp__notes__search");
  const qCfg = vm.runInNewContext(patched + ';httpMcpConfig("skymythos-user-question", { url: "http://127.0.0.1:9/mcp", headers: {} })', {});
  assert.equal(qCfg.config.toolCallTimeoutMs, 3605e3);
  const pCfg = vm.runInNewContext(patched + ';httpMcpConfig("skymythos-platform", { url: "http://127.0.0.1:9/mcp", headers: {} })', {});
  assert.equal(pCfg.config.toolCallTimeoutMs, undefined);
});

test("unknown versions and changed sources fail before writing", t => {
  const changed = ["changed source", source.replace('kind: "other"', 'kind: "tool"'),
    source.replace("size\n", "capacity\n"), source.replace("setup: (agentCtx)", "setup: (context)"),
    source.replace("record = await AcpSession.resume", "record = await OtherSession.resume"), source + resumeSource];
  for (const root of [fixture(t, "0.3.0"), ...changed.map(content => fixture(t, "0.2.2-rc.5", content))]) {
    const file = path.join(root, "lib/index.js");
    const before = fs.readFileSync(file, "utf8");
    assert.throws(() => patchDeepSeekACP(root));
    assert.equal(fs.readFileSync(file, "utf8"), before);
  }
});

test("an installed usage/tool patch upgrades once; corrupted patched sources fail closed", t => {
  const root = fixture(t);
  const file = path.join(root, "lib/index.js");
  patchDeepSeekACP(root);
  const patched = fs.readFileSync(file, "utf8");
  const legacy = patched.slice(0, patched.indexOf("class AcpSession"))
    .replace(',\n\t\t\t\t\t...(serverName === "skymythos-user-question" || serverName === "skymythos-platform-interaction" ? { toolCallTimeoutMs: 3605e3 } : {})', "") + resumeSource;
  fs.writeFileSync(file, legacy);
  patchDeepSeekACP(root);
  assert.equal(fs.readFileSync(file, "utf8"), patched);
  const corrupted = patched.replace("await ctx.llm.resolveModelInfo", "await ctx.llm.changedResolver");
  fs.writeFileSync(file, corrupted);
  assert.throws(() => patchDeepSeekACP(root), /fingerprint changed/);
  assert.equal(fs.readFileSync(file, "utf8"), corrupted);
});

test("resume selects the configured model before compose/publish and preserves same-model thinking", async t => {
  const root = fixture(t);
  patchDeepSeekACP(root);
  const patched = fs.readFileSync(path.join(root, "lib/index.js"), "utf8");
  for (const kind of ["changed", "same", "unselected", "no flag", "nonboolean flag", "invalid", "resolve failure", "cancelled"]) {
    await t.test(kind, async () => {
      const order = [];
      const target = { provider: "gateway", model: kind === "invalid" ? "" : "new" };
      let current = kind === "unselected" ? undefined : { provider: "gateway", model: kind === "same" ? "new" : "old", reasoningEffort: "low" };
      const agent = { model: { current: () => current, select: value => { order.push("select"); current = value; } } };
      const controller = new AbortController();
      const signal = controller.signal;
      const ctx = {
        agents: { resume: async options => { await options.setup({}, agent); order.push("publish"); return agent; } },
        llm: { resolveModelInfo: async (provider, model, receivedSignal) => {
          assert.deepEqual([provider, model, receivedSignal], [target.provider, target.model, signal]);
          order.push("resolve");
          if (kind === "resolve failure") throw new Error("unavailable model");
          if (kind === "cancelled") controller.abort(new Error("cancelled"));
        } },
      };
      const params = { sessionId: "original-id", config: target, signal,
        _meta: { "fusion.io/model-on-resume": kind === "no flag" ? undefined : kind === "nonboolean flag" ? "true" : true } };
      const run = vm.runInNewContext(patched + ";resumeRequest(ctx, params)", {
        ctx, params, composeAgent: async () => { order.push("compose"); }, invalidParams: message => new Error(message),
      });
      if (["invalid", "resolve failure", "cancelled"].includes(kind)) {
        await assert.rejects(run, /required|unavailable|cancelled/);
        assert.ok(!order.some(step => ["select", "compose", "publish"].includes(step)));
      } else {
        await run;
        const selected = ["changed", "unselected"].includes(kind);
        assert.deepEqual(order, selected ? ["resolve", "select", "compose", "publish"] : ["compose", "publish"]);
        if (selected) assert.equal(current, target);
        else assert.equal(current.reasoningEffort, "low");
      }
    });
  }
});

test("approval/request forwards tool name, rawInput, and reason for top-level and nested PTC calls", async t => {
  const root = fixture(t);
  patchDeepSeekACP(root);
  const patched = fs.readFileSync(path.join(root, "lib/index.js"), "utf8");
  const handlers = new Map();
  const requests = [];
  const session = { id: "sess-1" };
  const agent = { session };
  const record = vm.runInNewContext(
    patched + ";const r = new AcpSession({ logger: { warn() {} } }, agent); registerApproval(ctx, () => r, conn, methods); r",
    {
      agent,
      parseToolArguments: (value) => { try { return JSON.parse(value); } catch { return value; } },
      ctx: { on: (name, fn) => handlers.set(name, fn) },
      conn: {
        request: async (_method, params) => {
          requests.push(params);
          return { outcome: { outcome: "selected", optionId: "allow-once" } };
        },
      },
      methods: { client: { session: { requestPermission: "session/request_permission" } } },
    },
  );
  const onApproval = handlers.get("approval/request");
  record.onSessionEvent(session, { type: "tool/call", data: { callId: "call-1", name: "bash", arguments: '{"command":"git status"}' } });
  const topOutcome = await onApproval({ agent, callId: "call-1", toolName: "bash", displayReason: "执行只读 git 检查" }, () => "next");
  assert.equal(topOutcome, "allowed-once");
  const normalized = () => JSON.parse(JSON.stringify(requests));
  assert.deepEqual(normalized()[0].toolCall, {
    toolCallId: "call-1",
    title: "bash",
    _meta: { "fusion/dsh-tool": { name: "bash" } },
    rawInput: { command: "git status" },
  });
  assert.deepEqual(normalized()[0]._meta, { "fusion/permission": { reason: "执行只读 git 检查" } });

  record.onSessionEvent(session, { type: "tool/ptc-dispatch-start", data: { subCallId: "sub-1", name: "bash", arguments: '{"command":"ls -la /etc"}' } });
  const subOutcome = await onApproval({ agent, callId: "sub-1", reason: "escalate sandbox" }, () => "next");
  assert.equal(subOutcome, "allowed-once");
  assert.deepEqual(normalized()[1].toolCall, {
    toolCallId: "sub-1",
    title: "bash",
    _meta: { "fusion/dsh-tool": { name: "bash" } },
    rawInput: { command: "ls -la /etc" },
  });
  assert.deepEqual(normalized()[1]._meta, { "fusion/permission": { reason: "escalate sandbox" } });

  record.onSessionEvent(session, { type: "turn/start", data: { turn: 2 } });
  await onApproval({ agent, callId: "sub-1", toolName: "bash" }, () => "next");
  assert.equal(normalized()[2].toolCall.rawInput, undefined);
});
