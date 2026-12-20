import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer, type ServerResponse } from "node:http";
import { mkdtemp, mkdir, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { spawn } from "node:child_process";
import { Readable, Writable } from "node:stream";
import test from "node:test";
import { ClientSideConnection, PROTOCOL_VERSION, ndJsonStream, type SessionNotification } from "@agentclientprotocol/sdk";

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(r => { resolve = r; });
  return { promise, resolve };
}
async function waitGate<T>(name: string, promise: Promise<T>): Promise<T> {
  let timer: NodeJS.Timeout | undefined;
  try { return await Promise.race([promise, new Promise<T>((_, reject) => { timer = setTimeout(() => reject(new Error(`controlled gate timeout: ${name}`)), 5000); })]); }
  finally { clearTimeout(timer); }
}

function reply(response: ServerResponse): void {
  response.writeHead(200, { "content-type": "text/event-stream" });
  const base = { id: "controlled", object: "chat.completion.chunk", created: 0, model: "probe-model" };
  response.write(`data: ${JSON.stringify({ ...base, choices: [{ index: 0, delta: { role: "assistant", content: "controlled reply" }, finish_reason: null }] })}\n\n`);
  response.write(`data: ${JSON.stringify({ ...base, choices: [{ index: 0, delta: {}, finish_reason: "stop" }], usage: { prompt_tokens: 5, completion_tokens: 3 } })}\n\ndata: [DONE]\n\n`);
  response.end();
}

