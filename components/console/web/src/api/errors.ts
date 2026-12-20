export interface ApiEnvelope<T> {
  code: string;
  info: string;
  data: T;
  total?: number;
}

export class ApiClientError extends Error {
  /** 响应头 X-Trace-Id；错误信封的 data.traceId 仍保留在 data 中。 */
  traceId?: string;
  constructor(
    public readonly status: number,
    public readonly code: string,
    message: string,
    public readonly data?: unknown,
    options?: ErrorOptions,
  ) {
    super(message, options);
    this.name = "ApiClientError";
  }
}

/** 访问失效或响应身份失配必须清除资源；网络和普通 5xx 故障可保留已验证内容。 */
export function isResourceAccessError(error: unknown): boolean {
  return error instanceof ApiClientError && ([401, 403, 404].includes(error.status)
    || error.code === "chat.thread_scope_mismatch" || error.code === "chat.thread_execution_mismatch");
}
