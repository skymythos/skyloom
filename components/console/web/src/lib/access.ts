import { canDeleteByOwnership, hasPlatformPermission, hasWorkspacePermission, resolveWorkspacePermissionSet } from "./permissions";
import type { AuthIdentity } from "./types";

export function isPlatformAdmin(identity: AuthIdentity | undefined) {
  if (!identity) return false;
  return hasPlatformPermission(identity, "platform.users:manage");
}

export function canManageWorkspaceResource(identity: AuthIdentity | undefined, workspaceId: string | undefined) {
  if (!identity || !workspaceId) return false;
  const perms = resolveWorkspacePermissionSet(identity, workspaceId);
  return perms.has("workflow.task:create") || perms.has("agent.employee:write") || perms.has("knowledge.base:write") || perms.has("connector.capability:write");
}

export function canMaintainWorkspaceResource(identity: AuthIdentity | undefined, workspaceId: string | undefined, _authorUserId?: string) {
  return canManageWorkspaceResource(identity, workspaceId);
}

export function canDeleteWorkspaceResource(identity: AuthIdentity | undefined, workspaceId: string | undefined, authorUserId: string | undefined) {
  return canDeleteByOwnership(identity, workspaceId, "workflow.task:delete_any", "workflow.task:delete_own", authorUserId).allowed;
}

export function canManageAutomationEnvironment(identity: AuthIdentity | undefined, workspaceId: string, environment?: { scope?: "workspace" | "platform" | "personal"; workspaceId?: string; ownerUserId?: string }) {
  if (environment?.scope === "personal") return Boolean(identity && environment.ownerUserId === identity.userId);
  if (environment?.scope === "platform") {
    return hasPlatformPermission(identity, "platform.sandbox_infra:manage");
  }
  const target = environment?.workspaceId ?? workspaceId;
  if (!identity || !target) return false;
  return Boolean(
    identity.workspaceMemberships?.some((membership) => membership.workspaceId === target
      && (membership.role === "workspace_admin" || membership.role === "workspace_member"))
    && hasWorkspacePermission(identity, target, "environment.profile:write"),
  );
}

export function canDeleteCapability(identity: AuthIdentity | undefined, resource: { scope?: string; workspaceId?: string; ownerUserId?: string }) {
  return canDeleteByOwnership(identity, resource.workspaceId, "connector.capability:delete_any", "connector.capability:delete_own", resource.ownerUserId).allowed;
}

export function canMaintainCapability(identity: AuthIdentity | undefined, resource: { scope?: string; workspaceId?: string; ownerUserId?: string }) {
  if (!identity) return false;
  if (!resource.workspaceId) return hasPlatformPermission(identity, "platform.capabilities:manage");
  return hasWorkspacePermission(identity, resource.workspaceId, "connector.capability:write");
}

export function canManageAgentRoleTags(identity: AuthIdentity | undefined, workspaceId: string | undefined) {
  if (!identity) return false;
  if (hasPlatformPermission(identity, "platform.capabilities:manage")) return true;
  if (!workspaceId) return false;
  return hasWorkspacePermission(identity, workspaceId, "workspace.members:manage");
}
