import { useMemo } from "react";
import { useCurrentIdentity } from "./auth-api";
import type { AuthIdentity } from "./types";

export interface AssignedRoleSummary {
  id: string;
  slug: string;
  displayName: string;
  isSystem: boolean;
}

export type PermissionKey =
  | "platform.users:read"
  | "platform.users:manage"
  | "platform.roles:read"
  | "platform.roles:manage"
  | "platform.workspaces:read"
  | "platform.workspaces:manage"
  | "platform.ai_gateway:manage"
  | "platform.im_connectors:manage"
  | "platform.git_providers:manage"
  | "platform.sandbox_infra:manage"
  | "platform.capabilities:manage"
  | "platform.security_vault:manage"
  | "workspace.settings:read"
  | "workspace.settings:manage"
  | "workspace.members:read"
  | "workspace.members:manage"
  | "workspace.roles:read"
  | "workspace.roles:manage"
  | "workspace.billing_cost:read"
  | "chat.session:use"
  | "groupchat.session:read"
  | "groupchat.session:participate"
  | "groupchat.session:manage"
  | "workflow.task:read"
  | "workflow.task:create"
  | "workflow.task:execute"
  | "workflow.task:delete_own"
  | "workflow.task:delete_any"
  | "workflow.flow:read"
  | "workflow.flow:write"
  | "workflow.flow:delete_own"
  | "workflow.flow:delete_any"
  | "agent.employee:read"
  | "agent.employee:write"
  | "agent.employee:delete_own"
  | "agent.employee:delete_any"
  | "agent.employee_training:manage"
  | "agent.managed:read"
  | "agent.managed:write"
  | "agent.managed:delete_own"
  | "agent.managed:delete_any"
  | "agent.managed_group_binding:manage"
  | "automation.schedule:read"
  | "automation.schedule:write"
  | "automation.schedule:execute"
  | "automation.schedule:delete_own"
  | "automation.schedule:delete_any"
  | "knowledge.base:read"
  | "knowledge.base:write"
  | "knowledge.base:delete_own"
  | "knowledge.base:delete_any"
  | "knowledge.sync:read"
  | "knowledge.sync:manage"
  | "knowledge.quality:read"
  | "knowledge.quality:manage"
  | "connector.capability:read"
  | "connector.capability:write"
  | "connector.capability:delete_own"
  | "connector.capability:delete_any"
  | "environment.profile:read"
  | "environment.profile:write"
  | "environment.profile:delete_own"
  | "environment.profile:delete_any"
  | "environment.cloud_pc:use"
  | "environment.cloud_pc:manage_any"
  | "openapi.key:manage_own"
  | "openapi.key:manage_any"
  | "observability.metrics:read"
  | "observability.trace:read"
  | "observability.content:read_own"
  | "observability.content:read_any";

const ALL_PLATFORM_PERMISSIONS: readonly PermissionKey[] = [
  "platform.users:read",
  "platform.users:manage",
  "platform.roles:read",
  "platform.roles:manage",
  "platform.workspaces:read",
  "platform.workspaces:manage",
  "platform.ai_gateway:manage",
  "platform.im_connectors:manage",
  "platform.git_providers:manage",
  "platform.sandbox_infra:manage",
  "platform.capabilities:manage",
  "platform.security_vault:manage",
];

const OPS_PLATFORM_PERMISSIONS: readonly PermissionKey[] = [
  "platform.users:read",
  "platform.workspaces:read",
  "platform.workspaces:manage",
  "platform.ai_gateway:manage",
  "platform.im_connectors:manage",
  "platform.git_providers:manage",
  "platform.sandbox_infra:manage",
];

