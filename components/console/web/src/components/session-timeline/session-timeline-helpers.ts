import type { TaskEvent } from "../../lib/types";
import { fallbackTranslator, type Translator } from "../../lib/i18n";

export type TranscriptEvent = TaskEvent & { transcriptStartSeq?: number };

export function buildTranscript(events: TaskEvent[]) {
  const pendingByMessage = new Map<string, number[]>();
  const resolvedPending = new Set<number>();
  for (const event of events) {
    const message = event.message ?? "";
    if (event.type === "session.message.pending") pendingByMessage.set(message, [...(pendingByMessage.get(message) ?? []), event.seq]);
    if (event.type === "session.user_message" || event.type === "session.message.dropped") {
      const queue = pendingByMessage.get(message);
      const pendingSequence = queue?.shift();
      if (pendingSequence !== undefined) resolvedPending.add(pendingSequence);
    }
  }
  const visibleEvents = mergeToolEvents(events.filter((event) => !resolvedPending.has(event.seq) && event.type.startsWith("session.")));
  return visibleEvents.reduce<TranscriptEvent[]>((transcript, event) => {
    const previous = transcript.at(-1);
    if (previous && isSameTextMessage(previous, event)) {
      transcript[transcript.length - 1] = { ...event, transcriptStartSeq: previous.transcriptStartSeq ?? previous.seq, message: (previous.message ?? "") + (event.message ?? "") };
    } else {
      transcript.push(event);
    }
    return transcript;
  }, []);
}

export function mergeToolEvents(events: TaskEvent[]) {
  const positions = new Map<string, number>();
  return events.reduce<TaskEvent[]>((merged, event) => {
    if (!event.type.startsWith("session.tool.") || !event.toolCallId) {
      merged.push(event);
      return merged;
    }
    const key = toolMergeKey(event);
    const position = positions.get(key);
    if (position === undefined) {
      positions.set(key, merged.length);
      merged.push(event);
      return merged;
    }
    const previous = merged[position]!;
    merged[position] = {
      ...previous,
      ...event,
      summary: event.summary ?? previous.summary,
      toolName: event.toolName ?? previous.toolName,
      message: event.message ?? previous.message,
      content: event.content ?? previous.content,
      durationMs: event.durationMs ?? previous.durationMs,
      data: previous.data || event.data ? { ...previous.data, ...event.data } : undefined,
    };
    return merged;
  }, []);
}

export function toolMergeKey(event: TaskEvent) {
  return `${event.workNodeId ?? ""}\u0000${event.sessionId ?? ""}\u0000${event.attempt ?? 1}\u0000${event.toolCallId ?? ""}`;
}

export function activityEventKey(event: TaskEvent) {
  return event.type.startsWith("session.tool.") && event.toolCallId ? `tool-${toolMergeKey(event)}` : `event-${event.seq}`;
}

export function toolActivityStatus(event: TaskEvent) {
  if (event.type === "session.tool.started" || event.type === "session.tool.updated") return "running";
  if (event.type === "session.tool.completed") return "completed";
  if (event.type === "session.tool.failed") return "failed";
  if (event.type === "session.tool.pending") return "pending";
  return undefined;
}

export function isSuccessfulSystemEvent(event: TaskEvent) {
  return ["session.started", "session.completed", "session.turn.started", "session.turn.completed", "session.usage", "session.context.updated", "session.mode.updated", "session.config.updated", "session.commands.updated"].includes(event.type);
}

export function isSameTextMessage(previous: TaskEvent, current: TaskEvent) {
  if (previous.type !== current.type || !["session.user_message", "session.assistant_message", "session.reasoning"].includes(current.type)) return false;
  if (previous.sessionId !== current.sessionId || previous.agentName !== current.agentName || previous.content || current.content) return false;
  if (previous.data?.kind !== "message" || current.data?.kind !== "message" || previous.data.contentType !== "text" || current.data.contentType !== "text") return false;
  return previous.data.role === current.data.role && previous.data.messageId === current.data.messageId;
}

export function eventLabel(event: TaskEvent, t: Translator = fallbackTranslator) {
  if (event.type === "session.started") return t("chat.sessionTimeline.agentSessionStarted");
  if (event.type === "session.completed") return t("chat.sessionTimeline.agentSessionCompleted");
  if (event.type === "session.turn.started") return t("chat.sessionTimeline.turnHasStarted");
  if (event.type === "session.turn.completed") return t("chat.sessionTimeline.turnCompleted");
  if (event.type === "session.turn.failed") return event.summary ? t("chat.sessionTimeline.turnFailed", { value1: event.summary }) : t("chat.sessionTimeline.turnFailed_ac63a5");
  if (event.type === "session.context.updated") return t("chat.sessionTimeline.contextWindowOccupancyUpdated");
  if (event.type === "session.usage") return t("chat.sessionTimeline.modelUsageUpdatedInputOutput", { value1: event.inputTokens ?? 0, value2: event.outputTokens ?? 0 });
  if (event.type === "session.mode.updated") return t("chat.sessionTimeline.sessionMode", { value1: event.summary ?? t("chat.sessionTimeline.updated") });
  if (event.type === "session.config.updated") return t("chat.sessionTimeline.sessionConfigurationUpdated");
  if (event.type === "session.commands.updated") return t("chat.sessionTimeline.availableCommandsHaveBeenUpdated");
  if (event.type === "session.plan.removed") return t("chat.sessionTimeline.executionPlanHasBeenRemoved");
  return event.summary ?? event.message ?? event.type.replace("session.", "");
}

export function formatBytes(value: number) {
  return value < 1024 ? `${value} B` : value < 1 << 20 ? `${(value / 1024).toFixed(1)} KiB` : `${(value / (1 << 20)).toFixed(1)} MiB`;
}
