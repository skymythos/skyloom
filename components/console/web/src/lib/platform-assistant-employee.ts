import type { ChatAgentMention } from "../components/chat-prompt-input";
import type { ChatBuiltinEmployeeParticipation, ChatConversationTurn } from "./types";
import type { ChatMemberUsage } from "./chat-runtime-usage";
import type { Translator } from "./i18n";

export const platformAssistantEmployeeId = "builtin-platform-assistant";

export function platformAssistantMention(t: Translator): ChatAgentMention {
  return {
    employeeId: platformAssistantEmployeeId,
    agentAssetId: "",
    releaseVersion: "",
    displayName: t("chat.platformAssistant.name"),
    description: t("chat.platformAssistant.description"),
    scope: t("chat.platformAssistant.builtin"),
  };
}

export const isPlatformAssistantMention = (mention?: ChatAgentMention) => mention?.employeeId === platformAssistantEmployeeId;

export function platformAssistantTurnMember(turn: ChatConversationTurn | undefined, t: Translator) {
  const assignments = turn?.instructions?.sources?.filter(source => source.kind === "employee_assignment") ?? [];
  if (assignments.length !== 1 || assignments[0].id !== platformAssistantEmployeeId
    || assignments[0].version !== "1" || !assignments[0].enabled) return undefined;
  return {
    kind: "builtin_employee" as const,
    sessionId: platformAssistantEmployeeId,
    agentAssetId: platformAssistantEmployeeId,
    displayName: t("chat.platformAssistant.name"),
  };
}

// 成员事实来自服务端冻结的轮次，选择草稿和正文中的同名文字不产生参与记录。
export function platformAssistantMemberUsage(turns: ChatConversationTurn[], t: Translator, participation: ChatBuiltinEmployeeParticipation[] = []): ChatMemberUsage | undefined {
  const candidates = turns.filter(candidate => platformAssistantTurnMember(candidate, t)).map(turn => ({ turnId: turn.id, status: turn.status, createdAt: turn.createdAt, updatedAt: turn.updatedAt }));
  candidates.push(...participation.filter(item => item.employeeId === platformAssistantEmployeeId));
  const time = (value: string) => Date.parse(value) || 0;
  const turn = candidates.sort((a, b) => time(b.createdAt) - time(a.createdAt)
    || time(b.updatedAt) - time(a.updatedAt) || b.turnId.localeCompare(a.turnId))[0];
  if (!turn) return undefined;
  const working = turn.status === "running" || turn.status === "queued";
  return {
    id: platformAssistantEmployeeId,
    name: t("chat.platformAssistant.name"),
    avatarIdentity: "assistant",
    state: working ? "working" : turn.status === "failed" ? "error" : "idle",
    status: t(working ? "chat.chatRuntimeUsage.running" : turn.status === "failed"
      ? "chat.chatRuntimeUsage.failed" : turn.status === "canceled" ? "chat.chatRuntimeUsage.ended" : "chat.chatRuntimeUsage.ready"),
  };
}
