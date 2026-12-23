import { fallbackTranslator } from "./i18n";
import { translate, type Translator } from "./i18n";
import type { ChatConversationMessage, RoleAgentSession } from "./types";

/** 只接受服务端按当前授权投影的实际使用历史；配置可用性不属于此合同。 */
export interface ChatRuntimeUsage {
  employeeId?: string;
  skills: Array<{ id: string; name: string; releaseVersion?: string; lastUsedTurnId?: string }>;
  mcp: Array<{ id: string; name: string; callCount: number; activeCalls: number; releaseVersion?: string; lastStatus?: "running" | "succeeded" | "failed" | "canceled" | "unknown"; failedCalls?: number; cancelledCalls?: number }>;
  processes: Array<{ id: string; name: string; state: "running" | "ended" }>;
}

export interface ChatMemberUsage { id: string; name: string; status: string; avatarPreset?: string; avatarIdentity?: "assistant"; state?: "working" | "error" | "idle" }

// 会话中已展示过的具名成员结果保留在历史里；当前状态只取当前会话的成员投影。
export function sessionMembers(messages: ChatConversationMessage[], sessions: RoleAgentSession[], t: Translator = fallbackTranslator): ChatMemberUsage[] {
  const members = new Map<string, ChatMemberUsage>();
  for (const message of messages) {
    for (const sender of [message.sender, message.recipient]) {
      if (sender) members.set(sender.sessionId, { id: sender.sessionId, name: sender.displayName, status: t("chat.chatRuntimeUsage.alreadyParticipated") });
    }
  }
  for (const session of sessions) {
    const status = session.status === "working" ? t("chat.chatRuntimeUsage.running") : session.status === "input_required" ? t("chat.chatRuntimeUsage.waitingForInput") : session.status === "failed" ? t("chat.chatRuntimeUsage.failed") : session.status === "left" ? t("chat.chatRuntimeUsage.ended") : t("chat.chatRuntimeUsage.ready");
    members.set(session.id, { id: session.id, name: session.agent.displayName, status, avatarPreset: session.agent.managedRole?.avatarPreset, state: session.status === "working" ? "working" : session.status === "failed" ? "error" : "idle" });
  }
  return [...members.values()];
}
