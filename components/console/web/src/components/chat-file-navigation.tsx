import { createContext, useContext } from "react";
import type { ChatFileTarget, ResolvedChatFileTarget } from "../lib/chat-file-target";
import type { readChatSessionFile } from "../lib/http-api";

// 每个聊天面板独立绑定自己的会话，Thread 不继承主会话的文件目标。
export const ChatFileNavigation = createContext<((target: ChatFileTarget) => Promise<void>) | undefined>(undefined);
export const useChatFileNavigation = () => useContext(ChatFileNavigation);

export const ChatInternalLinkNavigation = createContext<((href: string) => boolean) | undefined>(undefined);
export const useChatInternalLinkNavigation = () => useContext(ChatInternalLinkNavigation);

export interface ChatImagePreviewContextValue {
  workspaceId: string;
  conversationId: string;
  enabled: boolean;
  readFile?: typeof readChatSessionFile;
  resolveTarget?: (target: ChatFileTarget) => Promise<ResolvedChatFileTarget | undefined>;
}

export const ChatImagePreview = createContext<ChatImagePreviewContextValue | undefined>(undefined);
export const useChatImagePreviewContext = () => useContext(ChatImagePreview);
