const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");
const { pathToFileURL } = require("node:url");
const { patchDeepSeekEffort } = require("./patch-dsh-effort.cjs");
const { patchPiProtocolEffort } = require("./patch-pi-protocol-effort.cjs");
const root = process.env.FUSION_HARNESSES_NPM_ROOT ?? path.resolve(__dirname, "..");
patchPiProtocolEffort(root);
patchDeepSeekEffort(root);
const entry = path.join(root, "node_modules/@deepseek-ai/dsh-llm-pi-ai/lib/index.js");

async function adapterFor(api, managed = true) {
  const { Config, apply } = await import(pathToFileURL(entry).href);
  const levels = api === "anthropic-messages"
    ? ["default", "off", "low", "medium", "high", "xhigh", "max"]
    : ["default", "off", "minimal", "low", "medium", "high", "xhigh", "max"];
  const raw = { providers: { fixture: {
    api, baseURL: "http://127.0.0.1:1/v1", apiKeyEnv: "FIXTURE_KEY",
    reasoning: managed ? "default" : "medium",
    models: [{ id: "unregistered-model", contextWindow: 128000, maxTokens: 4096, input: ["text"],
      reasoningEfforts: Object.fromEntries((managed ? levels : ["off", "medium"]).map(level => [level, level === "off" ? "none" : level])) }],
  } } };
  const validated = Config(raw);
  let adapter;
  const ctx = {
    fiber: {}, inject: () => {}, on: () => {},
    waterfall: (_event, _request, _headers, fallback) => fallback(),
    get: name => name === "credentials" ? { resolve: async () => ({ value: "fixture-key" }) } : undefined,
    llm: {
      registerConfigurableProviders: () => ({}), registerModelDiscovery: () => {},
      registerAdapter: (_routes, value) => { adapter = value; return {}; },
    },
  };
  apply(ctx, validated);
  assert.ok(adapter);
  return { adapter, levels };
}

for (const api of ["anthropic-messages", "openai-responses", "openai-completions"]) {
  test(`DSH ${api}: protocol menu and requests retain defaults and exact efforts`, async () => {
    const { adapter, levels } = await adapterFor(api);
    const info = await adapter.resolveModel("fixture", "unregistered-model");
    assert.deepEqual(info.reasoning.efforts.map(value => value.id), levels);
    assert.equal(info.reasoning.defaultEffort, "default");
    const originalFetch = globalThis.fetch;
    try {
      for (const selected of [undefined, ...levels]) {
        let body;
        globalThis.fetch = async (_url, request) => {
          body = JSON.parse(request.body);
          return new Response(JSON.stringify({ error: { message: "fixture rejected effort", type: "invalid_request_error" } }), { status: 400, headers: { "content-type": "application/json" } });
        };
        const chunks = adapter.stream({ provider: "fixture", model: "unregistered-model", reasoningEffort: selected,
          messages: [{ role: "user", content: [{ type: "text", text: "hello" }] }], maxTokens: 128 });
        const received = [];
        for await (const chunk of chunks) received.push(chunk);
        const finish = received.find(chunk => chunk.type === "finish");
        assert.equal(finish?.reason.kind, "error");
        assert.match(finish.reason.failure.message, /fixture rejected effort/);
        assert.ok(body, "DSH did not reach provider");
        if (selected === undefined || selected === "default") {
          for (const key of ["thinking", "output_config", "reasoning", "reasoning_effort"])
            assert.equal(Object.hasOwn(body, key), false, `default included ${key}`);
        } else {
          const expected = selected === "off" ? "none" : selected;
          if (api === "anthropic-messages") {
            assert.equal(body.thinking.type, selected === "off" ? "disabled" : "adaptive");
            if (selected === "off") assert.equal(Object.hasOwn(body, "output_config"), false);
            else assert.equal(body.output_config.effort, expected);
          }
          else if (api === "openai-responses") assert.equal(body.reasoning.effort, expected);
          else assert.equal(body.reasoning_effort, expected);
        }
      }
    } finally { globalThis.fetch = originalFetch; }
    await assert.rejects(async () => {
      for await (const _chunk of adapter.stream({ provider: "fixture", model: "unregistered-model", reasoningEffort: "invented", messages: [] })) {}
    }, /does not support reasoning effort/);
  });
}

test("DSH unmarked profiles keep their native menu and default", async () => {
  const { adapter } = await adapterFor("openai-responses", false);
  const info = await adapter.resolveModel("fixture", "unregistered-model");
  assert.deepEqual(info.reasoning.efforts.map(value => value.id), ["off", "medium"]);
  assert.equal(info.reasoning.defaultEffort, "medium");
});

test("DSH effort patch rejects unknown versions and changed source before writing", t => {
  const temporary = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-dsh-patch-"));
  t.after(() => fs.rmSync(temporary, { recursive: true, force: true }));
  const target = path.join(temporary, "node_modules/@deepseek-ai/dsh-llm-pi-ai");
  fs.cpSync(path.dirname(path.dirname(entry)), target, { recursive: true });
  const source = path.join(target, "lib/index.js");
  const original = fs.readFileSync(source, "utf8");
  fs.writeFileSync(path.join(target, "package.json"), JSON.stringify({ version: "0.0.0" }));
  assert.throws(() => patchDeepSeekEffort(temporary), /Unsupported DSH pi-ai version/);
  assert.equal(fs.readFileSync(source, "utf8"), original);
  fs.copyFileSync(path.join(path.dirname(path.dirname(entry)), "package.json"), path.join(target, "package.json"));
  const changed = original.replace('const THINKING_LEVELS = Object.keys({', 'const RENAMED_LEVELS = Object.keys({');
  fs.writeFileSync(source, changed);
  assert.throws(() => patchDeepSeekEffort(temporary), /source fingerprint changed/);
  assert.equal(fs.readFileSync(source, "utf8"), changed);
});

test("DSH effort patch is idempotent", () => {
  const before = fs.readFileSync(entry, "utf8");
  const write = fs.writeFileSync;
  fs.writeFileSync = () => { throw new Error("prepared DSH files must not be rewritten"); };
  try { patchDeepSeekEffort(root); } finally { fs.writeFileSync = write; }
  assert.equal(fs.readFileSync(entry, "utf8"), before);
});
