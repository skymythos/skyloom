import { expect, it } from "vitest";
import { clearedMCPRows, readMCPParameterRows, writeMCPParameterRows } from "./mcp-source-bindings";
import { definitionIssue, prepareMCPDefinition, previewSource } from "./mcp-create-definition";
import { mcpSourceIssue } from "./mcp-source-validation";
import type { MCPConnection } from "../lib/mcp-assets-api";

it("未修改legacy行保持原值，编辑后只写typed且不更改原source", () => {
  const source: MCPConnection = { type: "remote_mcp", url: "https://example.test", auth: { type: "header" }, headers: { Authorization: "Bearer {{artifact.TOKEN}}" } };
  const original = structuredClone(source);
  const rows = readMCPParameterRows(source, "headers");
  expect(writeMCPParameterRows(source, "headers", rows)).toEqual(source);
  rows[0].binding = { kind: "envRef", key: "DOCS_TOKEN" };
  const next = writeMCPParameterRows(source, "headers", rows);
  expect(next.headers).toBeUndefined();
  expect(next.parameterBindings?.headers?.Authorization).toEqual({ kind: "envRef", key: "DOCS_TOKEN" });
  expect(source).toEqual(original);
});

it("保存typed固定值和envRef不抽取个人凭据，字面引用不被重新解释", () => {
  const source: MCPConnection = { type: "remote_mcp", url: "https://example.test", auth: { type: "query" } };
  const rows = [{ id: "fixed", name: "units", value: "", binding: { kind: "literal" as const, value: "{{env.NOT_A_REFERENCE}}" } }, { id: "token", name: "api_key", value: "", binding: { kind: "envRef" as const, key: "WEATHER_MCP_API_KEY" } }];
  expect(definitionIssue(source, [], [], "", rows, "weather-mcp")).toBe("");
  const result = prepareMCPDefinition(source, [], [], "", "weather-mcp", undefined, rows);
  expect(result.personalValues).toEqual({});
  expect(result.content.mcpServers["weather-mcp"].query).toBeUndefined();
  expect(result.content.mcpServers["weather-mcp"].parameterBindings?.query?.units).toEqual({ kind: "literal", value: "{{env.NOT_A_REFERENCE}}" });
});

it("typed认证结构按正式Header/Query互斥且重复位置不能双写", () => {
  const source: MCPConnection = { url: "https://example.test", auth: { type: "header" }, parameterBindings: { headers: { Authorization: { kind: "envRef", key: "DOCS_TOKEN" } } } };
  expect(mcpSourceIssue(source, "docs")).toBe("");
  for (const type of ["none", "oauth", "query"] as const) expect(mcpSourceIssue({ ...source, auth: { type } }, "docs")).toBeTruthy();
  expect(mcpSourceIssue({ ...source, headers: { authorization: "old" } }, "docs")).toBeTruthy();
  expect(mcpSourceIssue({ ...source, parameterBindings: { headers: { Authorization: { kind: "envRef", key: "OTHER_TOKEN" } } } }, "docs")).toBeTruthy();
  expect(previewSource({ ...source, auth: { type: "none" } }, [], []).parameterBindings).toBeUndefined();
});

it("认证切换的缓存只保留键与引用，literal与旧明文清空", () => {
  const rows = [{ id: "ref", name: "Token", value: "", binding: { kind: "envRef" as const, key: "DOCS_TOKEN" } }, { id: "fixed", name: "Fixed", value: "", binding: { kind: "literal" as const, value: "fixed-secret" } }, { id: "legacy", name: "Legacy", value: "Bearer {{artifact.TOKEN}}" }, { id: "old", name: "Old", value: "old-secret" }];
  const next = clearedMCPRows(rows);
  expect(next.map(row => row.name)).toEqual(rows.map(row => row.name));
  expect(next[0].binding).toEqual(rows[0].binding);
  expect(next[1].binding).toEqual({ kind: "literal", value: "" });
  expect(next[2].value).toBe(rows[2].value);
  expect(next[3].value).toBe("");
  expect(rows[1].binding?.kind === "literal" && rows[1].binding.value).toBe("fixed-secret");
});
