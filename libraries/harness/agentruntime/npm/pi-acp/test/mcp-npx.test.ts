import assert from "node:assert/strict";
import test from "node:test";
import { execFileSync } from "node:child_process";
import { mkdtemp, realpath, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { connectMcp } from "../src/mcp.js";

test("offline npx local package discovers and calls tools in the current sandbox", async () => {
  const directory = await realpath(await mkdtemp(join(tmpdir(), "fusion-mcp-npx-")));
  const fixturePackage = fileURLToPath(new URL("./local-mcp-package/", import.meta.url));
  try {
    const packed = JSON.parse(execFileSync("npm", ["pack", fixturePackage, "--ignore-scripts", "--json", "--pack-destination", directory], { encoding: "utf8" })) as { filename: string }[];
    const bundle = await connectMcp([{ name: "offline-npx", command: "npx", args: ["--offline", "--yes", "--cache", join(directory, "cache"), "--package", `file:${join(directory, packed[0]!.filename)}`, "fusion-test-local-mcp"], env: [{ name: "FUSION_TEST_MCP_MODULE", value: new URL("./mcp-local-fixture.mjs", import.meta.url).href }, { name: "MCP_PERSONAL_TOKEN", value: "npx-owner" }] }], directory);
    let pid = 0;
    try {
      assert.equal(bundle.tools.length, 1);
      const result = await bundle.tools[0]!.execute("inspect", {}, undefined, undefined, {} as never);
      const seen = JSON.parse((result.content[0] as { text: string }).text) as { cwd: string; pid: number; token: string };
      pid = seen.pid;
      assert.equal(seen.cwd, directory);
      assert.equal(seen.token, "npx-owner");
    } finally { await bundle.close(); }
    assert.throws(() => process.kill(pid, 0), { code: "ESRCH" });
  } finally { await rm(directory, { recursive: true, force: true }); }
});
