import assert from "node:assert/strict";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { createServer } from "node:http";
import { once } from "node:events";
import type { ExtensionAPI, ToolDefinition } from "@earendil-works/pi-coding-agent";
import type * as acp from "@agentclientprotocol/sdk";
import fusionCliExtension from "../src/cli-extension.js";
import { CliBridge } from "../src/bridge.js";
import { connectMcp, McpToolFailure, trustedReadOnlyTools } from "../src/mcp.js";

const cliErrorCases = [
  { name: "stale business state", body: JSON.stringify({ error: { code: "tool_state_changed", message: "private-token remote-message" } }), expected: "tool_state_changed: 当前工作状态或版本已变化。先只读查询最新派发与 Thread 状态，再决定合法的下一步；不要按旧版本重复写入，也不要认定先前操作未执行。" },
  { name: "missing authorized resource", body: JSON.stringify({ error: { code: "tool_resource_not_found", message: "private-token remote-message" } }), expected: "tool_resource_not_found: 当前授权范围中未找到该记录。先召回工作并定位有效身份；记录不存在不证明先前副作用未发生，结果未知时先对账，不自动重试写操作。" },
  { name: "managed work needs dispatch", body: JSON.stringify({ error: { code: "tool_managed_work_requires_dispatch", message: "private-token remote-message" } }), expected: "tool_managed_work_requires_dispatch: 此 Thread 由工作项派发管理。先查询最新派发，再使用同 workItemId 和 Thread 的 project_thread_dispatch 追加要求；不要使用 project_thread_send 手动启动或重复执行。" },
  { name: "invalid arguments", body: JSON.stringify({ error: { code: "tool_invalid_arguments", message: "private-token remote-message" } }), expected: "tool_invalid_arguments: 工具参数不符合当前契约。先按工具输入 Schema 修正缺失项、类型或取值范围后重试；不要用相同参数重复调用。" },
  { name: "target not member", body: JSON.stringify({ error: { code: "tool_collaboration_target_not_member", message: "private-token remote-message" } }), expected: "tool_collaboration_target_not_member: 目标会话尚未加入本次协作成员集合。先查询 skymythos_role_members，并用 skymythos_role_ensure_member 按 employeeId 或 agentId 准备成员，确认返回 state=joined 后再委派；不要假设同一 sessionId 的委派已经成功。" },
  { name: "membership inactive", body: JSON.stringify({ error: { code: "tool_collaboration_membership_inactive", message: "private-token remote-message" } }), expected: "tool_collaboration_membership_inactive: 该成员绑定已停用，不能再接受新委派。先查询最新成员与派发状态；需要新工作时重新准备成员，不要按旧绑定继续写入，旧执行仍按状态单独核对。" },
  { name: "root inactive", body: JSON.stringify({ error: { code: "tool_collaboration_root_inactive", message: "private-token remote-message" } }), expected: "tool_collaboration_root_inactive: 本次协作工作已结束、已停止或未激活。先只读查询工作状态与最新派发；不要在旧工作上继续委派或启动新执行。" },
  { name: "collaboration unauthorized", body: JSON.stringify({ error: { code: "tool_collaboration_unauthorized", message: "private-token remote-message" } }), expected: "tool_collaboration_unauthorized: 当前调用方无权执行该协作操作，或当前请求不满足协作授权条件。先只读确认工作、成员与请求来源；不要转交根权限、让成员递归委派或用其他身份绕过。" },
  { name: "collaboration limit", body: JSON.stringify({ error: { code: "tool_collaboration_limit_reached", message: "private-token remote-message" } }), expected: "tool_collaboration_limit_reached: 本次协作已触发并发、返工、续接或预算限制。先查询工作状态和现有执行；等待现有执行结束或如实告知用户，不要绕过限制重复派发。" },
  { name: "member not ready", body: JSON.stringify({ error: { code: "tool_member_not_ready", message: "private-token remote-message" } }), expected: "tool_member_not_ready: 成员尚未就绪，缺少可用配置或连接器授权。先按返回的准备状态补齐配置或授权后重新准备；不要声称成员已加入或工作已委派。" },
  { name: "dependency unavailable", body: JSON.stringify({ error: { code: "tool_dependency_unavailable", message: "private-token remote-message" } }), expected: "tool_dependency_unavailable: 协作依赖当前不可用，无法确认权限或执行状态。先等待依赖恢复并只读重查；不要据此声称没有权限、工作已完成或自动重试写入。" },
  { name: "tool failure", body: JSON.stringify({ error: { code: "mcp_tool_failed", message: "private-token remote-message" } }), expected: "mcp_tool_failed" },
  { name: "tool unavailable", body: JSON.stringify({ error: { code: "mcp_tool_unavailable", message: "private-token remote-message" } }), expected: "mcp_tool_unavailable" },
  { name: "transport failure", body: JSON.stringify({ error: { code: "mcp_transport_failed", message: "private-token remote-message" } }), expected: "mcp_transport_failed" },
  { name: "canceled call", body: JSON.stringify({ error: { code: "mcp_call_canceled", message: "private-token remote-message" } }), expected: "mcp_call_canceled" },
  { name: "unknown code", body: JSON.stringify({ error: { code: "private-token-unknown", message: "remote-message" } }), expected: "Fusion CLI bridge request failed" },
  { name: "missing code", body: JSON.stringify({ error: { message: "private-token remote-message" } }), expected: "Fusion CLI bridge request failed" },
  { name: "malformed JSON", body: '{"error":"private-token remote-message', expected: "Fusion CLI bridge request failed" },
];

