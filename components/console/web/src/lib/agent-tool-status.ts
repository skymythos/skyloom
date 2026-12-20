import { fallbackTranslator } from "./i18n";
import { translate, type Translator } from "./i18n";
export type AgentToolState = "completed" | "failed" | "running" | "pending" | "cancelled" | "unknown";

export function agentToolStatus(status?: string, t: Translator = fallbackTranslator): { label: string; state: AgentToolState } {
  if (status === "completed" || status === "succeeded") return { label: t("chat.agentToolActivity.completed"), state: "completed" };
  if (status === "failed" || status === "error") return { label: t("chat.agentToolActivity.executionFailed"), state: "failed" };
  if (status === "running" || status === "in_progress") return { label: t("chat.agentToolActivity.executing"), state: "running" };
  if (status === "pending" || status === "queued") return { label: t("chat.agentToolActivity.waitingForExecution"), state: "pending" };
  if (status === "cancelled" || status === "canceled") return { label: t("chat.agentToolActivity.canceled"), state: "cancelled" };
  return { label: t("chat.agentToolActivity.statusUnknown"), state: "unknown" };
}
