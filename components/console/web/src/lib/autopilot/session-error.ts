import type { MessageKey } from "../i18n";

export interface SessionErrorSummary {
  headlineKey: MessageKey;
  technical: string;
}

const SESSION_ERROR_RULES: readonly { patterns: readonly string[]; key: MessageKey }[] = [
  {
    patterns: ["exclient", "e2b", "sandbox", "method not allowed", "status=405", "status=401", "status=403", "dial tcp", "connection refused", "no healthy", "cluster"],
    key: "autopilot.sessionDetail.errorSandboxInfra",
  },
  {
    patterns: ["deadline exceeded", "timeout", "timed out"],
    key: "autopilot.sessionDetail.errorTimeout",
  },
  {
    patterns: ["mcp", "credential", "missing keys", "oauth", "unauthorized"],
    key: "autopilot.sessionDetail.errorMcpAuth",
  },
  {
    patterns: ["model", "gateway", "rate limit", "quota", "429"],
    key: "autopilot.sessionDetail.errorModel",
  },
];

/** 将托管会话的底层运行错误归纳为面向用户的摘要文案，并保留原始技术细节。 */
export function classifySessionError(raw?: string): SessionErrorSummary | null {
  const technical = raw?.trim();
  if (!technical) return null;
  const lower = technical.toLowerCase();
  const matched = SESSION_ERROR_RULES.find((rule) => rule.patterns.some((p) => lower.includes(p)));
  return {
    headlineKey: matched?.key ?? "autopilot.sessionDetail.errorGeneric",
    technical,
  };
}
