import type { AuthIdentity } from "./types";

/** 平台 Admin 可操作任意工作区；Operations 与旧系统管理员标记保持既有平台边界。 */
export function isPlatformAdmin(identity: AuthIdentity | undefined) {
  if (!identity) return false;
  return identity.platformRole ? identity.platformRole === "admin" : Boolean(identity.isSystemAdmin || identity.isAdmin);
}

/** 创建普通资源要求可写工作区：Member 与 Workspace Admin 均可，平台 Admin 不受工作区限制。 */
export function canManageWorkspaceResource(identity: AuthIdentity | undefined, workspaceId: string | undefined) {
  if (!identity || !workspaceId) return false;
  if (isPlatformAdmin(identity)) return true;
  return Boolean(
    identity.workspaceMemberships?.some((membership) => membership.workspaceId === workspaceId
      && (membership.role === "workspace_admin" || membership.role === "workspace_member")),
  );
}

/** 编辑普通资源与创建遵循同一工作区可写边界，历史资源缺少作者不影响编辑。 */
export function canMaintainWorkspaceResource(identity: AuthIdentity | undefined, workspaceId: string | undefined, _authorUserId?: string) {
  if (isPlatformAdmin(identity)) return true;
  return canManageWorkspaceResource(identity, workspaceId);
}

/** 删除仍要求创建者 Member、所属 Workspace Admin 或平台 Admin；历史作者未知时不授予 Member 删除权。 */
export function canDeleteWorkspaceResource(identity: AuthIdentity | undefined, workspaceId: string | undefined, authorUserId: string | undefined) {
  if (!identity) return false;
  if (isPlatformAdmin(identity)) return true;
  if (!workspaceId) return false;
  const membership = identity.workspaceMemberships?.find((item) => item.workspaceId === workspaceId);
  if (!membership) return false;
  if (membership.role === "workspace_admin") return true;
  return membership.role === "workspace_member" && Boolean(authorUserId) && authorUserId === identity.userId;
}

export function canManageAutomationEnvironment(identity: AuthIdentity | undefined, workspaceId: string, environment?: { scope?: "workspace" | "platform" | "personal"; workspaceId?: string;ownerUserId?:string }) {
  if(environment?.scope === "personal") return Boolean(identity && environment.ownerUserId === identity.userId);
  if (environment?.scope === "platform") {
    return identity?.platformRole ? identity.platformRole === "admin" || identity.platformRole === "operations" : Boolean(identity?.isAdmin || identity?.isSystemAdmin);
  }
  // 环境保存同时要求工作区成员身份，平台 Admin 也不例外（与 Control Plane 一致）。
  const target = environment?.workspaceId ?? workspaceId;
  if (!identity || !target) return false;
  return Boolean(
    identity.workspaceMemberships?.some((membership) => membership.workspaceId === target
      && (membership.role === "workspace_admin" || membership.role === "workspace_member")),
  );
}

export function canDeleteCapability(identity: AuthIdentity | undefined, resource: { scope?: string; workspaceId?: string; ownerUserId?: string }) {
  return canDeleteWorkspaceResource(identity, resource.workspaceId, resource.ownerUserId);
}

export function canMaintainCapability(identity: AuthIdentity | undefined, resource: { scope?: string; workspaceId?: string; ownerUserId?: string }) {
  if (!identity) return false;
  if (!resource.workspaceId) return isPlatformAdmin(identity);
  return canMaintainWorkspaceResource(identity, resource.workspaceId, resource.ownerUserId);
}

/** 员工角色标签全平台公开共享，仅平台管理员或当前工作区管理员可创建、重命名与删除。 */
export function canManageAgentRoleTags(identity: AuthIdentity | undefined, workspaceId: string | undefined) {
  if (!identity) return false;
  if (isPlatformAdmin(identity)) return true;
  if (!workspaceId) return false;
  return Boolean(identity.workspaceMemberships?.some((membership) => membership.workspaceId === workspaceId && membership.role === "workspace_admin"));
}
