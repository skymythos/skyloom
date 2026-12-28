import type { MessageKey, Translator } from "../../../lib/i18n";

export const PUBLISH_BLOCKER_KEYS: Readonly<Record<string, MessageKey>> = {
  legacy_responsibility_requires_instruction_decision: "autopilot.publish.legacyResponsibilities",
  employee_source_import_required: "autopilot.publish.blocker.employeeSourceImportRequired",
  knowledge_execution_unavailable: "autopilot.publish.blocker.knowledgeExecutionUnavailable",
  workspace_skill_unavailable: "autopilot.publish.blocker.workspaceSkillUnavailable",
  skill_downloads_unavailable: "autopilot.publish.blocker.skillDownloadsUnavailable",
  mcp_automation_unavailable: "autopilot.publish.blocker.mcpAutomationUnavailable",
  mcp_obo_credential_mode_required: "autopilot.publish.blocker.mcpOboCredentialModeRequired",
  mcp_bot_credential_mode_required: "autopilot.publish.blocker.mcpBotCredentialModeRequired",
  mcp_bot_im_binding_required: "autopilot.publish.blocker.mcpBotImBindingRequired",
  workspace_mcp_configuration_unavailable: "autopilot.publish.blocker.workspaceMcpConfigurationUnavailable",
  mcp_requires_workspace_environment: "autopilot.publish.blocker.mcpRequiresWorkspaceEnvironment",
  mcp_duplicate_binding: "autopilot.publish.blocker.mcpDuplicateBinding",
  mcp_asset_disabled: "autopilot.publish.blocker.mcpAssetDisabled",
  mcp_asset_deprecated: "autopilot.publish.blocker.mcpAssetDeprecated",
  mcp_asset_unavailable: "autopilot.publish.blocker.mcpAssetUnavailable",
  exact_workspace_model_required: "autopilot.publish.blocker.exactWorkspaceModelRequired",
  workspace_model_unavailable: "autopilot.publish.blocker.workspaceModelUnavailable",
  workspace_environment_unavailable: "autopilot.publish.blocker.workspaceEnvironmentUnavailable",
};

export function formatPublishBlocker(t: Translator, blocker: string): string {
  const exact = PUBLISH_BLOCKER_KEYS[blocker];
  if (exact) return t(exact);
  if (blocker.startsWith("workspace_skill_unavailable:")) {
    const [, skill = ""] = blocker.split(":", 2);
    if (skill) return t("autopilot.publish.blocker.workspaceSkillUnavailableNamed", { name: skill });
    return t("autopilot.publish.blocker.workspaceSkillUnavailable");
  }
  if (blocker.startsWith("workspace_mcp_configuration_unavailable:")) {
    const [, mcp = "", keys = ""] = blocker.split(":", 3);
    if (mcp && keys) return t("autopilot.publish.blocker.workspaceMcpMissingKeys", { name: mcp, keys });
    if (mcp) return t("autopilot.publish.blocker.workspaceMcpUnavailableNamed", { name: mcp });
    return t("autopilot.publish.blocker.workspaceMcpConfigurationUnavailable");
  }
  return t("automation.managedAgent.unavailable");
}
