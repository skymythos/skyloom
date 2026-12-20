import { createHash } from "node:crypto";
import { describe, expect, it, vi } from "vitest";
import { loadSessionMessageSnapshot, projectSessionMessages, readSessionMessage } from "./session-message-content";
import type { EventContentChunk, TaskEvent } from "./types";

const event = (seq: number, type: string, data?: Record<string, unknown>): TaskEvent => ({ seq, type, taskId: "task", workNodeId: "node", sessionId: "session", attempt: 1, at: "", data });
const message = (revision: number, text: string) => ({ id: "answer", contentRevision: revision, content: [{ type: "text", text }, { type: "ui", id: "card", format: "fusion.ui/1", candidate: {} }] });

describe("Session 正式消息投影", () => {
  it("工具事件可携带正式快照，按身份和版本绑定已有消息而不读取工具结果", () => {
    const events = [event(1, "session.assistant_message", { kind: "message", messageId: "answer", contentType: "text" }), event(2, "session.tool.completed", { message: message(2, "新版") }), event(3, "session.tool.completed", { message: message(1, "旧版"), uiArtifact: { secret: true } })];
    const projected = projectSessionMessages(events);
    const replies = projected.filter(item => item.type === "session.assistant_message");
    expect(replies).toHaveLength(1);
    expect(replies[0].seq).toBe(1);
    expect(readSessionMessage(replies[0])?.contentRevision).toBe(2);
    expect(replies[0].message).toBe("新版");
    expect(projected.filter(item => item.type === "session.tool.completed")).toHaveLength(2);
  });
  it("仅有正式快照时生成一条消息，按 Session 隔离同名消息", () => {
    const projected = projectSessionMessages([event(1, "session.tool.completed", { message: message(1, "一") }), { ...event(2, "session.tool.completed", { message: message(1, "二") }), sessionId: "other" }]);
    expect(projected.filter(item => item.type === "session.assistant_message").map(item => item.message)).toEqual(["一", "二"]);
  });
});

describe("外置正式消息", () => {
  const full = { id: "answer", role: "assistant", contentRevision: 2, content: [{ type: "text", text: "中文正文" }] };
  const raw = JSON.stringify(full);
  const sha256 = createHash("sha256").update(raw).digest("hex");
  const size = Buffer.byteLength(raw);
  const reference = { id: "answer", role: "assistant", contentRevision: 2, contentRef: { id: sha256, size, sha256, previewBytes: 0 } };
  const prefix = raw.slice(0, 35);
  const suffix = raw.slice(35);
  const boundary = Buffer.byteLength(prefix);
  const page = (offset: number): EventContentChunk => offset === 0
    ? { id: sha256, offset, data: prefix, nextOffset: boundary, size: 0, done: false }
    : { id: sha256, offset, data: suffix, nextOffset: size, size, done: true };

  it("按字节偏移分页并验证摘要后返回消息内容", async () => {
    const load = vi.fn(async (_id: string, offset: number) => page(offset));
    expect(await loadSessionMessageSnapshot(reference, load)).toMatchObject({ id: "answer", contentRevision: 2, content: full.content });
    expect(load.mock.calls.map(call => call[1])).toEqual([0, boundary]);
  });
  it("摘要、身份、版本或偏移不一致时拒绝挂载", async () => {
    await expect(loadSessionMessageSnapshot({ ...reference, contentRef: { ...reference.contentRef, sha256: "0".repeat(64) } }, async (_id, offset) => page(offset))).rejects.toThrow();
    await expect(loadSessionMessageSnapshot({ ...reference, id: "other" }, async (_id, offset) => page(offset))).rejects.toThrow();
    await expect(loadSessionMessageSnapshot({ ...reference, contentRevision: 1 }, async (_id, offset) => page(offset))).rejects.toThrow();
    await expect(loadSessionMessageSnapshot(reference, async (_id, offset) => ({ ...page(offset), nextOffset: offset }))).rejects.toThrow();
  });
});
