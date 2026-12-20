import { createRequestId } from "../lib/request-id";
import type { MCPConnection, MCPParameterBindings } from "../lib/mcp-assets-api";
import type { MCPParameterGroup } from "../lib/mcp-value-bindings";
import type { MCPKeyValueRow } from "./mcp-create-definition";

export function readMCPParameterRows(source: MCPConnection, group: MCPParameterGroup): MCPKeyValueRow[] {
  const legacy = Object.entries(source[group] ?? {}).map(([name, value]) => ({ id: createRequestId(), name, value }));
  const typed = Object.entries(source.parameterBindings?.[group] ?? {}).map(([name, binding]) => ({ id: createRequestId(), name, value: "", binding: { ...binding } }));
  return [...legacy, ...typed];
}

/** 未触碰的旧字符串保留原合同；编辑后的行只写结构化字段，避免同键双写。 */
export function writeMCPParameterRows(source: MCPConnection, group: MCPParameterGroup, rows: MCPKeyValueRow[]): MCPConnection {
  const next = { ...source };
  const legacy = Object.fromEntries(rows.filter(row => !row.binding).map(row => [row.name, row.value]));
  const parameterBindings: MCPParameterBindings = { ...source.parameterBindings };
  const typed = Object.fromEntries(rows.flatMap(row => row.binding ? [[row.name, { ...row.binding }]] : []));
  if (Object.keys(legacy).length) next[group] = legacy; else delete next[group];
  if (Object.keys(typed).length) parameterBindings[group] = typed; else delete parameterBindings[group];
  if (Object.keys(parameterBindings).length) next.parameterBindings = parameterBindings; else delete next.parameterBindings;
  return next;
}

export function clearedMCPRows(rows: MCPKeyValueRow[]): MCPKeyValueRow[] {
  return rows.map(row => row.binding?.kind === "envRef" ? { ...row, binding: { ...row.binding } }
    : row.binding ? { ...row, binding: { ...row.binding, value: "" } }
      : { ...row, value: /^(?:(?:Bearer|Basic) )?\{\{(?:artifact|platform)\.[A-Z_][A-Z0-9_]*\}\}$/.test(row.value) ? row.value : "" });
}
