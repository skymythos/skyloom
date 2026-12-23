import type { EmployeeCapabilityRef } from "../api/generated/models";
import type { ColleagueScope } from "../store/colleague-store";
import type { MessageKey, Translator } from "./i18n";
import type { EmployeeMaterial } from "./employee-materials";

/** 建议的检查只覆盖格式、基础配置和依赖，实际任务效果由真实试做提供证据。 */
export interface EmployeeCapabilityChange {
  id: string;
  target: "role" | "skill";
  title: string;
  before: string;
  after: string;
  skillId?: string;
  skill?: EmployeeCapabilityRef;
  remove?: boolean;
  tools?: string[];
  sources: string[];
  selected: boolean;
  verified: boolean;
  validationErrors?: string[];
}

export interface EmployeeCultivationState {
  employeeId: string;
  revision: number;
  baseEmployeeRevision: number;
  materials: EmployeeMaterial[];
  guidance: string;
  changes: EmployeeCapabilityChange[];
}

type Target = ColleagueScope & { employeeId: string };

const reasonKeys: Record<string, MessageKey> = {
  lark_connector_unavailable: "employee.cultivation.reason.larkUnavailable",
  lark_workspace_required: "employee.cultivation.reason.workspace",
  lark_organization_required: "employee.cultivation.reason.workspace",
  lark_invalid_url: "employee.cultivation.reason.larkUrl",
  lark_scope_missing: "employee.cultivation.reason.larkScope",
  lark_authorization_expired: "employee.cultivation.reason.larkAuthorization",
  lark_authorization_denied: "employee.cultivation.reason.larkAuthorization",
  lark_connection_revoked: "employee.cultivation.reason.larkAuthorization",
  lark_authorization_required: "employee.cultivation.reason.larkAuthorization",
  lark_forbidden: "employee.cultivation.reason.forbidden",
  lark_connection_not_found: "employee.cultivation.reason.larkAuthorization",
  lark_provider_unavailable: "employee.cultivation.reason.larkUnavailable",
  lark_document_empty: "employee.cultivation.reason.nonText",
  lark_unavailable: "employee.cultivation.reason.larkUnavailable",
  knowledge_forbidden: "employee.cultivation.reason.forbidden",
  knowledge_not_found: "employee.cultivation.reason.notFound",
  knowledge_not_published: "employee.cultivation.reason.notPublished",
  knowledge_non_text: "employee.cultivation.reason.nonText",
  material_empty: "employee.cultivation.reason.empty",
  title_invalid: "employee.cultivation.reason.title",
  content_invalid: "employee.cultivation.reason.content",
  markdown_fence_unclosed: "employee.cultivation.reason.markdown",
  content_unchanged: "employee.cultivation.reason.unchanged",
  skill_unavailable: "employee.cultivation.reason.skill",
  skill_dependency_unavailable: "employee.cultivation.reason.skillDependency",
  reference_limit: "employee.cultivation.reason.references",
};

export function cultivationReason(reason: string | undefined, t: Translator, fallback: MessageKey): string {
  return t(reason && Object.hasOwn(reasonKeys, reason) ? reasonKeys[reason] : fallback);
}

type Command = Target & { expectedRevision: number; idempotencyKey: string };

/** 可选入口兼容既有只读页面替身；正式适配器必须提供全部操作。 */
export interface EmployeeCultivationApi {
  cultivation?(input: Target, signal: AbortSignal): Promise<EmployeeCultivationState>;
  saveCultivation?(input: Command & { materials: EmployeeMaterial[]; guidance: string }): Promise<EmployeeCultivationState>;
  prepareCultivation?(input: Command & { expectedEmployeeRevision: number }): Promise<EmployeeCultivationState>;
  editCultivation?(input: Command & { changes: EmployeeCapabilityChange[] }): Promise<EmployeeCultivationState>;
  verifyCultivation?(input: Command): Promise<EmployeeCultivationState>;
  applyCultivation?(input: Command & { expectedEmployeeRevision: number }): Promise<EmployeeCultivationState>;
}
