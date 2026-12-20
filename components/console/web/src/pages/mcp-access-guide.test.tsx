// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { MCPAccessGuide } from "./mcp-access-guide";
import type { MCPConnection } from "../lib/mcp-assets-api";
afterEach(cleanup);
function display(source: MCPConnection) { render(<MCPAccessGuide content={{ mcpServers: { tools: source } }} source={source} />); }
it("本地说明显示stdio、命令、参数和个人环境引用", () => {
  display({ type: "local_mcp", url: "", command: "npx", args: ["-y", "@acme/docs"], env: { API_KEY: "{{artifact.DOCS_KEY}}" } });
  for (const value of ["stdio", "npx", "DOCS_KEY", "{{artifact.DOCS_KEY}}"] ) expect(screen.getByText(value)).toBeTruthy();
  expect(screen.getByText(/@acme\/docs/)).toBeTruthy();
});
it.each([ ["sse", "SSE"], ["streamable-http", "Streamable HTTP"], ["auto", "自动识别"] ] as const)("远程%s展示协议与地址", (transport, label) => {
  display({ type: "remote_mcp", url: "https://example.test/mcp", transport });
  expect(screen.getByText(label)).toBeTruthy(); expect(screen.getByText("https://example.test/mcp")).toBeTruthy();
});
it("OpenAPI显示实际HTTP基址和Header引用", () => {
  display({ type: "openapi", url: "https://example.test/v1", headers: { Authorization: "{{artifact.API_KEY}}" } });
  expect(screen.getByText("HTTP")).toBeTruthy(); expect(screen.getByText("https://example.test/v1")).toBeTruthy(); expect(screen.getByText("Authorization")).toBeTruthy();
});
