import { writeMCPParameterRows } from "./mcp-source-bindings";
import { validMCPEnvironmentReference } from "../lib/mcp-value-bindings";
import type { MCPAssetContent, MCPConnection, MCPValueBinding } from "../lib/mcp-assets-api";
import { LocalizedError } from "../lib/i18n-errors";
import { mcpSourceIssue } from "./mcp-source-validation";

export interface MCPKeyValueRow { id: string; name: string; value: string; binding?: MCPValueBinding }
const artifactReference = /^\{\{artifact\.([A-Z][A-Z0-9_]{0,127})\}\}$/;
export const initialLocalMCP = (): MCPConnection => ({ type: "local_mcp", url: "", command: "npx", args: [], env: {} });
export const argumentLines = (value: string) => value.split("\n").map(item => item.trim()).filter(Boolean);
export function rowIssue(rows: MCPKeyValueRow[], environment = false, query = false, sourceName?: string): LocalizedError | "" {
  const seen = new Set<string>();
  const error = new LocalizedError(environment ? "mcp.gateway.invalidEnvironment" : query ? "mcp.onboarding.invalidQuery" : "mcp.onboarding.invalidHeaders");
  if (rows.length > 64) return error;
  for (const row of rows) {
    const name = environment || query ? row.name : row.name.toLowerCase();
    const validName = environment ? /^[A-Za-z_][A-Za-z0-9_]*$/.test(row.name) : query ? Boolean(row.name) && row.name.length <= 128 && !/[\s\x00-\x1f\x7f{}&#=?]/.test(row.name) : /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(row.name);
    if (!validName || seen.has(name)) return error;
    if (row.binding) {
      if (row.binding.kind === "envRef" && !validMCPEnvironmentReference(row.binding.key, sourceName)) return new LocalizedError("mcp.binding.invalidReference");
      if (row.binding.kind === "literal" && (!row.binding.value || row.binding.value.length > 8192 || /[\r\n]/.test(row.binding.value))) return error;
    } else {
      if (!row.value || row.value.length > 8192 || /[\r\n]/.test(row.value)) return error;
      if (environment && !artifactReference.test(row.value)) return error;
    }
    seen.add(name);
  }
  return "";
}
export function queryTemplatesIssue(query: MCPConnection["query"]): LocalizedError | "" {
  const rows = Object.entries(query ?? {}).map(([name, value]) => ({ id: name, name, value }));
  return rowIssue(rows, false, true) || (rows.some(row => !artifactReference.test(row.value)) ? new LocalizedError("mcp.onboarding.queryReference") : "");
}
export function previewSource(source: MCPConnection, headers: MCPKeyValueRow[], env: MCPKeyValueRow[], query: MCPKeyValueRow[] = []): MCPConnection {
  let result: MCPConnection = { ...source, url: source.url?.trim() ?? "" };
  result = writeMCPParameterRows(result, "headers", source.type !== "local_mcp" && source.auth?.type === "header" ? headers : []);
  result = writeMCPParameterRows(result, "query", source.type !== "local_mcp" && source.auth?.type === "query" ? query : []);
  result = writeMCPParameterRows(result, "env", source.type === "local_mcp" ? env : []);
  if (source.type === "local_mcp") return { type: "local_mcp", url: "", command: source.command?.trim(), args: source.args ?? [], ...(result.env ? { env: result.env } : { env: {} }), ...(result.parameterBindings ? { parameterBindings: result.parameterBindings } : {}) };
  if (result.auth?.type !== "oauth" && result.auth?.oauth) result.auth = { type: result.auth.type };
  return result;
}
/** 提交只带动作与新值，不把公共 DTO 的配置状态当作凭据。 */
export function submissionSource(source: MCPConnection): MCPConnection {
  const result = { ...source };
  if (result.auth?.type === "oauth" && result.auth.oauth) {
    const { clientSecretConfigured, ...oauth } = result.auth.oauth;
    const action = oauth.clientSecretAction ?? (oauth.clientSecret && !artifactReference.test(oauth.clientSecret) ? "replace" : clientSecretConfigured ? "keep" : undefined);
    if (action === "keep" || action === "clear") delete oauth.clientSecret;
    if (action) oauth.clientSecretAction = action;
    result.auth = { ...result.auth, oauth };
  }
  return result;
}
export function definitionIssue(source: MCPConnection, headers: MCPKeyValueRow[], env: MCPKeyValueRow[], secret: string, query: MCPKeyValueRow[] = [], sourceName?: string): LocalizedError | "" {
  const rows = source.type === "local_mcp" ? rowIssue(env, true, false, sourceName) : source.auth?.type === "header" ? rowIssue(headers, false, false, sourceName) : source.auth?.type === "query" ? rowIssue(query, false, true, sourceName) : "";
  if (rows) return rows;
  if (source.auth?.type === "header" && !headers.length) return new LocalizedError("mcp.onboarding.invalidHeaders");
  if (source.auth?.type === "query" && !query.length) return new LocalizedError("mcp.onboarding.invalidQuery");
  if (secret && !source.auth?.oauth?.clientId?.trim()) return new LocalizedError("mcp.onboarding.secretNeedsID");
  if (source.type !== "local_mcp") {
    try { const url = new URL(source.url); if (!["http:", "https:"].includes(url.protocol) || url.username || url.password || url.hash || url.search || /\{\{|\}\}/.test(source.url)) throw new Error(); }
    catch { return new LocalizedError(source.type === "openapi" ? "mcp.gateway.baseRequired" : "mcp.mcpCreateDrawer.invalidRemoteUrl"); }
  }
  return mcpSourceIssue(previewSource(source, headers, env, query), sourceName);
}
export function prepareMCPDefinition(source: MCPConnection, headers: MCPKeyValueRow[], env: MCPKeyValueRow[], secret: string, serverName: string, tools?: string[], query: MCPKeyValueRow[] = []): { content: MCPAssetContent; personalValues: Record<string, string> } {
  const publicSource = submissionSource(previewSource(source, headers, env, query));
  const personalValues: Record<string, string> = {};
  if (source.type !== "local_mcp" && (source.auth?.type === "header" || source.auth?.type === "query")) {
    const isQuery = source.auth.type === "query";
    publicSource[isQuery ? "query" : "headers"] = Object.fromEntries((isQuery ? query : headers).filter(row => !row.binding).map(row => {
      if ((isQuery ? artifactReference : /^(?:(?:Bearer|Basic) )?\{\{artifact\.[A-Z][A-Z0-9_]{0,127}\}\}$/).test(row.value)) return [row.name, row.value];
      const key = `MCP_${isQuery ? "QUERY" : "HEADER"}_${row.id.replace(/[^A-Za-z0-9]/g, "").toUpperCase()}`;
      personalValues[key] = row.value;
      return [row.name, `{{artifact.${key}}}`];
    }));
    if (!Object.keys(publicSource[isQuery ? "query" : "headers"] ?? {}).length) delete publicSource[isQuery ? "query" : "headers"];
  }
  if (source.auth?.type === "oauth" && secret) {
    const key = "MCP_OAUTH_CLIENT_SECRET";
    publicSource.auth = { ...source.auth, oauth: { ...source.auth.oauth, clientSecret: artifactReference.test(secret) ? secret : `{{artifact.${key}}}` } };
    if (!artifactReference.test(secret)) personalValues[key] = secret;
  }
  if (source.type !== "local_mcp" && tools !== undefined) publicSource.allowedTools = [...tools];
  return { content: { mcpServers: { [serverName]: publicSource } }, personalValues };
}
