import type { WorkspaceDirectoryMember } from "../api/generated/models";
import { HTTPClientError } from "./http-api";
import { createRequestId } from "./request-id";
import type { AssignedRoleSummary } from "./types";
export type WorkspaceRole = "workspace_admin" | "workspace_member" | "workspace_viewer";

export interface WorkspaceMember {
  userId: string;
  email: string;
  displayName: string;
  status: "active" | "suspended" | "deactivated";
  role: WorkspaceRole;
  roleIds?: string[];
  roles?: AssignedRoleSummary[];
  joinedAt: string;
  /** "service" marks an Agent Cowork identity; absent on older payloads. */
  kind?: "human" | "service";
}

export interface WorkspaceInvitation {
  id: string;
  workspaceId: string;
  email: string;
  role: WorkspaceRole;
  roleIds?: string[];
  roles?: AssignedRoleSummary[];
  createdAt: string;
  expiresAt: string;
}

export interface WorkspaceAccess {
  members: WorkspaceMember[];
  invitations: WorkspaceInvitation[];
}

interface Envelope<T> {
  code: string;
  info: string;
  data: T;
}

async function query<T>(path: string, params: Record<string, string>): Promise<T> {
  const response = await fetch(`${path}?${new URLSearchParams(params)}`, { headers: { Accept: "application/json" } });
  return unwrap<T>(response);
}

async function command<T>(path: string, body: Record<string, unknown>): Promise<T> {
  const response = await fetch(path, {
    method: "POST",
    headers: { Accept: "application/json", "Content-Type": "application/json", "Idempotency-Key": createRequestId() },
    body: JSON.stringify(body),
  });
  return unwrap<T>(response);
}

async function unwrap<T>(response: Response): Promise<T> {
  const envelope = await response.json() as Envelope<T>;
  if (!response.ok || envelope.code !== "ok") throw new HTTPClientError(response.status, envelope.code, envelope.info || `Request failed with HTTP ${response.status}`);
  return envelope.data;
}

export function getWorkspaceAccess(workspaceId: string): Promise<WorkspaceAccess> {
  return query("/api/v1/workspace-access/get", { workspaceId });
}

export function inviteWorkspaceMember(workspaceId: string, email: string, role: WorkspaceRole, roleIds?: string[]) {
  return command<{ invitation: WorkspaceInvitation; token: string }>("/api/v1/workspace-access/invite", { workspaceId, email, role, ...(roleIds && roleIds.length ? { roleIds } : {}) });
}

export interface CreatedWorkspaceAccount {
  member: WorkspaceMember;
  initialPassword: string;
}

export function createWorkspaceAccount(workspaceId: string, email: string, displayName: string, role: WorkspaceRole) {
  return command<CreatedWorkspaceAccount>("/api/v1/workspace-access/member-create", { workspaceId, email, displayName, role });
}

export interface WorkspaceCandidate {
  userId: string;
  email: string;
  displayName: string;
  status: WorkspaceMember["status"];
  kind?: WorkspaceMember["kind"];
}

/** Workspace 管理员可读取的人类账号候选，不包含平台角色与其他归属。 */
export function listWorkspaceCandidates(workspaceId: string): Promise<WorkspaceCandidate[]> {
  return query("/api/v1/workspace-access/candidates", { workspaceId });
}

/** 工作区任一成员可读取的启用成员名录，不包含邮箱、角色和邀请。没有成员时服务端可能返回 null。 */
export function listWorkspaceMemberDirectory(workspaceId: string): Promise<WorkspaceDirectoryMember[] | null> {
  return query("/api/v1/workspace-access/member-directory", { workspaceId });
}

export function addExistingWorkspaceMember(workspaceId: string, userId: string, role: WorkspaceRole, roleIds?: string[]): Promise<WorkspaceMember> {
  return command<WorkspaceMember>("/api/v1/workspace-access/member-add", { workspaceId, userId, role, ...(roleIds && roleIds.length ? { roleIds } : {}) });
}

export interface CreatedPlatformAccount {
  user: { userId: string; email: string; displayName: string; status: WorkspaceMember["status"]; platformRole: "admin" | "operations" | "member"; workspaceMemberships: [] };
}

export function createPlatformAccount(email: string, displayName: string, platformRole: CreatedPlatformAccount["user"]["platformRole"], initialPassword: string): Promise<CreatedPlatformAccount> {
  return command<CreatedPlatformAccount>("/api/v1/team/create-account", { email, displayName, platformRole, initialPassword });
}

export function updateWorkspaceMember(workspaceId: string, userId: string, role: WorkspaceRole) {
  return command<{ updated: boolean }>("/api/v1/workspace-access/member-update", { workspaceId, userId, role });
}

export function removeWorkspaceMember(workspaceId: string, userId: string) {
  return command<{ deleted: boolean }>("/api/v1/workspace-access/member-remove", { workspaceId, userId });
}

export function revokeWorkspaceInvitation(workspaceId: string, invitationId: string) {
  return command<{ revoked: boolean }>("/api/v1/workspace-access/invitation-revoke", { workspaceId, invitationId });
}

export function previewWorkspaceInvitation(token: string) {
  return authRequest<{ workspaceId: string; email: string; role: WorkspaceRole; expiresAt: string }>(`/auth/invitations/${encodeURIComponent(token)}`);
}

export function acceptWorkspaceInvitation(token: string, displayName: string, password: string) {
  return authRequest<{ workspaceId: string }>(`/auth/invitations/${encodeURIComponent(token)}/accept`, { method: "POST", body: JSON.stringify({ displayName, password }) });
}

async function authRequest<T>(url: string, init?: RequestInit): Promise<T> {
  const response = await fetch(url, { ...init, headers: { "Content-Type": "application/json", ...init?.headers } });
  if (!response.ok) {
    const message = (await response.text()).trim();
    throw new HTTPClientError(response.status, "auth.request_failed", message || `Request failed with HTTP ${response.status}`);
  }
  return response.json() as Promise<T>;
}
