const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { pathToFileURL } = require("node:url");
const test = require("node:test");
const { patchPiProtocolEffort } = require("./patch-pi-protocol-effort.cjs");
const root = path.resolve(__dirname, "..");
const modules = path.join(root, "node_modules/@earendil-works");
patchPiProtocolEffort(root);
const load = (file) => import(pathToFileURL(path.join(modules, file)).href);
const effortLevels = ["off", "minimal", "low", "medium", "high", "xhigh", "max"];

function model(api) {
  const levels = api === "anthropic-messages" ? ["off", "low", "medium", "high", "xhigh", "max"] : effortLevels;
  const thinkingLevelMap = Object.fromEntries(effortLevels.map((level) => [level, levels.includes(level) ? level === "off" ? "none" : level : null]));
  return {
    id: "unregistered-model", provider: "fusion-protocol-test", api,
    baseUrl: "http://127.0.0.1:1/v1", reasoning: true, type: "chat",
    contextWindow: 128000, maxTokens: 4096, input: ["text"],
    cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
    thinkingLevelMap: { default: "default", ...thinkingLevelMap },
    // 上游型号元数据不能把协议参数改为 high/medium 或添加消息级 effort。
    compat: { forceAdaptiveThinking: true, supportsMidConvoEffort: true, thinkingFormat: "openai", supportsReasoningEffort: true },
  };
}

async function capture(api, selected, direct = false, nativeModel = model(api)) {
  const provider = await load(`pi-ai/dist/api/${api}.js`);
  let body;
  const options = {
    apiKey: "fixture-key", maxRetries: 0,
    fetch: async (_url, request) => {
      body = JSON.parse(request.body);
      return new Response(JSON.stringify({ error: { message: "fixture rejected effort", type: "invalid_request_error" } }), { status: 400, headers: { "content-type": "application/json" } });
    },
  };
  if (selected !== undefined) {
    if (direct) {
      if (api === "anthropic-messages") Object.assign(options, { effort: selected, thinkingEnabled: true });
      else options.reasoningEffort = selected;
    } else options.reasoning = selected;
  }
  const result = await provider[direct ? "stream" : "streamSimple"](nativeModel, { messages: [{ role: "user", content: "hello", timestamp: Date.now() }] }, options).result();
  assert.ok(body, "provider did not send a request to the fixture fetch");
  assert.equal(result.stopReason, "error");
  assert.match(result.errorMessage, /fixture rejected effort/);
  return body;
}

for (const api of ["anthropic-messages", "openai-responses", "openai-completions"]) {
  test(`${api}: omitted and default selections leave the server default untouched`, async () => {
    for (const direct of [false, true]) {
      for (const selection of [undefined, "default"]) {
        const body = await capture(api, selection, direct);
        for (const key of ["thinking", "output_config", "reasoning", "reasoning_effort", "enable_thinking"]) {
          assert.equal(Object.hasOwn(body, key), false, `default request included ${key}`);
        }
        assert.ok(!(body.messages ?? body.input).some((message) => message.output_config || message.type === "configuration_update"));
      }
    }
  });
  test(`${api}: each explicit protocol effort survives serialization and server rejection`, async () => {
    const { getSupportedThinkingLevels } = await load("pi-ai/dist/models.js");
    for (const direct of [false, true]) {
      for (const selection of getSupportedThinkingLevels(model(api)).filter((level) => level !== "default")) {
        const body = await capture(api, selection, direct);
        const effort = selection === "off" ? "none" : selection;
        if (api === "anthropic-messages") {
          assert.equal(body.thinking.type, selection === "off" ? "disabled" : "adaptive");
          if (selection === "off") assert.equal(Object.hasOwn(body, "output_config"), false);
          else assert.equal(body.output_config.effort, effort);
        } else if (api === "openai-responses") assert.equal(body.reasoning.effort, effort);
        else assert.equal(body.reasoning_effort, effort);
      }
    }
  });
}

test("managed capability lists ignore model names, reject unsupported levels and keep native clamping", async () => {
  const { getSupportedThinkingLevels, clampThinkingLevel } = await load("pi-ai/dist/models.js");
  const messages = model("anthropic-messages");
  const levels = ["default", "off", "low", "medium", "high", "xhigh", "max"];
  assert.deepEqual(getSupportedThinkingLevels(messages), levels);
  assert.deepEqual(getSupportedThinkingLevels({ ...messages, id: "any-future-model-alias" }), levels);
  for (const invalid of ["minimal", "typo", "none"]) assert.throws(() => clampThinkingLevel(messages, invalid), /Unsupported protocol thinking level/);
  const native = { ...messages, thinkingLevelMap: { xhigh: null, max: null } };
  assert.deepEqual(getSupportedThinkingLevels(native), ["off", "minimal", "low", "medium", "high"]);
  assert.equal(clampThinkingLevel(native, "xhigh"), "high");
  assert.equal(clampThinkingLevel(native, "typo"), "off");
});

