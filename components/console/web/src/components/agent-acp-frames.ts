import type { ChatConversationEvent } from "../lib/types";
import type { UiArtifactSource } from "./assistant-ui/generative-ui/contract";
import { translate, type Translator } from "../lib/i18n";
export const chineseTranslator: Translator = (key, values) => translate("zh-CN", key, values);

type ACPKind = "session" | "configuration" | "message" | "thought" | "tool" | "plan" | "permission" | "permission_resolved" | "completed" | "failed";
const acpKinds = new Set<ACPKind>(["session", "configuration", "message", "thought", "tool", "plan", "permission", "permission_resolved", "completed", "failed"]);
const connectorAuthorizationReasons = new Set(["missing_scope", "application_scope_missing", "authorization_required", "connection_unavailable"]);
const connectorAuthorizationKinds = new Set(["git", "lark", "tracker", "custom_mcp"]);
const connectorAuthorizationWaitStates = new Set(["pending", "authorized", "expired", "cancelled"]);
const connectorIdentifierPattern = /^[A-Za-z0-9._:-]{1,128}$/;
type ACPPermission = {
  id: string;
  title: string;
  kind?: string;
  toolCallId?: string;
  toolName?: string;
  input?: string;
  reason?: string;
  options: Array<{ id: string; name: string; kind: string }>;
};

type ACPFrame = { kind: ACPKind; text?: string; toolId?: string; title?: string; status?: string; data?: unknown; configuration?: unknown; requestId?: string; permission?: ACPPermission; errorCode?: string };

type ConnectorAuthorizationKind = "git" | "lark" | "tracker" | "custom_mcp";
type ConnectorAuthorizationWaitState = "pending" | "authorized" | "expired" | "cancelled";
type ConnectorAuthorizationProvider = "feishu" | "lark" | "github" | "gitlab" | "gitea" | "jira" | "linear" | "custom" | "mcp";

export type ConnectorAuthorizationRequired = {
  workspaceId: string;
  connectionId?: string;
  connectorKind?: ConnectorAuthorizationKind;
  connectorId?: string;
  waitId?: string;
  waitState?: ConnectorAuthorizationWaitState;
  provider?: ConnectorAuthorizationProvider;
  reason: "missing_scope" | "application_scope_missing" | "authorization_required" | "connection_unavailable";
};

function validConnectorProviderForKind(kind: ConnectorAuthorizationKind | undefined, provider: unknown): provider is ConnectorAuthorizationProvider | undefined {
  if (provider === undefined) return true;
  if (typeof provider !== "string") return false;
  switch (kind) {
    case undefined:
    case "lark":
      return provider === "lark" || provider === "feishu";
    case "git":
      return provider === "github" || provider === "gitlab" || provider === "gitea";
    case "tracker":
      return provider === "jira" || provider === "linear";
    case "custom_mcp":
      return provider === "custom" || provider === "mcp";
  }
}

export type ACPArtifactScope = Pick<UiArtifactSource, "workspaceId" | "conversationId" | "scopeKey">;

export type ACPTool = { diffs?: Array<{ path: string; oldText: string; newText: string; truncated?: boolean }>; id: string; title: string; status?: string; kind?: string; input?: string; content?: string; truncated?: boolean; terminalIds: string[]; locations: string[] };
export type ACPItem = { type: "message"; key: string; text: string } | { type: "tool"; tool: ACPTool } | { type: "permission"; permission: ACPPermission; resolved?: boolean } | { type: "question"; id: string };
export type ACPProjection = { turnId: string; message: string; thoughts: string; tools: ACPTool[]; items: ACPItem[]; completed: boolean; authorizationRequired?: boolean; authorizationRequests?: ConnectorAuthorizationRequired[]; failed?: string; failureCode?: string; permissions: ACPPermission[] };
export type ACPQuestionAnchor = { id: string; turnId: string; createdAt: string; pending?: boolean };

