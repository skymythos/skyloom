#!/usr/bin/env node

const fs = require("node:fs");
const path = require("node:path");
const { packageVersion } = require("../install.cjs");

const APACHE_MODIFICATION_NOTICE = "// Modified by SkyMythos under Apache License 2.0.";

function withApacheModificationNotice(source) {
  if (source.includes(APACHE_MODIFICATION_NOTICE)) {
    return source;
  }
  if (source.startsWith("#!")) {
    const newline = source.indexOf("\n");
    if (newline !== -1) {
      return `${source.slice(0, newline + 1)}${APACHE_MODIFICATION_NOTICE}\n${source.slice(newline + 1)}`;
    }
  }
  return `${APACHE_MODIFICATION_NOTICE}\n${source}`;
}

function patchFile(filePath, marker, expected, replacement) {
  const source = fs.readFileSync(filePath, "utf8");
  const alreadyPatched = marker instanceof RegExp ? marker.test(source) : source.includes(marker);
  if (alreadyPatched) {
    const noticed = withApacheModificationNotice(source);
    if (noticed !== source) {
      fs.writeFileSync(filePath, noticed);
    }
    return;
  }
  const fingerprints = Array.isArray(expected) ? expected : [expected];
  for (const fingerprint of fingerprints) {
    const matched = fingerprint instanceof RegExp ? fingerprint.test(source) : source.includes(fingerprint);
    if (matched) {
      fs.writeFileSync(filePath, withApacheModificationNotice(source.replace(fingerprint, replacement)));
      return;
    }
  }
  throw new Error(`Refusing to patch ${filePath}: expected source fingerprint was not found`);
}

function requireVersion(packagePath, expected) {
  const actual = JSON.parse(fs.readFileSync(packagePath, "utf8")).version;
  if (actual !== expected) {
    throw new Error(`Refusing to patch ${packagePath}: expected ${expected}, found ${actual}`);
  }
}

