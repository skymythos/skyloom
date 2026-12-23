const fs = require("node:fs");
const path = require("node:path");
const { packageVersion } = require("../install.cjs");

const usageFingerprint = `\t\tsessionUpdate: "usage_update",
\t\tused: meter.measure(session).totalTokens,
\t\tsize`;
const toolFingerprint = `\t\ttitle: event.data.name,
\t\tkind: "other",`;
const httpMcpFingerprint = `\t\t\t\t\ttransport: "streamable-http",
\t\t\t\t\tserverName,
\t\t\t\t\turl: server.url,
\t\t\t\t\theaders,
\t\t\t\t\tfailOnStartupError: true`;
const resumeFingerprint = `\tstatic async resume(ctx, options) {
\t\treturn new AcpSession(ctx, await ctx.agents.resume({
\t\t\tresumeSessionId: options.sessionId,
\t\t\tagentOptions: options.agentOptions,
\t\t\tsignal: options.signal,
\t\t\tsetup: (agentCtx) => composeAgent(agentCtx, options)
\t\t}), options.notify);
\t}`;
const sessionEventToolInputsFingerprint = `\tonSessionEvent(session, event) {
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
\t\t\t} else if (event.type === "tool/result") {`;
const approvalRequestFingerprint = `\tctx.on("approval/request", (request, next) => {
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
\t\t})`;

function patchSection(source, marker, before, after) {
  if (source.includes(marker)) {
    if (source.split(after).length !== 2) throw new Error("DeepSeek ACP patched source fingerprint changed");
    return source;
  }
  if (source.split(before).length !== 2) throw new Error("DeepSeek ACP source fingerprint changed");
  return source.replace(before, after);
}

// 固定版本的语义适配；全部源码指纹通过后才写入，支持从旧补丁原地升级。
function patchDeepSeekACP(root) {
  const version = JSON.parse(fs.readFileSync(path.join(root, "package.json"), "utf8")).version;
  if (version !== packageVersion("@deepseek-ai/dsh-acp")) {
    throw new Error(`Unsupported DeepSeek ACP version: ${version}`);
  }
  const file = path.join(root, "lib/index.js");
  let source = fs.readFileSync(file, "utf8");
  source = patchSection(source, '"fusion/usage"', usageFingerprint, `${usageFingerprint},
\t\t_meta: {
\t\t\t"fusion/usage": {
\t\t\t\tschemaVersion: 1,
\t\t\t\tscope: "model_call",
\t\t\t\tinputTokens: event.data.usage.inputTokens,
\t\t\t\toutputTokens: event.data.usage.outputTokens,
\t\t\t\treasoningTokens: event.data.usage.reasoningTokens ?? 0,
\t\t\t\tcacheReadTokens: event.data.usage.cacheReadTokens ?? 0,
\t\t\t\tcacheWriteTokens: event.data.usage.cacheWriteTokens ?? 0,
\t\t\t\treasoningIncludedInOutput: true
\t\t\t}
\t\t}`);
  source = patchSection(source, '"fusion/dsh-tool"', toolFingerprint, `${toolFingerprint}
\t\t_meta: { "fusion/dsh-tool": { name: event.data.name } },`);
  source = patchSection(
    source,
    'serverName === "skymythos-platform-interaction"',
    httpMcpFingerprint,
    `${httpMcpFingerprint},
\t\t\t\t\t...(serverName === "skymythos-user-question" || serverName === "skymythos-platform-interaction" ? { toolCallTimeoutMs: 3605e3 } : {})`,
  );
  const entry = "record = await AcpSession.resume(ctx, {";
  source = patchSection(source, '"fusion.io/model-on-resume"', entry, `${entry}
\t\t\t\t\t\tmodelOnResume: params._meta?.["fusion.io/model-on-resume"] === true,`);
  source = patchSection(source, "if (options.modelOnResume)", resumeFingerprint, resumeFingerprint.replace(
    "setup: (agentCtx) => composeAgent(agentCtx, options)",
    `setup: async (agentCtx, agent) => {
\t\t\t\tif (options.modelOnResume) {
\t\t\t\t\tconst target = options.agentOptions;
\t\t\t\t\tif (!target.provider || !target.model) throw invalidParams("configured resume model is required");
\t\t\t\t\tconst current = agent.model.current();
\t\t\t\t\tif (!current || current.provider !== target.provider || current.model !== target.model) {
\t\t\t\t\t\tawait ctx.llm.resolveModelInfo(target.provider, target.model, options.signal);
\t\t\t\t\t\toptions.signal?.throwIfAborted();
\t\t\t\t\t\tagent.model.select(target);
\t\t\t\t\t}
\t\t\t\t}
\t\t\t\tawait composeAgent(agentCtx, options);
\t\t\t}`,
  ));
  source = patchSection(
    source,
    "this.toolInputs",
    sessionEventToolInputsFingerprint,
    sessionEventToolInputsFingerprint
      .replace(
        `\tif (event.type === "turn/start" && this.inflight?.turn !== void 0) {`,
        `\tif (event.type === "turn/start") this.toolInputs?.clear();
\t\tif (event.type === "turn/start" && this.inflight?.turn !== void 0) {`,
      )
      .replace(
        `\t\t\t} else if (event.type === "tool/call") {`,
        `\t\t\t} else if (event.type === "tool/call") {
\t\t\t\t(this.toolInputs ??= new Map()).set(event.data.callId, { name: event.data.name, rawInput: parseToolArguments(event.data.arguments) });`,
      )
      .replace(
        `\t\t\t} else if (event.type === "tool/result") {`,
        `\t\t\t} else if (event.type === "tool/ptc-dispatch-start") {
\t\t\t\t(this.toolInputs ??= new Map()).set(event.data.subCallId, { name: event.data.name, rawInput: parseToolArguments(event.data.arguments) });
\t\t\t} else if (event.type === "tool/result") {`,
      ),
  );
  source = patchSection(
    source,
    '"fusion/permission"',
    approvalRequestFingerprint,
    `\tctx.on("approval/request", (request, next) => {
\t\tconst record = ownedRecord(request.agent);
\t\tif (record === void 0 || request.callId === void 0) return next();
\t\tconst callId = request.callId;
\t\treturn record.drainUpdates().then(() => {
\t\t\tconst known = record.toolInputs?.get(callId);
\t\t\tconst toolName = typeof request.toolName === "string" && request.toolName ? request.toolName : known?.name;
\t\t\tconst reason = typeof request.displayReason === "string" && request.displayReason ? request.displayReason : typeof request.reason === "string" && request.reason ? request.reason : void 0;
\t\t\tconst params = {
\t\t\t\tsessionId: record.agent.session.id,
\t\t\t\ttoolCall: {
\t\t\t\t\ttoolCallId: callId,
\t\t\t\t\t...(toolName ? { title: toolName, _meta: { "fusion/dsh-tool": { name: toolName } } } : {}),
\t\t\t\t\t...(known?.rawInput !== void 0 ? { rawInput: known.rawInput } : {})
\t\t\t\t},
\t\t\t\t...(reason ? { _meta: { "fusion/permission": { reason } } } : {}),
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
\t\t})`,
  );
  fs.writeFileSync(file, source);
}

module.exports = { patchDeepSeekACP };
if (require.main === module) {
  patchDeepSeekACP(process.env.FUSION_DEEPSEEK_ACP_ROOT ?? "/usr/local/lib/node_modules/@deepseek-ai/dsh/node_modules/@deepseek-ai/dsh-acp");
}
