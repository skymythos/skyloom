import assert from "node:assert/strict";
import test from "node:test";
import type * as acp from "@agentclientprotocol/sdk";
import type { ExtensionAPI, ToolDefinition } from "@earendil-works/pi-coding-agent";
import { CliBridge } from "../src/bridge.js";
import extension from "../src/cli-extension.js";
import { PiAcpAgent } from "../src/agent.js";
import { createServer } from "node:http";
import { once } from "node:events";
import { mkdtemp, mkdir, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

test("native Pi restores execution tools when a persisted coordinator session changes role", { timeout: 30_000 }, async t => {
  const root = await mkdtemp(join(tmpdir(), "fusion-pi-role-"));
  t.after(() => rm(root, { recursive: true, force: true }));
  const agentDir = join(root, "agent"), cwd = join(root, "work");
  await mkdir(agentDir); await mkdir(cwd);
  const requests: string[][] = [];
  const gateway = createServer(async (req, res) => {
    const chunks: Buffer[] = [];
    for await (const chunk of req) chunks.push(Buffer.from(chunk));
    const body = JSON.parse(Buffer.concat(chunks).toString());
    requests.push(body.tools.map((tool: { function: { name: string } }) => tool.function.name));
    res.writeHead(200, { "content-type": "text/event-stream" });
    res.end('data: {"id":"role-test","choices":[{"index":0,"delta":{"role":"assistant","content":"OK"},"finish_reason":null}]}\n\ndata: {"id":"role-test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n');
  });
  gateway.listen(0, "127.0.0.1"); await once(gateway, "listening");
  t.after(() => new Promise<void>(resolve => gateway.close(() => resolve())));
  const port = (gateway.address() as { port: number }).port;
  await writeFile(join(agentDir, "models.json"), JSON.stringify({ providers: { fixture: {
    api: "openai-completions", baseUrl: `http://127.0.0.1:${port}/v1`, apiKey: "test-key",
    models: [{ id: "role-test", contextWindow: 128000, maxTokens: 4096 }],
  } } }));
  await writeFile(join(agentDir, "settings.json"), JSON.stringify({ defaultProvider: "fixture", defaultModel: "role-test" }));
  let sessionId: string | undefined;
  for (const coordinator of [true, false]) {
    const agent = new PiAcpAgent({ sessionUpdate: async () => {} } as unknown as acp.AgentSideConnection, {
      PATH: process.env.PATH, HOME: root, PI_CODING_AGENT_DIR: agentDir, PI_OFFLINE: "1",
      FUSION_PI_EXECUTABLE: resolve("../node_modules/.bin/pi"), FUSION_PI_CONFIG_SOURCE: "platform",
      FUSION_PI_MODEL: "role-test", FUSION_PROJECT_COORDINATOR: coordinator ? "1" : "0",
    });
    try {
      agent.initialize({ protocolVersion: 1, clientCapabilities: {} });
      if (sessionId) await agent.loadSession({ sessionId, cwd, mcpServers: [] });
      else sessionId = (await agent.newSession({ cwd, mcpServers: [] })).sessionId;
      await agent.prompt({ sessionId, prompt: [{ type: "text", text: "Reply OK" }] });
    } finally { await agent.close(); }
  }
  assert.equal(requests.length, 2);
  for (const tool of ["bash", "write", "edit"]) {
    assert.ok(!requests[0]!.includes(tool), `coordinator exposes ${tool}`);
    assert.ok(requests[1]!.includes(tool), `ordinary role lost ${tool} after restore`);
  }
});

test("coordinator Pi hides native mutations and its bridge rejects stale execution calls", async () => {
  let permissions = 0;
  const connection = { async requestPermission() {
    permissions++;
    return { outcome: { outcome: "selected", optionId: "allow_once" } };
  } } as unknown as acp.AgentSideConnection;
  const dispatch = { name: "mcp_platform_dispatch", label: "Dispatch", description: "Start durable work", parameters: { type: "object" }, execute: async () => ({ content: [] }) } as unknown as ToolDefinition;
  const bridge = new CliBridge(connection, { tools: [dispatch], close: async () => {} }, true);
  bridge.sessionId = "main";
  await bridge.start();
  const previous = new Map(["FUSION_PROJECT_COORDINATOR", "FUSION_PI_BRIDGE_URL", "FUSION_PI_BRIDGE_TOKEN"].map((key) => [key, process.env[key]]));
  Object.assign(process.env, { FUSION_PROJECT_COORDINATOR: "1", FUSION_PI_BRIDGE_URL: bridge.url, FUSION_PI_BRIDGE_TOKEN: bridge.token });
  const hooks = new Map<string, (event: unknown, context?: unknown) => Promise<unknown>>();
  let active: string[] = [];
  let initialized = false;
  const tools: Array<{ name: string }> = ["read", "bash", "edit", "write"].map((name) => ({ name }));
  try {
    await extension({
      registerTool: (tool: ToolDefinition) => tools.push(tool),
      getAllTools: () => tools,
      setActiveTools: (names: string[]) => {
        assert.ok(initialized, "action methods cannot run during extension loading");
        active = names;
      },
      on: (name: string, hook: (event: unknown, context?: unknown) => Promise<unknown>) => hooks.set(name, hook),
    } as unknown as ExtensionAPI);
    assert.deepEqual(active, [], "loading must only register hooks and tools");
    initialized = true;
    await hooks.get("session_start")!({}, { ui: { notify() {} } });
    assert.deepEqual(active, ["read", "mcp_platform_dispatch"]);
    active = ["bash", "write"];
    await hooks.get("session_start")!({}, { ui: { notify() {} } });
    assert.deepEqual(active, ["read", "mcp_platform_dispatch"], "restored active tools must not widen the coordinator");
    for (const name of ["bash", "edit", "write"]) {
      const result = await hooks.get("tool_call")!({ toolCallId: "stale", toolName: name, input: {} });
      assert.deepEqual(result, { block: true, terminate: true, reason: "Fusion permission denied" });
    }
    assert.equal(permissions, 0, "native execution must be rejected before automatic approval");
    assert.equal(await hooks.get("tool_call")!({ toolCallId: "dispatch", toolName: "mcp_platform_dispatch", input: {} }), undefined);
    assert.equal(permissions, 1, "durable dispatch remains available");
  } finally {
    for (const [key, value] of previous) value === undefined ? delete process.env[key] : process.env[key] = value;
    await bridge.close();
  }
});

test("ordinary Pi execution keeps native tool permissions", async () => {
  const connection = { async requestPermission() { return { outcome: { outcome: "selected", optionId: "allow_once" } }; } } as unknown as acp.AgentSideConnection;
  const bridge = new CliBridge(connection, { tools: [], close: async () => {} });
  bridge.sessionId = "thread";
  await bridge.start();
  try {
    const response = await fetch(bridge.url + "/permission", { method: "POST", headers: { authorization: `Bearer ${bridge.token}`, "content-type": "application/json" }, body: JSON.stringify({ id: "execute", name: "bash", input: { command: "fixture" } }) });
    assert.deepEqual(await response.json(), { allowed: true });
  } finally {
    await bridge.close();
  }
});
