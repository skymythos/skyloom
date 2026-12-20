import { ApiClientError } from "../api/errors";

/**
 * 与 Orval 传输层共用同一错误类，保证双轨迁移期间 instanceof HTTPClientError、
 * instanceof ApiClientError 与 isResourceAccessError 完全互通。
 */
export { ApiClientError as HTTPClientError };

/** 把响应头里的追踪编号带进错误；没有该头（如测试替身）时原样返回。HTTPClientError 与 Orval 的 ApiClientError 共用。 */
export function withTraceId<E extends { traceId?: string }>(error: E, response: { headers?: { get?: (name: string) => string | null } }): E {
  const traceId = response.headers?.get?.("X-Trace-Id");
  if (traceId) error.traceId = traceId;
  return error;
}