function patchCodexACP(codexRoot = process.env.FUSION_CODEX_ACP_ROOT ?? "/usr/local/lib/node_modules/@agentclientprotocol/codex-acp") {
  requireVersion(`${codexRoot}/package.json`, packageVersion("@agentclientprotocol/codex-acp"));
  // 容量未知只影响比例。将 170103/null 投影为 used=170103,size=0，
  // 保留真实用量并沿用 Fusion 的未知容量语义，不能丢弃整条更新。
  patchFile(
    `${codexRoot}/dist/index.js`,
    `size = size ?? 0;\n    if (!Number.isSafeInteger(used) || used < 0 || !Number.isSafeInteger(size) || size < 0) {`,
    `    if (used == null || size == null || size <= 0) {
      return null;
    }`,
    `    size = size ?? 0;
    if (!Number.isSafeInteger(used) || used < 0 || !Number.isSafeInteger(size) || size < 0) {
      return null;
    }`,
  );
  // 平台操作确认与 Runner 本地问答使用独立名称，均保留一小时的用户等待预算。
  // 原始与旧单端点补丁分别校验指纹，使新安装和存量升级得到相同配置。
  patchFile(
    `${codexRoot}/dist/index.js`,
    `...((server.name === "skymythos-user-question" || server.name === "skymythos-platform-interaction") ? { "tool_timeout_sec": 3605 } : {})`,
    [`    case "http":
      return { name, bridged, config: {
        "url": server.url,
        "http_headers": Object.fromEntries(server.headers.map((h) => [h.name, h.value]))
      } };`,
    `    case "http":
      return { name, bridged, config: {
        "url": server.url,
        "http_headers": Object.fromEntries(server.headers.map((h) => [h.name, h.value])),
        ...(server.name === "skymythos-user-question" ? { "tool_timeout_sec": 3605 } : {})
      } };`],
    `    case "http":
      return { name, bridged, config: {
        "url": server.url,
        "http_headers": Object.fromEntries(server.headers.map((h) => [h.name, h.value])),
        ...((server.name === "skymythos-user-question" || server.name === "skymythos-platform-interaction") ? { "tool_timeout_sec": 3605 } : {})
      } };`,
  );
  patchFile(
    `${codexRoot}/dist/index.js`,
    `"fusion/usage": {
          schemaVersion: 1,
          scope: "model_call",
          inputTokens: usage.inputTokens,`,
    [`    return {
      sessionUpdate: "usage_update",
      used,
      size
    };`, `    const usage = params.threadId === this.sessionState.sessionId ? this.sessionState.lastTokenUsage : toTokenCount(params.tokenUsage.last);
    return {
      sessionUpdate: "usage_update",
      used,
      size,
      _meta: {
        "fusion/usage": {
          schemaVersion: 1,
          scope: "model_call",
          inputTokens: Math.max(0, usage.inputTokens - usage.cachedInputTokens),
          outputTokens: usage.outputTokens,
          reasoningTokens: usage.reasoningOutputTokens,
          cacheReadTokens: usage.cachedInputTokens,
          cacheWriteTokens: usage.cacheWriteInputTokens ?? 0,
          reasoningIncludedInOutput: true
        }
      }
    };`],
    `    const usage = params.threadId === this.sessionState.sessionId ? this.sessionState.lastTokenUsage : toTokenCount(params.tokenUsage.last);
    return {
      sessionUpdate: "usage_update",
      used,
      size,
      _meta: {
        "fusion/usage": {
          schemaVersion: 1,
          scope: "model_call",
          inputTokens: usage.inputTokens,
          outputTokens: usage.outputTokens,
          reasoningTokens: usage.reasoningOutputTokens,
          cacheReadTokens: usage.cachedInputTokens,
          cacheWriteTokens: usage.cacheWriteInputTokens ?? 0,
          reasoningIncludedInOutput: true
        }
      }
    };`,
  );

  // ACP 1.2.0 将空推理目录投影成 none，并可能从恢复的轮次继承该值。
  // 空目录表示能力未知：每轮清除残留 effort，由上游选择默认推理策略。
  patchFile(
    `${codexRoot}/dist/index.js`,
    `modelId.fusionUnknownReasoning = sessionState.supportedReasoningEfforts.length === 0;`,
    `      const modelLacksReasoning = sessionState.supportedReasoningEfforts.length > 0 && sessionState.supportedReasoningEfforts.every((e) => e.reasoningEffort === "none");`,
    `      modelId.fusionUnknownReasoning = sessionState.supportedReasoningEfforts.length === 0;
      const modelLacksReasoning = modelId.fusionUnknownReasoning || sessionState.supportedReasoningEfforts.every((e) => e.reasoningEffort === "none");`,
  );
  patchFile(
    `${codexRoot}/dist/index.js`,
    `const effort = modelId.fusionUnknownReasoning ? null : modelId.effort;`,
    `    const effort = modelId.effort;`,
    `    const effort = modelId.fusionUnknownReasoning ? null : modelId.effort;
    if (modelId.fusionUnknownReasoning) {
      await this.codexClient.threadSettingsUpdate({
        threadId: request.sessionId,
        collaborationMode: {
          mode: this.getCollaborationMode(request.sessionId),
          settings: { model: modelId.model, reasoning_effort: null, developer_instructions: null }
        }
      });
    }`,
  );

  // Default 的内置 developer 模板强制纯文本提问。仅为已装配问题能力的会话
  // 提供工作模式指令；Plan 沿用原生模板，每轮同步，避免模型切换清空指令。
  patchFile(
    `${codexRoot}/dist/index.js`,
    `function fusionCollaborationModeInstructions(mode) {`,
    `function createCodexCollaborationMode(mode, currentModelId) {
  const modelId = ModelId.fromString(currentModelId);
  return {
    mode,
    settings: {
      model: modelId.model,
      reasoning_effort: modelId.effort,
      developer_instructions: null
    }
  };
}`,
    `function fusionCollaborationModeInstructions(mode) {
  const config = JSON.parse(process.env.CODEX_CONFIG || "{}");
  if (mode !== "default" || config["features.default_mode_request_user_input"] !== true) return null;
  if (typeof config.developer_instructions !== "string" || !config.developer_instructions.trim()) {
    throw new Error("Fusion structured questions require developer instructions");
  }
  return "# Collaboration Mode: Default\\n\\nYou are in Default mode. Make progress on the user request, reuse known context and ask only for necessary missing information. The work mode changes only through an explicit runtime mode change.\\n\\n" + config.developer_instructions;
}
function createCodexCollaborationMode(mode, currentModelId) {
  const modelId = ModelId.fromString(currentModelId);
  return {
    mode,
    settings: {
      model: modelId.model,
      reasoning_effort: modelId.effort,
      developer_instructions: fusionCollaborationModeInstructions(mode)
    }
  };
}`,
  );
  patchFile(
    `${codexRoot}/dist/index.js`,
    `const fusionModeInstructions = fusionCollaborationModeInstructions(this.getCollaborationMode(request.sessionId));`,
    `    const effort = modelId.fusionUnknownReasoning ? null : modelId.effort;
    if (modelId.fusionUnknownReasoning) {
      await this.codexClient.threadSettingsUpdate({
        threadId: request.sessionId,
        collaborationMode: {
          mode: this.getCollaborationMode(request.sessionId),
          settings: { model: modelId.model, reasoning_effort: null, developer_instructions: null }
        }
      });
    }`,
    `    const effort = modelId.fusionUnknownReasoning ? null : modelId.effort;
    const fusionModeInstructions = fusionCollaborationModeInstructions(this.getCollaborationMode(request.sessionId));
    if (modelId.fusionUnknownReasoning || fusionModeInstructions !== null) {
      await this.codexClient.threadSettingsUpdate({
        threadId: request.sessionId,
        collaborationMode: {
          mode: this.getCollaborationMode(request.sessionId),
          settings: { model: modelId.model, reasoning_effort: effort, developer_instructions: fusionModeInstructions }
        }
      });
    }`,
  );
}

