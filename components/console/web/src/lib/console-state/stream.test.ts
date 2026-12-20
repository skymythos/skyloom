import { expect, it } from "vitest";
import { parseStateFrame, readStateStream, StateProtocolError } from "./stream";
const encoder = new TextEncoder();
const envelope = { eventId: "cp", type: "state.changed", resourceId: "", revision: "9007199254740993", payload: { topics: ["chat.roles", "chat.threads"] } };
it("分片、CRLF、多行 data、注释与 id 保留协议含义", async () => {
  const source = `: heartbeat\r\nid: opaque\r\nevent: state.changed\r\ndata: ${JSON.stringify(envelope)}\r\n\r\n`;
  const frames: unknown[] = []; let activity = 0;
  const body = new ReadableStream<Uint8Array>({ start(controller) { for (let i = 0; i < source.length; i += 7) controller.enqueue(encoder.encode(source.slice(i, i + 7))); controller.close(); } });
  await readStateStream(body, new AbortController().signal, frame => frames.push(frame), () => activity++);
  expect(frames).toEqual([{ id: "opaque", type: "state.changed", revision: "9007199254740993", payload: envelope.payload }]);
  expect(activity).toBeGreaterThan(1);
});
it("未知 topic/schema 或非字符串 revision 不能被 ACK", () => {
  expect(() => parseStateFrame("state.changed", JSON.stringify({ ...envelope, payload: { topic: "unknown" } }), "cp")).toThrow(StateProtocolError);
  expect(() => parseStateFrame("state.changed", JSON.stringify({ ...envelope, revision: 2 }), "cp")).toThrow(StateProtocolError);
  expect(() => parseStateFrame("state.new", JSON.stringify(envelope), "cp")).toThrow(StateProtocolError);
});
it("配置 epoch 是 opaque 字符串，不强制十进制", () => {
  const parsed = parseStateFrame("state.ready", JSON.stringify({ ...envelope, type: "state.ready", payload: { configEpoch: "release:green", versions: { "chat.roles": "1" }, modes: { "chat.roles": "notification" } } }));
  expect(parsed.payload.configEpoch).toBe("release:green");
});
