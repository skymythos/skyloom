import type { ReactNode } from "react";
import { CircleAlert } from "lucide-react";
import type { ACPTool } from "./agent-acp-frames";
import type { MessageKey, Translator } from "../lib/i18n";
import { useI18n } from "./use-i18n";

export type PermissionDetailInput = {
  id: string;
  title: string;
  kind?: string;
  toolCallId?: string;
  toolName?: string;
  input?: string;
  reason?: string;
  options: Array<{ id: string; name: string; kind: string }>;
};

const GENERIC_TITLES = new Set([
  "permission required",
  "bash",
  "sh",
  "zsh",
  "pwsh",
  "powershell",
  "shell",
  "terminal",
  "exec",
  "exec_command",
  "command",
  "run_command",
  "run_shell_command",
  "run command",
  "run command?",
  "run command with file reads",
  "write",
  "write_file",
  "edit",
  "edit_file",
  "apply_patch",
  "editing files",
  "edit files",
  "make edits",
  "make edits?",
  "read",
  "read_file",
  "read file",
  "list files",
  "search files",
  "grep",
  "rg",
  "ripgrep",
  "find",
  "ls",
  "glob",
  "run_code",
  "use tool?",
  "grant permissions?",
  "additional sandbox permissions",
  "allow network access?",
]);

const PLACEHOLDER_TITLES = new Set([
  "permission required",
  "run command",
  "run command?",
  "run command with file reads",
  "editing files",
  "edit files",
  "make edits",
  "make edits?",
  "read file",
  "list files",
  "search files",
  "use tool",
  "use tool?",
  "grant permissions",
  "grant permissions?",
  "additional sandbox permissions",
  "allow network access",
  "allow network access?",
  "command",
  "exec",
]);

const BACKEND_ACTION_PREFIXES = [
  "执行命令",
  "修改文件",
  "读取文件",
  "搜索内容",
  "切换工作模式",
  "执行操作",
  "工具操作确认",
];

type ParsedInput = {
  codeBlock?: string;
  cwd?: string;
  paths: string[];
  networkTarget?: string;
  reason?: string;
};

type DescribedPermission = {
  heading: string;
  codeBlock?: string;
  cwd?: string;
  paths: string[];
  networkTarget?: string;
  reason?: string;
};

function asString(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined;
  const trimmed = value.trim();
  return trimmed || undefined;
}

function commandText(value: unknown): string | undefined {
  if (typeof value === "string") return value.trim() ? value.replace(/\s+$/, "") : undefined;
  if (Array.isArray(value)) {
    const parts = value.filter((item): item is string => typeof item === "string" && item.length > 0);
    if (parts.length > 0) return parts.join(" ");
  }
  return undefined;
}

function collectNestedPaths(raw: unknown, out: string[]) {
  if (!Array.isArray(raw)) return;
  for (const item of raw) {
    if (!item || typeof item !== "object") continue;
    const p = asString((item as Record<string, unknown>).path);
    if (p && !out.includes(p)) out.push(p);
  }
}

function parseJsonValue(raw: string): unknown {
  try {
    return JSON.parse(raw);
  } catch {
    return undefined;
  }
}

function parsePermissionInput(rawInput?: string): ParsedInput {
  const trimmed = rawInput?.trim();
  if (!trimmed) return { paths: [] };
  const parsed = parseJsonValue(trimmed);
  if (parsed === undefined) return { codeBlock: trimmed, paths: [] };
  if (typeof parsed === "string") return parsed.trim() ? parsePermissionInput(parsed) : { paths: [] };
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    return { codeBlock: JSON.stringify(parsed, null, 2), paths: [] };
  }
  const record = parsed as Record<string, unknown>;
  if (typeof record.input === "string" && record.input.trim() && Object.keys(record).length === 1) {
    return parsePermissionInput(record.input);
  }
  let codeBlock: string | undefined;
  for (const key of ["command", "cmd", "script", "code"]) {
    codeBlock = commandText(record[key]);
    if (codeBlock) break;
  }
  const cwd = asString(record.cwd) ?? asString(record.workdir) ?? asString(record.directory);
  const paths: string[] = [];
  for (const key of ["path", "file_path", "filePath", "target_file", "notebook_path", "inputPath"]) {
    const p = asString(record[key]);
    if (p && !paths.includes(p)) paths.push(p);
  }
  collectNestedPaths(record.locations, paths);
  collectNestedPaths(record.diffs, paths);
  const networkTarget = asString(record.url) ?? asString(record.host);
  const reason = asString(record.justification) ?? asString(record.description) ?? asString(record.command_description);
  if (!codeBlock) {
    const extraKeys = Object.keys(record).filter(
      (k) => !["cwd", "workdir", "directory", "path", "file_path", "filePath", "target_file", "notebook_path", "inputPath", "locations", "diffs", "url", "host", "justification", "description", "command_description"].includes(k),
    );
    if (extraKeys.length > 0) {
      const rest = Object.fromEntries(extraKeys.map((k) => [k, record[k]]));
      codeBlock = JSON.stringify(rest, null, 2);
    } else if (typeof record.input === "string" && record.input.trim()) {
      return parsePermissionInput(record.input);
    }
  }
  return { codeBlock, cwd, paths, networkTarget, reason };
}

