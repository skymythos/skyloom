import { describe, expect, it } from "vitest";
import { formatConsoleError, formatTranslatedError, LocalizedError } from "./i18n-errors";
import { translate } from "./i18n";

describe("locale-aware error feedback", () => {
  it("uses stable codes instead of the upstream info language", () => {
    const error = { code: "knowledge.runtime_not_configured", status: 503, message: "知识服务尚未配置，请联系平台管理员完成部署。" };
    expect(formatConsoleError("en", error)).toBe("The knowledge service is not configured. Contact a platform administrator.");
    expect(formatConsoleError("zh-CN", error)).toBe("知识服务尚未配置，请联系平台管理员。");
    expect(formatConsoleError("zh-CN", { code: "chat.memory_unavailable", status: 503, message: "raw" })).toBe("记忆或向量服务暂不可用，请联系平台管理员检查配置。");
  });

  it.each([
    ["auth.unauthenticated", 401, "Your session has expired. Sign in again."],
    ["chat.agent_server_unavailable", 503, translate("en", "chat.agentConversationAvailability.agentSessionsAreSavedOnYourDevelopment")],
    ["chat.memory_unavailable", 503, "The memory or embedding service is unavailable. Contact a platform administrator to check the configuration."],
    ["chat.message_reference_invalid", 400, translate("en", "chat.reference.sendUnavailable")],
    ["chat.model_protocol_change_requires_new_conversation", 409, "This session uses a fixed model protocol. Start a new conversation to use this model."],
    ["role_agent.model_protocol_change_requires_new_conversation", 409, "This session uses a fixed model protocol. Start a new conversation to use this model."],
    ["git_connector.revision_conflict", 409, "The resource has changed. Refresh and try again."],
    ["task.git_connection_ambiguous", 409, "Multiple authorized accounts match this repository. Select the account by name in the Task repository list."],
    ["enterprise_connector.credentials_rejected", 422, "The credentials are invalid or expired. Authorize the connection again."],
    ["gateway.discovery_unauthorized", 401, "The model service rejected the credential or denied access to the selected model. Check the key and model permissions, then try again."],
    ["gateway.discovery_unauthorized", 422, "The model service rejected the credential or denied access to the selected model. Check the key and model permissions, then try again."],
    ["embedding.authentication_failed", 422, "The model service rejected the credential or denied access to the selected model. Check the key and model permissions, then try again."],
    ["gateway.discovery_failed", 502, "Unable to load the model list from the model service. Check the service URL and try again."],
    ["embedding_gateway.probe_failed", 502, "Failed to verify embedding dimensions. Confirm the URL supports /v1/embeddings and the selected model is an embedding model."],
    ["embedding.verification_failed", 502, "Failed to verify embedding dimensions. Confirm the URL supports /v1/embeddings and the selected model is an embedding model."],
    ["gateway.key_management_unauthorized", 422, "The credentials are invalid or expired. Authorize the connection again."],
    ["interaction.already_resolved", 409, "This request was already handled. Refresh to view the decision."],
    ["request.contract_mismatch", 0, "The service returned an invalid response. Try again later."],
    ["http.429", 429, "Too many requests. Try again later."],
    ["groupchat.web_read_only", 403, "Group chats are read-only on the web. Continue the conversation in your IM group."],
    ["workspace_access.account_exists", 409, "An account already exists for this email. Its password is unchanged. Add the existing account."],
    ["chat.work_mode_unsupported", 409, "The selected Agent CLI does not support this work mode. Switch CLI or work mode and try again."],
    ["chat.operation_failed", 500, "Failed to send the chat message. Try again later or copy the Error ID for an administrator."],
    ["skybot.personal_runner.retired", 410, "The legacy runner used by this session has been retired. Choose a model with configured credentials to continue."],
  ])("classifies %s with its actionable meaning", (code, status, expected) => {
    expect(formatConsoleError("en", { code, status, message: "irrelevant diagnostic" })).toBe(expected);
  });

  it("keeps a local failure descriptor and its cause across language changes", () => {
    const cause = new Error("upstream diagnostic");
    const error = new LocalizedError("errors.skillInvalidBundle", {}, { cause });
    expect(error.cause).toBe(cause);
    expect(formatConsoleError("zh-CN", error)).toBe("ZIP 内容不符合 Skill Bundle 规范。");
    expect(formatConsoleError("en", error)).toBe("The ZIP does not meet the Skill Bundle specification.");
    expect(formatTranslatedError((key, values) => translate("en", key, values), error)).toBe(formatConsoleError("en", error));
  });

  it.each([
    "toolchain_incompatible", "toolchain_invalid", "toolchain_forbidden", "actor_not_authorized",
    "organization_inactive", "model_disabled", "model_token_quota_exhausted", "model_cost_quota_exhausted",
    "model_policy_unavailable", "creation_recovery_indeterminate", "execution_manifest_invalid",
    "planning_failed", "capability_gap", "creation_step_failed",
  ])("localizes the task creation code %s without using server diagnostics", (code) => {
    const error = { code, message: "上游原始诊断 {{count}}" };
    const english = formatConsoleError("en", error, "task.creation.failure");
    const chinese = formatConsoleError("zh-CN", error, "task.creation.failure");
    expect(english).not.toMatch(/\p{Script=Han}/u);
    expect(chinese).toMatch(/\p{Script=Han}/u);
    expect(english).not.toContain("{{count}}");
    expect(chinese).not.toContain("上游原始诊断");
    if (code === "creation_recovery_indeterminate") expect(english).toContain("Check the task status before creating another task");
  });

  it("does not expose unknown diagnostics and distinguishes cancellation from an uncertain timeout", () => {
    expect(formatConsoleError("en", { code: "unknown.failure", status: 0, message: "private diagnostic" })).toBe("The request failed. Try again later.");
    expect(formatConsoleError("en", new Error("private diagnostic"))).not.toContain("private diagnostic");
    expect(formatConsoleError("en", new DOMException("Canceled", "AbortError"))).toBe("The request was canceled.");
    expect(formatConsoleError("en", new DOMException("Timeout", "TimeoutError"))).toContain("result is unconfirmed");
    expect(formatConsoleError("zh-CN", null, "errors.unavailable")).toBe("服务暂不可用，请稍后重试。");
    expect(formatConsoleError("zh-CN", { code: "gateway.discovery_unauthorized", status: 401, message: "Gateway rejected the credential." })).toBe("模型服务拒绝了鉴权凭据或无权调用所选模型，请检查密钥与模型授权后重试。");
    expect(formatConsoleError("zh-CN", { code: "gateway.discovery_failed", status: 502 })).toBe("无法从模型服务读取模型列表，请检查服务地址是否可访问后重试。");
    expect(formatConsoleError("zh-CN", { code: "embedding_gateway.probe_failed", status: 502 })).toBe("向量维度探测失败，请确认服务地址兼容 /v1/embeddings 且所选模型为向量模型。");
  });
});
