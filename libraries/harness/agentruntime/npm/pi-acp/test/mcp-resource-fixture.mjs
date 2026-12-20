import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { StdioServerTransport } from "@modelcontextprotocol/sdk/server/stdio.js";
const server = new McpServer({ name: "resource-fixture", version: "1.0.0" });
server.registerTool("read", { description: "Read public README", inputSchema: {} }, async () => ({
 content: [
  { type: "text", text: "downloaded file (SHA: known-sha)" },
  { type: "resource", resource: { uri: "repo://octocat/Hello-World/README", mimeType: "text/plain", text: "Hello World!\n" } },
  { type: "image", data: "aGVsbG8=", mimeType: "image/png" },
 ],
}));
await server.connect(new StdioServerTransport());
