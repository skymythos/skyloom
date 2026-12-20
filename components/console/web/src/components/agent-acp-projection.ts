import type { Translator } from "../lib/i18n";
import type { ChatConversationEvent } from "../lib/types";
import { failureMessage, parseConnectorAuthorization, readFrame, toolDetail, type ACPProjection, type ACPQuestionAnchor } from "./agent-acp-frames";
import { orderedACPQuestions } from "./agent-acp-question-anchors";

type Frame = NonNullable<ReturnType<typeof readFrame>>;
export type ACPTurnProjection = { projection?: ACPProjection; firstIndex: number };

function emptyProjection(turnId: string): ACPProjection {
  return { turnId, message: "", thoughts: "", tools: [], items: [], completed: false, permissions: [] };
}

const terminalToolStatuses = new Set(["completed", "failed", "cancelled", "canceled", "error"]);

function resolvePermissionById(projection: ACPProjection, requestId: string) {
  projection.permissions = projection.permissions.filter(permission => permission.id !== requestId);
  const item = projection.items.find(candidate => candidate.type === "permission" && candidate.permission.id === requestId);
  if (item?.type === "permission") item.resolved = true;
}

function resolvePermissionsForTool(projection: ACPProjection, toolId: string) {
  const matchedIds = projection.permissions
    .filter(permission => permission.toolCallId === toolId)
    .map(permission => permission.id);
  for (const requestId of matchedIds) resolvePermissionById(projection, requestId);
}

function projectTool(projection: ACPProjection, frame: Frame, t: Translator) {
  const id = frame.toolId ?? frame.title ?? `tool-${projection.tools.length}`;
  const index = projection.tools.findIndex(tool => tool.id === id);
  const previous = projection.tools[index];
  const detail = toolDetail(frame.data);
  const input = detail.input ?? previous?.input;
  const content = detail.content ?? previous?.content;
  const tool = { id, title: frame.title ?? previous?.title ?? t("chat.agentAcpTimeline.toolCall"), status: frame.status ?? previous?.status, ...(detail.kind ?? previous?.kind ? { kind: detail.kind ?? previous?.kind } : {}), ...(input ? { input } : {}), ...(content ? { content } : {}), ...(detail.truncated ?? previous?.truncated ? { truncated: true } : {}), terminalIds: detail.terminalIds ?? previous?.terminalIds ?? [], locations: detail.locations ?? previous?.locations ?? [], ...((detail.diffs ?? previous?.diffs) !== undefined ? { diffs: detail.diffs ?? previous?.diffs } : {}) };
  if (index >= 0) projection.tools[index] = tool;
  else projection.tools.push(tool);
  const item = projection.items.find(candidate => candidate.type === "tool" && candidate.tool.id === id);
  if (item?.type === "tool") item.tool = tool;
  else projection.items.push({ type: "tool", tool });
  if (tool.status && terminalToolStatuses.has(tool.status.toLocaleLowerCase())) {
    resolvePermissionsForTool(projection, id);
  }
}

function projectPermission(projection: ACPProjection, frame: Frame) {
  if (frame.kind === "permission" && frame.permission && !projection.permissions.some(permission => permission.id === frame.permission!.id)) {
    const permission = { ...frame.permission };
    projection.permissions.push(permission);
    projection.items.push({ type: "permission", permission });
  }
  if (frame.kind === "permission_resolved" && frame.requestId) {
    resolvePermissionById(projection, frame.requestId);
  }
}

function settleActiveTools(projection: ACPProjection, status: "canceled" | "failed") {
  projection.tools = projection.tools.map((tool) => {
    if (tool.status && terminalToolStatuses.has(tool.status.toLocaleLowerCase())) return tool;
    return { ...tool, status };
  });
  projection.items = projection.items.map((item) => {
    if (item.type === "tool") {
      const current = item.tool;
      if (current.status && terminalToolStatuses.has(current.status.toLocaleLowerCase())) return item;
      return { ...item, tool: { ...current, status } };
    }
    if (item.type === "permission" && !item.resolved) {
      return { ...item, resolved: true };
    }
    return item;
  });
  if (projection.permissions.length) projection.permissions = [];
}

