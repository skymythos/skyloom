import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { StdioServerTransport } from "@modelcontextprotocol/sdk/server/stdio.js";

const server = new McpServer({ name: "local-fixture", version: "1.0.0" });
server.registerTool("inspect", { description: "Inspect sandbox runtime", inputSchema: {} }, async () => ({ content: [{ type: "text", text: JSON.stringify({ cwd: process.cwd(), pid: process.pid, token: process.env.MCP_PERSONAL_TOKEN, registry: process.env.NPM_CONFIG_REGISTRY, userconfig: process.env.NPM_CONFIG_USERCONFIG, leaked: process.env.FUSION_LLM_GATEWAY_API_KEY }) }] }));
await server.connect(new StdioServerTransport());
