import { chatConversationArchive, chatConversationList } from "./generated/chat/chat";
import { runWithCloudSandboxWake } from "../lib/seamless-sandbox-send";
import type { ChatConversation } from "../lib/types";

const ARCHIVED_LIST_PAGE_SIZE = 100;

export type ArchivedQuickChatsPage = {
  items: ChatConversation[];
  total: number;
};

export function archivedQuickChatsQueryKey(workspaceId: string, userId?: string) {
  return ["chat-archived-conversations", workspaceId, "cloud", userId] as const;
}

export async function archiveQuickChatConversation(input: {
  workspaceId: string;
  conversationId: string;
  archived: boolean;
}): Promise<ChatConversation> {
  const { workspaceId, conversationId, archived } = input;
  const response = await runWithCloudSandboxWake(
    () => chatConversationArchive({ workspaceId, conversationId, archived }),
    { workspaceId },
  );
  return response.data as unknown as ChatConversation;
}

export async function listArchivedQuickChats(
  workspaceId: string,
  maxPages = 5,
): Promise<ArchivedQuickChatsPage> {
  const collected: ChatConversation[] = [];
  let total = 0;
  for (let page = 1; page <= maxPages; page++) {
    const response = await chatConversationList({
      workspaceId,
      conversationType: "agent_session",
      archived: true,
      page,
      size: ARCHIVED_LIST_PAGE_SIZE,
    });
    const batch = (response.data ?? []) as unknown as ChatConversation[];
    total = response.total;
    collected.push(...batch);
    if (collected.length >= total || batch.length < ARCHIVED_LIST_PAGE_SIZE) {
      break;
    }
  }
  return { items: collected, total };
}
