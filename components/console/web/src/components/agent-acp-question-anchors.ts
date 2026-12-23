import type { ChatConversationEvent } from "../lib/types";
import type { ACPQuestionAnchor } from "./agent-acp-frames";

export type OrderedACPQuestion = ACPQuestionAnchor & { order: number };

function questionCreationID(event: ChatConversationEvent) {
  const kind = event.type as string;
  if (kind !== "question.requested" && kind !== "question.updated") return undefined;
  const value = event.data as { id?: unknown; revision?: unknown; state?: unknown } | undefined;
  if (typeof value?.id !== "string") return undefined;
  return kind === "question.requested" || value.revision === 1 && value.state === "pending" ? value.id : undefined;
}

function firstLater(prefix: number[], time: number) {
  if (Number.isNaN(time)) return prefix.length;
  let low = 0, high = prefix.length;
  while (low < high) {
    const middle = (low + high) >>> 1;
    if (prefix[middle] > time) high = middle;
    else low = middle + 1;
  }
  return low;
}

/** 前缀最大时间允许 occurredAt 乱序；二分结果仍为 cursor 顺序内的首个严格晚于锚点的事件。 */
export function orderedACPQuestions(events: ChatConversationEvent[], questions: ACPQuestionAnchor[]): OrderedACPQuestion[] {
  const seen = new Set<string>();
  const unique = questions.filter(anchor => {
    if (seen.has(anchor.id)) return false;
    seen.add(anchor.id);
    return true;
  });
  if (!unique.length) return [];
  const creation = new Map<string, ChatConversationEvent>();
  for (const event of events) {
    const id = questionCreationID(event);
    if (id !== undefined && seen.has(id) && !creation.has(id)) creation.set(id, event);
    if (creation.size === seen.size) break;
  }
  const prefix: number[] = [];
  if (unique.some(anchor => !creation.has(anchor.id) && !Number.isNaN(Date.parse(anchor.createdAt)))) {
    let latest = -Infinity;
    for (const event of events) {
      const time = Date.parse(event.occurredAt);
      if (time > latest) latest = time;
      prefix.push(latest);
    }
  }
  const result: OrderedACPQuestion[] = [];
  for (const anchor of unique) {
    const created = creation.get(anchor.id);
    const time = Date.parse(anchor.createdAt);
    const fallback = created || Number.isNaN(time) ? undefined : events[firstLater(prefix, time)];
    result.push({ ...anchor, order: created ? created.cursor + 0.5 : fallback ? fallback.cursor - 0.5 : Infinity });
  }
  return result.sort((left, right) => left.order - right.order || Date.parse(left.createdAt) - Date.parse(right.createdAt) || left.id.localeCompare(right.id));
}