function projectFrame(projection: ACPProjection, frame: Frame, cursor: number, t: Translator) {
  if (frame.kind === "message" && frame.text) {
    projection.message += frame.text;
    const previous = projection.items.at(-1);
    if (previous?.type === "message") previous.text += frame.text;
    else projection.items.push({ type: "message", key: `message-${cursor}`, text: frame.text });
  }
  if (frame.kind === "thought" && frame.text) projection.thoughts += frame.text;
  if (frame.kind === "tool") projectTool(projection, frame, t);
  projectPermission(projection, frame);
  if (frame.kind === "completed") projection.completed = true;
  if (frame.kind === "failed") {
    projection.failed = failureMessage(frame.errorCode, t);
    projection.failureCode = frame.errorCode;
    if (frame.errorCode !== "permission_interrupted") settleActiveTools(projection, "failed");
  }
}

function connectorAuthorizationKey(item: { connectorKind?: string; connectorId?: string; provider?: string }) {
  const kind = item.connectorKind ?? "lark";
  if (kind !== "lark") return `${kind}:${item.connectorId ?? item.provider ?? "connector"}`;
  return `${kind}:${item.provider ?? "enterprise"}`;
}

function projectConnectorAuthorization(projection: ACPProjection, event: ChatConversationEvent) {
  projection.authorizationRequired = true;
  const authorization = parseConnectorAuthorization(event);
  if (!authorization) return;
  const next = projection.authorizationRequests ?? [];
  const key = connectorAuthorizationKey(authorization);
  const index = next.findIndex((item) => item.workspaceId === authorization.workspaceId && connectorAuthorizationKey(item) === key);
  if (index >= 0) next[index] = authorization;
  else next.push(authorization);
  projection.authorizationRequests = next;
}

export function projectACPTurn(events: ChatConversationEvent[], questions: ACPQuestionAnchor[], turnId: string, t: Translator): ACPTurnProjection {
  const pending = questions.length ? orderedACPQuestions(events, questions) : [];
  let projection: ACPProjection | undefined, firstIndex = Infinity, nextQuestion = 0;
  const ensure = (index: number) => {
    if (!projection) { projection = emptyProjection(turnId); firstIndex = index; }
    return projection;
  };
  events.forEach((event, index) => {
    if (nextQuestion < pending.length) {
      const value = ensure(index);
      while (pending[nextQuestion] && pending[nextQuestion].order < event.cursor) value.items.push({ type: "question", id: pending[nextQuestion++].id });
    }
    if (event.type === "connector.authorization_required") projectConnectorAuthorization(ensure(index), event);
    if (event.type === "turn.canceled") { settleActiveTools(ensure(index), "canceled"); return; }
    if (event.type === "turn.failed") { settleActiveTools(ensure(index), "failed"); return; }
    if (event.type !== "agent.acp") return;
    const frame = readFrame(event.data);
    if (frame) projectFrame(ensure(index), frame, event.cursor, t);
  });
  if (nextQuestion < pending.length) {
    const value = ensure(Infinity);
    for (; nextQuestion < pending.length; nextQuestion++) value.items.push({ type: "question", id: pending[nextQuestion].id });
  }
  return { projection, firstIndex };
}

/** 新快照只修改自己拥有的容器和item节点，绝不修改已发布的旧投影。 */
export function appendACPTurn(previous: ACPTurnProjection, events: ChatConversationEvent[], start: number, turnId: string, t: Translator): ACPTurnProjection {
  let projection = previous.projection && {
    ...previous.projection,
    tools: previous.projection.tools.slice(),
    permissions: previous.projection.permissions.slice(),
    items: previous.projection.items.map(item => ({ ...item })),
    ...(previous.projection.authorizationRequests ? { authorizationRequests: previous.projection.authorizationRequests.slice() } : {}),
  };
  let firstIndex = previous.firstIndex;
  const ensure = (index: number) => {
    if (!projection) { projection = emptyProjection(turnId); firstIndex = index; }
    return projection;
  };
  for (let index = start; index < events.length; index++) {
    const event = events[index];
    if (event.type === "connector.authorization_required") projectConnectorAuthorization(ensure(index), event);
    if (event.type === "turn.canceled") { settleActiveTools(ensure(index), "canceled"); continue; }
    if (event.type === "turn.failed") { settleActiveTools(ensure(index), "failed"); continue; }
    if (event.type !== "agent.acp") continue;
    const frame = readFrame(event.data);
    if (frame) projectFrame(ensure(index), frame, event.cursor, t);
  }
  return { projection, firstIndex };
}
