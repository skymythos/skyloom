import { chatContentText, readChatContent, type ChatContentPart } from "./chat-message-content";
import type { EventContentChunk, EventContentRef, TaskEvent } from "./types";

export type SessionMessageSnapshot = { id: string; role?: string; content?: ChatContentPart[]; contentRevision?: number; contentRef?: EventContentRef };
const MAX_MESSAGE_SNAPSHOT_BYTES = 32 * 1024 * 1024;

function readContentRef(value: unknown): EventContentRef | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value)) return undefined;
  const ref = value as Record<string, unknown>;
  if (typeof ref.id !== "string" || !/^[a-f0-9]{64}$/i.test(ref.id) || typeof ref.sha256 !== "string" || !/^[a-f0-9]{64}$/i.test(ref.sha256)
    || !Number.isSafeInteger(ref.size) || (ref.size as number) < 1 || (ref.size as number) > MAX_MESSAGE_SNAPSHOT_BYTES
    || !Number.isSafeInteger(ref.previewBytes) || (ref.previewBytes as number) < 0 || (ref.previewBytes as number) > (ref.size as number)) return undefined;
  return { id: ref.id, sha256: ref.sha256, size: ref.size as number, previewBytes: ref.previewBytes as number };
}

export function readSessionMessage(event: TaskEvent): SessionMessageSnapshot | undefined {
  const value = event.data?.message;
  if (!value || typeof value !== "object" || Array.isArray(value)) return undefined;
  const message = value as Record<string, unknown>;
  if (typeof message.id !== "string" || !message.id || !("content" in message) && !("contentRef" in message)) return undefined;
  const ref = readContentRef(message.contentRef);
  const revision = Number.isSafeInteger(message.contentRevision) && (message.contentRevision as number) >= 0 ? message.contentRevision as number : undefined;
  return {
    id: message.id,
    ...(typeof message.role === "string" ? { role: message.role } : {}),
    ...("content" in message ? { content: readChatContent(message.content) } : ref ? { contentRef: ref } : { content: [{ type: "unsupported" as const }] }),
    ...(revision !== undefined ? { contentRevision: revision } : {}),
  };
}

/** 分页读取完整的正式消息快照，校验来源、偏移、长度与摘要后才交给投影层。 */
export async function loadSessionMessageSnapshot(message: SessionMessageSnapshot, onLoad: (id: string, offset: number) => Promise<EventContentChunk>): Promise<SessionMessageSnapshot> {
  const ref = message.contentRef;
  if (!ref) throw new Error("message content reference is missing");
  let offset = 0;
  const chunks: string[] = [];
  while (offset < ref.size) {
    const chunk = await onLoad(ref.id, offset);
    const size = new TextEncoder().encode(chunk.data).length;
    if (chunk.id !== ref.id || chunk.offset !== offset || chunk.nextOffset !== offset + size || chunk.nextOffset > ref.size
      || chunk.nextOffset <= offset || chunk.done !== (chunk.nextOffset === ref.size) || (chunk.size > 0 && chunk.size !== ref.size)) throw new Error("message content page is invalid");
    chunks.push(chunk.data);
    offset = chunk.nextOffset;
  }
  const raw = chunks.join("");
  const bytes = new TextEncoder().encode(raw);
  if (bytes.length !== ref.size || !globalThis.crypto?.subtle) throw new Error("message content size or digest is invalid");
  const digest = [...new Uint8Array(await globalThis.crypto.subtle.digest("SHA-256", bytes))].map(value => value.toString(16).padStart(2, "0")).join("");
  if (digest !== ref.sha256.toLowerCase()) throw new Error("message content digest is invalid");
  const value: unknown = JSON.parse(raw);
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error("message snapshot is invalid");
  const snapshot = value as Record<string, unknown>;
  if (snapshot.id !== message.id || snapshot.contentRevision !== message.contentRevision || message.role && snapshot.role !== message.role || !Array.isArray(snapshot.content)) throw new Error("message snapshot identity is inconsistent");
  return { id: message.id, ...(message.role ? { role: message.role } : {}), content: readChatContent(snapshot.content), ...(message.contentRevision !== undefined ? { contentRevision: message.contentRevision } : {}) };
}

function sessionMessageKey(event: TaskEvent, id: string): string {
  return JSON.stringify([event.taskId, event.workNodeId, event.sessionId, event.attempt ?? 1, id]);
}

export function sessionMessageReferenceKey(scopeKey: string, event: TaskEvent, message: SessionMessageSnapshot): string {
  return JSON.stringify([scopeKey, event.taskId, event.workNodeId, event.sessionId, event.attempt ?? 1, message.id, message.contentRevision ?? 0, message.contentRef?.id, message.contentRef?.sha256, message.contentRef?.size]);
}

/** 任意事件可携带完整消息快照，版本归并后只生成一条正文消息。 */
export function projectSessionMessages(events: TaskEvent[]): TaskEvent[] {
  const records = new Map<string, { message: SessionMessageSnapshot; anchor: number; assistantAnchor: boolean }>();
  events.forEach((event, index) => {
    const message = readSessionMessage(event);
    if (!message) return;
    const key = sessionMessageKey(event, message.id);
    const previous = records.get(key);
    if (!previous) records.set(key, { message, anchor: index, assistantAnchor: event.type === "session.assistant_message" });
    else {
      if ((message.contentRevision ?? 0) > (previous.message.contentRevision ?? 0)) previous.message = message;
      if (!previous.assistantAnchor && event.type === "session.assistant_message") { previous.anchor = index; previous.assistantAnchor = true; }
    }
  });
  events.forEach((event, index) => {
    if (event.type !== "session.assistant_message") return;
    const id = readSessionMessage(event)?.id ?? event.data?.messageId;
    if (typeof id !== "string") return;
    const record = records.get(sessionMessageKey(event, id));
    if (record && (!record.assistantAnchor || index < record.anchor)) { record.anchor = index; record.assistantAnchor = true; }
  });
  const at = new Map<number, SessionMessageSnapshot[]>();
  for (const record of records.values()) at.set(record.anchor, [...at.get(record.anchor) ?? [], record.message]);
  return events.flatMap((event, index) => {
    const id = event.type === "session.assistant_message" ? readSessionMessage(event)?.id ?? event.data?.messageId : undefined;
    const replaced = typeof id === "string" && records.has(sessionMessageKey(event, id));
    const messages = (at.get(index) ?? []).map(message => ({
      ...event, type: "session.assistant_message", toolCallId: undefined, content: undefined,
      message: chatContentText(message.content),
      data: { ...event.data, messageId: message.id, message, contentType: "snapshot" },
    }));
    return replaced ? messages : [event, ...messages];
  });
}
