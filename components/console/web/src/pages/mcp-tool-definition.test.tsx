// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { MCPToolDefinitionView } from "./mcp-tool-definition";

afterEach(cleanup);

it("参数概览保留联合类型、必填和布尔 Schema，完整定义仍可查看", () => {
  render(<MCPToolDefinitionView inputView="parameters" tool={{ name: "read", inputSchema: { type: "object", required: ["path"], properties: { path: { type: ["string", "null"], description: "File path" }, extra: false } } }} />);
  expect(screen.getByRole("row", { name: "path string | null 是 File path" })).toBeTruthy();
  expect(screen.getByRole("row", { name: "extra 见定义 否 —" })).toBeTruthy();
  expect(screen.getByRole("tab", { name: "完整定义" })).toBeTruthy();
});

it.each([
  { type: "object", properties: { path: { type: "string" } }, oneOf: [{ required: ["path"] }] },
  { $ref: "#/$defs/input", $defs: { input: { type: "object" } } },
  { type: "object", properties: null },
])("复杂或无效 properties 保留原始输入合同，不推断可选参数", inputSchema => {
  const { container } = render(<MCPToolDefinitionView inputView="parameters" tool={{ name: "read", inputSchema }} />);
  expect(screen.queryByRole("table")).toBeNull();
  expect(container.querySelector("pre")?.textContent).toBe(JSON.stringify(inputSchema, null, 2));
});

it("既有入口默认仍展示原始 Schema", () => {
  const inputSchema = { type: "object", properties: { path: { type: "string" } } };
  const { container } = render(<MCPToolDefinitionView tool={{ name: "read", inputSchema }} />);
  expect(screen.queryByRole("table")).toBeNull();
  expect(container.querySelector("pre")?.textContent).toBe(JSON.stringify(inputSchema, null, 2));
});


it("展示准确声明的约束并保留原始输入 Schema", () => {
  const inputSchema = { type: "object", required: ["path"], properties: { path: { type: ["string", "null"], minLength: 0, default: false, enum: ["a", false] }, choice: { type: "string", oneOf: [{ const: "x" }] } } };
  const { container } = render(<MCPToolDefinitionView inputView="parameters" tool={{ name: "read", inputSchema }} />);
  expect(screen.getByText('minLength: 0')).toBeTruthy();
  expect(screen.getByText('default: false')).toBeTruthy();
  expect(screen.getByText('enum: ["a",false]')).toBeTruthy();
  expect(screen.getByRole("row", { name: /choice 见定义 否/ })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "查看原始输入 Schema" }));
  expect(container.querySelector("pre")?.textContent).toBe(JSON.stringify(inputSchema, null, 2));
});

it.each([
  { type: "object", properties: {}, dependentRequired: { a: ["b"] } },
  { type: "object", properties: {}, if: { required: ["a"] } },
  { type: "array", properties: {} },
])("条件或非对象 Schema 回退原文", inputSchema => {
  const { container } = render(<MCPToolDefinitionView inputView="parameters" tool={{ name: "read", inputSchema }} />);
  expect(screen.queryByRole("table")).toBeNull();
  expect(container.querySelector("pre")?.textContent).toBe(JSON.stringify(inputSchema, null, 2));
});

it("空 properties 不推断禁止其他输入", () => {
  render(<MCPToolDefinitionView inputView="parameters" tool={{ name: "read", inputSchema: { type: "object", properties: {}, additionalProperties: true } }} />);
  expect(screen.getByText("未声明具名参数。" )).toBeTruthy();
});

it("父容器滚动模式移除原始 Schema 的纵向高度限制", () => {
  const { container } = render(<MCPToolDefinitionView scrollMode="parent" tool={{ name: "read", inputSchema: {} }} />);
  expect(container.querySelector("pre")?.className).toContain("overflow-x-auto");
  expect(container.querySelector("pre")?.className).not.toContain("max-h-80");
});

it.each([
  { type: "object", properties: { x: { type: "string" } }, required: "x" },
  { type: "object", properties: { x: { type: "string" } }, required: [false] },
  { properties: { x: { type: "string" } } },
])("无效必填声明或无对象类型时，不推断可选且回退遵守父容器滚动", inputSchema => {
  const { container } = render(<MCPToolDefinitionView inputView="parameters" scrollMode="parent" tool={{ name: "read", inputSchema }} />);
  expect(screen.queryByRole("table")).toBeNull();
  expect(container.querySelector("pre")?.textContent).toBe(JSON.stringify(inputSchema, null, 2));
  expect(container.querySelector("pre")?.className).toContain("overflow-x-auto");
  expect(container.querySelector("pre")?.className).not.toContain("max-h-80");
});

it("workbench 布局展示执行映射、Request/Response 表格与空返回提示", () => {
  const { rerender } = render(
    <MCPToolDefinitionView
      layout="workbench"
      tool={{
        name: "create_issue",
        execution: { type: "openapi", method: "post", path: "/repos/{owner}/issues" },
        inputSchema: { type: "object", required: ["title"], properties: { title: { type: "string", description: "标题" } } },
        outputSchema: { type: "object", required: ["id"], properties: { id: { type: "integer", description: "Issue ID" } } },
      }}
    />,
  );
  expect(screen.getByText("POST /repos/{owner}/issues")).toBeTruthy();
  expect(screen.getByRole("table", { name: "输入参数" })).toBeTruthy();
  expect(screen.getByRole("table", { name: "返回结构" })).toBeTruthy();

  rerender(<MCPToolDefinitionView layout="workbench" tool={{ name: "ping", inputSchema: { type: "object", properties: {} } }} />);
  expect(screen.getByText("MCP tools/call · ping")).toBeTruthy();
  expect(screen.getByText("服务未声明返回结构")).toBeTruthy();
});
