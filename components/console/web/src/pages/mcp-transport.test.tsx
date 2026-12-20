// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { MCPSourceEditor, mcpSourceIssue } from "./mcp-source-editor";
import { readMCPAssetContent, type MCPConnection } from "../lib/mcp-assets-api";

afterEach(cleanup);
function Editor({ initial = { url: "https://tools.example.test" }, disabled = false }: { initial?: MCPConnection; disabled?: boolean }) {
  const [value, setValue] = useState(initial);
  return <><MCPSourceEditor value={value} disabled={disabled} onChange={setValue} /><output aria-label="source">{JSON.stringify(value)}</output></>;
}
function source(): MCPConnection { return JSON.parse(screen.getByLabelText("source").textContent ?? ""); }
it("远程默认自动识别，可选HTTP并用键盘改SSE且归还焦点", async () => {
  render(<Editor />);
  const user = userEvent.setup();
  const trigger = screen.getByRole("combobox", { name: "传输协议" });
  expect(trigger.textContent).toContain("自动识别");
  await user.click(trigger);
  await user.click(screen.getByRole("option", { name: "Streamable HTTP" }));
  expect(source().transport).toBe("streamable-http");
  await user.click(trigger);
  await user.keyboard("{End}{Enter}");
  expect(source().transport).toBe("sse");
  expect(document.activeElement).toBe(trigger);
  await user.click(trigger);
  await user.click(screen.getByRole("option", { name: "自动识别" }));
  expect(source().transport).toBe("auto");
});
it("切到OpenAPI隐藏清空transport，切回远程自动识别且保留认证", async () => {
  render(<Editor initial={{ url: "https://tools.example.test", transport: "sse", auth: { type: "oauth", oauth: { clientId: "client" } } }} />);
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "OpenAPI 转换" }));
  expect(screen.queryByRole("combobox", { name: "传输协议" })).toBeNull();
  expect(source().transport).toBeUndefined();
  expect(source().auth?.oauth?.clientId).toBe("client");
  await user.click(screen.getByRole("tab", { name: "远程 MCP" }));
  expect(screen.getByRole("combobox", { name: "传输协议" }).textContent).toContain("自动识别");
  expect(source().transport).toBeUndefined();
});
it("禁用编辑器不可更改transport", async () => {
  render(<Editor disabled initial={{ url: "https://tools.example.test", transport: "sse" }} />);
  const user = userEvent.setup();
  const trigger = screen.getByRole("combobox", { name: "传输协议" }) as HTMLButtonElement;
  expect(trigger.disabled).toBe(true);
  await user.click(trigger);
  await user.keyboard("{ArrowDown}{Enter}");
  expect(screen.queryByRole("option")).toBeNull();
  expect(source().transport).toBe("sse");
});
it.each(["auto", "streamable-http", "sse"] as const)("%s草稿JSON编辑读取往返保留四种认证及显式参数类型", transport => {
  const authentication: Partial<MCPConnection>[] = [
    { auth: { type: "none" } },
    { auth: { type: "header" }, parameterBindings: { headers: { Authorization: { kind: "envRef", key: "TOOLS_TOKEN" } } } },
    { auth: { type: "query" }, parameterBindings: { query: { tenant: { kind: "literal", value: "{{env.FIXED_TENANT}}" } } } },
    { auth: { type: "oauth", oauth: {} } },
  ];
  for (const configuration of authentication) {
    const connection: MCPConnection = { url: "https://tools.example.test", transport, allowedTools: [], ...configuration };
    const content = readMCPAssetContent(JSON.parse(JSON.stringify({ mcpServers: { tools: connection } })));
    expect(content?.mcpServers.tools).toEqual(connection);
    expect(mcpSourceIssue(connection, "tools")).toBe("");
  }
});

it("非法协议和OpenAPI指定协议阻断定义校验", () => {
  for (const transport of ["websocket", "SSE", 7, null, {}, "{{artifact.TRANSPORT}}"] as unknown as MCPConnection["transport"][]) {
    expect(mcpSourceIssue({ url: "https://tools.example.test", transport })).toMatchObject({ messageKey: "mcp.gateway.invalidTransport" });
    expect(readMCPAssetContent({ mcpServers: { tools: { url: "https://tools.example.test", transport } } })).toBeUndefined();
  }
  for (const transport of ["auto", "streamable-http", "sse"] as const) {
    const connection: MCPConnection = { type: "openapi", url: "", document: "openapi: 3.1.0", transport };
    expect(mcpSourceIssue(connection)).toMatchObject({ messageKey: "mcp.gateway.remoteTransportOnly" });
    expect(readMCPAssetContent({ mcpServers: { tools: connection } })).toBeUndefined();
  }
  expect(mcpSourceIssue({ type: "openapi", url: "https://api.example.test", document: "openapi: 3.1.0", transport: "" })).toBe("");
});
