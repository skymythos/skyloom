import assert from "node:assert/strict";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import test from "node:test";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import extension from "../src/cli-extension.js";

type Hook = (event: unknown, context: unknown) => Promise<unknown>;

async function contextBridge() {
  const calls: Array<Record<string, unknown>> = [];
  const server = createServer(async (request, response) => {
    assert.equal(request.headers.authorization, "Bearer context-test");
    const chunks = [];
    for await (const chunk of request) chunks.push(chunk);
    if (request.url === "/context") calls.push(JSON.parse(Buffer.concat(chunks).toString()));
    response.setHeader("content-type", "application/json");
    response.end(request.url === "/tools" ? JSON.stringify([{ name: "echo", description: "MCP echo", parameters: {} }]) : "{}");
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  return { calls, server, url: `http://127.0.0.1:${(server.address() as AddressInfo).port}` };
}

async function withContextHook(run: (hook: Hook, calls: Array<Record<string, unknown>>) => Promise<void>) {
  const bridge = await contextBridge();
  const keys = ["FUSION_PI_BRIDGE_URL", "FUSION_PI_BRIDGE_TOKEN", "FUSION_PI_CONFIG_SOURCE"];
  const previous = keys.map((key) => process.env[key]);
  const hooks = new Map<string, Hook>();
  Object.assign(process.env, { FUSION_PI_BRIDGE_URL: bridge.url, FUSION_PI_BRIDGE_TOKEN: "context-test", FUSION_PI_CONFIG_SOURCE: "local_cli" });
  const pi = {
    registerTool: () => {},
    on: (name: string, hook: Hook) => hooks.set(name, hook),
    getActiveTools: () => ["read", "echo"],
    getAllTools: () => [{ name: "read", description: "read file" }, { name: "echo", description: "MCP echo" }, { name: "inactive", description: "x".repeat(10000) }],
  } as unknown as ExtensionAPI;
  try {
    await extension(pi);
    await run(hooks.get("context")!, bridge.calls);
  } finally {
    keys.forEach((key, index) => previous[index] === undefined ? delete process.env[key] : process.env[key] = previous[index]);
    await new Promise<void>((resolve) => bridge.server.close(() => resolve()));
  }
}

test("Pi context hook samples active tools, skills and time before model input", async () => {
  await withContextHook(async (hook, calls) => {
    await hook({ messages: [{ role: "user", content: "<skill name=\"probe\" location=\"/tmp/SKILL.md\">\nUse echo.\n</skill>" }] }, { getSystemPrompt: () => "system" });
    assert.equal(calls.length, 1);
    const sample = calls[0]!;
    assert.ok(Number.isFinite(Date.parse(sample.observedAt as string)));
    const estimate = sample.estimate as Record<string, number>;
    for (const category of ["skills", "mcp_tools", "tools"]) assert.ok((estimate[category] ?? 0) > 0);
    assert.ok((estimate.tools ?? 0) < 100, "inactive tool definitions must not count");
  });
});

test("Pi context hook clears a failed sample instead of reusing old attribution", async () => {
  await withContextHook(async (hook, calls) => {
    await hook({ messages: [] }, { getSystemPrompt: () => "valid" });
    await hook({ messages: [] }, { getSystemPrompt: () => { throw new Error("sampling failed"); } });
    assert.deepEqual(calls[1], { estimate: null });
  });
});
