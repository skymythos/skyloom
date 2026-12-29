import { isMCPParameterBindings, mcpEnvironmentKeys, type MCPParameterBindings } from "./mcp-value-bindings";
export type { MCPValueBinding, MCPParameterBindings } from "./mcp-value-bindings";
import { httpClient } from "../api/client";
import type { Translator } from "./i18n";
import { createRequestId } from "./request-id";
import type { MarketplaceAsset, MarketplaceAssetScope } from "./types";

export type MCPAuthType = "none" | "header" | "query" | "oauth" | "enterprise_connector";
export interface MCPOAuthConfig { clientId?: string; clientSecret?: string; clientSecretConfigured?: boolean; clientSecretAction?: "keep" | "replace" | "clear"; scopes?: string[]; authorizationUrl?: string; tokenUrl?: string }
export interface MCPConnection {
  type?: "local_mcp" | "remote_mcp" | "openapi";
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  parameterBindings?: MCPParameterBindings;
  transport?: "" | "auto" | "streamable-http" | "sse";
  document?: string;
  documentUrl?: string;
  auth?: { type: MCPAuthType; oauth?: MCPOAuthConfig };
  allowedTools?: string[] | null;
  url: string;
  headers?: Record<string, string>;
  query?: Record<string, string>;
}
export interface MCPAssetContent {
  description?: string;
  mcpServers: Record<string, MCPConnection>;
}
export interface PublishMCPAssetInput {
  assetId: string;
  scope: MarketplaceAssetScope;
  targetScope?: MarketplaceAssetScope;
  workspaceId?: string;
  version: string;
  notes: string;
  expectedRevision: number;
}

export interface MCPAssetErrorDetails {
  upstreamStatus?: number;
  rpcCode?: number;
  missingKeys?: string[];
  unauthorizedKeys?: string[];
  employeeId?: string;
}
export class MCPAssetError extends Error { constructor(public readonly code: string, message: string, public readonly details?: MCPAssetErrorDetails) { super(message); } }

/** 缺少个人参数属于待配置，不能与连接服务故障混为一类。 */
export function isMCPMissingParameters(error: unknown): boolean {
  return error instanceof MCPAssetError && ["marketplace.mcp.missing_parameters", "environment_config.missing_keys"].includes(error.code);
}

async function command<T>(t: Translator, operation: string, input: unknown, idempotencyKey: string): Promise<T> {
  const response = await fetch(`/api/v1/marketplace/${operation}`, {
    method: "POST",
    headers: { Accept: "application/json", "Content-Type": "application/json", "Idempotency-Key": idempotencyKey },
    body: JSON.stringify(input),
  });
  let envelope: { code: string; info?: string; data: T };
  try { envelope = await response.json(); } catch { throw new MCPAssetError(`http.${response.status}`, mcpAssetErrorMessage(t, `http.${response.status}`)); }
  if (!response.ok || envelope.code !== "ok") {
    const code = typeof envelope?.code === "string" ? envelope.code : `http.${response.status}`;
    const details = readMCPAssetErrorDetails(envelope?.data);
    throw new MCPAssetError(code, mcpAssetErrorMessage(t, code, details), details);
  }
  return envelope.data;
}

export function publishMCPAsset(t: Translator, input: PublishMCPAssetInput, idempotencyKey: string) {
  return command<MarketplaceAsset>(t, "asset-publish", input, idempotencyKey);
}
function readMCPAssetErrorDetails(value: unknown): MCPAssetErrorDetails | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value)) return undefined;
  const source = value as Record<string, unknown>;
  const details: MCPAssetErrorDetails = {};
  if (Number.isInteger(source.upstreamStatus) && (source.upstreamStatus as number) >= 100 && (source.upstreamStatus as number) <= 599) details.upstreamStatus = source.upstreamStatus as number;
  if (Number.isInteger(source.rpcCode) && Math.abs(source.rpcCode as number) <= 2147483647) details.rpcCode = source.rpcCode as number;
  if (Array.isArray(source.missingKeys) && source.missingKeys.length <= 32 && source.missingKeys.every(key => typeof key === "string" && key.length > 0 && key.length <= 128 && /^[A-Za-z0-9_.-]+$/.test(key))) details.missingKeys = [...source.missingKeys];
  if (Array.isArray(source.unauthorizedKeys) && source.unauthorizedKeys.length <= 32 && source.unauthorizedKeys.every(key => typeof key === "string" && key.length > 0 && key.length <= 128 && /^[A-Za-z0-9_.-]+$/.test(key))) details.unauthorizedKeys = [...source.unauthorizedKeys];
  if (typeof source.employeeId === "string" && source.employeeId.length > 0 && source.employeeId.length <= 256) details.employeeId = source.employeeId;
  return Object.keys(details).length ? details : undefined;
}

