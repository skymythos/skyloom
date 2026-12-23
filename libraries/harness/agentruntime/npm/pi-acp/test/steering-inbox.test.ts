import assert from "node:assert/strict";
import test from "node:test";
import { SteeringInbox } from "../src/steering-inbox.js";
import { steeringDigest, type SteeringRecord } from "../src/steering.js";

const record = (state: SteeringRecord["state"]): SteeringRecord => ({ inputId: "input-1", turnId: "turn-1", digest: steeringDigest("direction"), state });

test("host never equates RPC success with native acceptance and reconciles by query only", async () => {
  const inbox = new SteeringInbox("nonce");
  let submitted = 0, queried = 0;
  const rpc = {
    isPromptRunning: () => true,
    steer: async () => { submitted++; throw new Error("controlled lost response"); },
    steeringControl: async () => { queried++; await inbox.observe(record("accepted")); },
  };
  assert.deepEqual(await inbox.submit(rpc, "input-1", "direction", "turn-1"), { inputId: "input-1", state: "unknown" });
  assert.deepEqual(await inbox.query(rpc, "input-1", "turn-1"), { inputId: "input-1", state: "accepted" });
  assert.deepEqual(await inbox.submit(rpc, "input-1", "direction", "turn-1"), { inputId: "input-1", state: "accepted" });
  assert.equal(submitted, 1); assert.equal(queried, 1);
  await assert.rejects(inbox.submit(rpc, "input-1", "different", "turn-1"), /CONFLICT/);
  await assert.rejects(inbox.query(rpc, "input-1", "foreign-turn"), /CONFLICT/);
});

test("a concurrent retry shares one native submission and delivery proof outranks cancellation", async () => {
  const inbox = new SteeringInbox("nonce");
  let finish!: () => void, submissions = 0;
  const gate = new Promise<void>(r => { finish = r; });
  const rpc = { isPromptRunning: () => true, steer: async () => { submissions++; await gate; await inbox.observe(record("accepted")); }, steeringControl: async () => {} };
  const first = inbox.submit(rpc, "input-1", "direction", "turn-1");
  const second = inbox.submit(rpc, "input-1", "direction", "turn-1");
  finish(); await Promise.all([first, second]); assert.equal(submissions, 1);
  await inbox.observe(record("cancelled"));
  await inbox.observe(record("unknown"));
  assert.deepEqual(await inbox.query(rpc, "input-1", "turn-1"), { inputId: "input-1", state: "cancelled" });
  await inbox.observe(record("delivered"));
  await inbox.observe(record("cancelled"));
  assert.deepEqual(await inbox.query(rpc, "input-1", "turn-1"), { inputId: "input-1", state: "delivered" });
});

test("queries and invalid or idle targets do not create an input", async () => {
  const inbox = new SteeringInbox("nonce");
  let submissions = 0;
  const rpc = { isPromptRunning: () => false, steer: async () => { submissions++; }, steeringControl: async () => { throw new Error("unavailable"); } };
  assert.deepEqual(await inbox.query(rpc, "missing", "turn-1"), { inputId: "missing", state: "unknown" });
  assert.deepEqual(await inbox.submit(rpc, "input-1", "direction", "turn-1"), { inputId: "input-1", turnId: "turn-1", state: "not_ready", code: "prompt_not_ready", unsubmitted: true });
  await assert.rejects(inbox.submit(rpc, "bad id", "direction", "turn-1"), /INVALID/);
  assert.equal(await inbox.observe({ inputId: "x", state: "delivered" }), false);
  await inbox.observe(record("unknown"));
  assert.equal(await inbox.observe({ ...record("delivered"), digest: steeringDigest("forged") }), false);
  assert.deepEqual(await inbox.submit(rpc, "input-1", "direction", "turn-1"), { inputId: "input-1", state: "unknown" });
  assert.equal(submissions, 0);
});

test("a late refusal from a prior attempt cannot prove a subsequent attempt unsubmitted", async () => {
  const inbox = new SteeringInbox("nonce");
  const packets: Array<{ attemptId: string }> = [];
  let oldRefusal: Record<string, unknown>;
  const rpc = {
    isPromptRunning: () => true,
    steer: async (text: string) => {
      const packet = JSON.parse(text.slice(text.indexOf(":") + 1)) as { attemptId: string };
      packets.push(packet);
      if (packets.length === 1) {
        oldRefusal = { ...record("unknown"), attemptId: packet.attemptId, state: "not_ready", code: "prompt_not_ready", unsubmitted: true };
        assert.equal(await inbox.observe(oldRefusal), true);
      } else {
        assert.equal(await inbox.observe(oldRefusal), false, "prior attempt's late proof granted replay");
      }
    },
    steeringControl: async () => {},
  };
  assert.deepEqual(await inbox.submit(rpc, "input-1", "direction", "turn-1"), { inputId: "input-1", turnId: "turn-1", state: "not_ready", code: "prompt_not_ready", unsubmitted: true });
  assert.deepEqual(await inbox.submit(rpc, "input-1", "direction", "turn-1"), { inputId: "input-1", state: "unknown" });
  assert.notEqual(packets[0]!.attemptId, packets[1]!.attemptId);
  assert.equal(await inbox.observe(oldRefusal!), false, "completed attempt cannot be reclassified by a late proof");
});
