import { Server } from "@modelcontextprotocol/sdk/server/index.js";
import { StdioServerTransport } from "@modelcontextprotocol/sdk/server/stdio.js";
import { CallToolRequestSchema, ErrorCode, ListToolsRequestSchema, McpError } from "@modelcontextprotocol/sdk/types.js";

const server = new Server({ name: "unavailable-fixture", version: "1.0.0" }, { capabilities: { tools: {} } });
server.setRequestHandler(ListToolsRequestSchema, async () => ({ tools: [{
  name: "query-docs", description: "Removed after discovery", inputSchema: { type: "object" },
}] }));
server.setRequestHandler(CallToolRequestSchema, async () => {
  if (process.argv[2] === "disabled-result") return { isError: true, content: [{ type: "text", text: "tool is disabled or forbidden" }, { type: "text", text: "private-token remote stack" }] };
  throw new McpError(process.argv[2] === "internal" ? ErrorCode.InternalError : ErrorCode.InvalidParams,
    'unknown tool "query-docs" private-token remote stack');
});
await server.connect(new StdioServerTransport());
