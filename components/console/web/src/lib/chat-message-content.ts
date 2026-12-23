import type { ThreadMessageLike } from "@assistant-ui/react";

export type ChatContentPart =
  | { type: "text"; text: string; id?: string }
  | { type: "ui"; id: string; format: string; candidate: unknown; toolCallId?: string; revision?: number }
  | { type: "unsupported" };

/** 搜索、复制和引用从同一正文投影文字；UI 不伪造文本。 */
export function chatContentText(content: readonly ChatContentPart[] | undefined, text?: string): string {
  return content === undefined ? text ?? "" : content.filter((part) => part.type === "text").map((part) => part.text).join("");
}

/** content 缺失才回退旧文本；显式空数组代表没有正文。 */
export function chatContentParts(content: readonly ChatContentPart[] | undefined, text: string): readonly ChatContentPart[] {
  const parts = content ?? [{ type: "text" as const, text }];
  const newest = new Map<string, Extract<ChatContentPart, { type: "ui" }>>();
  for (const part of parts) {
    if (part.type !== "ui") continue;
    const previous = newest.get(part.id);
    if (!previous || (part.revision ?? 0) > (previous.revision ?? 0)) newest.set(part.id, part);
  }
  const seen = new Set<string>();
  return parts.flatMap<ChatContentPart>((part) => {
    if (part.type !== "ui") return [part];
    if (seen.has(part.id)) return [];
    seen.add(part.id);
    return [newest.get(part.id)!];
  });
}

/** assistant-ui 是投影而非正文所有者，宿主仍在消息正文槽渲染这些 Part。 */
export function assistantMessageContent(content: readonly ChatContentPart[] | undefined, text: string): ThreadMessageLike["content"] {
  if (content === undefined) return text;
  return chatContentParts(content, text).map((part) => {
    if (part.type === "text") return { type: "text" as const, text: part.text };
    if (part.type === "ui") return { type: "data" as const, id: part.id, name: "fusion.message.ui", data: part };
    return { type: "data" as const, name: "fusion.message.unsupported", data: part };
  });
}

/** 在手工解析的 API 边界保留已声明内容；无效项不退回旧正文。 */
export function readChatContent(value: unknown): ChatContentPart[] {
  if (!Array.isArray(value)) return [{ type: "unsupported" }];
  return value.map((value): ChatContentPart => {
    if (!value || typeof value !== "object" || Array.isArray(value)) return { type: "unsupported" };
    const part = value as Record<string, unknown>;
    if (part.type === "text" && typeof part.text === "string" && (part.id === undefined || typeof part.id === "string")) {
      return { type: "text", text: part.text, ...(typeof part.id === "string" ? { id: part.id } : {}) };
    }
    if (part.type !== "ui" || typeof part.id !== "string" || !part.id || typeof part.format !== "string" || !("candidate" in part)
      || (part.toolCallId !== undefined && typeof part.toolCallId !== "string")
      || (part.revision !== undefined && (!Number.isSafeInteger(part.revision) || (part.revision as number) < 0))) return { type: "unsupported" };
    return {
      type: "ui", id: part.id, format: part.format, candidate: part.candidate,
      ...(typeof part.toolCallId === "string" ? { toolCallId: part.toolCallId } : {}),
      ...(Number.isSafeInteger(part.revision) && (part.revision as number) >= 0 ? { revision: part.revision as number } : {}),
    };
  });
}
