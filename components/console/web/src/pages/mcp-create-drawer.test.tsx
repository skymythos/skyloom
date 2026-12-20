// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { translate as catalogTranslate } from "../lib/i18n";
import { afterEach, describe, expect, it } from "vitest";
import { HeaderTemplateEditor, validateHeaderTemplates, validateMcpEndpoint, type McpHeaderTemplate } from "./mcp-create-drawer";

afterEach(cleanup);

const catalogT = catalogTranslate.bind(null, "zh-CN");

describe("MCP 校验", () => {
  it("Header 编辑器可添加、编辑和删除模板行", async () => {
    function Editor() {
      const [headers, setHeaders] = useState<McpHeaderTemplate[]>([]);
      return <HeaderTemplateEditor headers={headers} pending={false} onChange={setHeaders} />;
    }
    const user = userEvent.setup();
    render(<Editor />);
    await user.click(screen.getByRole("button", { name: "添加 Header" }));
    await user.type(screen.getByLabelText("Header 名"), "Authorization");
    fireEvent.change(screen.getByLabelText("Header 模板值"), { target: { value: "Bearer {{artifact.MCP_API_KEY}}" } });
    expect((screen.getByLabelText("Header 模板值") as HTMLInputElement).value).toBe("Bearer {{artifact.MCP_API_KEY}}");
    await user.click(screen.getByRole("button", { name: "删除 Header 1" }));
    expect(screen.queryByLabelText("Header 名")).toBeNull();
  });

  it("拒绝重复和非法的 Header 名称", () => {
    expect(validateHeaderTemplates(catalogT, [{ id: "one", name: "X-Test", value: "ok" }, { id: "two", name: "x-test", value: "ok" }])).toContain("Header 名称不能重复");
    expect(validateHeaderTemplates(catalogT, [{ id: "one", name: "Invalid Header", value: "ok" }])).toContain("Header 名称包含非法字符");
  });
  it("拒绝注入型 Header 与不安全 URL，验证合法的 artifact 变量", () => {
    expect(validateHeaderTemplates(catalogT, [{ id: "one", name: "X-Test\r\nInjected", value: "ok" }])).toContain("换行符");
    expect(validateHeaderTemplates(catalogT, [{ id: "one", name: "Authorization", value: "Bearer literal-token" }])).toContain("敏感 Header");
    expect(validateHeaderTemplates(catalogT, [{ id: "one", name: "X-Test", value: "{{platform.SECRET}}" }])).toContain("只允许");
    expect(validateHeaderTemplates(catalogT, [{ id: "one", name: "X-Test", value: "{{artifact._KEY}}" }])).toContain("只允许");
    expect(validateHeaderTemplates(catalogT, [{ id: "one", name: "Authorization", value: "Bearer {{artifact.API_KEY}}" }])).toBe("");
    expect(validateHeaderTemplates(catalogT, [{ id: "one", name: "Proxy-Authorization", value: "Basic {{artifact.API_KEY}}" }])).toBe("");
    expect(validateMcpEndpoint(catalogT, "https://user:pass@mcp.example.com/mcp")).toContain("不带密码");
    expect(validateMcpEndpoint(catalogT, "http://mcp.internal.svc:8080/mcp")).toBe("");
    expect(validateMcpEndpoint(catalogT, "ftp://mcp.example.com/mcp")).toContain("HTTP 或 HTTPS");
  });
});