export function mcpAssetErrorMessage(
  t: Translator,
  code: string,
  details?: MCPAssetErrorDetails,
  options?: { credentialMode?: "workspace" | "obo" | "bot" },
): string {
  const safeDetails = readMCPAssetErrorDetails(details);
  const workspaceMode = options?.credentialMode === "workspace";
  const fallbackDiscoveryKey = workspaceMode ? "mcp.tools.workspaceDiscoveryFailed" : "mcp.mcpAssetsApi.discoveryFailed";
  if (code === "marketplace.mcp.variable_key_conflict") return t("mcp.binding.variableKeyConflict");
  if (code === "marketplace.mcp.upstream_unavailable") return t(fallbackDiscoveryKey);
  if (code === "marketplace.mcp.configuration_unavailable") return t("mcp.gateway.statusFailed");
  if (code === "marketplace.mcp.local_discovery_unsupported") return t("mcp.onboarding.localHelp");
  if (code === "marketplace.mcp.oauth_callback_unavailable") return t("mcp.gateway.httpsRequired");
  if (code === "marketplace.mcp.authorization_required") return t("mcp.gateway.authorizationRequired");
  if (code === "marketplace.mcp.unavailable") return t("mcp.gateway.unavailable");
  if (code === "marketplace.mcp.missing_parameters" || code === "environment_config.missing_keys") {
    if (workspaceMode) {
      if (safeDetails?.unauthorizedKeys?.length) {
        return t("mcp.tools.workspaceEmployeeUnauthorized", { keys: safeDetails.unauthorizedKeys.join(", ") });
      }
      return safeDetails?.missingKeys?.length
        ? t("mcp.tools.workspaceMissingKeys", { keys: safeDetails.missingKeys.join(", ") })
        : t("mcp.tools.workspaceMissingParameters");
    }
    return safeDetails?.missingKeys?.length ? t("mcp.tools.missingKeys", { keys: safeDetails.missingKeys.join(", ") }) : t("mcp.mcpAssetsApi.configureThisVersionSPersonalParametersInConnectionsAnd");
  }
  if (code === "marketplace.mcp.upstream_http_error") return safeDetails?.upstreamStatus ? upstreamHttpMessage(t, safeDetails.upstreamStatus) : t(fallbackDiscoveryKey);
  if (code === "marketplace.mcp.upstream_timeout") return t("mcp.tools.upstreamTimeout");
  if (code === "marketplace.mcp.upstream_dns_error") return t("mcp.tools.upstreamDnsError");
  if (code === "marketplace.mcp.upstream_tls_error") return t("mcp.tools.upstreamTlsError");
  if (code === "marketplace.mcp.upstream_connection_failed") return t("mcp.tools.upstreamConnectionFailed");
  if (code === "marketplace.mcp.upstream_protocol_error") {
    const message = safeDetails?.rpcCode !== undefined ? t("mcp.tools.upstreamProtocolErrorCode", { code: String(safeDetails.rpcCode) }) : t("mcp.tools.upstreamProtocolError");
    return safeDetails?.upstreamStatus ? `${upstreamHttpMessage(t, safeDetails.upstreamStatus)} ${message}` : message;
  }
  if (code === "marketplace.mcp.upstream_invalid_response") return t("mcp.tools.upstreamInvalidResponse");
  if (code === "marketplace.mcp.upstream_limit_exceeded") return t("mcp.tools.upstreamLimitExceeded");
  if (/^http\.\d{3}$/.test(code)) return t("mcp.tools.requestHttpStatus", { status: Number(code.slice(5)) });
  if (code === "marketplace.mcp.endpoint_rejected") return t("mcp.mcpAssetsApi.endpointRejected");
  if (code === "marketplace.mcp.discovery_failed") return t(fallbackDiscoveryKey);
  if (/forbidden|unauthorized/.test(code)) return t("mcp.mcpAssetsApi.youDoNotHavePermissionToMaintainThisMcp");
  if (/name.*exists/.test(code)) return t("mcp.mcpAssetsApi.thisMcpNameAlreadyExistsUseADifferentName");
  if (/version.*exists|revision|conflict|stale/.test(code)) return t("mcp.mcpAssetsApi.theMcpVersionOrDraftChangedRefreshAndTry");
  if (/invalid/.test(code)) return t("mcp.mcpAssetsApi.invalidDefinition");
  return t("mcp.mcpAssetsApi.mcpOperationFailedTryAgain");
}

