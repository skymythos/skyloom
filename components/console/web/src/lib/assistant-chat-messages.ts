import type { ThreadMessageLike } from "@assistant-ui/react";
import type { anchorWorkflowTasks } from "./chat-workflow-stream";
import type { ChatConversationMessage } from "./types";
import { assistantMessageContent } from "./chat-message-content";

export type MainChatItem = ReturnType<typeof anchorWorkflowTasks>[number];

export function mainChatMessageId(item: MainChatItem): string {
  return item.kind === "message" ? conversationChatMessageId(item.message) : item.id;
}

export function conversationChatMessageId(message: Pick<ChatConversationMessage, "id">): string {
  return `message:${message.id}`;
}

// 只投影已经由服务端和现有 ACP 逻辑确认的消息；排队、提问和 Task
// 保留各自身份，不把它们伪造成新用户消息或可在浏览器执行的工具调用。
export function mainChatMessage(item: MainChatItem): ThreadMessageLike {
  if (item.kind === "message") return conversationChatMessage(item.message);
  return {
    id: mainChatMessageId(item),
    role: "assistant",
    content: [{ type: "data", name: `fusion-${item.kind}`, data: item }],
  };
}

export function conversationChatMessage(message: ChatConversationMessage): ThreadMessageLike {
  return {
    id: conversationChatMessageId(message),
    role: message.role,
    content: assistantMessageContent(message.content, message.text),
    createdAt: new Date(message.createdAt),
    metadata: { custom: { fusion: { messageId: message.id, turnId: message.turnId, sender: message.sender, recipient: message.recipient } } },
  };
}
