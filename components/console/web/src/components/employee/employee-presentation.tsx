import { fallbackTranslator, type Translator, type MessageKey } from "../../lib/i18n";
import type { Employee } from "../../store/colleague-store";
export { EmployeeAvatar } from "./employee-avatar";
import { Badge } from "../ui/badge";
import { useI18n } from "../use-i18n";

const employeeStatus = (t: Translator = fallbackTranslator): Record<Employee["status"], string> => ({
  ready: t("employee.employeeComponents.ready"),
  preparing: t("employee.employeeComponents.preparing"),
  needs_capability: t("employee.employeeComponents.missingCapabilities"),
  unavailable: t("employee.employeeComponents.notAvailableYet"),
});

const readinessReasonMessages: Readonly<Record<string, MessageKey>> = {
  execution_environment_unavailable: "employee.overview.needEnvironment",
  execution_environment_check_unavailable: "employee.overview.environmentCheckUnavailable",
  root_environment_check_unavailable: "employee.overview.environmentCheckUnavailable",
  workspace_required: "employee.overview.needWorkspace",
  root_agent_unavailable: "employee.overview.rootUnavailable",
  model_unavailable: "employee.overview.needModel",
  runtime_starting: "employee.overview.environmentPreparing",
  role_binding_missing: "employee.overview.definitionUnavailable",
  role_definition_missing: "employee.overview.definitionUnavailable",
  role_unavailable: "employee.overview.definitionUnavailable",
  role_or_capability_unavailable: "employee.overview.definitionUnavailable",
  employee_profile_missing: "employee.overview.profileMissing",
  employee_profile_binding_mismatch: "employee.overview.profileMismatch",
  required_capability_missing: "employee.overview.needCapability",
  capability_unavailable: "employee.overview.needCapability",
  capability_check_unavailable: "employee.overview.capabilityCheckUnavailable",
  role_check_unavailable: "employee.overview.capabilityCheckUnavailable",
  connector_unauthorized: "employee.overview.needConnectorGrant",
  connector_revision_changed: "employee.overview.connectorChanged",
  group_scope_not_shared: "employee.overview.needSharedCapability",
  employee_retired: "employee.employeeComponents.deactivatedCanBeRestoredInMoreExisting",
};

/** 仅投影展示文案；领域原因与就绪状态继续由服务端原值判定。 */
export function employeeReadinessReasons(reasons: readonly string[], t: Translator): string[] {
  return [...new Set(reasons.map(reason => t(Object.hasOwn(readinessReasonMessages, reason) ? readinessReasonMessages[reason] : "employee.overview.readinessUnavailable")))];
}

export function EmployeeStatusBadge({ employee }: { employee: Employee }) {
  const { t } = useI18n();
  const tones = { ready: "success", needs_capability: "warning", preparing: "info", unavailable: "muted" } as const;
  return <Badge tone={employee.lifecycle === "retired" ? "muted" : tones[employee.status]} className="whitespace-nowrap">
    <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-current" />
    {employee.lifecycle === "retired" ? t("employee.employeeComponents.deactivated") : employeeStatus(t)[employee.status]}
  </Badge>;
}
