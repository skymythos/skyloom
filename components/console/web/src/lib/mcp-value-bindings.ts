export type MCPValueBinding = { kind: "literal"; value: string; secret?: boolean } | { kind: "envRef"; key: string; secret?: boolean };
export interface MCPParameterBindings {
  headers?: Record<string, MCPValueBinding>;
  query?: Record<string, MCPValueBinding>;
  env?: Record<string, MCPValueBinding>;
  args?: MCPValueBinding[];
}
export type MCPParameterGroup = "headers" | "query" | "env";

export function mcpVariablePrefix(name: string): string {
  return `${name.toUpperCase().replace(/[^A-Z0-9]/g, "_")}_`;
}
export function mcpVariableKey(name: string, suffix: string): string {
  return `${mcpVariablePrefix(name)}${suffix.toUpperCase()}`;
}
export function mcpVariableSuffix(name: string, key: string): string {
  const prefix = mcpVariablePrefix(name);
  return key.startsWith(prefix) ? key.slice(prefix.length) : key;
}
export function isMCPValueBinding(value: unknown): value is MCPValueBinding {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const item = value as Record<string, unknown>;
  if (item.secret !== undefined && typeof item.secret !== "boolean") return false;
  return item.kind === "literal" && typeof item.value === "string" && Object.keys(item).every(key => ["kind", "value", "secret"].includes(key))
    || item.kind === "envRef" && typeof item.key === "string" && Object.keys(item).every(key => ["kind", "key", "secret"].includes(key));
}
export function isMCPParameterBindings(value: unknown): value is MCPParameterBindings {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  return Object.entries(value).every(([key, item]) => {
    if (key === "args") return Array.isArray(item) && item.every(isMCPValueBinding);
    return ["headers", "query", "env"].includes(key) && item && typeof item === "object" && !Array.isArray(item) && Object.values(item).every(isMCPValueBinding);
  });
}
export function mcpEnvironmentKeys(bindings?: MCPParameterBindings): string[] {
  const values = [...Object.values(bindings?.headers ?? {}), ...Object.values(bindings?.query ?? {}), ...Object.values(bindings?.env ?? {}), ...(bindings?.args ?? [])];
  return [...new Set(values.flatMap(binding => binding.kind === "envRef" ? [binding.key] : []))].sort();
}
export function validMCPEnvironmentReference(key: string, name?: string): boolean {
  if (!/^[A-Z_][A-Z0-9_]{0,127}$/.test(key)) return false;
  if (!name) return true;
  const prefix = mcpVariablePrefix(name);
  return key.startsWith(prefix) && /^[A-Z_][A-Z0-9_]*$/.test(key.slice(prefix.length));
}