export function parseConnectorAuthorization(event: ChatConversationEvent): ConnectorAuthorizationRequired | undefined {
  if (event.type !== "connector.authorization_required" || !event.data || typeof event.data !== "object") return undefined;
  const value = event.data as Record<string, unknown>;
  if (typeof value.workspaceId !== "string" || !value.workspaceId) return undefined;
  if (!connectorAuthorizationReasons.has(String(value.reason))) return undefined;
  if (value.connectorKind !== undefined && (typeof value.connectorKind !== "string" || !connectorAuthorizationKinds.has(value.connectorKind))) return undefined;
  const connectorKind = value.connectorKind as ConnectorAuthorizationKind | undefined;
  if (!validConnectorProviderForKind(connectorKind, value.provider)) return undefined;
  if (value.waitState !== undefined && (typeof value.waitState !== "string" || !connectorAuthorizationWaitStates.has(value.waitState))) return undefined;
  if (value.connectorId !== undefined && (typeof value.connectorId !== "string" || !connectorIdentifierPattern.test(value.connectorId))) return undefined;
  if (value.waitId !== undefined && (typeof value.waitId !== "string" || !connectorIdentifierPattern.test(value.waitId))) return undefined;
  return {
    workspaceId: value.workspaceId,
    ...(connectorKind ? { connectorKind } : {}),
    ...(typeof value.connectorId === "string" ? { connectorId: value.connectorId } : {}),
    ...(typeof value.waitId === "string" ? { waitId: value.waitId } : {}),
    ...(typeof value.waitState === "string" ? { waitState: value.waitState as ConnectorAuthorizationWaitState } : {}),
    provider: value.provider as ConnectorAuthorizationProvider | undefined,
    reason: value.reason as ConnectorAuthorizationRequired["reason"],
  };
}

function readPermissionFrame(permission: unknown): ACPPermission | undefined {
  if (!permission || typeof permission !== "object") return undefined;
  const raw = permission as Record<string, unknown>;
  if (typeof raw.id !== "string" || typeof raw.title !== "string" || !Array.isArray(raw.options)) return undefined;
  const options = raw.options.filter(
    (option): option is { id: string; name: string; kind: string } =>
      Boolean(option && typeof option === "object" && typeof (option as { id?: unknown }).id === "string" && typeof (option as { name?: unknown }).name === "string" && typeof (option as { kind?: unknown }).kind === "string"),
  );
  return {
    id: raw.id,
    title: raw.title,
    ...(typeof raw.kind === "string" && raw.kind ? { kind: raw.kind } : {}),
    ...(typeof raw.toolCallId === "string" && raw.toolCallId ? { toolCallId: raw.toolCallId } : {}),
    ...(typeof raw.toolName === "string" && raw.toolName ? { toolName: raw.toolName } : {}),
    ...(typeof raw.input === "string" && raw.input ? { input: raw.input } : {}),
    ...(typeof raw.reason === "string" && raw.reason ? { reason: raw.reason } : {}),
    options,
  };
}

function readPermissionID(permission: unknown): string | undefined {
  if (!permission || typeof permission !== "object") return undefined;
  const id = (permission as { id?: unknown }).id;
  return typeof id === "string" && id ? id : undefined;
}

export function readFrame(data: unknown): ACPFrame | undefined {
  if (!data || typeof data !== "object" || !Object.hasOwn(data, "kind")) return undefined;
  const frame = data as Record<string, unknown>;
  if (typeof frame.kind !== "string" || !acpKinds.has(frame.kind as ACPKind)) return undefined;
  const permission = readPermissionFrame(frame.permission);
  return {
    kind: frame.kind as ACPKind,
    text: typeof frame.text === "string" ? frame.text : undefined,
    toolId: typeof frame.toolId === "string" ? frame.toolId : undefined,
    title: typeof frame.title === "string" ? frame.title : undefined,
    status: typeof frame.status === "string" ? frame.status : undefined,
    data: frame.data,
    configuration: frame.configuration,
    requestId: typeof frame.requestId === "string"
      ? frame.requestId
      : typeof frame.permissionId === "string"
        ? frame.permissionId
        : permission?.id ?? readPermissionID(frame.permission),
    errorCode: typeof frame.errorCode === "string" ? frame.errorCode : undefined,
    permission,
  };
}

