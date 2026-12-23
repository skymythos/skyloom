export type LLMSettingsSection = "gateway" | "chat-agent" | "memory" | "agent-cli";
export type SettingsNavigationLocation = { pathname: string; search: string };
const maasSections = new Set(["platform-ai-gateway", "platform-llm", "gateways", "platform-voice"]);

export function retainsMaaSSettingsDraft(current: SettingsNavigationLocation, next: SettingsNavigationLocation): boolean {
  if (current.pathname !== next.pathname || !current.pathname.endsWith("/settings")) return false;
  const scope = (search: string) => {
    const params = new URLSearchParams(search);
    if (params.has("organization") || params.get("gateway") === "embedding" || !maasSections.has(params.get("section") ?? "")) return undefined;
    params.delete("section");
    params.delete("gateway");
    params.delete("gatewayTab");
    params.delete("gatewayId");
    params.sort();
    return params.toString();
  };
  const currentScope = scope(current.search);
  return currentScope !== undefined && currentScope === scope(next.search);
}

const modelSections: Record<string, LLMSettingsSection> = {
  "platform-ai-gateway": "gateway",
  "platform-llm": "gateway",
  gateways: "gateway",
  "platform-chat-agent": "chat-agent",
  "platform-memory": "memory",
  "platform-agent-cli": "agent-cli",
};

export function platformModelSettingsSection(search: string): LLMSettingsSection | undefined {
  const params = new URLSearchParams(search);
  if (params.get("gateway") === "embedding" || params.get("organization")) return undefined;
  return modelSections[params.get("section") ?? ""];
}

/** 语言模型页内部和 Assistant / Memory / CLI 内部分别保活；进入知识库管理等其他组件须保护草稿。 */
export function retainsPlatformModelDraft(current: SettingsNavigationLocation, next: SettingsNavigationLocation, canAccessMemory = true): boolean {
  if (retainsMaaSSettingsDraft(current, next)) return true;
  if (current.pathname !== next.pathname || !current.pathname.endsWith("/settings")) return false;
  const currentSection = platformModelSettingsSection(current.search);
  const nextSection = platformModelSettingsSection(next.search);
  if (!currentSection || !nextSection || currentSection === "gateway" || nextSection === "gateway") return false;
  if (!canAccessMemory && nextSection === "memory") return false;
  const scope = (search: string) => {
    const params = new URLSearchParams(search);
    params.delete("section");
    if (params.get("gateway") === "llm") params.delete("gateway");
    params.sort();
    return params.toString();
  };
  return scope(current.search) === scope(next.search);
}
