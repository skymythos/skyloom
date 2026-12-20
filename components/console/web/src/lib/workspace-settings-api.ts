import { requestHTTP, getWorkspaceLLMCredentials, setWorkspaceLLMCredential, deleteWorkspaceLLMCredential } from "./http-api";
import type { AuthIdentity } from "./types";

export type WorkspaceMetadata = { id: string; name: string; description?: string; revision: number; status: string; public?: boolean };
export type WorkspaceDefault = { workspaceId: string; modelKey: string; revision: number };
export type CredentialKind = "llm" | "git";
export type WorkspaceCredential = { workspaceId: string; gatewayId?: string; connectorId?: string; configured: boolean; needsReauthorization?: boolean; revision: number };

export function canManageWorkspaceSettings(identity: AuthIdentity | undefined, workspaceId: string): boolean {
  const platformAdmin = identity?.platformRole ? identity.platformRole === "admin" : Boolean(identity?.isSystemAdmin || identity?.isAdmin);
  return Boolean(workspaceId && (platformAdmin || identity?.workspaceMemberships?.some(item => item.workspaceId === workspaceId && item.role === "workspace_admin")));
}

export function getWorkspaceSettings(workspaceId: string) {
  return requestHTTP<WorkspaceMetadata>("workspace.get", { workspaceId });
}

export function updateWorkspaceSettings(input: { workspaceId: string; name: string; description: string; expectedRevision: number }) {
  return requestHTTP<WorkspaceMetadata>("workspace.update", input);
}

export function getWorkspaceModelDefault(workspaceId: string) {
  return requestHTTP<WorkspaceDefault>("workspace.modelDefault.get", { workspaceId });
}

export function selectWorkspaceModelDefault(input: { workspaceId: string; modelKey: string; expectedRevision: number }) {
  return requestHTTP<WorkspaceDefault>("workspace.modelDefault.select", input);
}

export function getWorkspaceCredentials(kind: CredentialKind, workspaceId: string): Promise<WorkspaceCredential[]> {
  if (kind === "llm") return getWorkspaceLLMCredentials(workspaceId);
  return requestHTTP<WorkspaceCredential[]>("workspace.gitCredential.status", { workspaceId });
}

export function setWorkspaceCredential(kind: CredentialKind, workspaceId: string, serviceId: string, secret: string, expectedRevision: number): Promise<WorkspaceCredential> {
  if (kind === "llm") return setWorkspaceLLMCredential({ workspaceId, gatewayId: serviceId, apiKey: secret, expectedRevision });
  return requestHTTP<WorkspaceCredential>("workspace.gitCredential.set", { workspaceId, connectorId: serviceId, token: secret, expectedRevision });
}

export function deleteWorkspaceCredential(kind: CredentialKind, workspaceId: string, serviceId: string, expectedRevision: number): Promise<WorkspaceCredential> {
  if (kind === "llm") return deleteWorkspaceLLMCredential({ workspaceId, gatewayId: serviceId, expectedRevision });
  return requestHTTP<WorkspaceCredential>("workspace.gitCredential.delete", { workspaceId, connectorId: serviceId, expectedRevision });
}
