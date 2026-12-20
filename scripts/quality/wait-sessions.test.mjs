import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const wait = vm.runInNewContext(readFileSync(new URL("./wait-sessions.js", import.meta.url), "utf8"));
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));

function terminal(t, definitions) {
  const jobs = new Map(definitions.map(([id, code]) => {
    const process = spawn(globalThis.process.execPath, ["-e", code]);
    const job = { process, output: "", offset: 0, code: null, calls: 0 };
    process.stdout.on("data", data => { job.output += data; });
    process.stderr.on("data", data => { job.output += data; });
    process.on("close", code => { job.code = code; });
    t.after(() => { if (job.code === null) process.kill(); });
    return [id, job];
  }));
  return {
    jobs,
    writeStdin: async ({ session_id, chars }) => {
      assert.equal(chars, "");
      const job = jobs.get(session_id);
      if (!job) throw new Error("unknown fixture session");
      job.calls++;
      await delay(15);
      const output = job.output.slice(job.offset);
      job.offset = job.output.length;
      return job.code === null ? { session_id, output } : { exit_code: job.code, output };
    },
  };
}

test("等待真实进程，保留失败码与逐块输出，并等待其他进程完成", async t => {
  const adapter = terminal(t, [
    [1, 'console.log("begin"); setTimeout(() => { console.error("failure"); process.exit(7); }, 80)'],
    [2, 'setTimeout(() => { console.log("done"); }, 140)'],
  ]);
  const notices = [];
  const result = await wait([1, 2], { ...adapter, progress: value => notices.push(value) });
  assert.equal(result.status, "failed");
  assert.equal(result.sessions[0].exit_code, 7);
  assert.equal(result.sessions[0].output, "begin\nfailure\n");
  assert.equal(result.sessions[1].output, "done\n");
  assert.equal(result.sessions[1].exit_code, 0);
  assert.ok(adapter.jobs.get(1).calls > 1);
  assert.ok(notices.length < adapter.jobs.get(1).calls + adapter.jobs.get(2).calls);
});

test("超时返回未完成且不杀进程，同一会话随后可继续等待", async t => {
  const adapter = terminal(t, [[3, 'console.log("started");setTimeout(() => console.log("finished"), 180)']]);
  const first = await wait([3], { ...adapter, timeoutMs: 1 });
  assert.equal(first.status, "pending");
  assert.equal(first.sessions[0].exit_code, null);
  assert.equal(adapter.jobs.get(3).process.killed, false);
  const second = await wait([3], adapter);
  assert.equal(second.status, "passed");
  assert.equal(first.sessions[0].output + second.sessions[0].output, "started\nfinished\n");
});

test("会话丢失不能报通过，也不自动重启命令", async () => {
  let calls = 0;
  const result = await wait([4], { writeStdin: async () => { calls++; throw new Error("session lost"); } });
  assert.equal(result.status, "pending");
  assert.equal(result.sessions[0].state, "unknown");
  assert.match(result.sessions[0].error, /session lost/);
  assert.equal(calls, 1);
});

test("同轮一个工具失败时，仍保留其他会话已完成的输出", async () => {
  const result = await wait([4, 5], { writeStdin: async ({ session_id }) => {
    if (session_id === 4) throw new Error("session lost");
    return { exit_code: 0, output: "retained\n" };
  } });
  assert.equal(result.status, "pending");
  assert.equal(result.sessions[1].output, "retained\n");
});

test("损坏结果与不匹配的会话 ID 不能报通过", async () => {
  for (const value of [null, { output: "partial" }, { session_id: 99, output: "partial" }]) {
    const result = await wait([6], { writeStdin: async () => value });
    assert.equal(result.status, "pending");
    assert.equal(result.sessions[0].state, "unknown");
  }
});

test("空清单、重复 ID 和无效时间不允许被当成验证通过", async () => {
  for (const ids of [[], [1, 1], [0], [1.5]]) {
    await assert.rejects(wait(ids, { writeStdin: async () => {} }));
  }
  await assert.rejects(wait([1], { timeoutMs: 0 }));
});
