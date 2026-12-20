import { mcpParameterIssue } from "./mcp-source-parameters";
import { parse } from "yaml";
import { LocalizedError } from "../lib/i18n-errors";
import type { MCPConnection } from "../lib/mcp-assets-api";

export function mcpSourceIssue(source: MCPConnection, sourceName?: string): LocalizedError | "" {
  const parameters = mcpParameterIssue(source, sourceName);
  if (parameters) return parameters;
  if (source.type === "local_mcp") return localMCPSourceIssue(source);
  if (source.auth?.type === "enterprise_connector") return new LocalizedError("mcp.gateway.invalidSource");
  if (source.command !== undefined || source.args !== undefined || source.env !== undefined) return new LocalizedError("mcp.gateway.invalidSource");
  if (source.transport !== undefined && !["", "auto", "streamable-http", "sse"].includes(source.transport)) return new LocalizedError("mcp.gateway.invalidTransport");
  if (source.type === "openapi" && source.transport) return new LocalizedError("mcp.gateway.remoteTransportOnly");
  if (source.type === "openapi") {
    if (!source.url?.trim()) return new LocalizedError("mcp.gateway.baseRequired");
    if (Boolean(source.document) === Boolean(source.documentUrl)) return new LocalizedError("mcp.gateway.invalidDocument");
    if (source.document) { const issue = openAPIDocumentIssue(source.document); if (issue) return issue; }
  }

  const oauth = source.auth?.oauth;
  const secret = oauth?.clientSecret;
  if (oauth?.clientSecretAction === "replace" && /^\{\{artifact\.[A-Z][A-Z0-9_]{0,127}\}\}$/.test(secret ?? "")) return new LocalizedError("mcp.binding.oauthSecretReferenceNotAllowed");
  if (oauth?.clientSecretAction === "replace" && !secret?.trim()) return new LocalizedError("mcp.binding.oauthSecretReplacementRequired");
  if (oauth?.clientSecretAction === "keep" && !oauth?.clientId?.trim()) return new LocalizedError("mcp.onboarding.secretNeedsID");
  if (secret && !source.auth?.oauth?.clientId?.trim()) return new LocalizedError("mcp.onboarding.secretNeedsID");
  const tools = source.allowedTools;
  if (tools && (tools.length > 1000 || new Set(tools).size !== tools.length || tools.some(name => !name.trim() || name.includes("{{")))) return new LocalizedError("mcp.gateway.invalidTools");
  return "";
}

export function openAPIDocumentIssue(value: string): LocalizedError | "" {
  try {
    const document: unknown = parse(value);
    if (!document || typeof document !== "object" || !("openapi" in document) || typeof document.openapi !== "string" || !/^3\.(0|1)\./.test(document.openapi) || value.includes("{{")) return new LocalizedError("mcp.gateway.invalidDocument");
    return "";
  } catch { return new LocalizedError("mcp.gateway.invalidDocument"); }
}
function localMCPSourceIssue(source: MCPConnection): LocalizedError | "" {
  if (!source.command?.trim() || !/^[\w./-]+$/.test(source.command.trim()) || (source.command.trim() === "npx" && !source.args?.length)) return new LocalizedError("mcp.gateway.invalidCommand");
  if (source.url || source.document || source.documentUrl || source.transport || source.query && Object.keys(source.query).length || source.headers && Object.keys(source.headers).length || Object.keys(source.parameterBindings?.headers ?? {}).length || Object.keys(source.parameterBindings?.query ?? {}).length || source.auth && source.auth.type !== "none") return new LocalizedError("mcp.gateway.invalidSource");
  if (source.args?.some(value => typeof value !== "string" || /[\r\n]/.test(value))) return new LocalizedError("mcp.gateway.invalidCommand");
  for (const [key, value] of Object.entries(source.env ?? {})) {
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key) || !/^\{\{artifact\.[A-Z][A-Z0-9_]{0,127}\}\}$/.test(value)) return new LocalizedError("mcp.gateway.invalidEnvironment");
  }
  return "";
}
