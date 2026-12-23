import { stateTopics, type StateMode, type StateTopic } from "./query-registry";

export type StateFrame = { id?: string; type: string; revision: string; payload: Record<string, unknown> };
export class StateProtocolError extends Error {}
const knownTypes = new Set(["state.ready", "state.changed", "state.resync", "state.mode", "state.access-revoked"]);
const knownEventTopics = new Set<string>([...stateTopics, "auth.permissions"]);
export function parseStateFrame(event: string, data: string, id?: string): StateFrame {
  const value: unknown = JSON.parse(data);
  if (!value || typeof value !== "object") throw new StateProtocolError("Invalid state envelope");
  const frame = value as Record<string, unknown>;
  if (frame.type !== event || !knownTypes.has(event) || typeof frame.eventId !== "string" || typeof frame.resourceId !== "string" || typeof frame.revision !== "string" || !/^\d+$/.test(frame.revision) || !frame.payload || typeof frame.payload !== "object" || Array.isArray(frame.payload)) throw new StateProtocolError("Unsupported state envelope");
  const payload = frame.payload as Record<string, unknown>;
  if (event === "state.changed" || event === "state.resync") {
    const topics = Array.isArray(payload.topics) ? payload.topics : [payload.topic];
    if (!topics.length || !topics.every(topic => typeof topic === "string" && knownEventTopics.has(topic))) throw new StateProtocolError("Unknown state topic");
  }
  if (payload.configEpoch !== undefined && typeof payload.configEpoch !== "string") throw new StateProtocolError("Invalid configuration epoch");
  if (payload.topics !== undefined && (!Array.isArray(payload.topics) || !payload.topics.every(topic => typeof topic === "string" && knownEventTopics.has(topic)))) throw new StateProtocolError("Unknown state topics");
  if (event === "state.ready" && (!payload.versions || typeof payload.versions !== "object" || Array.isArray(payload.versions))) throw new StateProtocolError("Invalid state versions");
  if (payload.versions !== undefined && (!payload.versions || typeof payload.versions !== "object" || Array.isArray(payload.versions) || !Object.values(payload.versions).every(version => typeof version === "string" && /^\d+$/.test(version)))) throw new StateProtocolError("Invalid state versions");
  if (event === "state.ready" || event === "state.mode") readModes(payload.modes);
  return { id, type: event, revision: frame.revision, payload };
}
export function readModes(value: unknown): Partial<Record<StateTopic, StateMode>> {
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new StateProtocolError("Invalid state modes");
  for (const [topic, mode] of Object.entries(value)) {
    if (!stateTopics.includes(topic as StateTopic) || (mode !== "notification" && mode !== "legacy")) throw new StateProtocolError("Unsupported state mode");
  }
  return value as Partial<Record<StateTopic, StateMode>>;
}
/** 增量解析 SSE：注释只刷新心跳，只有已校验并处理的完整帧才能推进 checkpoint。 */
export async function readStateStream(body: ReadableStream<Uint8Array>, signal: AbortSignal, onFrame: (frame: StateFrame) => void, onActivity: () => void) {
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let pending = "", event = "message", id: string | undefined, data: string[] = [], frameBytes = 0;
  const abort = () => { void reader.cancel(); };
  signal.addEventListener("abort", abort, { once: true });
  try {
    while (!signal.aborted) {
      const chunk = await reader.read();
      if (chunk.done) break;
      onActivity();
      pending += decoder.decode(chunk.value, { stream: true });
      if (pending.length > 256 * 1024) throw new StateProtocolError("State frame exceeds size limit");
      let newline: number;
      while ((newline = pending.indexOf("\n")) >= 0) {
        const line = pending.slice(0, newline).replace(/\r$/, "");
        pending = pending.slice(newline + 1);
        if (!line) {
          if (data.length) onFrame(parseStateFrame(event, data.join("\n"), id));
          event = "message"; id = undefined; data = []; frameBytes = 0;
          continue;
        }
        if (line.startsWith(":")) continue;
        const colon = line.indexOf(":");
        const field = colon < 0 ? line : line.slice(0, colon);
        const value = colon < 0 ? "" : line.slice(colon + 1).replace(/^ /, "");
        if (field === "event") event = value;
        if (field === "data") {
          frameBytes += value.length;
          if (frameBytes > 256 * 1024) throw new StateProtocolError("State frame exceeds size limit");
          data.push(value);
        }
        if (field === "id" && !value.includes("\0")) {
          if (value.length > 8192) throw new StateProtocolError("State checkpoint exceeds size limit");
          id = value;
        }
      }
    }
  } finally {
    signal.removeEventListener("abort", abort);
    await reader.cancel().catch(() => undefined);
    reader.releaseLock();
  }
}
