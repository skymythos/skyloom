import type { MCPConnection } from "../lib/mcp-assets-api";
import { isMCPParameterBindings, validMCPEnvironmentReference } from "../lib/mcp-value-bindings";
import { LocalizedError } from "../lib/i18n-errors";

export function mcpParameterIssue(source: MCPConnection, sourceName?: string): LocalizedError | "" {
  const bindings = source.parameterBindings;
  if (bindings !== undefined && !isMCPParameterBindings(bindings)) return new LocalizedError("mcp.binding.invalidSource");
  for (const group of ["headers", "query", "env"] as const) {
    if (Object.keys(source[group] ?? {}).length + Object.keys(bindings?.[group] ?? {}).length > 64) return new LocalizedError("mcp.binding.invalidSource");
    const seen = new Set(Object.keys(source[group] ?? {}).map(key => group === "headers" ? key.toLowerCase() : key));
    for (const [key, binding] of Object.entries(bindings?.[group] ?? {})) {
      const normalized = group === "headers" ? key.toLowerCase() : key;
      const valid = group === "env" ? /^[A-Za-z_][A-Za-z0-9_]*$/.test(key) : group === "headers" ? /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(key) : !!key && key.length <= 128 && !/[\s\x00-\x1f\x7f{}&#=?]/.test(key);
      if (!valid || seen.has(normalized)) return new LocalizedError("mcp.binding.invalidSource");
      if (binding.kind === "envRef" && !validMCPEnvironmentReference(binding.key, sourceName)) return new LocalizedError("mcp.binding.invalidReference");
      if (binding.kind === "literal" && (!binding.value || binding.value.length > 8192 || /[\r\n]/.test(binding.value))) return new LocalizedError("mcp.binding.invalidSource");
      seen.add(normalized);
    }
  }
  if (bindings?.args?.length && source.args?.length) return new LocalizedError("mcp.gateway.invalidSource");
  for (const binding of bindings?.args ?? []) {
    if (binding.kind === "envRef" && !validMCPEnvironmentReference(binding.key, sourceName)) return new LocalizedError("mcp.binding.invalidReference");
    if (binding.kind === "literal" && /[\r\n]/.test(binding.value)) return new LocalizedError("mcp.gateway.invalidCommand");
  }
  const headers = Object.keys(source.headers ?? {}).length + Object.keys(bindings?.headers ?? {}).length;
  const query = Object.keys(source.query ?? {}).length + Object.keys(bindings?.query ?? {}).length;
  const auth = source.auth?.type ?? (query ? "query" : headers ? "header" : "none");
  if (source.type !== "local_mcp" && (headers && auth !== "header" || query && auth !== "query")) return new LocalizedError("mcp.binding.invalidSource");
  if (source.type !== "local_mcp" && (auth === "header" && !headers || auth === "query" && !query)) return new LocalizedError(auth === "header" ? "mcp.onboarding.invalidHeaders" : "mcp.onboarding.invalidQuery");
  if (source.type !== "local_mcp" && (Object.keys(bindings?.env ?? {}).length || bindings?.args?.length)) return new LocalizedError("mcp.gateway.invalidSource");
  return "";
}