export function failureMessage(code?: string, t: Translator = chineseTranslator) {
  if (code === "permission_denied") return t("chat.agentAcpTimeline.permissionRequestWasNotApproved");
  if (code === "permission_interrupted") return t("chat.agentAcpTimeline.permissionWaitingAfterSleep");
  if (code === "cancelled") return t("chat.agentAcpTimeline.thisTurnWasCanceled");
  if (code === "timeout") return t("chat.agentAcpTimeline.thisTurnTimedOutTryAgain");
  if (code === "ambiguous_recovery") return t("chat.agentAcpTimeline.theExecutionResultIsUnconfirmedCheckThe");
  if (code === "action_mode_unsupported") return t("chat.agentAcpTimeline.theCurrentAgentDoesNotSupportThe");
  return t("chat.agentAcpTimeline.thisTurnFailedTryAgain");
}

export function toolDetail(data: unknown) {
  if (!data || typeof data !== "object") return { kind: undefined, input: undefined, content: undefined, truncated: undefined, terminalIds: undefined, locations: undefined, diffs: undefined };
  const value = data as { kind?: unknown; input?: unknown; content?: unknown; rawContent?: unknown; truncated?: unknown; diffs?: unknown; terminalIds?: unknown; locations?: unknown };
  const locations = Array.isArray(value.locations)
    ? value.locations.flatMap((location) => location && typeof location === "object" && typeof (location as { path?: unknown }).path === "string" ? [(location as { path: string }).path] : []).slice(0, 12)
    : undefined;
  const diffText = Array.isArray(value.diffs) ? value.diffs.flatMap((diff) => diff && typeof diff === "object" && typeof (diff as { path?: unknown }).path === "string" ? [`--- ${(diff as { path: string }).path}\n${typeof (diff as { oldText?: unknown }).oldText === "string" ? (diff as { oldText: string }).oldText : ""}\n+++\n${typeof (diff as { newText?: unknown }).newText === "string" ? (diff as { newText: string }).newText : ""}`] : []).join("\n") : "";
  const content = typeof value.content === "string" ? value.content || diffText : typeof value.rawContent === "string" ? value.rawContent : diffText || undefined;
  const input = typeof value.input === "string" ? value.input : undefined;
  const truncated = typeof value.truncated === "boolean" || input !== undefined || content !== undefined
    ? value.truncated === true || Boolean(input && input.length > 4096) || Boolean(content && content.length > 4096)
    : undefined;
  const terminalIds = Array.isArray(value.terminalIds) ? value.terminalIds.filter((id): id is string => typeof id === "string").slice(0, 12) : undefined;
  const diffs = Array.isArray(value.diffs) ? value.diffs.flatMap((diff) => diff && typeof diff === "object" && typeof (diff as { path?: unknown }).path === "string" && typeof (diff as { oldText?: unknown }).oldText === "string" && typeof (diff as { newText?: unknown }).newText === "string" ? [(() => { const { path, oldText, newText } = diff as { path: string; oldText: string; newText: string }; return { path, oldText: toolPreview(oldText)!, newText: toolPreview(newText)!, ...(oldText.length > 4096 || newText.length > 4096 ? { truncated: true } : {}) }; })()] : []) : undefined;
  return { diffs, kind: typeof value.kind === "string" ? value.kind : undefined, input: toolPreview(input), content: toolPreview(content), truncated, terminalIds, locations };
}

// 预览预算按 UTF-16 计数；尾部高代理项需要一并移除，避免将 emoji 切成乱码。
function toolPreview(value: string | undefined) {
  return value?.slice(0, 4096).replace(/[\uD800-\uDBFF]$/, "");
}
