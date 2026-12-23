import type { Translator } from "./i18n";
import type { AuthIdentity } from "./types";

/**
 * 格式化工作区展示名称：未自定义改名的默认工作区（is_public 且 name === "Default"）
 * 按当前界面语言显示「默认」或 "Default"，改名后原样返回自定义名称。
 */
export function formatWorkspaceName(t: Translator, name: string | undefined, isPublic?: boolean): string {
  const trimmed = name?.trim() ?? "";
  if (isPublic && trimmed === "Default") return t("workspaceSettings.defaultWorkspaceName");
  return trimmed;
}

/** 从当前登录身份的工作区成员关系中读取并格式化工作区展示名称。 */
export function formatIdentityWorkspaceName(t: Translator, identity: AuthIdentity | undefined, workspaceId: string): string | undefined {
  const membership = identity?.workspaceMemberships?.find(item => item.workspaceId === workspaceId);
  if (!membership) return undefined;
  return formatWorkspaceName(t, membership.workspaceName, membership.workspacePublic) || undefined;
}