const ALL_WORKSPACE_ADMIN_PERMISSIONS: readonly PermissionKey[] = [
  "workspace.settings:read",
  "workspace.settings:manage",
  "workspace.members:read",
  "workspace.members:manage",
  "workspace.roles:read",
  "workspace.roles:manage",
  "workspace.billing_cost:read",
  "chat.session:use",
  "groupchat.session:read",
  "groupchat.session:participate",
  "groupchat.session:manage",
  "workflow.task:read",
  "workflow.task:create",
  "workflow.task:execute",
  "workflow.task:delete_own",
  "workflow.task:delete_any",
  "workflow.flow:read",
  "workflow.flow:write",
  "workflow.flow:delete_own",
  "workflow.flow:delete_any",
  "agent.employee:read",
  "agent.employee:write",
  "agent.employee:delete_own",
  "agent.employee:delete_any",
  "agent.employee_training:manage",
  "agent.managed:read",
  "agent.managed:write",
  "agent.managed:delete_own",
  "agent.managed:delete_any",
  "agent.managed_group_binding:manage",
  "automation.schedule:read",
  "automation.schedule:write",
  "automation.schedule:execute",
  "automation.schedule:delete_own",
  "automation.schedule:delete_any",
  "knowledge.base:read",
  "knowledge.base:write",
  "knowledge.base:delete_own",
  "knowledge.base:delete_any",
  "knowledge.sync:read",
  "knowledge.sync:manage",
  "knowledge.quality:read",
  "knowledge.quality:manage",
  "connector.capability:read",
  "connector.capability:write",
  "connector.capability:delete_own",
  "connector.capability:delete_any",
  "environment.profile:read",
  "environment.profile:write",
  "environment.profile:delete_own",
  "environment.profile:delete_any",
  "environment.cloud_pc:use",
  "environment.cloud_pc:manage_any",
  "openapi.key:manage_own",
  "openapi.key:manage_any",
  "observability.metrics:read",
  "observability.trace:read",
  "observability.content:read_own",
  "observability.content:read_any",
];

const WORKSPACE_MEMBER_PERMISSIONS: readonly PermissionKey[] = [
  "chat.session:use",
  "groupchat.session:read",
  "groupchat.session:participate",
  "workflow.task:read",
  "workflow.task:create",
  "workflow.task:execute",
  "workflow.task:delete_own",
  "workflow.flow:read",
  "workflow.flow:write",
  "workflow.flow:delete_own",
  "agent.employee:read",
  "agent.employee:write",
  "agent.employee:delete_own",
  "agent.managed:read",
  "agent.managed:write",
  "agent.managed:delete_own",
  "automation.schedule:read",
  "automation.schedule:write",
  "automation.schedule:execute",
  "automation.schedule:delete_own",
  "knowledge.base:read",
  "knowledge.base:write",
  "knowledge.base:delete_own",
  "knowledge.sync:read",
  "knowledge.quality:read",
  "connector.capability:read",
  "connector.capability:write",
  "connector.capability:delete_own",
  "environment.profile:read",
  "environment.profile:write",
  "environment.profile:delete_own",
  "environment.cloud_pc:use",
  "openapi.key:manage_own",
  "observability.metrics:read",
  "observability.trace:read",
  "observability.content:read_own",
];

const WORKSPACE_VIEWER_PERMISSIONS: readonly PermissionKey[] = [
  "groupchat.session:read",
  "workflow.task:read",
  "workflow.flow:read",
  "agent.employee:read",
  "agent.managed:read",
  "automation.schedule:read",
  "knowledge.base:read",
  "connector.capability:read",
  "environment.profile:read",
  "observability.metrics:read",
];

function fallbackPlatformPermissions(identity: AuthIdentity): Set<string> {
  if (identity.platformRole === "admin" || (!identity.platformRole && (identity.isSystemAdmin || identity.isAdmin))) {
    return new Set(ALL_PLATFORM_PERMISSIONS);
  }
  if (identity.platformRole === "operations") {
    return new Set(OPS_PLATFORM_PERMISSIONS);
  }
  return new Set();
}

function fallbackGlobalWorkspacePermissions(identity: AuthIdentity): Set<string> {
  if (identity.platformRole === "admin" || (!identity.platformRole && (identity.isSystemAdmin || identity.isAdmin))) {
    return new Set(ALL_WORKSPACE_ADMIN_PERMISSIONS);
  }
  return new Set();
}

function fallbackWorkspacePermissions(role: "workspace_admin" | "workspace_member" | "workspace_viewer"): readonly PermissionKey[] {
  if (role === "workspace_admin") return ALL_WORKSPACE_ADMIN_PERMISSIONS;
  if (role === "workspace_viewer") return WORKSPACE_VIEWER_PERMISSIONS;
  return WORKSPACE_MEMBER_PERMISSIONS;
}

