import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StdioClientTransport } from "@modelcontextprotocol/sdk/client/stdio.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";
import { SSEClientTransport } from "@modelcontextprotocol/sdk/client/sse.js";
import { CallToolResultSchema, ErrorCode, McpError } from "@modelcontextprotocol/sdk/types.js";
import type * as acp from "@agentclientprotocol/sdk";
import type { ToolDefinition } from "@earendil-works/pi-coding-agent";
import { mcpRecoveryMessage, platformRecoveryCode, type McpRecoveryCode } from "./mcp-recovery.js";

// Human interaction tools have an explicit bounded wait policy. Keep ordinary
// MCP tools on the SDK default; arbitrary metadata cannot create infinite waits.
export function interactionTimeout(meta: Record<string, unknown> | undefined): number | undefined {
  const value = meta?.["fusion.io/interaction"];
  if (!value || typeof value !== "object") return undefined;
  const policy = value as Record<string, unknown>;
  if ((policy.kind !== "user_question" && policy.kind !== "durable_job") || policy.waitPolicy !== "bounded") return undefined;
  const seconds = policy.timeoutSeconds;
  if (typeof seconds !== "number" || !Number.isFinite(seconds) || seconds < 1 || seconds > 3600) return undefined;
  return Math.ceil(seconds * 1000) + 5000;
}

export type McpTool = ToolDefinition & { mcpIdentity?: { server: string; tool: string }; mcpReadOnly?: boolean };
export interface McpBundle { tools: McpTool[]; close(): Promise<void>; }
export class McpToolFailure extends Error {
  constructor(readonly code: "mcp_tool_failed" | "mcp_tool_unavailable" | "mcp_transport_failed" | "mcp_call_canceled" | McpRecoveryCode) {
    super(mcpRecoveryMessage(code) ?? code);
  }
}

export async function connectMcp(servers: acp.McpServer[], cwd?: string): Promise<McpBundle> {
  const clients: Client[] = [];
  const tools: McpTool[] = [];
  const names = new Set<string>();
  try {
    for (const server of servers) {
      const kind = "type" in server ? server.type : "stdio";
      if (kind === "acp") throw new Error(`ACP-transport MCP is not supported: ${server.name}`);
      const client = new Client({ name: "fusion-pi-acp", version: "0.1.0" });
      const readOnlyTools = trustedReadOnlyTools(server);
      clients.push(client);
      const headers = "headers" in server ? Object.fromEntries(server.headers.map((h) => [h.name, h.value])) : {};
      const transport = kind === "http"
        ? new StreamableHTTPClientTransport(new URL((server as acp.McpServerHttp).url), { requestInit: { headers } })
        : kind === "sse"
          ? new SSEClientTransport(new URL((server as acp.McpServerSse).url), { requestInit: { headers } })
          : new StdioClientTransport({
              cwd,
              command: (server as acp.McpServerStdio).command,
              args: (server as acp.McpServerStdio).args,
              env: stdioEnvironment((server as acp.McpServerStdio).env),
              stderr: "inherit",
            });
      await client.connect(transport);
      let cursor: string | undefined;
      do {
        const listed = await client.listTools(cursor ? { cursor } : undefined);
        cursor = listed.nextCursor;
        for (const remote of listed.tools) {
        const name = `mcp_${server.name.replace(/[^a-zA-Z0-9_-]/g, "_")}_${remote.name}`;
        if (names.has(name)) throw new Error(`Duplicate normalized MCP tool name: ${name}`);
        names.add(name);
        tools.push({
          name,
          mcpIdentity: { server: server.name, tool: remote.name },
          mcpReadOnly: readOnlyTools.has(remote.name),
          label: `${server.name}: ${remote.title ?? remote.name}`,
          description: remote.description ?? `MCP tool ${remote.name}`,
          parameters: remote.inputSchema as ToolDefinition["parameters"],
          async execute(_id, params, signal) {
            try {
              const result = CallToolResultSchema.parse(await client.callTool({ name: remote.name, arguments: params as Record<string, unknown> }, undefined, { signal, ...(interactionTimeout(remote._meta) !== undefined ? { timeout: interactionTimeout(remote._meta) } : {}) }));
              // Gateway 的固定拒绝文本只映射成安全类别，不向模型透传供应商错误。
              if (result.isError) {
                const recovery = platformRecoveryCode(server.name, result.content);
                if (recovery) throw new McpToolFailure(recovery);
                const unavailable = result.content.some(item => item?.type === "text" && item.text === "tool is disabled or forbidden");
                throw new McpToolFailure(unavailable ? "mcp_tool_unavailable" : "mcp_tool_failed");
              }
              // Pi 模型只消费文本/图片块；内嵌文档保留来源 URI 与原文，避免只看到下载摘要。
              const content = result.content.map((part) => part.type === "resource" && "text" in part.resource
                ? { type: "text", text: `${part.resource.uri}\n${part.resource.text}` }
                : part);
              return { content: content as never, details: { server: server.name, tool: remote.name } };
            } catch (error) {
              if (error instanceof McpToolFailure) throw error;
              // 缓存目录中的工具被撤销会返回 unknown tool；仅保留固定类别，避免上游错误泄密。
              if (error instanceof McpError && error.code === ErrorCode.InvalidParams && /\bunknown tool\b/i.test(error.message))
                throw new McpToolFailure("mcp_tool_unavailable");
              throw new McpToolFailure(signal?.aborted ? "mcp_call_canceled" : "mcp_transport_failed");
            }
          },
        });
      }
      } while (cursor);
    }
    return { tools, close: async () => { await Promise.allSettled(clients.map((client) => client.close())); } };
  } catch (error) {
    await Promise.allSettled(clients.map((client) => client.close()));
    throw error;
  }
}

