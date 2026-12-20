import {
  roleMemoryContributionGet,
  roleMemoryDelete,
  roleMemoryEntries,
  roleMemoryPut,
  roleMemorySettingsGet,
  roleMemorySettingsSave,
} from "./generated/role-memory/role-memory";
import type { RoleMemoryDeleteInput, RoleMemoryEditInput, RoleMemoryEntriesParams, RoleMemorySettingsInput } from "./generated/models";

export type {
  RoleMemoryEntry,
  RoleMemoryEntriesParams,
} from "./generated/models";
export const getRoleMemories = async (scope: RoleMemoryEntriesParams, signal?: AbortSignal) => (await roleMemoryEntries(scope, { signal })).data;
export const putRoleMemory = async (input: RoleMemoryEditInput, signal?: AbortSignal) => (await roleMemoryPut(input, { signal })).data;
export const deleteRoleMemory = async (input: RoleMemoryDeleteInput, signal?: AbortSignal) => (await roleMemoryDelete(input, { signal })).data;
export const getRoleMemorySettings = async (agentId: string, signal?: AbortSignal) => (await roleMemorySettingsGet({ agentId }, { signal })).data;
export const saveRoleMemorySettings = async (input: RoleMemorySettingsInput, signal?: AbortSignal) => (await roleMemorySettingsSave(input, { signal })).data;
export const getRoleContribution = async (sessionId: string, invocationId: string, signal?: AbortSignal) => (await roleMemoryContributionGet({ sessionId, invocationId }, { signal })).data;
