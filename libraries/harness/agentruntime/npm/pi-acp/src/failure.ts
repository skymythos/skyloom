export interface ClassifiedFailure {
  category: string;
  safeMessage: string;
  retryable: boolean;
  statusCode?: number;
}

const SAFE_IDENTIFIER_RE = /^[A-Za-z0-9._-]{1,64}$/;
const TIMEOUT_PATTERN =
  /\b(?:timed?\s*out|timeout|ETIMEDOUT|UND_ERR_HEADERS_TIMEOUT|UND_ERR_BODY_TIMEOUT)\b/i;
const NETWORK_PATTERN =
  /\b(?:ECONNREFUSED|ENOTFOUND|EAI_AGAIN|ECONNRESET|fetch failed|network error|socket hang up|transport_error)\b/i;

export function supportsSessionFailure(capabilities: unknown): boolean {
  if (!capabilities || typeof capabilities !== "object") return false;
  const meta = (capabilities as Record<string, unknown>)._meta;
  if (!meta || typeof meta !== "object") return false;
  const jetbrains = (meta as Record<string, unknown>).jetbrains;
  if (!jetbrains || typeof jetbrains !== "object") return false;
  const air = (jetbrains as Record<string, unknown>).air;
  if (!air || typeof air !== "object") return false;
  const record = air as { version?: unknown; capabilities?: unknown };
  return (
    record.version === 1 &&
    Array.isArray(record.capabilities) &&
    record.capabilities.includes("sessionFailure")
  );
}

export function classifyProviderFailure(
  rawMessage: string | undefined,
  secrets: readonly string[] = [],
): ClassifiedFailure {
  const sanitized = redactSecrets(rawMessage ?? "", secrets);
  const statusCode = extractStatusCode(sanitized);
  const detail = extractSafeErrorDetail(sanitized);

  if (statusCode !== undefined) {
    return classifyHttpStatus(statusCode, detail);
  }
  if (TIMEOUT_PATTERN.test(sanitized)) {
    return {
      category: "timeout",
      safeMessage: "Model gateway request timed out",
      retryable: true,
    };
  }
  if (NETWORK_PATTERN.test(sanitized)) {
    return {
      category: "upstream_unavailable",
      safeMessage: appendDetail("Model gateway connection failed", detail),
      retryable: true,
    };
  }
  return {
    category: "provider_error",
    safeMessage: appendDetail("Model provider returned an error", detail),
    retryable: false,
  };
}

export function sessionFailureMeta(
  turnId: string | undefined,
  failure: ClassifiedFailure,
): Record<string, unknown> {
  return {
    jetbrains: {
      air: {
        version: 1,
        sessionFailure: {
          id: turnId || "turn-error",
          revision: 1,
          phase: "active",
          category: failure.category,
          source: "pi",
          safeMessage: failure.safeMessage,
          retryable: failure.retryable,
          ...(failure.statusCode !== undefined
            ? { statusCode: failure.statusCode }
            : {}),
        },
      },
    },
  };
}

function classifyHttpStatus(
  statusCode: number,
  detail: string | undefined,
): ClassifiedFailure {
  if (statusCode === 401) {
    return {
      category: "authentication_failed",
      safeMessage: appendDetail(
        "Model gateway rejected credentials (HTTP 401)",
        detail,
      ),
      retryable: false,
      statusCode,
    };
  }
  if (statusCode === 403) {
    return {
      category: "access_denied",
      safeMessage: appendDetail(
        "Model gateway denied access (HTTP 403)",
        detail,
      ),
      retryable: false,
      statusCode,
    };
  }
  if (statusCode === 429) {
    return {
      category: "rate_limited",
      safeMessage: appendDetail(
        "Model gateway rate limited the request (HTTP 429)",
        detail,
      ),
      retryable: true,
      statusCode,
    };
  }
  if (statusCode === 400 || statusCode === 422) {
    return {
      category: "provider_rejected",
      safeMessage: appendDetail(
        `Model gateway rejected the request (HTTP ${statusCode})`,
        detail,
      ),
      retryable: false,
      statusCode,
    };
  }
  if (statusCode >= 500) {
    return {
      category: "upstream_unavailable",
      safeMessage: appendDetail(
        `Model gateway returned HTTP ${statusCode}`,
        detail,
      ),
      retryable: true,
      statusCode,
    };
  }
  return {
    category: "provider_rejected",
    safeMessage: appendDetail(
      `Model gateway returned HTTP ${statusCode}`,
      detail,
    ),
    retryable: false,
    statusCode,
  };
}

function appendDetail(base: string, detail: string | undefined): string {
  if (!detail) return base;
  if (base.endsWith(")")) {
    return `${base.slice(0, -1)}: ${detail})`;
  }
  return `${base} (${detail})`;
}

function redactSecrets(input: string, secrets: readonly string[]): string {
  let out = input;
  for (const secret of secrets) {
    const trimmed = secret.trim();
    if (trimmed) out = out.split(trimmed).join("[REDACTED]");
  }
  out = out.replace(/Bearer\s+[A-Za-z0-9._~+/=-]+/gi, "Bearer [REDACTED]");
  out = out.replace(/\b(?:sk-[A-Za-z0-9_-]{6,}|key_[A-Za-z0-9_-]{6,})\b/g, "[REDACTED]");
  out = out.replace(
    /([?&](?:api_key|key|token|access_token)=)[^&\s"'<>]+/gi,
    "$1[REDACTED]",
  );
  return out;
}

function extractStatusCode(text: string): number | undefined {
  const patterns = [
    /^\s*(\d{3})(?=[\s:]|$)/,
    /\((\d{3})\)\s*:/,
    /\bHTTP\s+(\d{3})\b/i,
    /\bstatus(?:\s+code)?\s*[:=]\s*(\d{3})\b/i,
    /"status"\s*:\s*(\d{3})\b/,
  ];
  for (const pattern of patterns) {
    const match = pattern.exec(text);
    if (!match?.[1]) continue;
    const code = Number(match[1]);
    if (Number.isInteger(code) && code >= 400 && code <= 599) {
      return code;
    }
  }
  return undefined;
}

function extractSafeErrorDetail(text: string): string | undefined {
  const start = text.indexOf("{");
  if (start >= 0) {
    const parsed = tryParseJsonObject(text.slice(start));
    if (parsed) {
      const nested =
        parsed.error && typeof parsed.error === "object"
          ? (parsed.error as Record<string, unknown>)
          : undefined;
      for (const candidate of [
        nested?.code,
        nested?.type,
        parsed.code,
        parsed.type,
      ]) {
        const safe = safeIdentifier(candidate);
        if (safe) return safe;
      }
    }
  }
  if (/\btransport_error\b/.test(text)) return "transport_error";
  return undefined;
}

function tryParseJsonObject(raw: string): Record<string, unknown> | undefined {
  try {
    const value = JSON.parse(raw) as unknown;
    return value && typeof value === "object" && !Array.isArray(value)
      ? (value as Record<string, unknown>)
      : undefined;
  } catch {
    return undefined;
  }
}

function safeIdentifier(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined;
  const trimmed = value.trim();
  if (!trimmed || trimmed === "error" || !SAFE_IDENTIFIER_RE.test(trimmed)) {
    return undefined;
  }
  return trimmed;
}