function upstreamHttpMessage(t: Translator, status: number): string {
  if (status === 401) return t("mcp.tools.http401");
  if (status === 403) return t("mcp.tools.http403");
  if (status === 404) return t("mcp.tools.http404");
  if (status === 405) return t("mcp.tools.http405");
  if (status === 429) return t("mcp.tools.http429");
  return t("mcp.tools.upstreamHttpError", { status });
}

export function readMCPAssetContent(content: unknown): MCPAssetContent | undefined {
  if (!content || typeof content !== "object" || !("mcpServers" in content)) return undefined;
  if ("description" in content && typeof content.description !== "string") return undefined;
  const servers = content.mcpServers;
  if (!servers || typeof servers !== "object" || Array.isArray(servers) || Object.keys(servers).length !== 1) return undefined;
  for (const server of Object.values(servers)) {
    if (!server || typeof server !== "object" || (typeof server.url !== "string" && !(["openapi", "local_mcp"].includes(server.type) && server.url === undefined))) return undefined;
    if (server.headers && (typeof server.headers !== "object" || Array.isArray(server.headers) || Object.values(server.headers).some(value => typeof value !== "string"))) return undefined;
    if (server.query !== undefined && (!server.query || typeof server.query !== "object" || Array.isArray(server.query) || Object.values(server.query).some(value => typeof value !== "string"))) return undefined;
  }
  for (const server of Object.values(servers) as MCPConnection[]) {
    if (server.type && !["local_mcp", "remote_mcp", "openapi"].includes(server.type)) return undefined;
    if (server.parameterBindings !== undefined && !isMCPParameterBindings(server.parameterBindings)) return undefined;
    if (server.command !== undefined && typeof server.command !== "string") return undefined;
    if (server.args !== undefined && (!Array.isArray(server.args) || server.args.some(value => typeof value !== "string"))) return undefined;
    if (server.env !== undefined && (!server.env || typeof server.env !== "object" || Array.isArray(server.env) || Object.values(server.env).some(value => typeof value !== "string"))) return undefined;
    if (server.transport !== undefined && !["", "auto", "streamable-http", "sse"].includes(server.transport)) return undefined;
    if (server.type === "openapi" && server.transport) return undefined;
    if (server.auth && !["none", "header", "query", "oauth", "enterprise_connector"].includes(server.auth.type)) return undefined;
    if (server.auth?.type === "enterprise_connector" && ((server.type && server.type !== "remote_mcp") || server.auth.oauth !== undefined)) return undefined;
    if (server.allowedTools != null && (!Array.isArray(server.allowedTools) || server.allowedTools.some(value => typeof value !== "string"))) return undefined;
    if (server.document !== undefined && typeof server.document !== "string") return undefined;
    if (server.documentUrl !== undefined && typeof server.documentUrl !== "string") return undefined;
  }
  return content as MCPAssetContent;
}

export function mcpAssetVariables(content: MCPAssetContent): string[] {
  const values = Object.values(content.mcpServers).flatMap(server => [...Object.values(server.headers ?? {}), ...Object.values(server.query ?? {}), ...Object.values(server.env ?? {}), server.auth?.oauth?.clientId ?? "", server.auth?.oauth?.clientSecret ?? ""]);
  return [...new Set(values.flatMap(value => [...value.matchAll(/\{\{artifact\.([A-Z][A-Z0-9_]{0,127})\}\}/g)].map(match => match[1])))].sort();
}

