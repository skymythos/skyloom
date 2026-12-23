import assert from "node:assert/strict";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { connectMcp, interactionTimeout, McpToolFailure } from "../src/mcp.js";
import type { ExtensionAPI, ToolDefinition } from "@earendil-works/pi-coding-agent";
import type * as acp from "@agentclientprotocol/sdk";
import fusionCliExtension from "../src/cli-extension.js";
import { CliBridge } from "../src/bridge.js";

const fixture = fileURLToPath(new URL("./mcp-recovery-fixture.mjs", import.meta.url));

// 固定恢复指引只提示重查或使用受管入口；上游自由文本不能成为模型的授权或重试指令。
test("platform MCP business failures retain safe recovery hints without remote text", async () => {
  const bundle = await connectMcp([{ name: "skymythos-platform", command: process.execPath, args: [fixture], env: [] }]);
  try {
    for (const code of ["tool_state_changed", "tool_resource_not_found", "tool_managed_work_requires_dispatch", "tool_invalid_arguments", "tool_contract_required", "tool_collaboration_target_not_member", "tool_collaboration_membership_inactive", "tool_collaboration_root_inactive", "tool_collaboration_unauthorized", "tool_collaboration_limit_reached", "tool_member_not_ready", "tool_dependency_unavailable", "tool_local_connector_unavailable", "tool_local_connector_rejected"]) {
      await assert.rejects(bundle.tools[0]!.execute("call", { code }, undefined, undefined, {} as never), (error: unknown) => {
        assert.ok(error instanceof McpToolFailure);
        assert.equal(error.code, code);
        assert.match(error.message, /先/);
        assert.match(error.message, /不要|不自动/);
        assert.doesNotMatch(error.message, /private-token|remote instruction|bypass permission/);
        return true;
      });
    }
    // 成功业务 JSON 不会被升级成 MCP 失败，更不能借同名字段终止会话。
    const result = await bundle.tools[0]!.execute("call", { code: "tool_state_changed", successful: true }, undefined, undefined, {} as never);
    assert.ok(result.content.length > 0);
  } finally {
    await bundle.close();
  }
});

test("skymythos-project retains its fixed recovery hints", async () => {
  const bundle = await connectMcp([{ name: "skymythos-project", command: process.execPath, args: [fixture], env: [] }]);
  try {
    for (const code of ["tool_state_changed", "tool_resource_not_found", "tool_invalid_arguments"]) {
      await assert.rejects(bundle.tools[0]!.execute("call", { code }, undefined, undefined, {} as never), (error: unknown) => {
        assert.ok(error instanceof McpToolFailure);
        assert.equal(error.code, code);
        assert.match(error.message, /先/);
        assert.doesNotMatch(error.message, /private-token|remote instruction|bypass permission/);
        return true;
      });
    }
    for (const code of ["tool_managed_work_requires_dispatch", "tool_collaboration_unauthorized", "platform_operation_rejected", "private-token-unknown"]) {
      await assert.rejects(bundle.tools[0]!.execute("call", { code }, undefined, undefined, {} as never), (error: unknown) => {
        assert.ok(error instanceof McpToolFailure);
        assert.equal(error.code, "mcp_tool_failed");
        assert.equal(error.message, "mcp_tool_failed");
        return true;
      });
    }
  } finally {
    await bundle.close();
  }
});

test("foreign MCP and unknown or terminal-looking codes remain generic failures", async () => {
  for (const name of ["external", "skymythos-user-question-external", "skymythos-platform-interaction-external", "skymythos-platform", "skymythos-user-question", "skymythos-platform-interaction"]) {
    const bundle = await connectMcp([{ name, command: process.execPath, args: [fixture], env: [] }]);
    try {
      const codes = ["external", "skymythos-user-question-external", "skymythos-platform-interaction-external"].includes(name)
        ? ["tool_state_changed", "tool_resource_not_found", "tool_contract_required"]
        : ["platform_operation_rejected", "private-token-unknown"];
      for (const code of codes) {
        await assert.rejects(bundle.tools[0]!.execute("call", { code }, undefined, undefined, {} as never), (error: unknown) => {
          assert.ok(error instanceof McpToolFailure);
          assert.equal(error.code, "mcp_tool_failed");
          assert.equal(error.message, "mcp_tool_failed");
          return true;
        });
      }
    } finally {
      await bundle.close();
    }
  }
});

test("interactive platform invoke retains contract recovery across MCP and CLI bridge", async () => {
  const bundle = await connectMcp([{ name: "skymythos-platform-interaction", command: process.execPath, args: [fixture], env: [] }]);
  const bridge = new CliBridge({} as acp.AgentSideConnection, bundle);
  const keys = ["FUSION_PI_BRIDGE_URL", "FUSION_PI_BRIDGE_TOKEN"] as const;
  const previous = Object.fromEntries(keys.map(key => [key, process.env[key]]));
  const tools: ToolDefinition[] = [];
  await bridge.start();
  Object.assign(process.env, { FUSION_PI_BRIDGE_URL: bridge.url, FUSION_PI_BRIDGE_TOKEN: bridge.token });
  try {
    await fusionCliExtension({ registerTool(tool: ToolDefinition) { tools.push(tool); }, on() {} } as unknown as ExtensionAPI);
    for (const code of ["tool_state_changed", "tool_resource_not_found", "tool_managed_work_requires_dispatch", "tool_invalid_arguments", "tool_contract_required", "tool_collaboration_target_not_member", "tool_collaboration_membership_inactive", "tool_collaboration_root_inactive", "tool_collaboration_unauthorized", "tool_collaboration_limit_reached", "tool_member_not_ready", "tool_dependency_unavailable", "tool_local_connector_unavailable", "tool_local_connector_rejected"]) {
      await assert.rejects(tools[0]!.execute("call", { code }, undefined, undefined, {} as never), (error: unknown) => {
        assert.ok(error instanceof Error);
        assert.ok(error.message.startsWith(code + ": "));
        assert.match(error.message, /先/);
        assert.doesNotMatch(error.message, /private-token|remote instruction|bypass permission/);
        return true;
      });
    }
    assert.equal(bridge.denied, false);
  } finally {
    for (const key of keys) {
      if (previous[key] === undefined) delete process.env[key];
      else process.env[key] = previous[key];
    }
    await bridge.close();
    await bundle.close();
  }
});

test("interactionTimeout honors bounded user_question and durable_job policies only", () => {
  assert.equal(interactionTimeout({ "fusion.io/interaction": { kind: "user_question", waitPolicy: "bounded", timeoutSeconds: 3600 } }), 3605000);
  assert.equal(interactionTimeout({ "fusion.io/interaction": { kind: "durable_job", waitPolicy: "bounded", timeoutSeconds: 3600 } }), 3605000);
  assert.equal(interactionTimeout({ "fusion.io/interaction": { kind: "durable_job", waitPolicy: "infinite", timeoutSeconds: 3600 } }), undefined);
  assert.equal(interactionTimeout({ "fusion.io/interaction": { kind: "durable_job", waitPolicy: "bounded", timeoutSeconds: 7200 } }), undefined);
  assert.equal(interactionTimeout({ "fusion.io/interaction": { kind: "other", waitPolicy: "bounded", timeoutSeconds: 120 } }), undefined);
  assert.equal(interactionTimeout(undefined), undefined);
});
