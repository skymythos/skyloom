import assert from "node:assert/strict";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { once } from "node:events";
import { spawn } from "node:child_process";
import { Readable, Writable } from "node:stream";
import test from "node:test";
import { AgentSideConnection, ClientSideConnection, PROTOCOL_VERSION, ndJsonStream, type SessionNotification } from "@agentclientprotocol/sdk";

function sse(res: ServerResponse, events: Array<{ event?: string; data: unknown }>): void {
  res.writeHead(200, { "content-type": "text/event-stream", connection: "keep-alive" });
  for (const item of events) res.write(`${item.event ? `event: ${item.event}\n` : ""}data: ${typeof item.data === "string" ? item.data : JSON.stringify(item.data)}\n\n`);
  res.end();
}

async function body(req: IncomingMessage): Promise<Record<string, unknown>> {
  let text = "";
  for await (const chunk of req) text += chunk;
  return JSON.parse(text) as Record<string, unknown>;
}

test("real ACP stdio -> native Pi CLI handles all protocols, policy, cancellation and ordered terminal events", { timeout: 30_000 }, async () => {
  const requests: Array<{ url: string; body: Record<string, unknown> }> = [];
  let cancelledAtGateway = false;
  let toolRound = false;
  const server = createServer(async (req, res) => {
    const payload = await body(req);
    requests.push({ url: req.url!, body: payload });
    const prompt = JSON.stringify(payload);
    if (prompt.includes("CANCEL_ME")) {
      res.once("close", () => { cancelledAtGateway = true; });
      res.writeHead(200, { "content-type": "text/event-stream" });
      res.write(": waiting\n\n");
      return;
    }
    if (req.url!.includes("chat/completions")) {
      if (prompt.includes("DENY_TOOL") && !toolRound) {
        toolRound = true;
        sse(res, [
          { data: { id: "c1", object: "chat.completion.chunk", created: 0, model: "chat-model", choices: [{ index: 0, delta: { role: "assistant", tool_calls: [{ index: 0, id: "write-1", type: "function", function: { name: "write", arguments: JSON.stringify({ path: join(work!, "denied.txt"), content: "bad" }) } }] }, finish_reason: null }] } },
          { data: { id: "c1", object: "chat.completion.chunk", created: 0, model: "chat-model", choices: [{ index: 0, delta: {}, finish_reason: "tool_calls" }], usage: { prompt_tokens: 3, completion_tokens: 2 } } },
          { data: "[DONE]" },
        ]);
      } else sse(res, [
        { data: { id: "c2", object: "chat.completion.chunk", created: 0, model: "chat-model", choices: [{ index: 0, delta: { role: "assistant", content: "chat-ok" }, finish_reason: null }] } },
        { data: { id: "c2", object: "chat.completion.chunk", created: 0, model: "chat-model", choices: [{ index: 0, delta: {}, finish_reason: "stop" }], usage: { prompt_tokens: 4, completion_tokens: 2 } } }, { data: "[DONE]" },
      ]);
    } else if (req.url!.includes("responses")) {
      sse(res, [
        { data: { type: "response.output_item.added", item: { type: "message", id: "r1", role: "assistant", status: "in_progress", content: [] } } },
        { data: { type: "response.content_part.added", part: { type: "output_text", text: "" } } },
        { data: { type: "response.output_text.delta", delta: "responses-ok" } },
        { data: { type: "response.output_item.done", item: { type: "message", id: "r1", role: "assistant", status: "completed", content: [{ type: "output_text", text: "responses-ok" }] } } },
        { data: { type: "response.completed", response: { status: "completed", usage: { input_tokens: 5, output_tokens: 2, total_tokens: 7, input_tokens_details: { cached_tokens: 0 } } } } },
      ]);
    } else {
      sse(res, [
        { event: "message_start", data: { type: "message_start", message: { id: "a1", usage: { input_tokens: 4, output_tokens: 0, cache_read_input_tokens: 0, cache_creation_input_tokens: 0 } } } },
        { event: "content_block_start", data: { type: "content_block_start", index: 0, content_block: { type: "text", text: "" } } },
        { event: "content_block_delta", data: { type: "content_block_delta", index: 0, delta: { type: "text_delta", text: "anthropic-ok" } } },
        { event: "content_block_stop", data: { type: "content_block_stop", index: 0 } },
        { event: "message_delta", data: { type: "message_delta", delta: { stop_reason: "end_turn" }, usage: { input_tokens: 4, output_tokens: 2, cache_read_input_tokens: 0, cache_creation_input_tokens: 0 } } },
        { event: "message_stop", data: { type: "message_stop" } },
      ]);
    }
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const port = (server.address() as { port: number }).port;
  let work: string | undefined = await mkdtemp(join(tmpdir(), "fusion-pi-acp-e2e-"));
  const agentDir = join(work, "agent");
  await import("node:fs/promises").then((fs) => fs.mkdir(agentDir));
  const provider = (api: string, id: string) => ({ baseUrl: `http://127.0.0.1:${port}`, api, apiKey: "$TEST_PI_KEY", authHeader: true, models: [{ id, contextWindow: 8192, maxTokens: 321, input: ["text"], reasoning: false }] });
  await writeFile(join(agentDir, "models.json"), JSON.stringify({ providers: { anthropic: { ...provider("anthropic-messages", "anthropic-model"), models: [{ id: "anthropic-model", input: ["text"] }] } } }));
  await writeFile(join(agentDir, "settings.json"), JSON.stringify({ defaultProvider: "anthropic", defaultModel: "anthropic-model" }));
  const rejectedChild = spawn(process.execPath, ["--import", "tsx", resolve("src/cli.ts")], { cwd: resolve("."), env: { ...process.env, PI_CODING_AGENT_DIR: agentDir, FUSION_PI_EXECUTABLE: resolve("../node_modules/.bin/pi"), TEST_PI_KEY: "test-secret" }, stdio: ["pipe", "pipe", "pipe"] });
  const rejectedConnection = new ClientSideConnection(() => ({ sessionUpdate() {}, requestPermission() { return { outcome: { outcome: "cancelled" } }; } }) as never, ndJsonStream(Writable.toWeb(rejectedChild.stdin) as WritableStream<Uint8Array>, Readable.toWeb(rejectedChild.stdout) as ReadableStream<Uint8Array>));
  try {
    await rejectedConnection.initialize({ protocolVersion: PROTOCOL_VERSION, clientCapabilities: {} });
    await rejectedConnection.authenticate({ methodId: "gateway", _meta: { gateway: { baseUrl: `http://127.0.0.1:${port}`, providerName: "anthropic", headers: { Authorization: "Bearer test-secret" } } } });
    const rejection = await rejectedConnection.newSession({ cwd: work, mcpServers: [] }).then(() => "resolved", (error) => String(error));
    assert.notEqual(rejection, "resolved", "session/new must reject omitted managed model capabilities");
  } finally {
    rejectedChild.kill("SIGKILL");
    await once(rejectedChild, "exit");
  }
  await writeFile(join(agentDir, "models.json"), JSON.stringify({ providers: { anthropic: provider("anthropic-messages", "anthropic-model"), responses: provider("openai-responses", "responses-model"), chat: provider("openai-completions", "chat-model") } }));
  const child = spawn(process.execPath, ["--import", "tsx", resolve("src/cli.ts")], { cwd: resolve("."), env: { ...process.env, PI_CODING_AGENT_DIR: agentDir, FUSION_PI_EXECUTABLE: resolve("../node_modules/.bin/pi"), TEST_PI_KEY: "test-secret" }, stdio: ["pipe", "pipe", "pipe"] });
  const updates: SessionNotification[] = [];
  let permissionCount = 0;
  const connection = new ClientSideConnection(() => ({
    sessionUpdate(value: SessionNotification) { updates.push(value); },
    requestPermission() { permissionCount++; return { outcome: { outcome: "selected", optionId: "reject_once" } }; },
  }) as never, ndJsonStream(Writable.toWeb(child.stdin) as WritableStream<Uint8Array>, Readable.toWeb(child.stdout) as ReadableStream<Uint8Array>));
  try {
    await connection.initialize({ protocolVersion: PROTOCOL_VERSION, clientCapabilities: {} });
    await connection.authenticate({ methodId: "gateway", _meta: { gateway: { baseUrl: `http://127.0.0.1:${port}`, providerName: "anthropic", headers: { Authorization: "Bearer test-secret" } } } });
    const session = await connection.newSession({ cwd: work, mcpServers: [] });
    for (const [model, expected] of [["anthropic-model", "anthropic-ok"], ["responses-model", "responses-ok"], ["chat-model", "chat-ok"]] as const) {
      await connection.setSessionConfigOption({ sessionId: session.sessionId, configId: "model", value: model });
      const before = updates.length;
      assert.deepEqual(await connection.prompt({ sessionId: session.sessionId, prompt: [{ type: "text", text: `reply ${model}` }] }), { stopReason: "end_turn" });
      assert.equal(updates.slice(before).filter((u) => u.update.sessionUpdate === "agent_message_chunk").map((u) => (u.update as { content: { text: string } }).content.text).join(""), expected);
      assert.equal(updates.at(-1)?.update.sessionUpdate, "usage_update", "usage must flush before terminal response");
    }
    const anthropicTools = requests.find((request) => request.body.model === "anthropic-model")?.body.tools as Array<{ name: string }> | undefined;
    for (const name of ["read", "edit", "write", "bash"]) {
      assert.ok(anthropicTools?.some((tool) => tool.name === name), `Native Pi tool ${name} must reach the real provider request`);
    }
    await assert.rejects(connection.prompt({ sessionId: session.sessionId, prompt: [{ type: "text", text: "DENY_TOOL" }] }));
    assert.equal(permissionCount, 1);
    await assert.rejects(readFile(join(work, "denied.txt")), { code: "ENOENT" });
    const pending = connection.prompt({ sessionId: session.sessionId, prompt: [{ type: "text", text: "CANCEL_ME" }] });
    await new Promise((resolve) => setTimeout(resolve, 100));
    await connection.cancel({ sessionId: session.sessionId });
    assert.equal((await pending).stopReason, "cancelled");
    assert.equal(cancelledAtGateway, true);
    assert.ok(requests.some((r) => r.body.max_tokens === 321 || r.body.max_output_tokens === 321), "managed maxTokens must reach provider");
  } finally {
    child.kill("SIGKILL");
    server.close();
    if (work) await rm(work, { recursive: true, force: true });
  }
});
