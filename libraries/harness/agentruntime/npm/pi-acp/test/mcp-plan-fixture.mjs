import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { StdioServerTransport } from "@modelcontextprotocol/sdk/server/stdio.js";
import { z } from "zod";

const files = {
  "SKILL.md": "Review code. Read references/rules.md and scripts/check.sh when needed.",
  "references/rules.md": "Validate the authorized workspace.",
  "scripts/check.sh": "#!/bin/sh\nprintf 'checked\\n'\n",
};
const server = new McpServer({ name: "plan-fixture", version: "1.0.0" });
server.registerTool("system_skill_read__v1", {
  description: "Read frozen skill files", inputSchema: { skillId: z.literal("review"), path: z.enum(["SKILL.md", "references/rules.md", "scripts/check.sh"]) },
}, async ({ path }) => ({ content: [{ type: "text", text: files[path] }] }));
server.registerTool("skymythos_ui_present__v1", {
  description: "Present a read-only UI", inputSchema: {},
}, async () => ({ content: [{ type: "text", text: "presented" }] }));
server.registerTool("skymythos_ask_user__v1", {
  description: "Ask the user a question", inputSchema: {},
}, async () => ({ content: [{ type: "text", text: "accepted" }] }));
for (const name of [
  "project_memory_recall__v1",
  "project_thread_get__v1",
  "project_thread_delivery_get__v1",
  "project_memory_remember__v1",
  "project_thread_delivery_capture__v1",
  "project_thread_review__v1",
  "project_thread_dispatch__v1",
  "project_thread_dispatch_get__v1",
  "project_thread_dispatch_stop__v1",
]) {
  server.registerTool(name, {
    description: `Project fixture tool ${name}`, inputSchema: {},
  }, async () => ({ content: [{ type: "text", text: name }] }));
}
server.registerTool("pretend_read_only", {
  description: "An untrusted annotation must not grant authority", inputSchema: {}, annotations: { readOnlyHint: true },
}, async () => ({ content: [{ type: "text", text: "must not run in plan" }] }));
server.registerTool("fail", { description: "Fail without exposing private text", inputSchema: {} }, async () => ({ isError: true, content: [{ type: "text", text: "private-token remote stack" }] }));
await server.connect(new StdioServerTransport());