function splitTitleEnvelope(title: string): { prefix: string; hasDerivedBody: boolean; parenReason?: string } {
  const trimmed = title.trim();
  const parenMatch = /^(.*?)\s*（([^（）]+)）$/.exec(trimmed);
  const head = parenMatch ? parenMatch[1]!.trim() : trimmed;
  const parenReason = parenMatch ? parenMatch[2]!.trim() : undefined;
  const colonIndex = head.indexOf(": ");
  const prefix = (colonIndex >= 0 ? head.slice(0, colonIndex) : head).trim();
  const hasDerivedPrefix = GENERIC_TITLES.has(prefix.toLowerCase()) || BACKEND_ACTION_PREFIXES.includes(prefix);
  return {
    prefix,
    hasDerivedBody: hasDerivedPrefix && (colonIndex >= 0 || Boolean(parenReason)),
    parenReason: hasDerivedPrefix ? parenReason : undefined,
  };
}

function inferActionTitle(kind: string | undefined, parsed: ParsedInput, t: Translator): string {
  switch (kind) {
    case "execute":
      return t("chat.agentAcpTimeline.requestExecuteCommand");
    case "edit":
      return t("chat.agentAcpTimeline.requestModifyFiles");
    case "read":
      return t("chat.agentAcpTimeline.requestReadContent");
    case "search":
      return t("chat.agentAcpTimeline.requestSearchContent");
    case "switch_mode":
      return t("chat.agentAcpTimeline.requestSwitchMode");
    default:
      if (parsed.codeBlock && !parsed.codeBlock.startsWith("{")) return t("chat.agentAcpTimeline.requestExecuteCommand");
      if (parsed.paths.length > 0) return t("chat.agentAcpTimeline.requestModifyFiles");
      return t("chat.agentAcpTimeline.agentPermissionRequest");
  }
}

function titleDuplicatesCommand(rawTitle: string, codeBlock?: string): boolean {
  const normCmd = codeBlock?.trim();
  const normTitle = rawTitle.trim();
  if (!normCmd || !normTitle || normCmd.startsWith("{") || normCmd.startsWith("[")) return false;
  if (normTitle === normCmd || normTitle.replace(/\s+/g, " ") === normCmd.replace(/\s+/g, " ")) return true;
  if (normTitle.startsWith(normCmd)) {
    const rest = normTitle.slice(normCmd.length).trim();
    return rest === "" || rest.startsWith("[") || rest.startsWith("(");
  }
  return false;
}

function describePermission(
  permission: PermissionDetailInput,
  tools: readonly ACPTool[] | undefined,
  t: Translator,
): DescribedPermission {
  const matchedTool = permission.toolCallId ? tools?.find((tool) => tool.id === permission.toolCallId) : undefined;
  const effectiveInput = permission.input?.trim() ? permission.input : matchedTool?.input;
  const parsed = parsePermissionInput(effectiveInput);
  const envelope = splitTitleEnvelope(permission.title);
  const rawReason = permission.reason?.trim() || parsed.reason || envelope.parenReason;
  const lowerTitle = permission.title.trim().toLowerCase();
  const duplicatesCommand = titleDuplicatesCommand(permission.title, parsed.codeBlock);
  const isGenericOrDerived = GENERIC_TITLES.has(lowerTitle) || envelope.hasDerivedBody || duplicatesCommand;
  const hasDetails = Boolean(parsed.codeBlock || parsed.cwd || parsed.paths.length > 0 || parsed.networkTarget || rawReason);

  let heading = permission.title.trim() || t("chat.agentAcpTimeline.agentPermissionRequest");
  if (isGenericOrDerived) {
    const actionTitle = inferActionTitle(permission.kind ?? matchedTool?.kind, parsed, t);
    const candidates = [
      permission.toolName?.trim(),
      matchedTool?.title?.trim(),
      envelope.hasDerivedBody ? envelope.prefix : "",
    ].filter((c): c is string => Boolean(c));
    const toolCandidate = candidates.find(
      (c) =>
        !titleDuplicatesCommand(c, parsed.codeBlock)
        && !PLACEHOLDER_TITLES.has(c.toLowerCase())
        && !BACKEND_ACTION_PREFIXES.includes(c)
        && c !== actionTitle,
    );
    heading = toolCandidate ? `${actionTitle} · ${toolCandidate}` : actionTitle;
  } else if (!hasDetails) {
    return { heading, paths: [] };
  }

  const reason = rawReason && rawReason !== heading && rawReason !== parsed.codeBlock ? rawReason : undefined;
  return {
    heading,
    codeBlock: parsed.codeBlock,
    cwd: parsed.cwd,
    paths: parsed.paths.filter((path) => path !== parsed.codeBlock),
    networkTarget: parsed.networkTarget && parsed.networkTarget !== parsed.codeBlock ? parsed.networkTarget : undefined,
    reason,
  };
}

