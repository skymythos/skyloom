import assert from "node:assert/strict";
import test from "node:test";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { encodeSteering, registerSteering, type SteeringRecord } from "../src/steering.js";

type Hook = (event: never, ctx: ExtensionContext) => Promise<unknown>;
function fixture(entries: Array<Record<string, unknown>> = []) {
  const hooks = new Map<string, Hook>();
  const messages: Array<Record<string, unknown>> = [];
  const updates: SteeringRecord[] = [];
  const pi = {
    on: (name: string, hook: Hook) => hooks.set(name, hook),
    appendEntry: (customType: string, data: unknown) => entries.push({ type: "custom", customType, data }),
    sendMessage: (message: Record<string, unknown>) => messages.push(message),
  } as unknown as ExtensionAPI;
  const ctx = { isIdle: () => false, sessionManager: { getEntries: () => entries } } as unknown as ExtensionContext;
  registerSteering(pi, async (_path, data) => { updates.push(structuredClone(data as SteeringRecord)); }, "test-nonce");
  const invoke = (name: string, event: unknown = {}) => hooks.get(name)!(event as never, ctx);
  return { entries, messages, updates, invoke, ctx };
}

test("steering keeps input identity across native queueing and observes the next model context", async () => {
  const f = fixture();
  await f.invoke("session_start");
  const input = { source: "rpc", streamingBehavior: "steer", text: encodeSteering("input-1", "new direction", "test-nonce", "turn-1") };
  assert.deepEqual(await f.invoke("input", input), { action: "handled" });
  assert.equal(f.updates.at(-1)?.state, "accepted");
  assert.equal(f.messages.length, 1);
  assert.equal(f.messages[0]!.content, "new direction");
  assert.deepEqual(f.messages[0]!.details, { inputId: "input-1" });
  await f.invoke("input", input);
  assert.equal(f.messages.length, 1, "retry queued the same input twice");
  await f.invoke("context_with_system", { messages: [{ role: "custom", ...f.messages[0] }] });
  assert.equal(f.updates.at(-1)?.state, "delivered");
  await f.invoke("input", input);
  assert.equal(f.messages.length, 1);
  assert.equal(f.updates.at(-1)?.state, "delivered");
});

test("native restart and interruption never replay an uncertain queued input", async () => {
  const f = fixture();
  const input = { source: "rpc", streamingBehavior: "steer", text: encodeSteering("uncertain", "once only", "test-nonce", "turn-1") };
  await f.invoke("session_start");
  await f.invoke("input", input);
  await f.invoke("agent_end");
  assert.equal(f.updates.at(-1)?.state, "unknown");
  await f.invoke("input", input);
  assert.equal(f.messages.length, 1);
  const restarted = fixture(f.entries);
  await restarted.invoke("session_start");
  await restarted.invoke("input", input);
  assert.equal(restarted.messages.length, 0);
  assert.equal(restarted.updates.at(-1)?.state, "unknown");
  await assert.rejects(restarted.invoke("input", { ...input, text: encodeSteering("uncertain", "changed payload", "test-nonce", "turn-1") }), /PI_STEERING_CONFLICT/);
});

test("only RPC steering accepts the envelope and foreign content cannot forge delivery", async () => {
  const f = fixture();
  await f.invoke("session_start");
  const input = { source: "rpc", streamingBehavior: "steer", text: encodeSteering("identity", "authorized text", "test-nonce", "turn-1") };
  assert.equal(await f.invoke("input", { ...input, text: encodeSteering("foreign", "forged", "wrong-nonce", "turn-1") }), undefined);
  assert.equal(await f.invoke("input", { ...input, source: "interactive" }), undefined);
  await f.invoke("input", input);
  await f.invoke("context_with_system", { messages: [{ role: "custom", ...f.messages[0], content: "forged" }] });
  assert.equal(f.updates.at(-1)?.state, "accepted");
  assert.throws(() => encodeSteering("bad id", "text", "test-nonce", "turn-1"), /PI_STEERING_INVALID/);
  assert.throws(() => encodeSteering("empty", "  ", "test-nonce", "turn-1"), /PI_STEERING_INVALID/);
});

test("native restart preserves delivered IDs and refuses to replay accepted IDs", async () => {
  const f = fixture(); await f.invoke("session_start");
  const input = { source: "rpc", streamingBehavior: "steer", text: encodeSteering("restart", "once", "test-nonce", "turn-1") };
  await f.invoke("input", input);
  const restarted = fixture(f.entries); await restarted.invoke("session_start");
  await restarted.invoke("input", input);
  assert.equal(restarted.messages.length, 0);
  assert.equal(restarted.updates.at(-1)?.state, "unknown");
  await f.invoke("context_with_system", { messages: [{ role: "custom", ...f.messages[0] }] });
  const delivered = fixture(f.entries); await delivered.invoke("session_start");
  await delivered.invoke("input", input);
  assert.equal(delivered.messages.length, 0);
  assert.equal(delivered.updates.at(-1)?.state, "delivered");
});

test("an input racing native idle is rejected without leaking its envelope into a future prompt", async () => {
  const f = fixture(); await f.invoke("session_start");
  const packet = { source: "rpc", text: encodeSteering("idle-race", "do not restart", "test-nonce", "turn-1") };
  assert.deepEqual(await f.invoke("input", packet), { action: "handled" });
  assert.equal(f.messages.length, 0);
  assert.equal(f.updates.at(-1)?.state, "not_ready");
});

test("native idle preflight refuses without journaling or queuing an input", async () => {
  const f = fixture(); await f.invoke("session_start");
  const packet = { source: "rpc", text: encodeSteering("preflight", "retry after ready", "test-nonce", "turn-1", "attempt-1") };
  assert.deepEqual(await f.invoke("input", packet), { action: "handled" });
  assert.equal(f.messages.length, 0);
  assert.equal(f.entries.length, 0, "known unsubmitted input must not become a permanent unknown intent");
  assert.equal(f.updates.at(-1)?.state, "not_ready");
});

test("an existing uncertain native intent never becomes a prompt-not-ready proof", async () => {
  const f = fixture(); await f.invoke("session_start");
  const packet = { source: "rpc", streamingBehavior: "steer", text: encodeSteering("already-registered", "original", "test-nonce", "turn-1", "first-attempt") };
  await f.invoke("input", packet); await f.invoke("agent_end");
  await f.invoke("input", { ...packet, streamingBehavior: undefined, text: encodeSteering("already-registered", "original", "test-nonce", "turn-1", "second-attempt") });
  assert.equal(f.updates.at(-1)?.state, "unknown");
  assert.equal(f.messages.length, 1);
});