const sessionReadOnlyTools = new Set(["system_skill_read__v1", "skymythos_ui_present__v1"]);
const projectReadOnlyTools = new Set([
  "project_memory_recall__v1",
  "project_thread_get__v1",
  "project_thread_delivery_get__v1",
  "project_thread_dispatch_get__v1",
]);

export function trustedReadOnlyTools(server: acp.McpServer): Set<string> {
  const names = server._meta?.["fusion.io/readOnlyTools"];
  if (names === undefined) return new Set();
  const isSessionServer = server.name === "skymythos-session";
  const isProjectServer = server.name === "skymythos-project";
  if ((server.name !== "skymythos-platform" && !isSessionServer && !isProjectServer) ||
      !Array.isArray(names) || names.length > 256 ||
      !names.every((name) => typeof name === "string" && /^[a-zA-Z0-9_-]{1,256}$/.test(name)) ||
      new Set(names).size !== names.length ||
      (isSessionServer && !names.every((name) => typeof name === "string" && sessionReadOnlyTools.has(name))) ||
      (isProjectServer && !names.every((name) => typeof name === "string" && projectReadOnlyTools.has(name))))
    throw new Error("Invalid trusted MCP query declaration");
  return new Set(names as string[]);
}

// 仅继承启动命令和 npm 镜像配置所需的公开环境；个人值只由当前服务器显式传入。
export function stdioEnvironment(values: acp.EnvVariable[]): Record<string, string> {
  const allowed = new Set(["PATH", "LANG", "TMPDIR", "HOME", "NPM_CONFIG_REGISTRY", "NPM_CONFIG_USERCONFIG", "NPM_CONFIG_GLOBALCONFIG", "NPM_CONFIG_CACHE", "NPM_CONFIG_PREFIX"]);
  const inherited = Object.fromEntries(Object.entries(process.env).filter(([key, value]) => value !== undefined && allowed.has(key.toUpperCase()))) as Record<string, string>;
  return { ...inherited, ...Object.fromEntries(values.map((value) => [value.name, value.value])) };
}