export function resolvePlatformPermissionSet(identity: AuthIdentity | undefined): Set<string> {
  if (!identity) return new Set();
  if (identity.status && identity.status !== "active") return new Set();
  if (Array.isArray(identity.platformPermissions)) {
    return new Set(identity.platformPermissions);
  }
  return fallbackPlatformPermissions(identity);
}

export function resolveWorkspacePermissionSet(identity: AuthIdentity | undefined, workspaceId: string | undefined): Set<string> {
  if (!identity || !workspaceId) return new Set();
  if (identity.status && identity.status !== "active") return new Set();
  const out = Array.isArray(identity.globalWorkspacePermissions)
    ? new Set(identity.globalWorkspacePermissions)
    : fallbackGlobalWorkspacePermissions(identity);
  const membership = identity.workspaceMemberships?.find((item) => item.workspaceId === workspaceId);
  if (membership) {
    const perms = Array.isArray(membership.permissions)
      ? membership.permissions
      : fallbackWorkspacePermissions(membership.role);
    for (const perm of perms) out.add(perm);
  }
  return out;
}

export function hasPlatformPermission(identity: AuthIdentity | undefined, perm: PermissionKey): boolean {
  return resolvePlatformPermissionSet(identity).has(perm);
}

export function hasAnyPlatformPermission(identity: AuthIdentity | undefined, perms: readonly PermissionKey[]): boolean {
  const set = resolvePlatformPermissionSet(identity);
  return perms.some((perm) => set.has(perm));
}

export function hasWorkspacePermission(identity: AuthIdentity | undefined, workspaceId: string | undefined, perm: PermissionKey): boolean {
  return resolveWorkspacePermissionSet(identity, workspaceId).has(perm);
}

export function hasAnyWorkspacePermission(identity: AuthIdentity | undefined, workspaceId: string | undefined, perms: readonly PermissionKey[]): boolean {
  const set = resolveWorkspacePermissionSet(identity, workspaceId);
  return perms.some((perm) => set.has(perm));
}

export function canDeleteByOwnership(
  identity: AuthIdentity | undefined,
  workspaceId: string | undefined,
  deleteAnyPerm: PermissionKey,
  deleteOwnPerm: PermissionKey,
  ownerUserId: string | undefined,
): { allowed: boolean; reasonKey?: "rbac.denied.deleteOwnOnly" | "rbac.denied.noDeletePermission" } {
  if (!identity) return { allowed: false, reasonKey: "rbac.denied.noDeletePermission" };
  const perms = resolveWorkspacePermissionSet(identity, workspaceId);
  if (perms.has(deleteAnyPerm)) return { allowed: true };
  if (perms.has(deleteOwnPerm)) {
    if (Boolean(ownerUserId) && ownerUserId === identity.userId) {
      return { allowed: true };
    }
    return { allowed: false, reasonKey: "rbac.denied.deleteOwnOnly" };
  }
  return { allowed: false, reasonKey: "rbac.denied.noDeletePermission" };
}

export function usePermissions(workspaceId?: string) {
  const identity = useCurrentIdentity();
  return useMemo(() => {
    const platformSet = resolvePlatformPermissionSet(identity.data);
    const workspaceSet = resolveWorkspacePermissionSet(identity.data, workspaceId);
    return {
      identity: identity.data,
      isLoading: identity.isLoading,
      platformPermissions: platformSet,
      workspacePermissions: workspaceSet,
      canPlatform: (perm: PermissionKey) => platformSet.has(perm),
      canAnyPlatform: (perms: readonly PermissionKey[]) => perms.some((perm) => platformSet.has(perm)),
      canWorkspace: (perm: PermissionKey) => workspaceSet.has(perm),
      canAnyWorkspace: (perms: readonly PermissionKey[]) => perms.some((perm) => workspaceSet.has(perm)),
      canDelete: (deleteAnyPerm: PermissionKey, deleteOwnPerm: PermissionKey, ownerUserId: string | undefined) =>
        canDeleteByOwnership(identity.data, workspaceId, deleteAnyPerm, deleteOwnPerm, ownerUserId),
    };
  }, [identity.data, identity.isLoading, workspaceId]);
}
