import { describe, expect, it } from "vitest";
import { sourceMessageId } from "./chat-source-location";
import type { ChatConversationMessage, ChatConversationTurn } from "./types";

const messages: ChatConversationMessage[] = [
  { id: "request", conversationId: "chat", role: "user", text: "发布检查", createdAt: "" },
  { id: "result", conversationId: "chat", turnId: "turn", role: "assistant", text: "检查完成", createdAt: "" },
  { id: "other", conversationId: "other-chat", role: "assistant", text: "其他会话", createdAt: "" },
];
const turns = [{ id: "turn", conversationId: "chat", messageId: "request" }] as ChatConversationTurn[];
describe("来源消息定位", () => {
  it("显式消息优先且仅可定位所属会话", () => {
    expect(sourceMessageId("chat", messages, turns, new URLSearchParams("message=result&turn=missing"))).toBe("result");
    expect(sourceMessageId("chat", messages, turns, new URLSearchParams("message=other&turn=turn"))).toBeUndefined();
    expect(sourceMessageId("chat", messages, turns, new URLSearchParams("message=missing&turn=turn"))).toBeUndefined();
  });
  it("轮次定位交付消息，缺交付时定位原请求，失效轮次不猜其他消息", () => {
    expect(sourceMessageId("chat", messages, turns, new URLSearchParams("turn=turn"))).toBe("result");
    expect(sourceMessageId("chat", messages.slice(0, 1), turns, new URLSearchParams("turn=turn"))).toBe("request");
    expect(sourceMessageId("other-chat", messages, turns, new URLSearchParams("turn=turn"))).toBeUndefined();
    expect(sourceMessageId("chat", messages, turns, new URLSearchParams("turn=missing"))).toBeUndefined();
  });
  it("ACP折叠回复定位同轮次的可见消息轴，不宣称已定位隐藏或缺失消息", () => {
    const presentation = { messageIds: ["request"], turnAnchors: [{ id: "acp:turn", turnId: "turn" }] };
    expect(sourceMessageId("chat", messages, turns, new URLSearchParams("message=result"), presentation)).toBe("acp:turn");
    expect(sourceMessageId("chat", messages, turns, new URLSearchParams("turn=turn"), presentation)).toBe("acp:turn");
    expect(sourceMessageId("chat", messages, turns, new URLSearchParams("message=result"), { messageIds: ["request"], turnAnchors: [] })).toBeUndefined();
  });
  it("用户消息重试多次后定位其最新 Turn 对应的 ACP 锚点", () => {
    const retriedTurns = [
      { id: "turn-old", conversationId: "chat", messageId: "request" },
      { id: "turn-retry", conversationId: "chat", messageId: "request" },
    ] as ChatConversationTurn[];
    const msgsWithRetryOrigin: ChatConversationMessage[] = [
      { id: "request", conversationId: "chat", turnId: "turn-old", role: "user", text: "重试输入", createdAt: "" },
    ];
    expect(
      sourceMessageId("chat", msgsWithRetryOrigin, retriedTurns, new URLSearchParams("message=request"), {
        messageIds: [],
        turnAnchors: [{ id: "acp:turn-retry", turnId: "turn-retry" }],
      }),
    ).toBe("acp:turn-retry");
  });
});
