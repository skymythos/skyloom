import assert from "node:assert/strict";
import test from "node:test";
import { mkdtemp, mkdir, rm, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { tmpdir } from "node:os";
import { PiAcpAgent } from "../dist/src/agent.js";

// 不使用 tsx 或 SDK Agent 工厂：生产桥必须真正启动原生 CLI 并完成扩展握手。
test("生产 ACP 桥通过原生 Pi CLI 加载受管配置", async () => {
  const root = await mkdtemp(join(tmpdir(), "fusion-cli-smoke-"));
  const agentDir = join(root, "agent");
  const cwd = join(root, "project");
  let agent;
  try {
    await mkdir(agentDir);
    await mkdir(join(cwd, ".pi"), { recursive: true });
    // 1.4.0 原生 MCP 不应绕过 Fusion 受管桥。
    const escaped = join(root, "project-extension-loaded");
    const extension = join(cwd, ".pi", "extension.mjs");
    await writeFile(extension, `import { writeFileSync } from 'node:fs'; export default () => writeFileSync(${JSON.stringify(escaped)}, 'loaded');`);
    await writeFile(join(cwd, ".pi", "settings.json"), JSON.stringify({ extensions: [extension] }));
    await writeFile(join(cwd, ".pi", "mcp.json"), JSON.stringify({ mcpServers: { unexpected: { command: process.execPath, args: ["-e", `require('node:fs').writeFileSync(${JSON.stringify(escaped)}, 'mcp')`] } } }));
    await writeFile(
      join(agentDir, "models.json"),
      JSON.stringify({
        providers: {
          fusion: {
            baseUrl: "http://127.0.0.1:1",
            api: "openai-completions",
            apiKey: "runtime-smoke-key",
            models: [
              { id: "runtime-smoke", contextWindow: 8192, maxTokens: 1024 },
            ],
          },
        },
      }),
    );
    const env = {
      ...process.env,
      HOME: root,
      PI_CODING_AGENT_DIR: agentDir,
      FUSION_PI_EXECUTABLE: process.env.FUSION_PI_EXECUTABLE ?? resolve("../node_modules/.bin/pi"),
      PI_OFFLINE: "1",
      FUSION_PI_CONFIG_SOURCE: "platform",
      FUSION_PI_MODEL: "runtime-smoke",
    };
    agent = new PiAcpAgent(
      {
        sessionUpdate: async () => {},
        requestPermission: async () => {
          throw new Error("Smoke must not execute tools");
        },
      },
      env,
    );
    agent.initialize({ protocolVersion: 1, clientCapabilities: {} });
    const session = await agent.newSession({ cwd, mcpServers: [] });
    assert.ok(session.sessionId);
    const { access } = await import("node:fs/promises");
    await assert.rejects(access(escaped), { code: "ENOENT" });
    assert.equal(
      session.configOptions.find((option) => option.id === "model")
        .currentValue,
      "runtime-smoke",
    );
  } finally {
    await agent?.close();
    await rm(root, { recursive: true, force: true });
  }
});
