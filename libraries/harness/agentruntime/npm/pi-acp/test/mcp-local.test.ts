import assert from "node:assert/strict";
import test from "node:test";
import { mkdtemp, realpath, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { connectMcp, stdioEnvironment } from "../src/mcp.js";

test("stdio inherits npm configuration and never the parent model secret", async () => {
  const original = { ...process.env };
  const cwd = await realpath(await mkdtemp(join(tmpdir(), "fusion-mcp-local-")));
  process.env.NPM_CONFIG_REGISTRY = "https://npm-mirror.example.test";
  process.env.NPM_CONFIG_USERCONFIG = "/home/fusion/.npmrc";
  process.env.FUSION_LLM_GATEWAY_API_KEY = "parent-only-secret";
  let pid = 0;
  try {
    const env = stdioEnvironment([{ name: "MCP_PERSONAL_TOKEN", value: "current-owner" }]);
    assert.equal(env.FUSION_LLM_GATEWAY_API_KEY, undefined);
    assert.equal(env.NPM_CONFIG_REGISTRY, process.env.NPM_CONFIG_REGISTRY);
    const fixture = fileURLToPath(new URL("./mcp-local-fixture.mjs", import.meta.url));
    const bundle = await connectMcp([{ name: "local", command: process.execPath, args: [fixture], env: [{ name: "MCP_PERSONAL_TOKEN", value: "current-owner" }] }], cwd);
    try {
      assert.equal(bundle.tools.length, 1);
      const result = await bundle.tools[0]!.execute("inspect", {}, undefined, undefined, {} as never);
      const text = result.content[0] as { type: string; text: string };
      const seen = JSON.parse(text.text) as { cwd: string; pid: number; token: string; registry: string; userconfig: string; leaked?: string };
      pid = seen.pid;
      assert.equal(seen.cwd, cwd);
      assert.equal(seen.token, "current-owner");
      assert.equal(seen.registry, process.env.NPM_CONFIG_REGISTRY);
      assert.equal(seen.userconfig, "/home/fusion/.npmrc");
      assert.equal(seen.leaked, undefined);
    } finally { await bundle.close(); }
    assert.throws(() => process.kill(pid, 0), { code: "ESRCH" });
  } finally {
    for (const key of Object.keys(process.env)) if (!(key in original)) delete process.env[key];
    Object.assign(process.env, original);
    await rm(cwd, { recursive: true, force: true });
  }
});
