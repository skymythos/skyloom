import type { ChatUserQuestion } from "../api/generated/models";

function canonicalJSON(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(canonicalJSON).join(",")}]`;
  if (value !== null && typeof value === "object") {
    return `{${Object.entries(value).sort(([a], [b]) => a.localeCompare(b)).map(([key, item]) => `${JSON.stringify(key)}:${canonicalJSON(item)}`).join(",")}}`;
  }
  return JSON.stringify(value) ?? "null";
}

// 只合并同一执行作用域中完全相同且已交付的历史答案；待答或待交付项必须保留独立操作。
export function visibleQuestionHistory(questions: ChatUserQuestion[]): ChatUserQuestion[] {
  const seen = new Set<string>();
  return questions.filter((question) => {
    if (question.state !== "answered" || question.waitState !== "returned" || question.deliveryState !== "accepted") return true;
    const signature = canonicalJSON([question.userId, question.workspaceId, question.conversationId, question.turnId, question.memberId ?? "", question.message.trim(), question.schema, question.answers]);
    if (seen.has(signature)) return false;
    seen.add(signature);
    return true;
  });
}