export function formatPermissionSummary(
  permission: PermissionDetailInput,
  tools: readonly ACPTool[] | undefined,
  t: Translator,
): string {
  const detail = describePermission(permission, tools, t);
  if (detail.codeBlock) {
    const firstLine = detail.codeBlock.split("\n").map((line) => line.trim()).find(Boolean);
    if (firstLine) {
      const compact = firstLine.length > 80 ? `${firstLine.slice(0, 80)}…` : firstLine;
      return `${detail.heading}: ${compact}`;
    }
  }
  if (detail.paths.length > 0) return `${detail.heading}: ${detail.paths[0]}`;
  if (detail.reason) return `${detail.heading}（${detail.reason}）`;
  return detail.heading;
}

const STANDARD_PERMISSION_OPTION_KEYS: Record<string, MessageKey> = {
  "allow once": "chat.agentAcpTimeline.allowOnce",
  allow: "chat.agentAcpTimeline.allowOnce",
  once: "chat.agentAcpTimeline.allowOnce",
  yes: "chat.agentAcpTimeline.allowOnce",
  always: "chat.agentAcpTimeline.allowAlways",
  "allow always": "chat.agentAcpTimeline.allowAlways",
  reject: "chat.agentAcpTimeline.reject",
  deny: "chat.agentAcpTimeline.reject",
  no: "chat.agentAcpTimeline.reject",
  "reject once": "chat.agentAcpTimeline.reject",
};

export function permissionOptionLabel(option: { id: string; name: string; kind: string }, t: Translator): string {
  const trimmed = option.name.trim();
  const mappedKey = trimmed ? STANDARD_PERMISSION_OPTION_KEYS[trimmed.toLowerCase()] : undefined;
  if (mappedKey) return t(mappedKey);
  if (trimmed) return trimmed;
  if (option.kind === "allow_always") return t("chat.agentAcpTimeline.allowAlways");
  if (option.kind.startsWith("allow")) return t("chat.agentAcpTimeline.allowOnce");
  if (option.kind.startsWith("reject")) return t("chat.agentAcpTimeline.reject");
  return option.id;
}

export function AgentPermissionDetail({
  permission,
  tools,
  showIcon = true,
  badge,
}: {
  permission: PermissionDetailInput;
  tools?: readonly ACPTool[];
  showIcon?: boolean;
  badge?: ReactNode;
}) {
  const { t } = useI18n();
  const detail = describePermission(permission, tools, t);
  return (
    <div className="grid min-w-0 gap-2">
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2 text-sm font-semibold text-foreground">
        <span className="flex min-w-0 items-center gap-2">
          {showIcon && <CircleAlert size={16} aria-hidden="true" className="shrink-0 text-warning" />}
          <span className="min-w-0 break-words [overflow-wrap:anywhere]">{detail.heading}</span>
        </span>
        {badge}
      </div>
      {detail.codeBlock && (
        <pre
          tabIndex={0}
          aria-label={detail.heading}
          className="max-h-48 min-w-0 overflow-auto overscroll-contain rounded-md border border-border bg-background px-2.5 py-2 font-mono text-xs leading-5 text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <code>{detail.codeBlock}</code>
        </pre>
      )}
      {detail.paths.length > 0 && (
        <p className="min-w-0 break-all font-mono text-xs leading-5 text-muted-foreground">
          {t("chat.agentAcpTimeline.targetPaths", { value1: detail.paths.join(", ") })}
        </p>
      )}
      {detail.networkTarget && (
        <p className="min-w-0 break-all font-mono text-xs leading-5 text-muted-foreground">
          {detail.networkTarget}
        </p>
      )}
      {detail.cwd && (
        <p className="min-w-0 break-all font-mono text-xs leading-5 text-muted-foreground">
          {t("chat.agentAcpTimeline.workingDirectory", { value1: detail.cwd })}
        </p>
      )}
      {detail.reason && (
        <p className="min-w-0 break-words text-xs leading-5 text-muted-foreground [overflow-wrap:anywhere]">
          {detail.reason}
        </p>
      )}
    </div>
  );
}
