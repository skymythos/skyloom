import { request as httpRequest } from "node:http";
import type {
  ExtensionAPI,
  ToolDefinition,
} from "@earendil-works/pi-coding-agent";
import { registerSteering } from "./steering.js";
import { estimateContext } from "./context-breakdown.js";
import { mcpRecoveryMessage } from "./mcp-recovery.js";

// 本地 loopback 桥可能阻塞等待人工审批或长耗时工具，显式禁用 Node HTTP headers/socket 超时。
function loopbackCall(
  target: string,
  token: string,
  value?: unknown,
  signal?: AbortSignal,
): Promise<{ ok: boolean; status: number; text: string }> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(new Error("ABORTED"));
      return;
    }
    const url = new URL(target);
    const body = value === undefined ? undefined : JSON.stringify(value);
    let settled = false;
    const req = httpRequest(
      {
        hostname: url.hostname,
        port: url.port,
        path: url.pathname + url.search,
        method: value === undefined ? "GET" : "POST",
        headers: {
          authorization: `Bearer ${token}`,
          "content-type": "application/json",
          ...(body === undefined ? {} : { "content-length": String(Buffer.byteLength(body)) }),
        },
      },
      (res) => {
        const chunks: Buffer[] = [];
        res.on("data", (chunk: Buffer) => chunks.push(chunk));
        res.on("end", () => {
          if (settled) return;
          settled = true;
          signal?.removeEventListener("abort", onAbort);
          const status = res.statusCode ?? 500;
          resolve({
            ok: status >= 200 && status < 300,
            status,
            text: Buffer.concat(chunks).toString("utf8"),
          });
        });
        res.on("error", (err) => {
          if (settled) return;
          settled = true;
          signal?.removeEventListener("abort", onAbort);
          reject(err);
        });
      },
    );
    const onAbort = () => {
      if (settled) return;
      settled = true;
      req.destroy(new Error("ABORTED"));
      reject(new Error("ABORTED"));
    };
    signal?.addEventListener("abort", onAbort, { once: true });
    req.setTimeout(0);
    req.on("socket", (socket) => socket.setTimeout(0));
    req.on("error", (err) => {
      if (settled) return;
      settled = true;
      signal?.removeEventListener("abort", onAbort);
      reject(err);
    });
    if (body !== undefined) req.write(body);
    req.end();
  });
}

// 此扩展由原生 pi --mode rpc 加载。Agent、工具执行与权限 hook 均在 CLI 进程内运行。
export default async function fusionCliExtension(
  pi: ExtensionAPI,
): Promise<void> {
  const endpoint = process.env.FUSION_PI_BRIDGE_URL;
  const token = process.env.FUSION_PI_BRIDGE_TOKEN;
  if (!endpoint || !/^http:\/\/127\.0\.0\.1:\d+$/.test(endpoint) || !token)
    throw new Error("Fusion CLI bridge unavailable");
  const call = async (path: string, value?: unknown, signal?: AbortSignal) => {
    const response = await loopbackCall(endpoint + path, token, value, signal);
    if (!response.ok) {
      let result: { error?: { code?: unknown } } | null = null;
      try {
        result = JSON.parse(response.text) as { error?: { code?: unknown } } | null;
      } catch {
        result = null;
      }
      const code = result?.error?.code;
      const recovery = mcpRecoveryMessage(code);
      if (recovery) throw new Error(recovery);
      if (code === "mcp_tool_failed" || code === "mcp_tool_unavailable" || code === "mcp_transport_failed" || code === "mcp_call_canceled")
        throw new Error(code);
      throw new Error("Fusion CLI bridge request failed");
    }
    return JSON.parse(response.text);
  };
  const tools = (await call("/tools")) as Array<
    Pick<ToolDefinition, "name" | "label" | "description" | "parameters">
  >;
  for (const tool of tools)
    pi.registerTool({
      ...tool,
      execute: async (id, input, signal) =>
        call("/tool", { id, name: tool.name, input }, signal),
    });
  const coordinatorTools = new Set(["read", "grep", "find", "ls", "obs_recall", ...tools.map((tool) => tool.name)]);
  const constrainTools = () => {
    const coordinator = process.env.FUSION_PROJECT_COORDINATOR === "1";
    pi.setActiveTools(pi.getAllTools().filter((tool) => !coordinator || coordinatorTools.has(tool.name)).map((tool) => tool.name));
  };
  registerSteering(pi, call, token);
  registerPermissionGuard(pi, call);
  registerContextReporter(pi, call, new Set(tools.map((tool) => tool.name)));
  pi.on("session_start", async (_event, ctx) => {
    // Pi 1.4 在此时才允许操作工具；按当前角色覆盖历史 loadout，支持双向角色切换。
    constrainTools();
    ctx.ui.notify("fusion_acp_bridge_ready", "info");
  });
}

type BridgeCall = (path: string, value?: unknown, signal?: AbortSignal) => Promise<unknown>;

function registerPermissionGuard(pi: ExtensionAPI, call: BridgeCall) {
  pi.on("tool_call", async (event) => {
    let allowed = false;
    let transportFailed = false;
    try {
      const result = (await call("/permission", {
        id: event.toolCallId,
        name: event.toolName,
        input: event.input,
      })) as { allowed?: boolean };
      allowed = result.allowed === true;
    } catch {
      /* 传输失败与明确拒绝均不能执行工具，但错误语义区分记录。 */
      transportFailed = true;
    }
    if (allowed) return;
    return {
      block: true,
      terminate: true,
      reason: transportFailed ? "Fusion permission interrupted" : "Fusion permission denied",
    };
  });
}

function registerContextReporter(pi: ExtensionAPI, call: BridgeCall, mcpToolNames: Set<string>) {
  pi.on("context", async (event, ctx) => {
    try {
      const active = new Set(pi.getActiveTools());
      await call("/context", {
        observedAt: new Date().toISOString(),
        estimate: estimateContext({
          systemPrompt: ctx.getSystemPrompt(),
          tools: pi.getAllTools().filter((tool) => active.has(tool.name)),
          mcpToolNames,
          messages: event.messages,
        }),
      });
    } catch {
      // 清除本轮估算，避免把前一轮归因投影到新的模型输入。
      await call("/context", { estimate: null }).catch(() => {});
    }
  });
}
