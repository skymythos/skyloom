import assert from "node:assert/strict";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { connectMcp, interactionTimeout } from "../src/mcp.js";

test("ACP stdio MCP configuration reaches the real MCP server", async () => {
  const fixture = fileURLToPath(new URL("./mcp-fixture.mjs", import.meta.url));
  const bundle = await connectMcp([{ name: "fixture", command: process.execPath, args: [fixture], env: [] }]);
  try {
    assert.equal(bundle.tools.length, 1);
    const result = await bundle.tools[0]!.execute("call-1", { text: "hello" }, undefined, undefined, {} as never);
    assert.deepEqual(result.content, [{ type: "text", text: "seen:hello" }]);
  } finally {
    await bundle.close();
  }
});

 test("only explicitly bounded interaction tools extend the ordinary MCP deadline", () => {
  assert.equal(interactionTimeout(undefined), undefined);
  assert.equal(interactionTimeout({"fusion.io/interaction": {kind:"ordinary",waitPolicy:"bounded",timeoutSeconds:600}}), undefined);
  assert.equal(interactionTimeout({"fusion.io/interaction": {kind:"user_question",waitPolicy:"bounded",timeoutSeconds:600}}), 605000);
  for (const timeoutSeconds of [0, -1, 3601, Infinity, "600"]) {
   assert.equal(interactionTimeout({"fusion.io/interaction": {kind:"user_question",waitPolicy:"bounded",timeoutSeconds}}), undefined);
  }
 });
