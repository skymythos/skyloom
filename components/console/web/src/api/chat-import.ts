import type { ChatConversationDetail } from "../lib/types";
import { runWithCloudSandboxWake } from "../lib/seamless-sandbox-send";
import { chatConversationImport } from "./generated/chat/chat";
import type { ChatConversationImportRequest } from "./generated/models";

export async function importChatConversation(
  input: ChatConversationImportRequest & { idempotencyKey: string },
): Promise<ChatConversationDetail> {
  const { idempotencyKey, ...body } = input;
  const response = await runWithCloudSandboxWake(
    () => chatConversationImport(body, { headers: { "Idempotency-Key": idempotencyKey } }),
    { workspaceId: input.workspaceId },
  );
  return response.data as unknown as ChatConversationDetail;
}
