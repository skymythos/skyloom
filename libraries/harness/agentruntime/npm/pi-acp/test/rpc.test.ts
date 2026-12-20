import assert from "node:assert/strict";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { PiRpc, type RpcEvent } from "../src/rpc.js";

const fixture = fileURLToPath(new URL("./rpc-fixture.mjs", import.meta.url));
function create(events: RpcEvent[] = []): PiRpc {
  return new PiRpc(
    process.execPath,
    [fixture],
    process.cwd(),
    process.env,
    (event) => events.push(event),
  );
}
function gone(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return false;
  } catch {
    return true;
  }
}

test("native RPC waits beyond agent_end, preserves Unicode JSONL and verifies settlement", async () => {
  const events: RpcEvent[] = [];
  const rpc = create(events);
  try {
    await rpc.initialized();
    let completed = false;
    const prompt = rpc.prompt("work").then(() => {
      completed = true;
    });
    const state = await rpc.command<{ isStreaming: boolean }>("get_state");
    assert.equal(state.isStreaming, true);
    assert.equal(completed, false);
    assert.equal(
      (
        events.find((event) => event.type === "message_update")
          ?.assistantMessageEvent as { delta: string }
      ).delta,
      "中文\u2028继续\u2029完成",
    );
    await rpc.command("settle");
    await prompt;
    assert.equal(completed, true);
  } finally {
    await rpc.close();
  }
});

test("native RPC failures and command timeouts invalidate and reap the process", async () => {
  for (const command of ["hang", "invalid", "oversized"]) {
    const rpc = create();
    await rpc.initialized();
    const { pid } = await rpc.command<{ pid: number }>("get_state");
    await assert.rejects(rpc.command(command, {}, 30));
    await rpc.close();
    assert.equal(gone(pid), true, command);
    assert.throws(() => rpc.command("get_state"));
  }
});

test("a process exiting after settlement cannot report prompt success", async () => {
  const rpc = create();
  await rpc.initialized();
  try {
    await assert.rejects(rpc.prompt("exit-after-settled"));
  } finally {
    await rpc.close();
  }
});

test("spawn failures close promptly and ignored SIGTERM descendants are killed", async () => {
  const absent = new PiRpc(
    "/does-not-exist/fusion-pi",
    [],
    process.cwd(),
    process.env,
    () => {},
  );
  await assert.rejects(absent.initialized());
  await absent.close();
  const rpc = create();
  await rpc.initialized();
  const { pid } = await rpc.command<{ pid: number }>("descendant");
  await rpc.close();
  for (let i = 0; i < 20 && !gone(pid); i++)
    await new Promise((resolve) => setTimeout(resolve, 25));
  assert.equal(gone(pid), true, "native CLI descendant survived cleanup");
});


test("steering timeout does not cancel or replace the active prompt", async () => {
  const rpc = create();
  try {
    await rpc.initialized();
    const prompt = rpc.prompt("working");
    await rpc.command("get_state");
    assert.equal(rpc.isPromptRunning(), true);
    await assert.rejects(rpc.steer("hang", 10), /PI_RPC_TIMEOUT:steer/);
    const state = await rpc.command<{ isStreaming: boolean }>("get_state");
    assert.equal(state.isStreaming, true);
    await rpc.command("settle");
    await prompt;
    assert.equal(rpc.isPromptRunning(), false);
    assert.throws(() => rpc.steer("idle"), /PI_STEERING_NOT_RUNNING/);
  } finally { await rpc.close(); }
});
