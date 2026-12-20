import { describe, expect, it } from "vitest";
import { conversationChatMessageId, mainChatMessage, mainChatMessageId, type MainChatItem } from "./assistant-chat-messages";

describe("主 Chat 的 assistant-ui 消息投影", () => {
  it("ID selector与完整投影共用派生规则，保留message和synthetic身份前缀", () => {
    const message = { id: "one", conversationId: "chat", role: "assistant" as const, text: "正文", createdAt: "" };
    const items: MainChatItem[] = [{ kind: "message", message }, { kind: "acp", id: "acp:turn", turnId: "turn", text: "正文", navigable: true }, { kind: "assistant-tool", id: "assistant-tool:turn", turnId: "turn" }, { kind: "task", id: "task:one", taskId: "one" }];
    expect(items.map(mainChatMessageId)).toEqual(["message:one", "acp:turn", "assistant-tool:turn", "task:one"]);
    expect(items.map(mainChatMessageId)).toEqual(items.map(item => mainChatMessage(item).id));
    expect(conversationChatMessageId(message)).toBe("message:one");
  });

  it("只读ID不访问正文、时间或成员元数据", () => {
    const message = { id: "one", get content(): never { throw new Error("content read"); }, get text(): never { throw new Error("text read"); }, get createdAt(): never { throw new Error("date read"); }, get sender(): never { throw new Error("sender read"); } };
    expect(mainChatMessageId({ kind: "message", message } as unknown as MainChatItem)).toBe("message:one");
  });

  it("完整投影不盲目缓存相同对象或相同contentRevision，元数据与正文均取当前值", () => {
    const message = { id: "one", conversationId: "chat", role: "assistant" as const, text: "原正文", contentRevision: 1, createdAt: "2026-10-24T01:00:00Z", sender: { kind: "role_agent" as const, agentAssetId: "employee", sessionId: "session", displayName: "原名" } };
    const item: MainChatItem = { kind: "message", message };
    const first = mainChatMessage(item);
    message.text = "更新正文";
    message.sender = { ...message.sender, displayName: "现名" };
    message.createdAt = "2026-10-25T01:00:00Z";
    const changed = mainChatMessage(item);
    expect(changed.id).toBe(first.id);
    expect(changed.content).toBe("更新正文");
    expect(changed.metadata?.custom?.fusion).toMatchObject({ sender: { displayName: "现名" } });
    expect(changed.createdAt).toEqual(new Date(message.createdAt));
  });

  it("保留消息与 Turn、成员身份，流式正文更新不改变消息锚点", () => {
    const message = { id: "one", conversationId: "chat", role: "assistant" as const, text: "开始", turnId: "turn-a", createdAt: "2026-10-24T01:00:00Z", sender: { kind: "role_agent" as const, agentAssetId: "employee", sessionId: "session", displayName: "开发" } };
    const first = mainChatMessage({ kind: "message", message });
    const next = mainChatMessage({ kind: "message", message: { ...message, text: "开始执行" } });
    expect(next.id).toBe(first.id);
    expect(next.content).toBe("开始执行");
    expect(next.metadata?.custom?.fusion).toEqual({ messageId: "one", turnId: "turn-a", sender: message.sender, recipient: undefined });
  });

  it("ACP、工具活动和任务保留独立 data 身份，不产生新的用户消息或客户端工具", () => {
    const acp = mainChatMessage({ kind: "acp", id: "acp:turn", turnId: "turn", text: "正文", navigable: true });
    const tool = mainChatMessage({ kind: "assistant-tool", id: "assistant-tool:turn", turnId: "turn" });
    const task = mainChatMessage({ kind: "task", id: "task:one", taskId: "one" });
    expect(new Set([acp.id, tool.id, task.id]).size).toBe(3);
    expect([acp, tool, task].map(item => item.role)).toEqual(["assistant", "assistant", "assistant"]);
    expect(acp.content).toEqual([{ type: "data", name: "fusion-acp", data: { kind: "acp", id: "acp:turn", turnId: "turn", text: "正文", navigable: true } }]);
    expect(tool.content).toEqual([{ type: "data", name: "fusion-assistant-tool", data: { kind: "assistant-tool", id: "assistant-tool:turn", turnId: "turn" } }]);
  });

  it("保序投影正式内容，显式空内容不回退旧文本", () => {
    const message = { id: "m", conversationId: "chat", role: "assistant" as const, text: "旧正文", createdAt: "", content: [{ type: "text" as const, text: "前" }, { type: "ui" as const, id: "ui", format: "fusion.ui/1", candidate: {} }, { type: "text" as const, text: "后" }] };
    const projected = mainChatMessage({ kind: "message", message });
    expect(projected.content).toEqual([{ type: "text", text: "前" }, { type: "data", id: "ui", name: "fusion.message.ui", data: message.content[1] }, { type: "text", text: "后" }]);
    expect(mainChatMessage({ kind: "message", message: { ...message, content: [] } }).content).toEqual([]);
  });
});
