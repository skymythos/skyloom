import { roleRunsControl, roleRunsList } from "./generated/role-runs/role-runs";
import type { RoleRunControl, RoleRunsListParams } from "./generated/models";
export type { RoleRun, RoleRunControl } from "./generated/models";
export const getRoleRuns = async (scope: RoleRunsListParams, signal?: AbortSignal) => (await roleRunsList(scope, { signal })).data;
export const controlRoleRun = async (input: RoleRunControl, signal?: AbortSignal) => (await roleRunsControl(input, { signal })).data;
