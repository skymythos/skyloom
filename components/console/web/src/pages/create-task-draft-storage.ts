import type { TaskDocument, WorkItem, TaskConnectorSelection } from "../lib/types";
import type { CreateTaskInitialDraft, RequirementSourceDraft, RequirementSourceID } from "./create-task-page";

type DraftDocument = TaskDocument & { clientKey: string; fileSize?: number };
type DraftWorkItem = WorkItem & { clientKey: string };
type StoredTaskDraft = Partial<Pick<CreateTaskInitialDraft, "mcpEnvironmentId" | "selectedFlow" | "requirementText" | "taskName" | "selectedGitConnectorId" | "repository" | "branch" | "executionTarget">> & {
  requirementSources?: RequirementSourceDraft[]; documents?: DraftDocument[]; workItems?: DraftWorkItem[];
  knowledgeBaseIds?: string[]; requirementSource?: RequirementSourceID;
  flowInputs?: Record<string, string>; connectorSelections?: TaskConnectorSelection[];
};
const stringFields = ["mcpEnvironmentId", "selectedFlow", "requirementText", "taskName", "selectedGitConnectorId", "repository", "branch"] as const;
const sourceIDs: readonly RequirementSourceID[] = ["markdown", "git-issue", "lark", "feishu", "slack", "linear", "jira"];
function object(value: unknown): value is Record<string, unknown> { return !!value && typeof value === "object" && !Array.isArray(value); }
function strings(value: Record<string, unknown>, keys: string[]) { return keys.every(key => typeof value[key] === "string"); }
function optionalStrings(value: Record<string, unknown>, keys: string[]) { return keys.every(key => value[key] === undefined || typeof value[key] === "string"); }
function sourceID(value: unknown): value is RequirementSourceID { return typeof value === "string" && sourceIDs.includes(value as RequirementSourceID); }
function document(value: unknown): value is DraftDocument {
  return object(value) && ["prd", "td", "attachment"].includes(value.kind as string) && strings(value, ["title", "source", "version"]) && optionalStrings(value, ["clientKey", "uri", "content"]) && (value.fileSize === undefined || typeof value.fileSize === "number");
}
function workItem(value: unknown): value is DraftWorkItem {
  return object(value) && strings(value, ["provider", "key", "title", "uri", "status"]) && optionalStrings(value, ["clientKey"]);
}
function source(value: unknown): value is RequirementSourceDraft {
  return object(value) && sourceID(value.type) && optionalStrings(value, ["clientKey", "suggestedTaskName"]) && (value.document === undefined || document(value.document)) && (value.workItem === undefined || workItem(value.workItem));
}
function array<T>(value: unknown, valid: (item: unknown) => item is T): T[] | undefined { return Array.isArray(value) ? value.filter(valid) : undefined; }

function preservedField(original: unknown, restored: unknown): boolean {
  if (original === undefined) return true;
  if (restored === undefined) return false;
  if (Array.isArray(original)) return Array.isArray(restored) && original.length === restored.length;
  if (object(original)) return object(restored) && Object.keys(original).length === Object.keys(restored).length;
  return typeof original === typeof restored;
}

/** 恢复安全字段；兼容标志为假时调用方须保留原记录，不能自动写回筛选后的草稿。 */
export function parseStoredTaskDraft(raw: string): StoredTaskDraft & { compatible: boolean } {
  const value: unknown = JSON.parse(raw);
  if (!object(value)) return { compatible: false };
  const draft: StoredTaskDraft = {};
  for (const key of stringFields) {
    if (typeof value[key] === "string") draft[key] = value[key];
  }
  draft.requirementSources = array(value.requirementSources, source);
  draft.documents = array(value.documents, document);
  draft.workItems = array(value.workItems, workItem);
  draft.knowledgeBaseIds = array(value.knowledgeBaseIds, (item): item is string => typeof item === "string");
  if (sourceID(value.requirementSource)) draft.requirementSource = value.requirementSource;
  if (object(value.flowInputs)) draft.flowInputs = Object.fromEntries(Object.entries(value.flowInputs).filter((entry): entry is [string, string] => typeof entry[1] === "string"));
  draft.connectorSelections = array(value.connectorSelections, (item): item is TaskConnectorSelection => object(item) && strings(item, ["capabilityId", "slot", "connectorId"]));
  const target = value.executionTarget;
  if (object(target)) {
    if (target.kind === "sandbox_pool") draft.executionTarget = { kind: "sandbox_pool" };
    if (target.kind === "local_machine" && typeof target.machineId === "string") draft.executionTarget = { kind: "local_machine", machineId: target.machineId };
  }
  const fields = [...stringFields, "requirementSources", "documents", "workItems", "knowledgeBaseIds", "requirementSource", "flowInputs", "connectorSelections", "executionTarget"] as const;
  return { ...draft, compatible: fields.every(key => preservedField(value[key], draft[key])) };
}
