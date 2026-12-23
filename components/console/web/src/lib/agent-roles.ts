import type { MessageKey, Translator } from "./i18n";

const ROLE_ID_PATTERN = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;
const RESERVED_ROLE_IDS = new Set(["all", "uncategorized", "mine"]);
const MAX_MANAGED_ROLE_ROLES = 64;

/** 默认预置四个核心协作角色；完整可管理标签列表由后端公开目录接口返回。 */
export type AgentRoleID = string;
export type BuiltinAgentRoleID = AgentRoleID;
const BUILTIN_ROLE_KEYS: Record<string, MessageKey> = {
  architect: "agent.agentRoles.architect",
  developer: "agent.agentRoles.softwareEngineer",
  reviewer: "agent.agentRoles.codeReviewer",
  tester: "agent.agentRoles.testEngineer",
};

export function builtinAgentRoleLabel(t: Translator, id: string): string | undefined {
  const key = BUILTIN_ROLE_KEYS[id];
  return key ? t(key) : undefined;
}

export function isValidAgentRoleId(value: string): boolean {
  return value.length >= 1 && value.length <= 64 && !RESERVED_ROLE_IDS.has(value) && ROLE_ID_PATTERN.test(value);
}

export function validAgentRoles(value: unknown): value is AgentRoleID[] {
  return Array.isArray(value)
    && value.length <= MAX_MANAGED_ROLE_ROLES
    && value.every((id) => typeof id === "string" && isValidAgentRoleId(id))
    && new Set(value).size === value.length;
}
