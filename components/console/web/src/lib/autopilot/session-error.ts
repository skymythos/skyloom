import type { MessageKey } from "../i18n";

export interface SessionErrorSummary {
  headlineKey: MessageKey;
  technical: string;
}

export type SessionSelfHealingKind =
  | "employee_unauthorized"
  | "shared_key_missing"
  | "personal_oauth_required"
  | "skill_script_failed";

export interface SessionSelfHealingDiagnosis {
  kind: SessionSelfHealingKind;
  employeeId?: string;
  keys: string[];
  scriptName?: string;
  exitCode?: string;
  technical: string;
}

const SESSION_ERROR_RULES: readonly { patterns: readonly string[]; key: MessageKey }[] = [
  {
    patterns: ["deadline exceeded", "timeout", "timed out"],
    key: "autopilot.sessionDetail.errorTimeout",
  },
  {
    patterns: ["employee_unauthorized:", "unauthorized for employee", "not authorized for employee"],
    key: "autopilot.sessionDetail.errorEmployeeUnauthorized",
  },
  {
    patterns: ["missing_parameters", "missing required workspace", "missing environment", "missing keys"],
    key: "autopilot.sessionDetail.errorSharedKeyMissing",
  },
  {
    patterns: ["exit status ", "exit code ", "non-zero exit"],
    key: "autopilot.sessionDetail.errorSkillScriptFailed",
  },
  {
    patterns: ["mcp", "credential", "oauth", "unauthorized"],
    key: "autopilot.sessionDetail.errorMcpAuth",
  },
  {
    patterns: ["model", "gateway", "rate limit", "quota", "429"],
    key: "autopilot.sessionDetail.errorModel",
  },
  {
    patterns: ["e2bclient", "e2b", "sandbox", "method not allowed", "status=405", "dial tcp", "connection refused", "no healthy"],
    key: "autopilot.sessionDetail.errorSandboxInfra",
  },
];

function extractUpperKeys(raw: string): string[] {
  const matches = raw.match(/\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b/g) ?? [];
  return [...new Set(matches)].filter((k) => !k.startsWith("HTTP_") && k !== "HMAC_SHA256").slice(0, 5);
}

export function diagnoseSessionSelfHealing(raw?: string): SessionSelfHealingDiagnosis | null {
  const technical = raw?.trim();
  if (!technical) return null;
  const lower = technical.toLowerCase();

  const empUnauthMatch = /employee_unauthorized:([a-zA-Z0-9_-]+)/i.exec(technical);
  if (empUnauthMatch || lower.includes("unauthorized for employee") || lower.includes("not authorized for employee")) {
    return {
      kind: "employee_unauthorized",
      employeeId: empUnauthMatch?.[1],
      keys: extractUpperKeys(technical),
      technical,
    };
  }

  if (
    lower.includes("personal_auth_required")
    || lower.includes("authorization_required")
    || lower.includes("oauth")
    || lower.includes("obo token")
    || lower.includes("personal credential")
  ) {
    return {
      kind: "personal_oauth_required",
      keys: [],
      technical,
    };
  }

  if (
    lower.includes("missing_parameters")
    || lower.includes("missing keys")
    || lower.includes("missing required")
    || lower.includes("missing environment")
    || (lower.includes("credential") && extractUpperKeys(technical).length > 0)
  ) {
    return {
      kind: "shared_key_missing",
      keys: extractUpperKeys(technical),
      technical,
    };
  }

  const exitMatch = /exit (?:status|code)[:=\s]+(\d+)/i.exec(technical);
  const scriptMatch = /([\w./-]+\.(?:py|sh|js|ts|rb))\b/i.exec(technical);
  if (exitMatch || (scriptMatch && (lower.includes("failed") || lower.includes("error") || lower.includes("traceback")))) {
    return {
      kind: "skill_script_failed",
      keys: extractUpperKeys(technical),
      scriptName: scriptMatch?.[1] ?? "script",
      exitCode: exitMatch?.[1],
      technical,
    };
  }

  return null;
}

export function isCleanLocalizedError(raw?: string): boolean {
  const technical = raw?.trim();
  if (!technical) return false;
  return /[\u4e00-\u9fff]/.test(technical) && !/https?:\/\/|status=\d{3}|rpc error:|dial tcp|\n/i.test(technical);
}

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
