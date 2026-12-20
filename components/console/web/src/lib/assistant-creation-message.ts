import type { AssistantPageContext } from "./assistant-page-context";
import type { ChatContentPart } from "./chat-message-content";
import type { ChatConversationDetail } from "./types";

type Message = ChatConversationDetail["messages"][number];

function creationFenceStart(lines: string[]): number {
  let open: { marker: string; length: number } | undefined;
  for (const [index, line] of lines.entries()) {
    const fence = line.match(/^ {0,3}(`{3,}|~{3,})(.*)$/);
    if (!fence) continue;
    const [, marker, info] = fence;
    if (open) {
      if (marker[0] === open.marker && marker.length >= open.length && !info.trim()) open = undefined;
    } else if (/^`{3,}fusion-field-draft$/.test(line)) return index;
    else open = { marker: marker[0], length: marker.length };
  }
  return -1;
}

/** Automation 的候选数据留给左侧表单；聊天只投影方案理由，原消息和提取合同保持原样。 */
export function projectAutomationCreationMessage(message: Message, page: AssistantPageContext | undefined, emptyText: string): Message {
  if (message.role !== "assistant" || page?.view.operation !== "create" || page.view.type !== "automation") return message;
  const lines = message.text.trim().split(/\r?\n/);
  const start = creationFenceStart(lines);
  if (start < 0) return message;
  const text = lines.slice(0, start).join("\n").trim() || emptyText;
  let projected = false;
  const content = message.content?.flatMap<ChatContentPart>(part => {
    if (part.type !== "text") return [part];
    if (projected) return [];
    projected = true;
    return [{ ...part, text }];
  });
  return { ...message, text, ...(message.content !== undefined && { content }) };
}
