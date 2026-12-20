import { createRequestId } from "./request-id";
import type { NotificationConnection, NotificationConnectionOption, NotificationConnectionSaveRequest, NotificationOAuthOption } from "../api/generated/models";
import { requestHTTP } from "./http-api";

export type ConnectionScope = NotificationConnection["scope"];
export const connectionKeys = { root: ["notification-connections"] as const, usable: (workspaceId: string) => ["notification-connections", "usable", workspaceId] as const };
export const listNotificationConnections = (scope: ConnectionScope, workspaceId: string) => requestHTTP<NotificationConnection[]>("notificationConnection.list", { scope, ...(scope === "workspace" && { workspaceId }) });
export const listNotificationOAuthOptions = (workspaceId: string) => requestHTTP<NotificationOAuthOption[]>("notificationConnection.oauthOptions", { workspaceId });
export const usableNotificationConnections = (workspaceId: string) => requestHTTP<NotificationConnectionOption[]>("notificationConnection.usable", { workspaceId });

/** 管理字段显式挑选；省略空的换密钥输入以保留现有密钥。 */
export function connectionSaveRequest(value: NotificationConnection, secret: string): Omit<NotificationConnectionSaveRequest, "connection"> & { connection: Omit<NotificationConnection, "secretConfigured" | "urlConfigured" | "oauthConnectorRevision" | "createdBy" | "createdAt" | "updatedBy" | "updatedAt"> } {
  const { id, name, scope, workspaceId, allowedWorkspaces, allWorkspaces, url, authType, headerName, username, responseType, oauthConnectorId, messageFormat, messageTemplate, receiverId, allowedFields, enabled, revision } = value;
  return { connection: { id, name: name.trim(), scope, workspaceId, allowedWorkspaces, allWorkspaces, url: url.trim(), authType, headerName, username, responseType, oauthConnectorId, messageFormat, messageTemplate, receiverId, allowedFields, enabled, revision }, expectedRevision: revision, ...(secret && authType !== "none" && authType !== "oauth2" && { secret }) };
}

export const saveNotificationConnection = (value: NotificationConnection, secret: string) => requestHTTP<NotificationConnection>("notificationConnection.save", { ...connectionSaveRequest(value, secret) });

export function emptyConnection(scope: ConnectionScope, workspaceId: string): NotificationConnection {
  return { id: createRequestId(), name: "", scope, ...(scope === "workspace" && { workspaceId }), allowedWorkspaces: [], allWorkspaces: false, url: "", urlConfigured: false, authType: "hmac", responseType: "http", messageFormat: "event", oauthConnectorRevision: 0, allowedFields: ["runId", "status", "conclusion"], enabled: true, revision: 0, secretConfigured: false };
}

export function validConnection(value: NotificationConnection, secret: string): boolean {
  const grants = value.scope === "workspace" || value.allWorkspaces || value.allowedWorkspaces.length > 0;
  return grants && !!value.name.trim() && value.name.length <= 200
    && (value.url ? validConnectionTarget(value.url) : value.urlConfigured) && validExportFields(value.allowedFields)
    && (value.messageTemplate?.length ?? 0) <= 4096
    && (!value.messageFormat.endsWith("_api") || !!value.receiverId?.trim()) && validAuthentication(value, secret);
}

function validConnectionTarget(value: string): boolean {
  try {
    const url = new URL(value);
    return (url.protocol === "http:" || url.protocol === "https:") && !url.username && !url.password && !url.hash && value.length <= 4096;
  } catch { return false; }
}

function validExportFields(fields: string[]): boolean {
  if (!fields.length || fields.length > 64 || new Set(fields).size !== fields.length) return false;
  return fields.every(field => field.length <= 200 && /^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*)*$/.test(field));
}

function validAuthentication(value: NotificationConnection, secret: string): boolean {
  if (value.authType === "none") return true;
  if (value.authType === "oauth2") return value.scope === "workspace" && !!value.oauthConnectorId;
  if (value.authType === "basic" && (!value.username || value.username.length > 200 || /[:\r\n\0]/.test(value.username))) return false;
  if (value.authType === "header" && (!value.headerName || value.headerName.length > 100 || !/^[!#$%&'*+.^_`|~A-Za-z0-9-]+$/.test(value.headerName)
    || /^(authorization|host|connection|content-length|content-type|transfer-encoding|trailer|upgrade|proxy-authorization|proxy-connection|cookie|set-cookie|te)$/i.test(value.headerName) || /^(x-cowork-|sec-)/i.test(value.headerName))) return false;
  if (!secret) return value.secretConfigured;
  const bytes = new TextEncoder().encode(secret).length;
  return bytes >= (value.authType === "hmac" ? 32 : 1) && bytes <= 16384 && !/[\r\n\0]/.test(secret)
    && (value.authType !== "bearer" || !/[ \t]/.test(secret));
}
