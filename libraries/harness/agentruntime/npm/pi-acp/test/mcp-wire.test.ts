import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import { AgentSideConnection, ndJsonStream, type NewSessionRequest } from "@agentclientprotocol/sdk";

// Go NewSessionRequest 的序列化测试使用同一 fixture；这里验证 Pi SDK 的真实 JSON-RPC schema 入口。
test("ACP session/new keeps zero-argument stdio MCP from the Go wire fixture", async () => {
  const fixture: unknown = JSON.parse(await readFile(new URL("./zero-args-session.json", import.meta.url), "utf8"));
  const incoming = new TransformStream<Uint8Array, Uint8Array>();
  const outgoing = new TransformStream<Uint8Array, Uint8Array>();
  let captured: NewSessionRequest | undefined;
  const connection = new AgentSideConnection(() => ({
    async newSession(params: NewSessionRequest) { captured = params; return { sessionId: "fixture-session" }; },
  }) as never, ndJsonStream(outgoing.writable, incoming.readable));
  const writer = incoming.writable.getWriter();
  const reader = outgoing.readable.getReader();
  try {
    await writer.write(new TextEncoder().encode(`${JSON.stringify({ jsonrpc: "2.0", id: 1, method: "session/new", params: fixture })}\n`));
    const response = await reader.read();
    assert.equal(response.done, false);
    const decoded = JSON.parse(new TextDecoder().decode(response.value)) as { result?: { sessionId: string }; error?: unknown };
    assert.equal(decoded.error, undefined);
    assert.equal(decoded.result?.sessionId, "fixture-session");
    assert.equal(captured?.mcpServers.length, 1, "schema must retain the configured MCP instead of silently dropping it");
    const server = captured!.mcpServers[0]!;
    assert.ok("command" in server);
    assert.equal(server.command, "/usr/bin/true");
    assert.deepEqual(server.args, []);
    assert.deepEqual(server.env, []);
  } finally {
    await writer.close();
    await connection.closed;
    reader.releaseLock();
    writer.releaseLock();
  }
});