test("native provider requests retain upstream defaults without the managed marker", async () => {
  const responses = model("openai-responses");
  delete responses.thinkingLevelMap.default;
  assert.equal((await capture("openai-responses", undefined, false, responses)).reasoning.effort, "none");
  const messages = model("anthropic-messages");
  delete messages.thinkingLevelMap.default;
  messages.compat.supportsMidConvoEffort = false;
  messages.thinkingLevelMap.off = "none";
  assert.equal((await capture("anthropic-messages", undefined, false, messages)).thinking.type, "disabled");
});

test("agent entry, request preparation and next-turn preparation preserve explicit off only for managed models", async () => {
  const { Agent } = await load("pi-agent-core/dist/agent.js");
  const { runAgentLoop } = await load("pi-agent-core/dist/agent-loop.js");
  for (const managed of [true, false]) {
    const target = model("openai-responses");
    if (!managed) delete target.thinkingLevelMap.default;
    const expected = managed ? "off" : undefined;
    const agent = new Agent({ initialState: { model: target, thinkingLevel: "off" }, streamFn: () => { throw new Error("unused stream"); } });
    assert.equal(agent.createLoopConfig().reasoning, expected);
    for (const preparation of ["request", "next-turn"]) {
      const observed = [];
      let turns = 0;
      const config = {
        model: target, reasoning: "high", convertToLlm: (messages) => messages,
        ...(preparation === "request" ? { prepareRequest: () => ({ thinkingLevel: "off" }) } : {
          prepareNextTurn: () => ({ thinkingLevel: "off" }),
          finishTurn: () => ({ action: ++turns === 1 ? "continue" : "end" }),
        }),
      };
      const stream = (_model, _context, options) => {
        observed.push(options.reasoning);
        return {
          async *[Symbol.asyncIterator]() {},
          result: async () => ({ role: "assistant", content: [], stopReason: "stop", usage: {}, timestamp: Date.now() }),
        };
      };
      await runAgentLoop([{ role: "user", content: "fixture", timestamp: Date.now() }], { messages: [], tools: [] }, config, async () => {}, undefined, stream);
      assert.deepEqual(observed, preparation === "request" ? [expected] : ["high", expected]);
    }
  }
});

test("reapplying a prepared SDK does not rewrite files read by concurrent CLI processes", () => {
  const write = fs.writeFileSync;
  const writes = [];
  fs.writeFileSync = (...args) => { writes.push(args[0]); return write(...args); };
  try { patchPiProtocolEffort(root); } finally { fs.writeFileSync = write; }
  assert.deepEqual(writes, []);
});

test("patches are repeatable, share the production CLI and fail closed before writing changed sources", (t) => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-pi-effort-patch-"));
  t.after(() => fs.rmSync(directory, { recursive: true, force: true }));
  const changed = [
    "pi-ai/dist/models.js", "pi-ai/dist/providers/model-schema.js", "pi-ai/dist/api/simple-options.js",
    "pi-ai/dist/api/anthropic-messages.js", "pi-ai/dist/api/openai-responses.js", "pi-ai/dist/api/openai-completions.js",
    "pi-agent-core/dist/agent.js", "pi-agent-core/dist/agent-loop.js", "pi-coding-agent/dist/core/model-runtime.js",
    "pi-coding-agent/dist/cli.js", "pi-ai/package.json", "pi-agent-core/package.json", "pi-coding-agent/package.json",
  ];
  for (const file of changed) {
    const target = path.join(directory, "node_modules/@earendil-works", file);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    fs.copyFileSync(path.join(modules, file), target);
  }
  const command = path.join(directory, "node_modules/.bin/pi");
  fs.mkdirSync(path.dirname(command), { recursive: true });
  fs.symlinkSync("../@earendil-works/pi-coding-agent/dist/bundle/cli.js", command);
  patchPiProtocolEffort(directory);
  patchPiProtocolEffort(directory);
  assert.equal(fs.readlinkSync(command), "../@earendil-works/pi-coding-agent/dist/cli.js");
  const fingerprints = changed.map((file) => fs.readFileSync(path.join(directory, "node_modules/@earendil-works", file), "utf8"));
  const corrupted = path.join(directory, "node_modules/@earendil-works/pi-coding-agent/dist/core/model-runtime.js");
  fs.writeFileSync(corrupted, "unrecognized SDK source");
  assert.throws(() => patchPiProtocolEffort(directory), /source fingerprint changed/);
  for (const [index, file] of changed.entries()) {
    if (file !== "pi-coding-agent/dist/core/model-runtime.js") assert.equal(fs.readFileSync(path.join(directory, "node_modules/@earendil-works", file), "utf8"), fingerprints[index]);
  }
});