/** 结构化引用使用环境变量字典，固定值不按字符串外观提取依赖。 */
export function mcpAssetEnvironmentVariables(content: MCPAssetContent): string[] {
  return [...new Set(Object.values(content.mcpServers).flatMap(server => mcpEnvironmentKeys(server.parameterBindings)))].sort();
}

export interface MCPBindingInput {
  assetId: string;
  version: string;
  workspaceId: string;
  environmentId: string;
  credentialMode?: "workspace" | "obo" | "bot";
  employeeId?: string;
}
export interface MCPConnectionStatus { connectionId: string; authStatus: string; callbackUrl?: string; personalSecretConfigured?: boolean }
export function getMCPConnectionStatus(t: Translator, input: MCPBindingInput, requestId: string) { return command<MCPConnectionStatus>(t, "mcp-connection-status", input, requestId); }
export function beginMCPOAuth(t: Translator, input: MCPBindingInput & { returnTo: string }, requestId: string) { return command<{ url: string }>(t, "mcp-oauth-begin", input, requestId); }
export function revokeMCPOAuth(t: Translator, input: MCPBindingInput, requestId: string) { return command<{ revoked: boolean }>(t, "mcp-oauth-revoke", input, requestId); }

interface MCPToolExecution { type: string; method?: string; path?: string; baseURL?: string; toolName?: string }
export interface MCPToolDefinition { execution?: MCPToolExecution; name: string; title?: string; description?: string; inputSchema: Record<string, unknown>; outputSchema?: Record<string, unknown>; annotations?: Record<string, unknown> }
export function discoverMCPTools(
  t: Translator,
  input: { assetId: string; version: string; workspaceId: string; environmentId: string; credentialMode?: "workspace" | "obo" | "bot"; employeeId?: string },
  idempotencyKey: string,
) {
  return command<{ tools: MCPToolDefinition[]; version: string; connectionId?: string; authStatus?: string }>(t, "mcp-discover", input, idempotencyKey);
}

export interface MCPToolPreview { tools: MCPToolDefinition[]; source?: MCPConnection }
export function previewMCPTools(t: Translator, input: { workspaceId: string; source: MCPConnection }, id: string) {
  return command<MCPToolPreview>(t, "mcp-preview", input, id);
}
export interface MCPToolCatalog { connectionId: string; authStatus: string; tools: MCPToolDefinition[]; allowedTools: string[] | null }
export function getMCPToolCatalog(t: Translator, input: MCPBindingInput, id: string) { return command<MCPToolCatalog>(t, "mcp-tool-catalog", input, id); }
export function saveMCPToolPolicy(t: Translator, input: MCPBindingInput & { allowedTools: string[] }, id: string) {
  return command<{ connectionId: string; authStatus: string; allowedTools: string[] | null }>(t, "mcp-tool-policy-save", input, id);
}

export type MCPToolExecutionPolicy = "allow" | "ask" | "deny";
export type MCPAssetDefaultPolicy = "" | MCPToolExecutionPolicy;

export interface MCPAssetPolicy {
  assetId: string;
  builtin: boolean;
  enabled: boolean;
  defaultPolicy: MCPAssetDefaultPolicy;
  toolPolicies: Record<string, MCPToolExecutionPolicy>;
  revision: number;
  updatedBy?: string;
  updatedAt?: string;
}

export interface SaveMCPAssetPolicyInput {
  assetId: string;
  enabled: boolean;
  defaultPolicy: MCPAssetDefaultPolicy;
  toolPolicies: Record<string, MCPToolExecutionPolicy>;
  expectedRevision: number;
}

export async function getMCPAssetPolicy(assetId: string): Promise<MCPAssetPolicy> {
  const result = await httpClient<{ data: MCPAssetPolicy }>(
    `/api/v1/marketplace/mcp-asset-policy-get?assetId=${encodeURIComponent(assetId)}`,
    { method: "GET" },
  );
  return result.data;
}

export async function saveMCPAssetPolicy(input: SaveMCPAssetPolicyInput): Promise<MCPAssetPolicy> {
  const result = await httpClient<{ data: MCPAssetPolicy }>("/api/v1/marketplace/mcp-asset-policy-save", {
    method: "POST",
    headers: { "Content-Type": "application/json", "Idempotency-Key": createRequestId() },
    body: JSON.stringify(input),
  });
  return result.data;
}
