import { parseDocument } from "yaml";
import { colleagueApi } from "./colleague-api";
import { listCapabilities, listWorkNodeDefinitions } from "./http-api";
import { LocalizedError } from "./i18n-errors";
import { parseCreationDefinition } from "./marketplace-creation-source";
import type { Capability, ModelRef, WorkNodeDefinition } from "./types";
import type { Employee } from "../store/colleague-store";
import type { FusionManagedCapabilityRef } from "../pages/fusion-managed-role";
import { parseAutomationCreationSource } from "./fusion-agents/automation-creation";

export type TaskCreationKind = "flow" | "worknode" | "automation";
export type TaskEmployeeSuggestion = { displayName: string; description: string; instructions: string; capabilityRefs: FusionManagedCapabilityRef[]; defaultModel?: ModelRef };
export type TaskCreationSuggestion = { stage: "skill"; source: string } | { stage: "employee"; employee: TaskEmployeeSuggestion } | { stage: TaskCreationKind; source: string };
export type TaskCreationInventory = { employees: Employee[]; capabilities: FusionManagedCapabilityRef[]; worknodes: WorkNodeDefinition[] };
export type TaskCreationReceipt = { kind: "skill"; reference: FusionManagedCapabilityRef } | { kind: "employee"; id: string; name: string; revision: number };
const record = (value: unknown): value is Record<string, unknown> => !!value && typeof value === "object" && !Array.isArray(value);
const nonempty = (value: unknown): value is string => typeof value === "string" && !!value.trim();

/** 所有分页成功才把员工库存交给助手；读取失败不能解释成没有员工。 */
export async function loadTaskCreationInventory(workspaceId: string, ownerId: string, signal: AbortSignal, worknodesQuery = () => listWorkNodeDefinitions(workspaceId)): Promise<TaskCreationInventory> {
  const [employees, skills, mcp, worknodes] = await Promise.all([
    listEmployees(workspaceId, ownerId, signal),
    listCapabilities({ workspaceId, kind: "skill" }),
    listCapabilities({ workspaceId, kind: "mcp" }),
    worknodesQuery(),
  ]);
  return { employees, capabilities: [...skills, ...mcp].flatMap(publishedTaskCapabilities), worknodes };
}

async function listEmployees(workspaceId: string, ownerId: string, signal: AbortSignal): Promise<Employee[]> {
  const employees: Employee[] = [];
  const seen = new Set<string>();
  let total: number | undefined;
  for (let page = 1; ; page++) {
    const result = await colleagueApi.list({ ownerId, workspaceId, kind: "professional", page, size: 100 }, signal);
    if (!Number.isSafeInteger(result.total) || result.total < 0 || (total !== undefined && total !== result.total)) throw new LocalizedError("taskCreation.inventoryFailed");
    total = result.total;
    for (const employee of result.items) {
      if (!employee.id || seen.has(employee.id)) throw new LocalizedError("taskCreation.inventoryFailed");
      seen.add(employee.id);
      if (employee.ownerUserId === ownerId && employee.kind === "specialist" && employee.lifecycle === "active") employees.push(employee);
    }
    if (seen.size === total) return employees;
    if (seen.size > total || result.items.length !== 100) throw new LocalizedError("taskCreation.inventoryFailed");
  }
}

export function publishedTaskCapabilities(capability: Capability): FusionManagedCapabilityRef[] {
  const release = capability.releases.find(item => item.version === capability.tags.latest && !item.yankedAt && !item.deprecatedAt);
  if (!release || !release.version) return [];
  const digest = release.sha256.startsWith("sha256:") ? release.sha256 : `sha256:${release.sha256}`;
  if (!/^sha256:[a-f0-9]{64}$/i.test(digest)) return [];
  return [{ kind: capability.kind, assetId: capability.id, name: capability.name, version: release.version, digest }];
}

/** 模型只提供数据，不能指定组件、API 或执行动作。 */
export function parseTaskCreationSuggestion(source: string, kind: TaskCreationKind): TaskCreationSuggestion {
  if (new TextEncoder().encode(source).length > 2 * 1024 * 1024) throw new LocalizedError("marketCreate.tooLarge");
  let value: unknown;
  try { value = JSON.parse(source); } catch { throw new LocalizedError("taskCreation.invalidSuggestion"); }
  if (!record(value)) throw new LocalizedError("taskCreation.invalidSuggestion");
  const stage = value.stage;
  if (kind === "automation" && stage !== "automation") throw new LocalizedError("taskCreation.invalidSuggestion");
  if ((stage === "skill" || stage === "flow" || stage === "worknode" || stage === "automation") && (stage === "skill" || stage === kind) && nonempty(value.source)) {
    if (stage === "automation") parseAutomationCreationSource(value.source);
    else parseCreationDefinition(stage, value.source);
    return { stage, source: value.source };
  }
  if (value.stage !== "employee" || !record(value.employee)) throw new LocalizedError("taskCreation.invalidSuggestion");
  const employee = value.employee;
  if (!nonempty(employee.displayName) || !nonempty(employee.instructions) || typeof employee.description !== "string" || !Array.isArray(employee.capabilityRefs)) throw new LocalizedError("taskCreation.invalidSuggestion");
  const refs = employee.capabilityRefs;
  if (!refs.every(ref => record(ref) && (ref.kind === "skill" || ref.kind === "mcp") && [ref.name, ref.assetId, ref.version, ref.digest].every(nonempty))) throw new LocalizedError("taskCreation.invalidSuggestion");
  return { stage: "employee", employee: { displayName: employee.displayName, description: employee.description, instructions: employee.instructions, capabilityRefs: refs as FusionManagedCapabilityRef[] } };
}

export function validateTaskEmployeeSuggestion(employee: TaskEmployeeSuggestion, inventory: TaskCreationInventory) {
  if (employee.capabilityRefs.some(ref => !inventory.capabilities.some(item => item.kind === ref.kind && item.assetId === ref.assetId && item.name === ref.name && item.version === ref.version && item.digest === ref.digest))) throw new LocalizedError("taskCreation.capabilityMissing");
}

/** 生成的编排只能引用当前库存中的真实可用 Employee，包含模板间接引用。 */
export function validateTaskCreationSource(kind: TaskCreationKind, source: string, inventory: TaskCreationInventory, workspaceId: string) {
  if (kind === "automation") { parseAutomationCreationSource(source); return; }
  parseCreationDefinition(kind, source);
  const document = parseDocument(source).toJS({ maxAliasCount: 0 });
  if (kind === "worknode" && (!nonempty(document.spec.title) || document.spec.unitGate !== undefined && !nonempty(document.spec.unitGate) || document.spec.timeout !== undefined && typeof document.spec.timeout !== "string")) throw new LocalizedError("taskCreation.invalidSuggestion");
  const nodes: unknown[] = kind === "flow" ? document.spec.worknodes : [document.spec];
  for (const value of nodes) {
    if (!record(value)) throw new LocalizedError("taskCreation.employeeMissing");
    let employee = value.employee;
    if (record(value.template) && nonempty(value.template.name)) {
      const template = value.template;
      const definition = inventory.worknodes.find(item => item.name === template.name && (item.workspaceId || workspaceId) === (template.workspaceId || workspaceId));
      const release = definition?.releases.find(item => item.version === (template.version || definition.tags.latest));
      employee = (template.version ? release?.spec : definition?.draft?.spec ?? release?.spec)?.employee;
    }
    if (!record(employee) || !inventory.employees.some(item => item.id === employee.id && item.status === "ready" && !!item.configuration?.defaultModel)) throw new LocalizedError("taskCreation.employeeMissing");
  }
}
