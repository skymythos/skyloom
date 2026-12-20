import { expect, it } from "vitest";
import type { ChatConversationMessage } from "./types";
import { continuesChatMessage } from "./chat-message-grouping";
const first: ChatConversationMessage = { id: "a", conversationId: "c", role: "assistant", text: "一", createdAt: "2026-10-29T09:00:00Z" };
it("只合并同身份相邻消息的有效时间窗口", () => {
  expect(continuesChatMessage({ ...first, id: "b", createdAt: "2026-10-29T09:01:00Z" }, first)).toBe(true);
  for (const change of [{ role: "user" as const }, { role: "system" as const }, { action: "task" as const }, { createdAt: "bad" }, { createdAt: "2026-10-29T08:59:00Z" }, { createdAt: "2026-10-29T09:03:00Z" }]) expect(continuesChatMessage({ ...first, ...change }, first)).toBe(false);
  expect(continuesChatMessage(first)).toBe(false);
});
it("不同协作执行身份不能合并", () => {
  const member = { ...first, sender: { kind: "role_agent" as const, agentAssetId: "agent-a", sessionId: "s-a", displayName: "工程师" } };
  expect(continuesChatMessage(member, first)).toBe(false);
  expect(continuesChatMessage({ ...member, sender: { ...member.sender, sessionId: "s-b" } }, member)).toBe(false);
});
