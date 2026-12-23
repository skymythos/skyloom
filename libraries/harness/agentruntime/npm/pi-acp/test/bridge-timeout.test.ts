import assert from "node:assert/strict";
import { createServer } from "node:http";
import test from "node:test";
import type * as acp from "@agentclientprotocol/sdk";
import { CliBridge } from "../src/bridge.js";
import type { McpBundle } from "../src/mcp.js";

const bundle: McpBundle = { tools: [], close: async () => {} };

test("CliBridge disables HTTP server headers/request timeouts and distinguishes interrupt vs denial", async (t) => {
  let resolvePermission!: (res: acp.RequestPermissionResponse) => void;
  const bridge = new CliBridge(
    {
      requestPermission: () =>
        new Promise<acp.RequestPermissionResponse>((resolve) => {
          resolvePermission = resolve;
        }),
    } as unknown as acp.AgentSideConnection,
    bundle,
  );
  bridge.sessionId = "sess-1";
  await bridge.start();
  t.after(() => bridge.close());

  const server = (bridge as unknown as { server: ReturnType<typeof createServer> }).server;
  assert.equal(server.requestTimeout, 0);
  assert.equal(server.headersTimeout, 0);
  assert.equal(server.keepAliveTimeout, 0);

  // 1. Bridge interrupt (e.g. turn cancel/abort) must mark interrupted, NOT denied.
  const pendingReq = fetch(`${bridge.url}/permission`, {
    method: "POST",
    headers: {
      authorization: `Bearer ${bridge.token}`,
      "content-type": "application/json",
    },
    body: JSON.stringify({ id: "call-1", name: "bash", input: { command: "ls" } }),
  });
  await new Promise((r) => setTimeout(r, 20));
  bridge.interrupt();
  const res1 = await pendingReq;
  assert.deepEqual(await res1.json(), { allowed: false });
  assert.equal(bridge.interrupted, true);
  assert.equal(bridge.denied, false);
  resolvePermission({ outcome: { outcome: "cancelled" } });

  // 2. Explicit user reject (without bridge interrupt) marks denied, NOT interrupted.
  bridge.interrupted = false;
  bridge.denied = false;
  const rejectBridge = new CliBridge(
    {
      requestPermission: async () => ({ outcome: { outcome: "selected", optionId: "reject_once" } }),
    } as unknown as acp.AgentSideConnection,
    bundle,
  );
  rejectBridge.sessionId = "sess-2";
  await rejectBridge.start();
  t.after(() => rejectBridge.close());
  const res2 = await fetch(`${rejectBridge.url}/permission`, {
    method: "POST",
    headers: {
      authorization: `Bearer ${rejectBridge.token}`,
      "content-type": "application/json",
    },
    body: JSON.stringify({ id: "call-2", name: "bash", input: { command: "ls" } }),
  });
  assert.deepEqual(await res2.json(), { allowed: false });
  assert.equal(rejectBridge.denied, true);
  assert.equal(rejectBridge.interrupted, false);
});
