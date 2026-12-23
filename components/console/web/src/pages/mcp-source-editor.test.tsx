// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { MCPSourceEditor, mcpSourceIssue } from "./mcp-source-editor";
import { mcpAssetVariables, type MCPConnection } from "../lib/mcp-assets-api";
import { translate } from "../lib/i18n";

afterEach(cleanup);
function Editor({ initialSource = { url: "https://api.example.test" } }: { initialSource?: MCPConnection }) {
  const [source, setSource] = useState<MCPConnection>(initialSource);
  return <><MCPSourceEditor sourceName="weather-mcp" value={source} onChange={setSource} /><output aria-label="source">{JSON.stringify(source)}</output></>;
}
it("来源采用Tabs，OpenAPI只显示上传或URL，切换清除互斥文档字段", async () => {
  render(<Editor />); const user = userEvent.setup();
  expect(screen.getAllByRole("tab").slice(0, 3).map(tab => tab.textContent)).toEqual(["本地 MCP", "远程 MCP", "OpenAPI 转换"]);
  await user.click(screen.getByRole("tab", { name: "OpenAPI 转换" }));
  expect(screen.getAllByRole("tab").slice(3).map(tab => tab.textContent)).toEqual(["从地址读取", "上传 OpenAPI 文件"]);
  expect(screen.getByRole("tab", { name: "上传 OpenAPI 文件" }).getAttribute("aria-selected")).toBe("true");
  expect(translate("en", "mcp.gateway.openapi")).toBe("OpenAPI conversion");
  expect(screen.queryByRole("textbox", { name: "OpenAPI 文档内容" })).toBeNull();
  await user.upload(screen.getByLabelText("上传 OpenAPI 文件", { selector: "input" }), new File(["openapi: 3.1.0"], "openapi.yaml", { type: "application/yaml" }));
  expect(await screen.findByLabelText("已上传的 OpenAPI 文档")).toBeTruthy();
  await user.click(screen.getByRole("combobox", { name: "认证方式" })); await user.click(screen.getByRole("option", { name: "个人 OAuth 授权" }));
  expect(screen.getByLabelText(/Client Secret/).getAttribute("type")).toBe("password");
  await user.type(screen.getByRole("textbox", { name: /OAuth scopes/ }), "read write");
  await user.click(screen.getByRole("tab", { name: "从地址读取" }));
  const source = JSON.parse(screen.getByLabelText("source").textContent ?? "");
  expect(source.document).toBeUndefined(); expect(source.documentUrl).toBe(""); expect(source.auth.type).toBe("oauth"); expect(source.auth.oauth.scopes).toEqual(["read", "write"]);
});
it("编辑已有本地定义时保留环境变量，修改凭据引用写回来源", async () => {
  const initialSource: MCPConnection = { type: "local_mcp", url: "", command: "npx", args: ["package@1.0.0"], env: { TOKEN: "{{artifact.TOKEN}}", TENANT: "{{artifact.TENANT}}" } };
  render(<Editor initialSource={initialSource} />);
  expect((screen.getByLabelText("环境变量 1 Key") as HTMLInputElement).value).toBe("TOKEN");
  expect((screen.getByLabelText("环境变量 1 Value") as HTMLInputElement).value).toBe("{{artifact.TOKEN}}");
  fireEvent.change(screen.getByLabelText("环境变量 1 Value"), { target: { value: "{{artifact.NEXT_TOKEN}}" } });
  const source = JSON.parse(screen.getByLabelText("source").textContent ?? "");
  expect(source).toEqual({ ...initialSource, env: { TENANT: "{{artifact.TENANT}}" }, parameterBindings: { env: { TOKEN: { kind: "literal", value: "{{artifact.NEXT_TOKEN}}" } } } });
  expect(mcpSourceIssue(source)).toBe("");
});
it("完整来源序列化保留OpenAPI/OAuth与空白工具策略，client配置允许定义固定值", () => {
  const source: MCPConnection = { type: "openapi", url: "https://api.example.test", document: "openapi: 3.1.0\npaths: {}", auth: { type: "oauth", oauth: { clientId: "client", clientSecret: "{{artifact.CLIENT_SECRET}}" } }, allowedTools: [] };
  const content = { mcpServers: { tools: source } };
  expect(content.mcpServers.tools).toEqual(source);
  expect(mcpAssetVariables(content)).toEqual(["CLIENT_SECRET"]);
  expect(mcpSourceIssue(source)).toBe("");
  expect(mcpSourceIssue({ ...source, auth: { type: "oauth", oauth: { clientSecret: "literal-secret" } } })).toMatchObject({ messageKey: "mcp.onboarding.secretNeedsID" });
  expect(mcpSourceIssue({ ...source, document: "invalid" })).toMatchObject({ messageKey: "mcp.gateway.invalidDocument" });
  expect(mcpSourceIssue({ ...source, allowedTools: ["dup", "dup"] })).toMatchObject({ messageKey: "mcp.gateway.invalidTools" });
});


it("字段值类型切换保留各自草稿，认证分支切换仍清空literal", async () => {
  const initialSource: MCPConnection = { type: "remote_mcp", url: "https://weather.example.test", auth: { type: "query" }, parameterBindings: { query: { units: { kind: "literal", value: "metric" } } } };
  render(<Editor initialSource={initialSource} />);
  const user = userEvent.setup();
  expect(screen.getByText(/统一固定值：所有人共用这一个值/)).toBeTruthy();
  expect((screen.getByLabelText("Query（URL 参数） 1 Value") as HTMLInputElement).placeholder).toBe("所有人共用这一个值，请勿填个人专属 Key");
  const select = async (name: string) => { await user.click(screen.getByRole("combobox", { name: "Query（URL 参数） 1 取值方式" })); await user.click(screen.getByRole("option", { name })); };
  await select("按环境各自配置");
  const suffixInput = screen.getByLabelText("Query（URL 参数） 1 变量名") as HTMLInputElement;
  expect(suffixInput.placeholder).toBe("如 API_KEY（实际值在各环境中填写）");
  fireEvent.change(suffixInput, { target: { value: "UNITS" } });
  await select("统一固定值");
  expect((screen.getByLabelText("Query（URL 参数） 1 Value") as HTMLInputElement).value).toBe("metric");
  await select("按环境各自配置");
  expect((screen.getByLabelText("Query（URL 参数） 1 变量名") as HTMLInputElement).value).toBe("UNITS");
  expect(screen.getByLabelText("source").textContent).toContain("WEATHER_MCP_UNITS");
});