test("ACP input reaches native Pi next request once; query never queues and abort cancels pending input", { timeout: 30_000 }, async () => {
  const requests: Array<Record<string, unknown>> = [];
  const first = deferred<ServerResponse>(), cancelling = deferred<ServerResponse>();
  const preflight = deferred<ServerResponse>(), preflightModel = deferred<ServerResponse>();
  const server = createServer(async (req, res) => {
    if (req.url === "/preflight-gate") { preflight.resolve(res); return; }
    let text = ""; for await (const chunk of req) text += chunk;
    const body = JSON.parse(text) as Record<string, unknown>;
    requests.push(body);
    const last = JSON.stringify((body.messages as unknown[]).at(-1));
    if (last.includes("PREFLIGHT_ROOT")) { preflightModel.resolve(res); return; }
    if (last.includes("RUN_ONE")) { first.resolve(res); return; }
    if (last.includes("RUN_CANCEL")) { cancelling.resolve(res); return; }
    reply(res);
  });
  await new Promise<void>(r => server.listen(0, "127.0.0.1", r));
  const port = (server.address() as { port: number }).port;
  const work = await mkdtemp(join(tmpdir(), "fusion-pi-steer-"));
  const agentDir = join(work, "agent"); await mkdir(agentDir);
  await writeFile(join(agentDir, "models.json"), JSON.stringify({ providers: { probe: { api: "openai-completions", baseUrl: `http://127.0.0.1:${port}`, apiKey: "controlled-key", models: [{ id: "probe-model", contextWindow: 8192, maxTokens: 256, reasoning: false, input: ["text"] }] } } }));
  await mkdir(join(agentDir, "extensions"));
  await writeFile(join(agentDir, "extensions", "preflight.ts"), `export default function(pi) { pi.on("input", async event => { if (event.text === "PREFLIGHT_ROOT") await fetch("http://127.0.0.1:${port}/preflight-gate"); }); }`);
  await writeFile(join(agentDir, "settings.json"), JSON.stringify({ defaultProvider: "probe", defaultModel: "probe-model", retry: { enabled: false }, compaction: { enabled: false } }));
  const child = spawn(process.execPath, ["--import", "tsx", process.env.FUSION_PI_TEST_ADAPTER || resolve("src/cli.ts")], {
    cwd: resolve("."), env: { PATH: `${dirname(process.execPath)}:/usr/bin:/bin`, HOME: work, PI_CODING_AGENT_DIR: agentDir, FUSION_PI_CONFIG_SOURCE: "local_cli", FUSION_PI_EXECUTABLE: resolve("../node_modules/.bin/pi"), FUSION_PI_MODEL: "probe-model", NODE_V8_COVERAGE: process.env.NODE_V8_COVERAGE }, stdio: ["pipe", "pipe", "pipe"],
  });
  child.stderr.resume();
  const updates: SessionNotification[] = [];
  const connection = new ClientSideConnection(() => ({ sessionUpdate: (value: SessionNotification) => { updates.push(value); }, requestPermission: () => ({ outcome: { outcome: "cancelled" } }) }) as never,
    ndJsonStream(Writable.toWeb(child.stdin) as WritableStream<Uint8Array>, Readable.toWeb(child.stdout) as ReadableStream<Uint8Array>));
  try {
    await connection.initialize({ protocolVersion: PROTOCOL_VERSION, clientCapabilities: {} });
    const session = await connection.newSession({ cwd: work, mcpServers: [] });
    const steer = (inputId: string, text: string, turnId = "turn-1", queryOnly = false) => connection.extMethod("_fusion/steer", { sessionId: session.sessionId, turnId, inputId, text, queryOnly });
    const expectedRefusal = { inputId: "input-preflight", turnId: "turn-preflight", state: "not_ready", code: "prompt_not_ready", unsubmitted: true };
    assert.deepEqual(await steer("input-preflight", "PRE_FLIGHT_DIRECTION", "turn-preflight"), expectedRefusal);
    const initialPrompt = connection.prompt({ sessionId: session.sessionId, _meta: { "fusion.io/turnId": "turn-preflight" }, prompt: [{ type: "text", text: "PREFLIGHT_ROOT" }] });
    const gate = await waitGate("native preflight", preflight.promise);
    assert.equal(requests.length, 0);
    assert.deepEqual(await steer("input-preflight", "PRE_FLIGHT_DIRECTION", "turn-preflight"), expectedRefusal);
    gate.end("{}");
    const modelGate = await waitGate("preflight model request", preflightModel.promise);
    assert.deepEqual(await steer("input-preflight", "PRE_FLIGHT_DIRECTION", "turn-preflight"), { inputId: "input-preflight", state: "accepted" });
    reply(modelGate);
    assert.equal((await initialPrompt).stopReason, "end_turn");
    assert.equal(requests.length, 2);
    assert.equal(JSON.stringify(requests.at(-1)).includes("PRE_FLIGHT_DIRECTION"), true);
    const beforeOriginal = requests.length;
    const prompt = connection.prompt({ sessionId: session.sessionId, _meta: { "fusion.io/turnId": "turn-1" }, prompt: [{ type: "text", text: "RUN_ONE" }] });
    const initialResponse = await waitGate("first model request", first.promise);
    await assert.rejects(connection.prompt({ sessionId: session.sessionId, _meta: { "fusion.io/turnId": "unrelated" }, prompt: [{ type: "text", text: "REJECT_CONCURRENT_PROMPT" }] }));
    assert.deepEqual(await steer("input-1", "STEER_DIRECTION"), { inputId: "input-1", state: "accepted" });
    assert.deepEqual(await steer("input-1", "STEER_DIRECTION"), { inputId: "input-1", state: "accepted" });
    await assert.rejects(steer("input-1", "different"));
    await assert.rejects(steer("old-turn-input", "reject old target", "old-turn"));
    assert.deepEqual(await steer("query-unknown", "NEVER_QUEUE_QUERY", "turn-1", true), { inputId: "query-unknown", state: "unknown" });
    reply(initialResponse);
    assert.equal((await prompt).stopReason, "end_turn");
    assert.equal(requests.length, beforeOriginal + 2);
    const deliveredBody = JSON.stringify(requests.at(-1));
    assert.equal(deliveredBody.includes("STEER_DIRECTION"), true);
    assert.equal(deliveredBody.includes("FUSION_STEERING_V1"), false);
    assert.equal(deliveredBody.includes("input-1"), false);
    assert.equal(deliveredBody.includes("NEVER_QUEUE_QUERY"), false);
    assert.deepEqual(await steer("input-1", "", "turn-1", true), { inputId: "input-1", state: "delivered" });
    const receiptUpdates = updates.flatMap(u => "_meta" in u.update ? [u.update._meta?.["fusion.io/steering"]] : []).filter(Boolean) as Array<{ inputId: string; state: string }>;
    assert.ok(receiptUpdates.some(r => r.inputId === "input-1" && r.state === "delivered"));
    const stopPrompt = connection.prompt({ sessionId: session.sessionId, _meta: { "fusion.io/turnId": "turn-2" }, prompt: [{ type: "text", text: "RUN_CANCEL" }] });
    await waitGate("cancel model request", cancelling.promise);
    assert.deepEqual(await steer("input-cancel", "MUST_NOT_CONTINUE", "turn-2"), { inputId: "input-cancel", state: "accepted" });
    await connection.cancel({ sessionId: session.sessionId });
    assert.equal((await stopPrompt).stopReason, "cancelled");
    assert.deepEqual(await steer("input-cancel", "", "turn-2", true), { inputId: "input-cancel", state: "cancelled" });
    assert.equal((await connection.prompt({ sessionId: session.sessionId, _meta: { "fusion.io/turnId": "turn-3" }, prompt: [{ type: "text", text: "AFTER_ABORT" }] })).stopReason, "end_turn");
    assert.equal(JSON.stringify(requests.at(-1)).includes("MUST_NOT_CONTINUE"), false);
  } finally {
    if (child.exitCode === null && child.signalCode === null) {
      const exited = once(child, "exit");
      child.kill("SIGTERM");
      await exited.catch(() => {});
    }
    server.closeAllConnections(); await new Promise<void>(r => server.close(() => r()));
    await rm(work, { recursive: true, force: true });
  }
});
