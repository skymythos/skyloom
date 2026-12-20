// 显式运行真实模型的验收入口。只保留用量与工具名，不保存凭据、提示词或模型正文。
import assert from "node:assert/strict";
import { parseArgs } from "node:util";
import { mkdtemp, mkdir, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { createRequire } from "node:module";
import { spawn } from "node:child_process";
import { Readable, Writable } from "node:stream";
import { once } from "node:events";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const require = createRequire(join(root, "libraries/harness/agentruntime/npm/pi-acp/package.json"));
const { ClientSideConnection, PROTOCOL_VERSION, ndJsonStream } = await import(pathToFileURL(require.resolve("@agentclientprotocol/sdk")));
const { values } = parseArgs({ options: { runtime: { type: "string" }, adapter: { type: "string" }, output: { type: "string" }, "pi-executable": { type: "string" }, "pi-model": { type: "string" }, "pi-agent-dir": { type: "string" } } });
assert.ok(["claude", "pi"].includes(values.runtime), "--runtime 必须为 claude 或 pi");
assert.ok(values.output, "必须指定 --output 保存脱敏证据");
const work = await mkdtemp(join(tmpdir(), "fusion-context-real-"));
const updates = [], tools = [], turns = [];
let stderr = "", child;

async function prepareWorkspace() {
  const body = "---\nname: context-probe\ndescription: Verify context accounting with the context_probe echo MCP tool.\n---\n\nRead this skill and call the context_probe echo tool once. Keep the reply short.\n";
  for (const directory of [".claude", ".pi"]) {
    const target = join(work, directory, "skills", "context-probe");
    await mkdir(target, { recursive: true });
    await writeFile(join(target, "SKILL.md"), body);
  }
  await writeFile(join(work, "AGENTS.md"), "# Context accounting acceptance\nUse the supplied skill and echo MCP tool. Do not edit files or run shell commands.\n");
}

function record(notification) {
  const update = notification.update;
  if (update.sessionUpdate === "tool_call") tools.push(update.title);
  if (update.sessionUpdate !== "usage_update") return;
  updates.push({ receivedAt: new Date().toISOString(), used: update.used, size: update.size, details: update._meta?.["fusion/context"] });
}

function permission(request) {
  const title = request.toolCall.title ?? "";
  const allowed = /echo|context-probe|Skill|Read/i.test(title) || request.toolCall.kind === "read";
  const choice = request.options.find((option) => option.kind === (allowed ? "allow_once" : "reject_once"));
  return { outcome: choice ? { outcome: "selected", optionId: choice.optionId } : { outcome: "cancelled" } };
}

async function run(connection, sessionId, text) {
  const start = updates.length;
  const response = await connection.prompt({ sessionId, prompt: [{ type: "text", text }] });
  assert.equal(response.stopReason, "end_turn");
  const samples = updates.slice(start);
  const last = samples.at(-1);
  assert.ok(last?.used > 0, "真实会话未上报总量");
  assert.equal(last.details?.status, "available", "终态没有当前明细");
  for (const category of ["skills", "mcp_tools"]) assert.ok(last.details.segments.some((row) => row.category === category && row.tokens > 0), `${category} 缺失`);
  assert.equal(last.details.segments.reduce((sum, row) => sum + row.tokens, 0), last.details.usedTokens);
  assert.ok(last.details.estimated && Number.isFinite(Date.parse(last.details.observedAt)), "明细缺少估算标记/统计时点");
  turns.push({ stopReason: response.stopReason, samples: samples.length, last });
}

try {
  await prepareWorkspace();
  const adapter = values.adapter ?? join(root, "libraries/harness/agentruntime/npm/pi-acp/dist/src/cli.js");
  const env = { ...process.env };
  if (values.runtime === "pi") {
    env.FUSION_PI_CONFIG_SOURCE = "local_cli";
    env.FUSION_PI_EXECUTABLE = values["pi-executable"] ?? join(root, "libraries/harness/agentruntime/npm/node_modules/@earendil-works/pi-coding-agent/dist/cli.js");
    if (values["pi-model"]) env.FUSION_PI_MODEL = values["pi-model"];
    if (values["pi-agent-dir"]) env.PI_CODING_AGENT_DIR = values["pi-agent-dir"];
  }
  child = spawn(process.execPath, [adapter], { cwd: work, env, detached: process.platform !== "win32", stdio: ["pipe", "pipe", "pipe"] });
  child.stderr.on("data", (chunk) => { stderr = (stderr + chunk.toString()).slice(-12000); });
  const connection = new ClientSideConnection(() => ({ sessionUpdate: record, requestPermission: permission }), ndJsonStream(Writable.toWeb(child.stdin), Readable.toWeb(child.stdout)));
  await connection.initialize({ protocolVersion: PROTOCOL_VERSION, clientCapabilities: {} });
  const session = await connection.newSession({ cwd: work, mcpServers: [{ name: "context_probe", command: process.execPath, args: [join(root, "libraries/harness/agentruntime/npm/pi-acp/test/mcp-fixture.mjs")], env: [] }] });
  const skill = values.runtime === "pi" ? "/skill:context-probe" : "请使用本项目 context-probe 技能（.claude/skills/context-probe/SKILL.md）";
  await run(connection, session.sessionId, `${skill}，调用 context_probe 的 echo 工具，text=context-usage-real-1，然后只回复 CONTEXT_OK。`);
  await run(connection, session.sessionId, "再次调用 context_probe 的 echo 工具，text=context-usage-real-2，然后只回复 CONTEXT_OK。");
  assert.ok(tools.some((name) => /echo/i.test(name)), "未发生真实 MCP 调用");
  const firstDetail = updates.findIndex((update) => update.details?.segments?.length);
  assert.ok(updates.slice(firstDetail).every((update) => update.details?.segments?.length), "总量更新清除了已有明细");
  const evidence = { runtime: values.runtime, verifiedAt: new Date().toISOString(), sessionId: session.sessionId, turns, tools, updates };
  await writeFile(values.output, JSON.stringify(evidence, null, 2) + "\n", { mode: 0o600 });
  console.log(JSON.stringify({ runtime: values.runtime, turns: turns.length, updates: updates.length, last: turns.at(-1).last }));
} catch (error) {
  const failure = error.code === "ERR_ASSERTION" ? error.message : error.name ?? "RuntimeError";
  await writeFile(values.output, JSON.stringify({ runtime: values.runtime, verifiedAt: new Date().toISOString(), error: failure, updates }, null, 2) + "\n", { mode: 0o600 });
  // stderr 只用于进程内判别；不输出原文，避免第三方 CLI 意外打印凭据。
  console.error(JSON.stringify({ runtime: values.runtime, error: failure, stderrBytes: stderr.length }));
  process.exitCode = 1;
} finally {
  if (child && child.exitCode === null) {
    child.stdin.end();
    const terminate = (signal) => {
      try {
        if (process.platform === "win32") child.kill(signal);
        else process.kill(-child.pid, signal);
      } catch (error) {
        if (error.code !== "ESRCH") throw error;
      }
    };
    terminate("SIGTERM");
    const timeout = setTimeout(() => terminate("SIGKILL"), 3000);
    await once(child, "exit");
    clearTimeout(timeout);
  }
  await rm(work, { recursive: true, force: true });
}
