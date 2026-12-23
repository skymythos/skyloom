import { translate, type Translator } from "./i18n";

const chineseTranslator: Translator = (key, values) => translate("zh-CN", key, values);
/** 仅服务端明确的会话不存在终止自动恢复；网络与运行环境故障仍可重试。 */
export function isChatConversationNotFound(error: unknown) {
  return typeof error === "object" && error !== null && "code" in error && error.code === "chat.not_found";
}

export function isChatSandboxWaking(error: unknown) {
  return typeof error === "object" && error !== null && "code" in error && error.code === "chat.sandbox_waking";
}

export function isChatAgentServerUnavailable(error: unknown) {
  return typeof error === "object" && error !== null && "code" in error && error.code === "chat.agent_server_unavailable";
}

export function agentConversationAvailability(error: unknown, en = false, t: Translator = chineseTranslator) {
  const code = typeof error === "object" && error !== null && "code" in error ? error.code : undefined;
  if (isChatConversationNotFound(error)) return {
    title: t("chat.agentConversationAvailability.notFound"),
    description: t("chat.agentConversationAvailability.notFoundDescription"),
  };
  if (code === "chat.sandbox_waking") return {
    title: t("chat.sandboxWaking.title"),
    description: t("chat.sandboxWaking.description"),
  };
  if (code === "chat.sandbox_recovery_required") return {
    title: t("chat.sandboxWaking.recoveryTitle"),
    description: t("chat.sandboxWaking.recoveryDescription"),
  };
  if (code === "chat.agent_server_unavailable") return {
    title: t("chat.agentConversationAvailability.theDevelopmentMachineIsTemporarilyUnavailable"),
    description: t("chat.agentConversationAvailability.agentSessionsAreSavedOnYourDevelopment"),
  };
  return undefined;
}