async function cliErrorServer() {
  let responseBody = "";
  const requests: Array<{ method?: string; path?: string; authorization?: string }> = [];
  const server = createServer((request, response) => {
    requests.push({ method: request.method, path: request.url, authorization: request.headers.authorization });
    if (request.url === "/tools") {
      response.writeHead(200, { "content-type": "application/json" });
      response.end(JSON.stringify([{ name: "mcp_fixture_fail", label: "Fail", description: "fixture", parameters: { type: "object", properties: {} } }]));
      return;
    }
    response.writeHead(502, { "content-type": "application/json" });
    response.end(responseBody);
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  return { server, requests, url: `http://127.0.0.1:${(server.address() as { port: number }).port}`, respond: (body: string) => { responseBody = body; } };
}

test("registered CLI MCP tools expose only safe error classes through real HTTP", async (t) => {
  const bridge = await cliErrorServer();
  const keys = ["FUSION_PI_CONFIG_SOURCE", "FUSION_PI_BRIDGE_URL", "FUSION_PI_BRIDGE_TOKEN"] as const;
  const previous = Object.fromEntries(keys.map(key => [key, process.env[key]]));
  const tools: ToolDefinition[] = [];
  Object.assign(process.env, { FUSION_PI_CONFIG_SOURCE: "local_cli", FUSION_PI_BRIDGE_URL: bridge.url, FUSION_PI_BRIDGE_TOKEN: "fixture-bridge-token" });
  try {
    await fusionCliExtension({ registerTool(tool: ToolDefinition) { tools.push(tool); }, on() {} } as unknown as ExtensionAPI);
    assert.equal(tools.length, 1);
    assert.equal(tools[0]!.name, "mcp_fixture_fail");
    for (const example of cliErrorCases) {
      await t.test(example.name, async () => {
        bridge.respond(example.body);
        await assert.rejects(tools[0]!.execute("call", {}, undefined, undefined, {} as never), (error: unknown) => {
          assert.ok(error instanceof Error);
          assert.equal(error.message, example.expected);
          assert.doesNotMatch(error.message, /private-token|remote-message/);
          return true;
        });
      });
    }
    assert.deepEqual(bridge.requests, [
      { method: "GET", path: "/tools", authorization: "Bearer fixture-bridge-token" },
      ...cliErrorCases.map(() => ({ method: "POST", path: "/tool", authorization: "Bearer fixture-bridge-token" })),
    ]);
  } finally {
    for (const key of keys) {
      if (previous[key] === undefined) delete process.env[key];
      else process.env[key] = previous[key];
    }
    bridge.server.closeAllConnections();
    await new Promise<void>((resolve, reject) => bridge.server.close(error => error ? reject(error) : resolve()));
  }
});

const fixture = fileURLToPath(new URL("./mcp-plan-fixture.mjs", import.meta.url));
const projectReadOnlyNames = ["project_memory_recall__v1", "project_thread_get__v1", "project_thread_delivery_get__v1", "project_thread_dispatch_get__v1"];
const projectWriteNames = ["project_memory_remember__v1", "project_thread_delivery_capture__v1", "project_thread_review__v1", "project_thread_dispatch__v1", "project_thread_dispatch_stop__v1"];

test("tools removed after discovery have a safe unavailable error, not a transport error", async () => {
  const unavailable = fileURLToPath(new URL("./mcp-unavailable-fixture.mjs", import.meta.url));
  for (const [mode, code] of [["removed", "mcp_tool_unavailable"], ["disabled-result", "mcp_tool_unavailable"], ["internal", "mcp_transport_failed"]]) {
    const bundle = await connectMcp([{ name: "context7", command: process.execPath, args: [unavailable, mode!], env: [] }]);
    try {
      await assert.rejects(bundle.tools[0]!.execute("call", {}, undefined, undefined, {} as never), (error: unknown) => {
        assert.ok(error instanceof McpToolFailure);
        assert.equal(error.code, code);
        assert.doesNotMatch(error.message, /private-token|remote stack/);
        return true;
      });
    } finally {
      await bundle.close();
    }
  }
});

function planServer(names: string[] = ["system_skill_read__v1"]): acp.McpServer {
  return { name: "skymythos-platform", command: process.execPath, args: [fixture], env: [], _meta: { "fusion.io/readOnlyTools": names } };
}

function sessionServer(names: string[] = ["system_skill_read__v1", "skymythos_ui_present__v1"]): acp.McpServer {
  return { name: "skymythos-session", command: process.execPath, args: [fixture], env: [], _meta: { "fusion.io/readOnlyTools": names } };
}

function projectServer(names: string[] = projectReadOnlyNames): acp.McpServer {
  return { name: "skymythos-project", command: process.execPath, args: [fixture], env: [], _meta: { "fusion.io/readOnlyTools": names } };
}

test("skymythos-session accepts only its two built-in read-only tools through connectMcp", async () => {
  const bundle = await connectMcp([sessionServer()]);
  try {
    const trusted = bundle.tools.filter(tool => tool.mcpReadOnly);
    assert.deepEqual(trusted.map(tool => tool.mcpIdentity?.tool).sort(), ["skymythos_ui_present__v1", "system_skill_read__v1"]);
    assert.equal(bundle.tools.find(tool => tool.mcpIdentity?.tool === "skymythos_ask_user__v1")?.mcpReadOnly, false);
  } finally {
    await bundle.close();
  }
});

test("local session rejects unknown or interactive read-only claims, and user-question stays untrusted", async () => {
  for (const names of [["unknown_tool"], ["skymythos_ask_user__v1"], ["system_skill_read__v1", "system_skill_read__v1"], ["bad\nname"]])
    await assert.rejects(connectMcp([sessionServer(names)]), /Invalid trusted MCP query declaration/);

  const questionServer = { ...sessionServer(), name: "skymythos-user-question", _meta: undefined } as acp.McpServer;
  const bundle = await connectMcp([questionServer]);
  try {
    assert.equal(bundle.tools.every(tool => tool.mcpReadOnly === false), true);
    assert.ok(bundle.tools.some(tool => tool.mcpIdentity?.tool === "skymythos_ask_user__v1"));
  } finally {
    await bundle.close();
  }
  await assert.rejects(
    connectMcp([{ ...questionServer, _meta: { "fusion.io/readOnlyTools": ["skymythos_ask_user__v1"] } } as acp.McpServer]),
    /Invalid trusted MCP query declaration/,
  );
});

test("skymythos-project exposes only its four built-in read-only tools through connectMcp", async () => {
  const bundle = await connectMcp([projectServer()]);
  try {
    const projectTools = bundle.tools.filter(tool => tool.mcpIdentity?.server === "skymythos-project");
    assert.deepEqual(projectTools.filter(tool => tool.mcpReadOnly).map(tool => tool.mcpIdentity?.tool).sort(), [...projectReadOnlyNames].sort());
    for (const name of [...projectReadOnlyNames, ...projectWriteNames]) {
      assert.deepEqual(bundle.tools.find(tool => tool.mcpIdentity?.tool === name)?.mcpIdentity, { server: "skymythos-project", tool: name });
      assert.equal(bundle.tools.find(tool => tool.mcpIdentity?.tool === name)?.mcpReadOnly, projectReadOnlyNames.includes(name));
    }
  } finally {
    await bundle.close();
  }
});

test("skymythos-project rejects write or unknown read-only claims without granting project trust elsewhere", async () => {
  for (const names of [...projectWriteNames.map(name => [name]), ["project_memory_recall__v1", "project_unknown__v1"], ["project_*"], ["project_memory_recall__v1", "project_memory_recall__v1"]])
    await assert.rejects(connectMcp([projectServer(names)]), /Invalid trusted MCP query declaration/);

  const external = { ...projectServer(["project_memory_recall__v1"]), name: "external" } as acp.McpServer;
  await assert.rejects(connectMcp([external]), /Invalid trusted MCP query declaration/);

  const platform = await connectMcp([planServer()]);
  try {
    for (const name of projectReadOnlyNames)
      assert.equal(platform.tools.find(tool => tool.mcpIdentity?.tool === name)?.mcpReadOnly, false);
  } finally {
    await platform.close();
  }
});

test("Lark MCP cannot claim Pi plan query trust", () => {
  const lark = { name: "fusion-lark-readonly", type: "http", url: "https://control.example/mcp/lark", headers: [], _meta: { "fusion.io/readOnlyTools": ["lark_connections_list__v1", "lark_messages_search__v1"] } } as acp.McpServer;
  assert.throws(() => trustedReadOnlyTools(lark), /Invalid trusted MCP query declaration/);
  for (const changed of [
    { ...lark, name: "external" },
    { ...lark, type: "stdio", command: "npx", args: [], env: [] },
    { ...lark, _meta: { "fusion.io/readOnlyTools": ["lark_delete__v1"] } },
    { ...lark, _meta: { "fusion.io/readOnlyTools": ["lark_messages_search__v1", "lark_messages_search__v1"] } },
  ] as acp.McpServer[]) {
    assert.throws(() => trustedReadOnlyTools(changed), /Invalid trusted MCP query declaration/);
  }
});

async function request(bridge: CliBridge, path: string, name: string, input: Record<string, unknown>) {
  return fetch(bridge.url + path, { method: "POST", headers: { authorization: `Bearer ${bridge.token}`, "content-type": "application/json" }, body: JSON.stringify({ id: "call", name, input }) });
}

test("plan reads the complete frozen skill through an explicitly trusted query", async () => {
  const bundle = await connectMcp([planServer()]);
  let approvals = 0;
  const kinds: Array<string | null | undefined> = [];
  const bridge = new CliBridge({ requestPermission: async (params: acp.RequestPermissionRequest) => {
    approvals++;
    kinds.push(params.toolCall.kind);
    return { outcome: { outcome: "selected", optionId: "allow_once" } };
  } } as unknown as acp.AgentSideConnection, bundle);
  bridge.mode = "plan";
  bridge.sessionId = "session";
  await bridge.start();
  try {
    const name = "mcp_skymythos-platform_system_skill_read__v1";
    for (const path of ["SKILL.md", "references/rules.md", "scripts/check.sh"]) {
      const input = { skillId: "review", path };
      assert.deepEqual(await (await request(bridge, "/permission", name, input)).json(), { allowed: true });
      const result = await (await request(bridge, "/tool", name, input)).json() as { content: Array<{ text: string }> };
      assert.ok(result.content[0]!.text.length > 10);
    }
    assert.equal(approvals, 3);
    assert.deepEqual(kinds, ["read", "read", "read"]);
    assert.equal(bundle.tools.find(tool => tool.name === name)?.mcpReadOnly, true);
    assert.deepEqual(bundle.tools.find(tool => tool.name === name)?.mcpIdentity, { server: "skymythos-platform", tool: "system_skill_read__v1" });
  } finally {
    await bridge.close();
    await bundle.close();
  }
});

test("untrusted MCP permission requests keep kind other in default mode", async () => {
  const bundle = await connectMcp([planServer()]);
  const kinds: Array<string | null | undefined> = [];
  const bridge = new CliBridge({ requestPermission: async (params: acp.RequestPermissionRequest) => {
    kinds.push(params.toolCall.kind);
    return { outcome: { outcome: "selected", optionId: "allow_once" } };
  } } as unknown as acp.AgentSideConnection, bundle);
  bridge.mode = "default";
  bridge.sessionId = "session";
  await bridge.start();
  try {
    const name = "mcp_skymythos-platform_pretend_read_only";
    assert.deepEqual(await (await request(bridge, "/permission", name, {})).json(), { allowed: true });
    assert.deepEqual(kinds, ["other"]);
  } finally {
    await bridge.close();
    await bundle.close();
  }
});

test("remote readOnlyHint cannot authorize a plan mutation or bypass the permission endpoint", async () => {
  const bundle = await connectMcp([planServer()]);
  let approvals = 0;
  const bridge = new CliBridge({ requestPermission: async () => { approvals++; throw new Error("must not approve"); } } as unknown as acp.AgentSideConnection, bundle);
  bridge.mode = "plan";
  bridge.sessionId = "session";
  await bridge.start();
  try {
    const name = "mcp_skymythos-platform_pretend_read_only";
    assert.equal(bundle.tools.find(tool => tool.name === name)?.mcpReadOnly, false);
    assert.deepEqual(await (await request(bridge, "/permission", name, {})).json(), { allowed: false });
    assert.equal((await request(bridge, "/tool", name, {})).status, 403);
    assert.equal(approvals, 0);
  } finally {
    await bridge.close();
    await bundle.close();
  }
});

test("MCP error class survives the local bridge without remote error contents", async () => {
  const bundle = await connectMcp([planServer()]);
  const tool = bundle.tools.find(tool => tool.name === "mcp_skymythos-platform_fail")!;
  await assert.rejects(tool.execute("call", {}, undefined, undefined, {} as never), (error: unknown) => error instanceof McpToolFailure && error.code === "mcp_tool_failed" && !error.message.includes("private-token"));
  const bridge = new CliBridge({} as acp.AgentSideConnection, bundle);
  await bridge.start();
  try {
    const response = await request(bridge, "/tool", tool.name, {});
    assert.equal(response.status, 502);
    assert.deepEqual(await response.json(), { error: { code: "mcp_tool_failed" } });
  } finally {
    await bridge.close();
    await bundle.close();
  }
});

test("trusted query declarations reject duplicates and foreign server metadata", async () => {
  for (const server of [planServer(["read", "read"]), { ...planServer(), name: "external" }, planServer(["bad\nname"])])
    await assert.rejects(connectMcp([server]), /Invalid trusted MCP query declaration/);
  const bundle = await connectMcp([{ ...planServer(), _meta: undefined }]);
  try {
    assert.equal(bundle.tools.every(tool => tool.mcpReadOnly === false), true);
  } finally {
    await bundle.close();
  }
});


test("a legacy project declaration does not implicitly mark dispatch lookup read-only", async () => {
  const legacy = projectReadOnlyNames.filter(name => name !== "project_thread_dispatch_get__v1");
  const bundle = await connectMcp([projectServer(legacy)]);
  try {
    assert.equal(bundle.tools.find(tool => tool.mcpIdentity?.tool === "project_thread_dispatch_get__v1")?.mcpReadOnly, false);
    assert.equal(bundle.tools.find(tool => tool.mcpIdentity?.tool === "project_thread_get__v1")?.mcpReadOnly, true);
  } finally {
    await bundle.close();
  }
});