function patchClaudeACP(claudeRoot = process.env.FUSION_CLAUDE_ACP_ROOT ?? "/usr/local/lib/node_modules/@agentclientprotocol/claude-agent-acp") {
  requireVersion(`${claudeRoot}/package.json`, packageVersion("@agentclientprotocol/claude-agent-acp"));
  patchFile(
    `${claudeRoot}/dist/mcp-servers.js`,
    `...((server.name === "skymythos-user-question" || server.name === "skymythos-platform-interaction") ? { timeout: 3605000 } : {}),`,
    [`            configs[server.name] = {
                type: server.type,
                url: server.url,
                headers: server.headers
                    ? Object.fromEntries(server.headers.map((e) => [e.name, e.value]))
                    : undefined,
            };`,
    `            configs[server.name] = {
                type: server.type,
                url: server.url,
                headers: server.headers
                    ? Object.fromEntries(server.headers.map((e) => [e.name, e.value]))
                    : undefined,
                ...(server.name === "skymythos-user-question" ? { timeout: 3605000 } : {}),
            };`],
    `            configs[server.name] = {
                type: server.type,
                url: server.url,
                headers: server.headers
                    ? Object.fromEntries(server.headers.map((e) => [e.name, e.value]))
                    : undefined,
                ...((server.name === "skymythos-user-question" || server.name === "skymythos-platform-interaction") ? { timeout: 3605000 } : {}),
            };`,
  );
  patchFile(
    `${claudeRoot}/dist/v1/acp-agent.js`,
    /"fusion\/usage":\s*\{\s*schemaVersion: 1,\s*scope: "model_call",\s*inputTokens: lastAssistantUsage\.input_tokens,/,
    `                                lastAssistantUsage = {
                                    input_tokens: usage.input_tokens ?? prev.input_tokens,
                                    output_tokens: usage.output_tokens,
                                    cache_read_input_tokens: usage.cache_read_input_tokens ?? prev.cache_read_input_tokens,
                                    cache_creation_input_tokens: usage.cache_creation_input_tokens ?? prev.cache_creation_input_tokens,
                                };`,
    `                                lastAssistantUsage = {
                                    input_tokens: usage.input_tokens ?? prev.input_tokens,
                                    output_tokens: usage.output_tokens,
                                    cache_read_input_tokens: usage.cache_read_input_tokens ?? prev.cache_read_input_tokens,
                                    cache_creation_input_tokens: usage.cache_creation_input_tokens ?? prev.cache_creation_input_tokens,
                                };
                                if (message.event.delta.stop_reason !== null) {
                                    await sendUpdate({
                                        sessionId: params.sessionId,
                                        update: {
                                            sessionUpdate: "usage_update",
                                            used: totalTokens(lastAssistantUsage),
                                            size: session.contextWindowSize,
                                            _meta: {
                                                "fusion/usage": {
                                                    schemaVersion: 1,
                                                    scope: "model_call",
                                                    inputTokens: lastAssistantUsage.input_tokens,
                                                    outputTokens: lastAssistantUsage.output_tokens,
                                                    reasoningTokens: 0,
                                                    cacheReadTokens: lastAssistantUsage.cache_read_input_tokens,
                                                    cacheWriteTokens: lastAssistantUsage.cache_creation_input_tokens,
                                                    reasoningIncludedInOutput: true,
                                                },
                                            },
                                        },
                                    });
                                }`,
  );
  // 分类采集不阻塞流式转发；所有主会话用量帧都携带最近明细及其独立时点。
  fs.copyFileSync(`${__dirname}/claude-context.cjs`, `${claudeRoot}/dist/v1/fusion-context.cjs`);
  patchFile(
    `${claudeRoot}/dist/v1/acp-agent.js`,
    `import { ClaudeContextReporter } from "./fusion-context.cjs";`,
    `import { agent as acpAgent,`,
    `import { ClaudeContextReporter } from "./fusion-context.cjs";\nimport { agent as acpAgent,`,
  );
  patchFile(
    `${claudeRoot}/dist/v1/acp-agent.js`,
    `const fusionContextReporter = session.fusionContextReporter = new ClaudeContextReporter`,
    [/        const fusionContextBreakdown = async \(query, used\) => \{[\s\S]*?        const attachUsageModel = \(update\) => \{/, `        const attachUsageModel = (update) => {`],
    `        const fusionContextReporter = session.fusionContextReporter = new ClaudeContextReporter({
            onChange: async () => {
                await sendUpdate({
                    sessionId: params.sessionId,
                    update: attachUsageModel({
                        sessionUpdate: "usage_update",
                        used: fusionContextReporter.used,
                        size: session.contextWindowSize,
                    }),
                });
            },
            onError: (error) => this.logger.error("Failed to publish context usage details:", error),
        });
        const attachUsageModel = (update) => {`,
  );
  patchFile(
    `${claudeRoot}/dist/v1/acp-agent.js`,
    `const changed = fusionContextReporter.observe`,
    `        const sendUpdate = async (notification) => {
            const { update } = notification;`,
    `        const sendUpdate = async (notification) => {
            const { update } = notification;
            if (update.sessionUpdate === "usage_update" && notification.sessionId === params.sessionId) {
                const changed = fusionContextReporter.observe(update.used, lastAssistantModel, currentStreamMessageId);
                update._meta = { ...(update._meta ?? {}), "fusion/context": fusionContextReporter.metadata() };
                if (changed) void fusionContextReporter.refresh(session.query);
            }`,
  );
  patchFile(
    `${claudeRoot}/dist/v1/acp-agent.js`,
    `await fusionContextReporter.refresh(session.query, true);`,
    /                            if \(lastAssistantTotalUsage !== null\) \{[\s\S]*?cost: \{[\s\S]*?currency: "USD",[\s\S]*?                            \}\n                            if \(session.cancelled\)/,
    `                            if (lastAssistantTotalUsage !== null) {
                                fusionContextReporter.observe(lastAssistantTotalUsage, lastAssistantModel, currentStreamMessageId);
                                await fusionContextReporter.refresh(session.query, true);
                                await sendUpdate({
                                    sessionId: params.sessionId,
                                    update: attachUsageModel({
                                        sessionUpdate: "usage_update",
                                        used: lastAssistantTotalUsage,
                                        size: session.contextWindowSize,
                                        cost: { amount: message.total_cost_usd, currency: "USD" },
                                        ...(message.origin && { _meta: { "_claude/origin": message.origin } }),
                                    }),
                                });
                            }
                            if (session.cancelled)`,
  );
  patchFile(
    `${claudeRoot}/dist/v1/acp-agent.js`,
    `fusionContextReporter.reset();\n                                const compactMetadata`,
    `                                const compactMetadata = message.compact_metadata;`,
    `                                fusionContextReporter.reset();\n                                const compactMetadata = message.compact_metadata;`,
  );
  patchFile(
    `${claudeRoot}/dist/v1/acp-agent.js`,
    `case "conversation_reset": {\n                        fusionContextReporter.reset();`,
    `case "conversation_reset": {`,
    `case "conversation_reset": {\n                        fusionContextReporter.reset();`,
  );
  patchFile(
    `${claudeRoot}/dist/v1/acp-agent.js`,
    `.finally(() => session.fusionContextReporter?.close());`,
    `session.consumer = this.runConsumer(session, { sessionId });`,
    `session.consumer = this.runConsumer(session, { sessionId }).finally(() => session.fusionContextReporter?.close());`,
  );
}

function defaultQwenRoot() {
  for (const candidate of [
    "/opt/fusion/harness/overlays/qwen/node_modules/@qwen-code/qwen-code",
    "/opt/fusion/harness/node_modules/@qwen-code/qwen-code",
    path.join(__dirname, "../overlays/qwen/node_modules/@qwen-code/qwen-code"),
    path.join(__dirname, "../node_modules/@qwen-code/qwen-code"),
  ]) {
    if (fs.existsSync(path.join(candidate, "package.json"))) {
      return candidate;
    }
  }
  return "/opt/fusion/harness/overlays/qwen/node_modules/@qwen-code/qwen-code";
}

function patchQwenACP(qwenRoot = process.env.FUSION_QWEN_ROOT ?? defaultQwenRoot()) {
  // Qwen Code 交互 MCP 同样保留 1 小时等待预算；普通 MCP 仍受 SDK 默认 60s 约束。
  requireVersion(`${qwenRoot}/package.json`, packageVersion("@qwen-code/qwen-code"));
  const qwenAcpChunks = fs
    .readdirSync(`${qwenRoot}/chunks`)
    .filter((name) => /^acpAgent-.*\.js$/.test(name))
    .sort();
  if (qwenAcpChunks.length !== 1) {
    throw new Error(`Expected one Qwen ACP chunk in ${qwenRoot}/chunks, found ${qwenAcpChunks.length}`);
  }
  patchFile(
    `${qwenRoot}/chunks/${qwenAcpChunks[0]}`,
    `httpServer.name==="skymythos-user-question"||httpServer.name==="skymythos-platform-interaction"?3605e3:void 0`,
    `sessionMcpServers[httpServer.name]=new MCPServerConfig(void 0,void 0,void 0,void 0,void 0,httpServer.url,Object.keys(headers).length>0?headers:void 0)`,
    `sessionMcpServers[httpServer.name]=new MCPServerConfig(void 0,void 0,void 0,void 0,void 0,httpServer.url,Object.keys(headers).length>0?headers:void 0,void 0,httpServer.name==="skymythos-user-question"||httpServer.name==="skymythos-platform-interaction"?3605e3:void 0)`,
  );
}

function parseTargets(argv) {
  const targets = [];
  for (let i = 0; i < argv.length; i++) {
    if (argv[i] === "--target" && argv[i + 1]) {
      targets.push(...argv[++i].split(",").map((item) => item.trim()).filter(Boolean));
    } else if (argv[i].startsWith("--target=")) {
      targets.push(...argv[i].slice("--target=".length).split(",").map((item) => item.trim()).filter(Boolean));
    }
  }
  return targets;
}

module.exports = { APACHE_MODIFICATION_NOTICE, patchCodexACP, patchClaudeACP, patchQwenACP, withApacheModificationNotice };

if (require.main === module) {
  const targets = parseTargets(process.argv.slice(2));
  if (targets.length === 0) {
    patchCodexACP();
    if (process.env.FUSION_CLAUDE_ACP_ROOT) patchClaudeACP();
    if (process.env.FUSION_QWEN_ROOT) patchQwenACP();
  } else {
    for (const target of targets) {
      if (target === "codex") patchCodexACP();
      else if (target === "claude") patchClaudeACP();
      else if (target === "qwen") patchQwenACP();
      else throw new Error(`Unsupported ACP patch target: ${target}`);
    }
  }
}
