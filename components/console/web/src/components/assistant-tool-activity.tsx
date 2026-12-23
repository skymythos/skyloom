import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import type { ChatConversationEvent } from "../lib/types";
import { turnPresentation } from "./chat-message-presentation";
import { AgentToolActivity, agentToolStatus } from "./agent-tool-activity";

export type AssistantToolActivitySnapshot = {
  callId: string;
  toolName: string;
  status?: string;
  durationMs?: number;
};

function nonBlankString(value: unknown, maxLength = 256) {
  return typeof value === "string" && value.trim() && value.trim().length <= maxLength ? value.trim() : undefined;
}

function snapshot(event: ChatConversationEvent): AssistantToolActivitySnapshot | undefined {
  if (event.type !== "tool.activity" || !event.data || typeof event.data !== "object") return undefined;
  const value = event.data as Record<string, unknown>;
  const callId = nonBlankString(value.callId, 512);
  const toolName = nonBlankString(value.toolName);
  if (!callId || !toolName) return undefined;
  const status = nonBlankString(value.status, 32);
  const durationMs = typeof value.durationMs === "number" && Number.isSafeInteger(value.durationMs) && value.durationMs >= 0
    ? value.durationMs
    : undefined;
  return { callId, toolName, ...(status ? { status } : {}), ...(durationMs !== undefined ? { durationMs } : {}) };
}

// 同一 callId 的生命周期按 cursor 只保留最新安全快照；不同 Turn 不会混合。
export function projectAssistantToolActivities(events: ChatConversationEvent[] | undefined, turnId: string | undefined) {
  if (!turnId) return [];
  const activities = new Map<string, AssistantToolActivitySnapshot>();
  for (const event of [...(events ?? [])].sort((left, right) => left.cursor - right.cursor)) {
    if (event.turnId !== turnId) continue;
    const next = snapshot(event);
    if (next) activities.set(next.callId, { ...activities.get(next.callId), ...next });
  }
  const terminal = events?.some((event) => event.turnId === turnId && ["turn.succeeded", "turn.failed", "turn.canceled"].includes(event.type));
  return [...activities.values()].map((activity) => terminal && ["running", "in_progress", "queued", "pending"].includes(activity.status ?? "")
    ? { ...activity, status: "unknown" }
    : activity);
}

function issueLabel(issue: "empty" | "too_large" | "invalid_json" | "schema_mismatch", t: Translator = fallbackTranslator) {
  switch (issue) {
    case "empty": return t("chat.assistantToolActivity.argumentsAreEmpty");
    case "too_large": return t("chat.assistantToolActivity.argumentsAreTooLarge");
    case "invalid_json": return t("chat.assistantToolActivity.invalidJSON");
    case "schema_mismatch": return t("chat.assistantToolActivity.argumentsDoNotMatchTheToolSchema");
  }
}

// 仅投影公开的安全工具快照及已验证的参数失败元数据，不回显原始参数或异常。
export function AssistantToolActivity({ events, turnId, onlyFailed = false }: { events?: ChatConversationEvent[]; turnId?: string; onlyFailed?: boolean }) {
  const { t } = useI18n();
  const allActivities = projectAssistantToolActivities(events, turnId);
  const activities = onlyFailed
    ? allActivities.filter((activity) => agentToolStatus(activity.status).state === "failed")
    : allActivities;
  const failure = turnPresentation(events, turnId).toolArgumentFailure;
  const rows = activities.length > 0 && <div className="my-2 grid min-w-0 gap-1">
    {activities.map((activity) => <AgentToolActivity key={activity.callId} title={activity.toolName} toolName={activity.toolName} callId={activity.callId} status={activity.status} durationMs={activity.durationMs} />)}
  </div>;
  if (!failure) return rows || null;
  const details = [
    t("chat.assistantToolActivity.argumentIssue", { value1: issueLabel(failure.issue, t) }),
    t("chat.assistantToolActivity.argumentSizeBytes", { value1: failure.argumentBytes }),
    ...(failure.issue === "invalid_json" && failure.jsonOffset !== undefined ? [t("chat.assistantToolActivity.jsonErrorByteOffset", { value1: String(failure.jsonOffset) })] : []),
  ].join("\n");
  return <>{rows}<div className="my-2 min-w-0"><AgentToolActivity
    title={t("chat.assistantToolActivity.toolArgumentValidationFailed", { value1: failure.toolName })}
    toolName={failure.toolName}
    status="failed"
    output={details}
  /></div></>;
}
