import assert from "node:assert/strict";
import test from "node:test";
import { mkdtemp, mkdir, writeFile, readFile, realpath, rm } from "node:fs/promises";
import { randomUUID } from "node:crypto";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { PROTOCOL_VERSION, type AgentSideConnection, type SessionConfigOption } from "@agentclientprotocol/sdk";
import { PiAcpAgent } from "../src/agent.js";

function thinking(options: SessionConfigOption[] | null | undefined) {
  const option = options?.find(value => value.category === "thought_level");
  assert.ok(option?.type === "select");
  return option;
}

// 经过真实 Pi CLI 与 ACP 配置入口，复现只检查 JSON 而漏掉菜单选项的缺口。
test("managed protocols preserve every CLI effort for unregistered models and restored sessions", { timeout: 60_000 }, async t => {
  for (const id of ["unregistered-model", "claude-sonnet-5-5", "claude-haiku-5-5"]) {
    for (const api of ["openai-completions", "openai-responses", "anthropic-messages"]) {
      await t.test(`${id}/${api}`, async () => {
        const nativeLevels = api === "anthropic-messages"
          ? ["default", "off", "low", "medium", "high", "xhigh", "max"]
          : ["default", "off", "minimal", "low", "medium", "high", "xhigh", "max"];
        const levelMap = Object.fromEntries(["default", "off", "minimal", "low", "medium", "high", "xhigh", "max"].map(level => [level, nativeLevels.includes(level) ? level === "off" ? "none" : level : null]));
        const root = await realpath(await mkdtemp(join(tmpdir(), "fusion-deepseek-levels-")));
        const home = join(root, "home"), work = join(root, "work"), agentDir = join(home, ".pi", "agent");
        await mkdir(agentDir, { recursive: true });
        await mkdir(work);
        // 本用例只读配置，不调用模型；保留真实 CLI bridge。
        const compat = api === "openai-completions" ? { thinkingFormat: "openai", supportsReasoningEffort: true } : api === "anthropic-messages" ? { forceAdaptiveThinking: true } : undefined;
        await writeFile(join(agentDir, "models.json"), JSON.stringify({ providers: { fixture: {
          api, baseUrl: "http://127.0.0.1:1", apiKey: "$FUSION_PI_TEST_KEY", authHeader: true,
          models: [{ id, contextWindow: 128000, maxTokens: 4096, input: ["text"], reasoning: true,
            thinkingLevelMap: levelMap, fusionNativeThinkingLevels: ["low", "high"], compat }],
        } } }));
        await writeFile(join(agentDir, "settings.json"), JSON.stringify({ defaultProvider: "fixture", defaultModel: id, defaultThinkingLevel: "default" }));
        const agent = new PiAcpAgent({ sessionUpdate: async () => {} } as unknown as AgentSideConnection, {
          PATH: process.env.PATH, HOME: home, PI_CODING_AGENT_DIR: agentDir, PI_OFFLINE: "1",
          FUSION_PI_EXECUTABLE: resolve("../node_modules/@earendil-works/pi-coding-agent/dist/cli.js"), FUSION_PI_CONFIG_SOURCE: "platform",
          FUSION_PI_MODEL: id, FUSION_PI_TEST_KEY: "offline-test-key",
        });
        try {
          agent.initialize({ protocolVersion: PROTOCOL_VERSION, clientCapabilities: {} });
          const session = await agent.newSession({ cwd: work, mcpServers: [] });
          const option = thinking(session.configOptions);
          assert.deepEqual(option.options, nativeLevels.map(value => ({ value, name: value })));
          assert.equal(option.currentValue, "default");
          for (const input of nativeLevels) {
            const applied = await agent.setSessionConfigOption({ sessionId: session.sessionId, configId: option.id, value: input! });
            const selected = thinking(applied.configOptions);
            assert.equal(selected.currentValue, input);
            assert.deepEqual(selected.options, nativeLevels.map(value => ({ value, name: value })));
          }
          await assert.rejects(agent.setSessionConfigOption({ sessionId: session.sessionId, configId: option.id, value: "invented" }));
          // 历史显式选择原样恢复，加载过程不改写日志。
          for (const savedLevel of ["xhigh", "off"]) {
            const legacyID = randomUUID();
            const sessionDir = join(agentDir, "sessions", `--${work.replace(/^[/\\]/, "").replace(/[/\\:]/g, "-")}--`);
            await mkdir(sessionDir, { recursive: true });
            const saved = join(sessionDir, `legacy_${legacyID}.jsonl`);
            const history = [
              { type: "session", version: 3, id: legacyID, cwd: work, timestamp: new Date().toISOString() },
              { type: "model_change", id: "model", parentId: null, provider: "fixture", modelId: id },
              { type: "thinking_level_change", id: "thinking", parentId: "model", thinkingLevel: savedLevel },
              { type: "message", id: "user", parentId: "thinking", message: { role: "user", content: "offline legacy fixture", timestamp: 0 } },
            ].map(value => JSON.stringify(value)).join("\n") + "\n";
            await writeFile(saved, history);
            const loaded = await agent.loadSession({ sessionId: legacyID, cwd: work, mcpServers: [] });
            assert.equal(thinking(loaded.configOptions).currentValue, savedLevel);
            assert.deepEqual(thinking(loaded.configOptions).options, nativeLevels.map(value => ({ value, name: value })));
            assert.equal(await readFile(saved, "utf8"), history, "loading must not rewrite legacy history");
          }
        } finally {
          await agent.close();
          await rm(root, { recursive: true, force: true });
        }
      });
    }
  }
});
