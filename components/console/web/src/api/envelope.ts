import type { ApiEnvelope } from "./errors";

type Envelope = ApiEnvelope<unknown> & { total?: number; nextCursor?: string };

function hasEnvelopeCode(value: unknown): value is Record<string, unknown> & { code: string } {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  return "code" in value && typeof value.code === "string" && Boolean(value.code);
}

/** 信封畸形必须成为可展示的请求错误，不能作为成功数据进入渲染和分页循环。 */
export function isAPIEnvelope(value: unknown): value is Envelope {
  if (!hasEnvelopeCode(value)) return false;
  if ("info" in value && typeof value.info !== "string") return false;
  if (value.code === "ok" && !("data" in value)) return false;
  if ("total" in value && (!Number.isSafeInteger(value.total) || (value.total as number) < 0)) return false;
  return !("nextCursor" in value) || typeof value.nextCursor === "string";
}
