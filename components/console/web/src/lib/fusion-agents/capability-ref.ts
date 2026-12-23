import type { CapabilityKind } from "./contract";

/** 能力引用：`<kind>/<assetId>@<semver>`，与 contracts/automation/v1 的 CapabilityRef 一致。 */
export interface CapabilityRef {
  kind: CapabilityKind;
  assetId: string;
  version: string;
}

const REF = /^(skill|cli|mcp)\/([^/@\s]+)@(\S+)$/;

export function parseCapabilityRef(ref: string): CapabilityRef | undefined {
  const match = REF.exec(ref);
  return match ? { kind: match[1] as CapabilityKind, assetId: match[2], version: match[3] } : undefined;
}

interface McpEndpoint {
  url: string;
  headers: Record<string, string>;
}

/** 读取 MCP 资产发布内容里的第一个服务；内容形态为 `{ mcpServers: { name: { url, headers } } }`。 */
function mcpEndpointOf(content: unknown): McpEndpoint | undefined {
  const servers = (content as { mcpServers?: Record<string, { url?: unknown; headers?: unknown }> } | null)?.mcpServers;
  const server = servers ? Object.values(servers)[0] : undefined;
  if (!server || typeof server.url !== "string") return undefined;
  const headers = server.headers && typeof server.headers === "object" ? (server.headers as Record<string, string>) : {};
  return { url: server.url, headers };
}

const CREDENTIAL_HEADER = /authorization|cookie|token|key/i;

/** 地址是明文 http:// 且请求头带凭据（authorization、cookie、token、key）时为 true。 */
export function mcpPlaintextCredentialWarning(content: unknown): boolean {
  const endpoint = mcpEndpointOf(content);
  if (!endpoint || !/^http:\/\//i.test(endpoint.url.trim())) return false;
  return Object.keys(endpoint.headers).some((name) => CREDENTIAL_HEADER.test(name));
}
