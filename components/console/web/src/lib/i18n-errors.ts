import { translate, type ConsoleLocale, type MessageKey, type MessageValues, type Translator } from "./i18n";

/** 本地错误保留翻译键，语言切换后由显示层重新解析，cause 保留原始诊断。 */
export class LocalizedError extends Error {
  constructor(public readonly messageKey: MessageKey, public readonly values: MessageValues = {}, options?: ErrorOptions) {
    super(messageKey, options);
    this.name = "LocalizedError";
  }
}

const exactCodeKeys: Readonly<Record<string, MessageKey>> = {
  "marketplace.mcp.variable_key_conflict": "mcp.binding.variableKeyConflict",
  "cowork.notification_authorization_required": "automation.notify.authorizationRequired",
  "notification_connection.authorization_required": "automation.notify.authorizationRequired",
  "task.git_connection_ambiguous": "git.connections.ambiguous",
  "task.credentials_required": "errors.taskCredentialsRequired",
  toolchain_incompatible: "errors.toolchainIncompatible",
  toolchain_invalid: "errors.toolchainInvalid",
  toolchain_forbidden: "errors.toolchainForbidden",
  actor_not_authorized: "errors.forbidden",
  organization_inactive: "errors.organizationInactive",
  model_disabled: "errors.modelDisabled",
  model_token_quota_exhausted: "errors.modelTokenQuotaExhausted",
  model_cost_quota_exhausted: "errors.modelCostQuotaExhausted",
  model_policy_unavailable: "errors.modelPolicyUnavailable",
  creation_recovery_indeterminate: "errors.creationRecoveryIndeterminate",
  execution_manifest_invalid: "errors.executionManifestInvalid",
  planning_failed: "errors.planningFailed",
  capability_gap: "errors.capabilityGap",
  creation_step_failed: "task.creation.failure",
  machine_key_unavailable: "errors.machineKeyUnavailable",
  "groupchat.web_read_only": "errors.groupChatReadOnly",
  "workspace_access.account_exists": "errors.accountExists",
  "workspace_access.last_admin": "errors.lastWorkspaceAdmin",
  "quality.unavailable": "errors.knowledgeQualityUnavailable",
  "embedding.authentication_failed": "errors.gatewayCredentialRejected",
  "gateway.discovery_failed": "errors.gatewayDiscoveryFailed",
  "embedding_gateway.probe_failed": "errors.embeddingProbeFailed",
  "embedding.verification_failed": "errors.embeddingProbeFailed",
  method_not_allowed: "errors.unsupportedOperation",
  "worknode.files_unavailable": "errors.worknodeFilesUnavailable",
  "chat.session_files_unavailable": "errors.sessionFilesUnavailable",
  "chat.agent_server_unavailable": "chat.agentConversationAvailability.agentSessionsAreSavedOnYourDevelopment",
  "chat.memory_unavailable": "errors.memoryUnavailable",
  "chat.message_reference_invalid": "chat.reference.sendUnavailable",
  "chat.sandbox_model_required": "errors.chatSandboxModelRequired",
  "chat.execution_environment_conflict": "errors.chatExecutionEnvironmentConflict",
  "chat.preparation_not_ready": "errors.chatPreparationNotReady",
  "chat.capability_unavailable": "errors.chatCapabilityUnavailable",
  "chat.work_mode_unsupported": "errors.chatWorkModeUnsupported",
  "chat.sidecar_capacity": "errors.chatSidecarCapacity",
  "chat.sidecar_start_failed": "errors.chatSidecarStartFailed",
  "chat.sidecar_read_only_unsupported": "errors.chatSidecarReadOnlyUnsupported",
  "chat.job_unavailable": "errors.chatJobUnavailable",
  "chat.operation_failed": "errors.chatOperationFailed",
  "skybot.personal_runner.retired": "errors.skybotPersonalRunnerRetired",
  "task_runtime.snapshot_unavailable": "errors.runtimeSnapshotsUnavailable",
  "knowledge.runtime_not_configured": "errors.knowledgeNotConfigured",
  "knowledge.release_pending": "errors.knowledgeReleasePending",
  "knowledge.graph_unsupported": "errors.knowledgeGraphUnsupported",
  "interaction.version_conflict": "errors.interactionVersionConflict",
  "interaction.already_resolved": "errors.interactionResolved",
  "interaction.idempotency_conflict": "errors.idempotencyConflict",
  "interaction.source_unavailable": "errors.sourceUnavailable",
  "request.contract_mismatch": "errors.invalidResponse",
  "response.pagination_incomplete": "errors.invalidResponse",
  "response.invalid": "errors.invalidResponse",
  "event.invalid_response": "errors.eventStreamUnavailable",
  "event.invalid_cursor": "errors.eventStreamUnavailable",
  "skill.import_forbidden": "errors.skillForbidden",
  "skill.import_revision_conflict": "errors.skillRevisionConflict",
  "skill.import_too_large": "errors.skillTooLarge",
  "skill.import_invalid_bundle": "errors.skillInvalidBundle",
  "capability.version_exists": "skill.lifecycle.versionExists",
  "skybot_capabilities.invalid_skill_bundle": "errors.skillBundleCorrupted",
  "skill.import_failed": "errors.skillUploadFailed",
  "openapikey.limit_reached": "openApiKeys.error.limitReached",
  "openapikey.invalid_expiry": "openApiKeys.error.invalidExpiry",
  "openapikey.owner_inactive": "openApiKeys.error.ownerInactive",
  "openapikey.revoked_immutable": "openApiKeys.error.revokedImmutable",
  "openapikey.insufficient_scope": "openApiKeys.error.insufficientScope",
  "openapikey.resource_not_granted": "openApiKeys.error.resourceNotGranted",
  "autopilot.im_app_already_bound": "autopilot.error.imAppAlreadyBound",
  "enterprise_connector.im_app_already_bound": "autopilot.error.imAppAlreadyBound",
  "employee_source_changed": "autopilot.error.employeeSourceChanged",
  "autopilot.im_credential_invalid": "autopilot.error.imCredentialInvalid",
  "autopilot.im_provider_unavailable": "autopilot.error.imProviderUnavailable",
  "autopilot.publish_preview_changed": "autopilot.error.publishPreviewChanged",
  "autopilot.publish_key_conflict": "autopilot.error.publishKeyConflict",
  "autopilot.agent_in_use": "autopilot.error.agentInUse",
  "autopilot.release_unavailable": "autopilot.error.releaseUnavailable",
  "autopilot.mcp_auth_required": "autopilot.error.mcpAuthRequired",
};

