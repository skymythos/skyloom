import { requestHTTP } from "./http-api";
import type { OpenApiKey } from "../api/generated/models";
import type { OpenApiKeyAction } from "../api/generated/models";
import type { OpenApiKeyCreateRequest } from "../api/generated/models";
import type { OpenApiKeyCreated } from "../api/generated/models";
import type { OpenApiKeyDomain } from "../api/generated/models";
import type { OpenApiKeyEvent } from "../api/generated/models";
import type { OpenApiKeyGrant } from "../api/generated/models";
import type { OpenApiKeyGrantInput } from "../api/generated/models";
import type { OpenApiKeyHashScheme } from "../api/generated/models";
import type { OpenApiKeyRebindOwnerRequest } from "../api/generated/models";
import type { OpenApiKeyRenewRequest } from "../api/generated/models";
import type { OpenApiKeyResourceRef } from "../api/generated/models";
import type { OpenApiKeyResourceType } from "../api/generated/models";
import type { OpenApiKeyRevokeRequest } from "../api/generated/models";
import type { OpenApiKeyRotateRequest } from "../api/generated/models";
import type { OpenApiKeyScope } from "../api/generated/models";
import type { OpenApiKeyScopeCatalog } from "../api/generated/models";
import type { OpenApiKeyScopeCatalogItem } from "../api/generated/models";
import type { OpenApiKeyScopeOption } from "../api/generated/models";
import type { OpenApiKeyStatus } from "../api/generated/models";
import type { OpenApiKeyUpdateRequest } from "../api/generated/models";

export type {
  OpenApiKey,
  OpenApiKeyCreateRequest,
  OpenApiKeyCreated,
  OpenApiKeyDomain,
  OpenApiKeyEvent,
  OpenApiKeyGrant,
  OpenApiKeyGrantInput,
  OpenApiKeyRebindOwnerRequest,
  OpenApiKeyRenewRequest,
  OpenApiKeyResourceType,
  OpenApiKeyRevokeRequest,
  OpenApiKeyRotateRequest,
  OpenApiKeyScope,
  OpenApiKeyScopeCatalog,
  OpenApiKeyScopeCatalogItem,
  OpenApiKeyScopeOption,
  OpenApiKeyStatus,
  OpenApiKeyUpdateRequest,
};

export const openApiKeysQueryKeys = {
  all: (workspaceId: string) => ["openapi-keys", workspaceId] as const,
  catalog: (workspaceId: string) => ["openapi-keys", workspaceId, "catalog"] as const,
  list: (workspaceId: string, filters?: { domain?: string; resourceType?: string; resourceId?: string; status?: string; query?: string }) =>
    ["openapi-keys", workspaceId, "list", filters ?? {}] as const,
  detail: (workspaceId: string, keyId: string) => ["openapi-keys", workspaceId, "detail", keyId] as const,
  events: (workspaceId: string, keyId: string) => ["openapi-keys", workspaceId, "events", keyId] as const,
};

export const getOpenApiKeyScopeCatalog = (workspaceId: string) =>
  requestHTTP<OpenApiKeyScopeCatalog>("openApiKey.scopeCatalog", { workspaceId });

export const listOpenApiKeys = (params: {
  workspaceId: string;
  domain?: OpenApiKeyDomain | "";
  resourceType?: OpenApiKeyResourceType | "";
  resourceId?: string;
  status?: OpenApiKeyStatus | "";
  query?: string;
}) => requestHTTP<OpenApiKey[]>("openApiKey.list", params);

export const getOpenApiKey = (workspaceId: string, keyId: string) =>
  requestHTTP<OpenApiKey>("openApiKey.get", { workspaceId, keyId });

export const listOpenApiKeyEvents = (workspaceId: string, keyId: string, limit = 50) =>
  requestHTTP<OpenApiKeyEvent[]>("openApiKey.events", { workspaceId, keyId, limit });

const toParams = (input: object): Record<string, unknown> => ({ ...input });

export const createOpenApiKey = (input: OpenApiKeyCreateRequest) =>
  requestHTTP<OpenApiKeyCreated>("openApiKey.create", toParams(input));

export const updateOpenApiKey = (input: OpenApiKeyUpdateRequest) =>
  requestHTTP<OpenApiKey>("openApiKey.update", toParams(input));

export const renewOpenApiKey = (input: OpenApiKeyRenewRequest) =>
  requestHTTP<OpenApiKey>("openApiKey.renew", toParams(input));

export const rotateOpenApiKey = (input: OpenApiKeyRotateRequest) =>
  requestHTTP<OpenApiKeyCreated>("openApiKey.rotate", toParams(input));

export const revokeOpenApiKey = (input: OpenApiKeyRevokeRequest) =>
  requestHTTP<OpenApiKey>("openApiKey.revoke", toParams(input));

export const rebindOpenApiKeyOwner = (input: OpenApiKeyRebindOwnerRequest) =>
  requestHTTP<OpenApiKey>("openApiKey.rebindOwner", toParams(input));

export function openApiKeysHref(workspaceId: string) {
  return `/w/${encodeURIComponent(workspaceId)}/openapi-keys`;
}

export function openApiKeyDetailHref(workspaceId: string, keyId: string) {
  return `${openApiKeysHref(workspaceId)}/${encodeURIComponent(keyId)}`;
}

export function openApiKeyEditHref(workspaceId: string, keyId: string) {
  return `${openApiKeyDetailHref(workspaceId, keyId)}/edit`;
}

export function openApiKeyCreateHref(
  workspaceId: string,
  prefill?: { scope?: OpenApiKeyScope; resourceType?: OpenApiKeyResourceType; resourceId?: string },
) {
  const base = `${openApiKeysHref(workspaceId)}/new`;
  if (!prefill) return base;
  const search = new URLSearchParams();
  if (prefill.scope) search.set("scope", prefill.scope);
  if (prefill.resourceType) search.set("resourceType", prefill.resourceType);
  if (prefill.resourceId) search.set("resourceId", prefill.resourceId);
  const query = search.toString();
  return query ? `${base}?${query}` : base;
}

/** 筛选当前工作区内对目标资源具有至少一项指定 Scope 访问权限的未吊销密钥。 */
export function filterKeysForResource(
  keys: readonly OpenApiKey[],
  scopes: readonly OpenApiKeyScope[],
  resourceId: string,
): OpenApiKey[] {
  if (!resourceId) return [];
  return keys.filter((key) =>
    key.status !== "revoked"
    && key.grants.some(
      (grant) =>
        scopes.includes(grant.scope)
        && (grant.resourceType === "workspace" || (grant.resourceIds ?? []).includes(resourceId)),
    ),
  );
}
