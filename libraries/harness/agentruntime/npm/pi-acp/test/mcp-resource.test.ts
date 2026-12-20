import assert from "node:assert/strict";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { connectMcp } from "../src/mcp.js";

test("MCP embedded text reaches the Pi model with source URI and original text/images", async () => {
 const fixture = fileURLToPath(new URL("./mcp-resource-fixture.mjs", import.meta.url));
 const bundle = await connectMcp([{ name: "github", command: process.execPath, args: [fixture], env: [] }]);
 try {
  const result = await bundle.tools[0]!.execute("call", {}, undefined, undefined, {} as never);
  assert.deepEqual(result.content, [
   { type: "text", text: "downloaded file (SHA: known-sha)" },
   { type: "text", text: "repo://octocat/Hello-World/README\nHello World!\n" },
   { type: "image", data: "aGVsbG8=", mimeType: "image/png" },
  ]);
  assert.deepEqual(result.details, { server: "github", tool: "read" });
 } finally { await bundle.close(); }
});