const suffixCodeKeys: Readonly<Record<string, MessageKey>> = {
  model_runtime_unconfigured: "modelRuntime.unconfiguredError",
  model_runtime_unavailable: "modelRuntime.unavailableError",
  model_protocol_change_requires_new_conversation: "modelRuntime.protocolChangeRequiresNewConversation",
  personal_credential_required: "errors.personalModelCredentialRequired",
  workspace_credential_required: "errors.workspaceModelCredentialRequired",
  unauthenticated: "errors.unauthenticated",
  unauthorized: "errors.unauthenticated",
  discovery_unauthorized: "errors.gatewayCredentialRejected",
  key_management_unauthorized: "errors.credentialsRejected",
  remote_unauthorized: "errors.credentialsRejected",
  authorization_invalid: "errors.credentialsRejected",
  forbidden: "errors.forbidden",
  not_found: "errors.notFound",
  revision_conflict: "errors.revisionConflict",
  version_conflict: "errors.revisionConflict",
  idempotency_conflict: "errors.idempotencyConflict",
  conflict: "errors.conflict",
  invalid: "errors.invalidInput",
  invalid_input: "errors.invalidInput",
  invalid_request: "errors.invalidInput",
  credentials_rejected: "errors.credentialsRejected",
  credential_unavailable: "errors.credentialUnavailable",
  credentials_unavailable: "errors.credentialUnavailable",
  authorization_unavailable: "errors.credentialUnavailable",
  secret_unavailable: "errors.credentialUnavailable",
  scope_missing: "errors.scopeMissing",
  identity_rebind_required: "errors.identityRebindRequired",
  connection_revoked: "errors.connectionRevoked",
  unavailable: "errors.unavailable",
  provider_unavailable: "errors.unavailable",
  backend_unavailable: "errors.unavailable",
  remote_unavailable: "errors.unavailable",
  source_unavailable: "errors.sourceUnavailable",
  body_too_large: "errors.bodyTooLarge",
  unsupported_media_type: "errors.unsupportedMedia",
  timeout: "errors.timeout",
  deadline_exceeded: "errors.timeout",
};

const statusKeys: Readonly<Record<number, MessageKey>> = {
  400: "errors.invalidInput", 401: "errors.unauthenticated", 403: "errors.forbidden",
  404: "errors.notFound", 408: "errors.timeout", 409: "errors.conflict",
  405: "errors.unsupportedOperation",
  413: "errors.bodyTooLarge", 415: "errors.unsupportedMedia", 422: "errors.invalidInput",
  429: "errors.rateLimited", 500: "errors.unavailable", 502: "errors.unavailable",
  503: "errors.unavailable", 504: "errors.timeout",
};

function structuredFailure(error: unknown): { code: string; status?: number } | undefined {
  if (typeof error !== "object" || error === null || !("code" in error) || typeof error.code !== "string") return undefined;
  return { code: error.code.toLowerCase(), status: "status" in error && typeof error.status === "number" ? error.status : undefined };
}

/** 错误反馈按稳定代码翻译；上游 info 只保留在 Error 中，不作为未知错误的界面译文。 */
export function formatConsoleError(locale: ConsoleLocale, error: unknown, fallbackKey: MessageKey = "errors.requestFailed"): string {
  return formatTranslatedError((key, values) => translate(locale, key, values), error, fallbackKey);
}

function formatIMAppConflict(t: Translator, error: unknown): string | undefined {
  if (typeof error !== "object" || error === null) return undefined;
  const rawData = "data" in error && typeof error.data === "object" && error.data !== null ? error.data : undefined;
  const data = rawData && "details" in rawData && typeof rawData.details === "object" && rawData.details !== null ? rawData.details : rawData;
  const holderKind = data && "holderKind" in data && typeof data.holderKind === "string" ? data.holderKind : "";
  const holderName = data && "holderName" in data && typeof data.holderName === "string" ? data.holderName.trim() : "";
  if (holderKind === "managed_agent" && holderName) return t("autopilot.error.imAppAlreadyBoundToAgent", { name: holderName });
  if (holderKind === "platform_bot") return t("autopilot.error.imAppAlreadyBoundToPlatform");
  const msg = "message" in error && typeof error.message === "string" ? error.message : "";
  const match = msg.match(/Managed Agent "([^"]+)"/);
  if (match?.[1]) return t("autopilot.error.imAppAlreadyBoundToAgent", { name: match[1] });
  if (msg.includes("platform shared IM connector")) return t("autopilot.error.imAppAlreadyBoundToPlatform");
  return undefined;
}

export function formatTranslatedError(t: Translator, error: unknown, fallbackKey: MessageKey = "errors.requestFailed"): string {
  if (error instanceof LocalizedError) return t(error.messageKey, error.values);
  const failure = structuredFailure(error);
  if (failure) {
    if (failure.code === "autopilot.im_app_already_bound" || failure.code === "enterprise_connector.im_app_already_bound") {
      const detailed = formatIMAppConflict(t, error);
      if (detailed) return detailed;
    }
    const suffix = failure.code.slice(failure.code.lastIndexOf(".") + 1);
    const key = exactCodeKeys[failure.code] ?? suffixCodeKeys[suffix] ?? (failure.status === undefined ? undefined : statusKeys[failure.status]);
    return t(key ?? fallbackKey);
  }
  if (error instanceof Error && error.name === "AbortError") return t("errors.canceled");
  if (error instanceof Error && error.name === "TimeoutError") return t("errors.timeout");
  return t(fallbackKey);
}
