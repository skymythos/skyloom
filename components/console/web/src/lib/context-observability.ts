import { contextSnapshots, isToolCall } from "./observability-execution";
import type {
  ObservabilityContentRecord,
  ObservabilitySpan,
  TaskObservabilityContent,
  TaskObservabilityOverview,
  TaskObservabilityTrace,
} from "./types";

type ContextProvenance = "measured" | "estimated" | "reconstructed" | "unavailable";

interface ContextBreakdownSegment {
  category: string;
  tokens: number;
}

export interface ContextRequest {
  requestId: string;
  modelCallId?: string;
  index: number;
  startedAt: string;
  endedAt?: string;
  model?: string;
  provider?: string;
  sessionId?: string;
  turnSpanId?: string;
  workNodeId?: string;
  attempt?: number;
  usedTokens?: number;
  capacityTokens?: number;
  inputTokens?: number;
  outputTokens?: number;
  cacheReadTokens?: number;
  costUsd?: number;
  breakdown: ContextBreakdownSegment[];
  source: "model" | "turn";
  startSeq?: number;
  endSeq?: number;
  toolCallIds: string[];
  contentIds: string[];
  provenance: ContextProvenance;
}

interface ContextTool {
  requestId: string;
  spanId: string;
  toolCallId?: string;
  name: string;
  status: string;
  startedAt: string;
  endedAt?: string;
  durationMs: number;
  startSeq?: number;
  endSeq?: number;
  input?: string;
  output?: string;
  contentIds: string[];
  provenance: ContextProvenance;
}

export interface ContextItem {
  id: string;
  requestId: string;
  kind: "tool" | "category" | "message" | "system" | "injection";
  category?: string;
  name: string;
  meta?: string;
  tokens: number;
  status?: string;
  spanId?: string;
  contentId?: string;
  body?: string;
  provenance: ContextProvenance;
}

interface ContextEvent {
  kind: "compact" | "prune" | "model_switch" | "cleanup";
  at: string;
  requestId?: string;
  deltaTokens: number;
  source: "event" | "inferred";
}

export interface ContextFileActivity {
  path: string;
  operation: "read" | "write" | "edit" | "search";
  requestId?: string;
  count: number;
}

export interface ContextAgentUsage {
  agentId: string;
  requests: number;
  usedTokens: number;
}

interface ContextCoverage {
  totalLLMCalls: number;
  withContext: number;
  withBreakdown: number;
  withContent: number;
  contentEnabled: boolean;
  contentAuthorized: boolean;
}

export interface ContextReport {
  taskId?: string;
  runId?: string;
  traceId?: string;
  workNodeId?: string;
  attempt?: number;
  availability: string;
  coverage: ContextCoverage;
  requests: ContextRequest[];
  items: ContextItem[];
  events: ContextEvent[];
  warnings: string[];
  total?: number;
  offset?: number;
  limit?: number;
}


function sortRequests(a: ContextRequest, b: ContextRequest) {
  if (a.startSeq !== undefined && b.startSeq !== undefined) return a.startSeq - b.startSeq;
  return Date.parse(a.startedAt) - Date.parse(b.startedAt);
}

function withinScope(span: { workNodeId?: string; attempt?: number }, workNodeId?: string, attempt?: number) {
  if (workNodeId && span.workNodeId !== workNodeId) return false;
  if (attempt && span.attempt !== attempt) return false;
  return true;
}

function nearestTool(tools: ContextTool[], content: ObservabilityContentRecord) {
  const at = Date.parse(content.capturedAt);
  if (!Number.isFinite(at)) return undefined;
  let best: ContextTool | undefined;
  let distance = Number.POSITIVE_INFINITY;
  for (const tool of tools) {
    const started = Date.parse(tool.startedAt);
    const ended = tool.endedAt ? Date.parse(tool.endedAt) : started;
    if (!Number.isFinite(started) || !Number.isFinite(ended)) continue;
    const current = at < started ? started - at : at > ended ? at - ended : 0;
    if (current < distance) {
      best = tool;
      distance = current;
    }
  }
  // 正文与工具时间的跨度不应超过一个工具调用的合理窗口；否则不硬挂。
  return distance <= 30_000 ? best : undefined;
}

function firstRequestAfter(requests: ContextRequest[], at: number) {
  return requests.find((request) => Date.parse(request.startedAt) >= at);
}

function lastRequestBefore(requests: ContextRequest[], at: number) {
  return [...requests].reverse().find((request) => Date.parse(request.startedAt) <= at);
}

/**
 * 从现有 OTel Trace 投影构造上下文观测数据。
 * 不新增采集点：请求来自 llm.call，工具来自 tool.call，正文来自受控内容记录。
 * Greptime 路径没有 seq 时按时间窗归并，并标记 reconstructed。
 */
export function buildContextReport(input: {
  trace?: TaskObservabilityTrace;
  overview?: TaskObservabilityOverview;
  content?: TaskObservabilityContent;
  workNodeId?: string;
  attempt?: number;
}): ContextReport {
  const spans = (input.trace?.spans ?? []).filter((span) => withinScope(span, input.workNodeId, input.attempt));
  const snapshots = contextSnapshots(spans);
  const modelSnapshots = snapshots.filter((snapshot) => snapshot.kind === "model");
  const turnSnapshots = snapshots.filter((snapshot) => snapshot.kind === "turn");

  const requests: ContextRequest[] = (modelSnapshots.length ? modelSnapshots : turnSnapshots).map((snapshot, index) => ({
    requestId: snapshot.span.id,
    modelCallId: snapshot.span.modelCallId,
    index: index + 1,
    startedAt: snapshot.span.startedAt,
    endedAt: snapshot.span.endedAt,
    model: snapshot.span.modelId,
    provider: snapshot.span.providerId,
    sessionId: snapshot.span.sessionId,
    turnSpanId: snapshot.span.parentId,
    workNodeId: snapshot.span.workNodeId,
    attempt: snapshot.span.attempt,
    usedTokens: snapshot.used,
    capacityTokens: snapshot.capacity,
    inputTokens: snapshot.span.tokens?.input,
    outputTokens: snapshot.span.tokens?.output,
    cacheReadTokens: snapshot.span.tokens?.cacheRead,
    costUsd: snapshot.span.cost?.totalUsd,
    breakdown: snapshot.breakdown,
    source: snapshot.kind,
    startSeq: snapshot.span.startSeq,
    endSeq: snapshot.span.endSeq,
    toolCallIds: [],
    contentIds: [],
    provenance: "measured" as const,
  })).sort(sortRequests).map((request, index) => ({ ...request, index: index + 1 }));

  const contentBySpanId = new Map<string, ObservabilityContentRecord[]>();
  for (const record of input.content?.items ?? []) {
    if (!withinScope(record, input.workNodeId, input.attempt)) continue;
    if (!record.spanId) continue;
    const existing = contentBySpanId.get(record.spanId) ?? [];
    existing.push(record);
    contentBySpanId.set(record.spanId, existing);
  }

  const tools = spans.filter(isToolCall).sort((a, b) => Date.parse(a.startedAt) - Date.parse(b.startedAt)).map((span) => {
    const matched = contentBySpanId.get(span.id) ?? [];
    return {
      requestId: "",
      spanId: span.id,
      toolCallId: span.toolCallId,
      name: span.attributes?.["gen_ai.tool.name"] || span.attributes?.["fusion.tool.name"] || span.name,
      status: span.status,
      startedAt: span.startedAt,
      endedAt: span.endedAt,
      durationMs: span.durationMs,
      startSeq: span.startSeq,
      endSeq: span.endSeq,
      input: matched.find((record) => record.role === "tool_request")?.body,
      output: matched.find((record) => record.role === "tool_result")?.body,
      contentIds: matched.map((record) => record.id),
      provenance: (matched.length ? "measured" : "reconstructed") as ContextProvenance,
    };
  });

  for (const tool of tools) {
    const toolEnd = tool.endedAt ? Date.parse(tool.endedAt) : Date.parse(tool.startedAt);
    const toolSeq = tool.endSeq ?? tool.startSeq;
    const bySeq = toolSeq !== undefined
      ? requests.find((request) => request.startSeq !== undefined && request.startSeq > toolSeq)
      : undefined;
    const byTime = requests.find((request) => Date.parse(request.startedAt) >= toolEnd);
    const target = bySeq ?? byTime ?? requests[requests.length - 1];
    if (!target) continue;
    tool.requestId = target.requestId;
    if (!target.toolCallIds.includes(tool.spanId)) target.toolCallIds.push(tool.spanId);
    for (const id of tool.contentIds) if (!target.contentIds.includes(id)) target.contentIds.push(id);
    if (!bySeq) tool.provenance = "reconstructed";
  }

  // 非工具正文：prompt 归到其后的第一个请求，response 归到其前最近的请求。
  const messageRecords = (input.content?.items ?? []).filter(
    (record) => record.role !== "tool_request" && record.role !== "tool_result",
  );
  for (const record of messageRecords) {
    if (!withinScope(record, input.workNodeId, input.attempt)) continue;
    const at = Date.parse(record.capturedAt);
    if (!Number.isFinite(at) || requests.length === 0) continue;
    const byModelCall = record.modelCallId ? requests.find((request) => request.modelCallId === record.modelCallId) : undefined;
    const byTurn = record.spanId ? requests.find((request) => request.turnSpanId === record.spanId) : undefined;
    const target = byModelCall ?? byTurn ?? (record.role === "prompt" ? firstRequestAfter(requests, at) : lastRequestBefore(requests, at));
    if (target && !target.contentIds.includes(record.id)) target.contentIds.push(record.id);
  }

  const items: ContextItem[] = [];
  for (const request of requests) {
    const requestTools = tools.filter((tool) => tool.requestId === request.requestId);
    const toolTokens = request.breakdown.find((segment) => segment.category === "tool_results")?.tokens;
    const share = requestTools.length && toolTokens ? Math.max(1, Math.round(toolTokens / requestTools.length)) : 0;
    for (const tool of requestTools) {
      items.push({
        id: `${request.requestId}-tool-${tool.spanId}`,
        requestId: request.requestId,
        kind: "tool",
        category: "tool_results",
        name: tool.name,
        meta: `${Math.max(tool.durationMs, 0)}ms`,
        tokens: share,
        status: tool.status,
        spanId: tool.spanId,
        body: [tool.input, tool.output].filter(Boolean).join("\n\n"),
        provenance: tool.provenance,
      });
    }
    const requestRecords = messageRecords.filter((record) => request.contentIds.includes(record.id));
    for (const segment of request.breakdown) {
      if (segment.category === "tool_results") continue;
      const bodies = requestRecords
        .filter((record) => {
          if (segment.category === "system_prompt") return record.role === "system";
          if (segment.category === "user_messages") return record.role === "prompt";
          if (segment.category === "assistant_messages") return record.role === "response";
          if (segment.category === "messages") return record.role === "prompt" || record.role === "response";
          return false;
        })
        .map((record) => record.body)
        .filter(Boolean);
      items.push({
        id: `${request.requestId}-category-${segment.category}`,
        requestId: request.requestId,
        kind: segment.category === "messages" || segment.category === "user_messages" || segment.category === "assistant_messages" ? "message" : segment.category === "system_prompt" ? "system" : "injection",
        category: segment.category,
        name: segment.category,
        tokens: segment.tokens,
        body: bodies.length ? bodies.join("\n\n---\n\n") : undefined,
        provenance: bodies.length ? "measured" : "estimated",
      });
    }
  }

  const events: ContextEvent[] = [];
  for (const span of spans) {
    for (const spanEvent of span.events ?? []) {
      const kind = spanEvent.name.includes("compacted") || spanEvent.name.includes("compact")
        ? "compact"
        : spanEvent.name.includes("prune") || spanEvent.name.includes("cleanup")
          ? "prune"
          : undefined;
      if (!kind) continue;
      const delta = Number(spanEvent.attributes?.["fusion.context.delta_tokens"] ?? spanEvent.attributes?.["fusion.context.compaction.delta_tokens"]);
      events.push({
        kind,
        at: spanEvent.timestamp ?? span.startedAt,
        requestId: span.id,
        deltaTokens: Number.isFinite(delta) ? delta : 0,
        source: "event",
      });
    }
  }
  for (let index = 1; index < requests.length; index++) {
    const previous = requests[index - 1];
    const current = requests[index];
    if (previous.usedTokens === undefined || current.usedTokens === undefined) continue;
    const delta = current.usedTokens - previous.usedTokens;
    if (delta <= -5_000 && current.usedTokens <= previous.usedTokens * 0.85) {
      const hasMeasured = events.some((event) => event.source === "event" && Math.abs(Date.parse(event.at) - Date.parse(current.startedAt)) < 10_000);
      if (hasMeasured) continue;
      events.push({
        kind: "compact",
        at: current.startedAt,
        requestId: current.requestId,
        deltaTokens: delta,
        source: "inferred",
      });
    }
  }

  const coverage: ContextCoverage = {
    totalLLMCalls: modelSnapshots.length || requests.length,
    withContext: requests.filter((request) => request.usedTokens !== undefined).length,
    withBreakdown: requests.filter((request) => request.breakdown.length > 0).length,
    withContent: messageRecords.length + tools.filter((tool) => tool.contentIds.length > 0).length,
    contentEnabled: Boolean(input.content && input.content.items.length > 0),
    contentAuthorized: Boolean(input.content && input.content.items.length > 0),
  };

  const sourceWarnings = (input.trace?.warnings?.length ? input.trace.warnings : (input.overview?.warnings ?? []));
  const warnings = [
    ...sourceWarnings,
    ...(input.content?.warnings ?? []),
  ].filter((value, index, all) => Boolean(value) && all.indexOf(value) === index);
  if (requests.length && coverage.withBreakdown === 0) warnings.push("context_breakdown_missing");

  return {
    taskId: input.trace?.taskId ?? input.overview?.taskId,
    traceId: input.trace?.traceId ?? input.overview?.traceId,
    workNodeId: input.workNodeId,
    attempt: input.attempt,
    availability: input.trace?.availability ?? input.overview?.availability ?? "partial",
    coverage,
    requests,
    items,
    events,
    warnings,
  };
}

/**
 * 服务端 task-context 只返回内容引用；正文仍由独立 reveal 接口提供。
 * 这里把已授权的内容正文合并回工具/分类条目，避免两套装配结果不一致。
 */
export function mergeContextContent(report: ContextReport, content?: TaskObservabilityContent): ContextReport {
  if (!content?.items.length) return report;
  const recordsBySpan = new Map<string, ObservabilityContentRecord[]>();
  for (const record of content.items) {
    if (!record.spanId) continue;
    const existing = recordsBySpan.get(record.spanId) ?? [];
    existing.push(record);
    recordsBySpan.set(record.spanId, existing);
  }
  const items = report.items.map((item) => {
    if (item.kind === "tool" && item.spanId) {
      const matched = recordsBySpan.get(item.spanId) ?? [];
      if (!matched.length) return item;
      const bodies = matched.map((record) => record.body).filter(Boolean);
      return { ...item, contentIds: matched.map((record) => record.id), body: bodies.join("\n\n"), provenance: "measured" as const };
    }
    if (!item.category) return item;
    const bodies = content.items
      .filter((record) => {
        if (record.role === "tool_request" || record.role === "tool_result") return false;
        if (item.category === "system_prompt") return record.role === "system";
        if (item.category === "user_messages") return record.role === "prompt";
        if (item.category === "assistant_messages") return record.role === "response";
        if (item.category === "messages") return record.role === "prompt" || record.role === "response";
        return false;
      })
      .filter((record) => !record.spanId || record.spanId === report.requests.find((request) => request.requestId === item.requestId)?.turnSpanId)
      .map((record) => record.body)
      .filter(Boolean);
    return bodies.length ? { ...item, body: bodies.join("\n\n---\n\n"), provenance: "measured" as const } : item;
  });
  return { ...report, items };
}

function operationForTool(name: string): ContextFileActivity["operation"] | undefined {
  const value = name.toLowerCase();
  if (value.includes("read") || value.includes("cat")) return "read";
  if (value.includes("write")) return "write";
  if (value.includes("edit") || value.includes("patch")) return "edit";
  if (value.includes("grep") || value.includes("search") || value.includes("glob")) return "search";
  return undefined;
}

/** 从已授权的工具内容中提取文件活动；没有结构化路径时不猜测。 */
export function deriveFileActivity(
  trace: TaskObservabilityTrace | undefined,
  content: TaskObservabilityContent | undefined,
  requests: ContextRequest[],
): ContextFileActivity[] {
  if (!content?.items.length) return [];
  const toolSpan = new Map((trace?.spans ?? []).filter((span) => span.name === "tool.call").map((span) => [span.id, span]));
  const requestByTool = new Map<string, string>();
  for (const request of requests) {
    for (const toolCallId of request.toolCallIds) requestByTool.set(toolCallId, request.requestId);
  }
  const activities = new Map<string, ContextFileActivity>();
  for (const record of content.items) {
    if (record.role !== "tool_request" || !record.body) continue;
    const span = record.spanId ? toolSpan.get(record.spanId) : undefined;
    const toolName = span?.attributes?.["fusion.tool.name"] || span?.attributes?.["gen_ai.tool.name"] || "";
    const operation = operationForTool(toolName);
    if (!operation) continue;
    let parsed: unknown;
    try { parsed = JSON.parse(record.body); } catch { continue; }
    const paths: string[] = [];
    if (parsed && typeof parsed === "object") {
      const value = parsed as Record<string, unknown>;
      for (const key of ["path", "file_path", "filePath", "target_file"]) {
        if (typeof value[key] === "string") paths.push(value[key]);
      }
      if (Array.isArray(value.paths)) paths.push(...value.paths.filter((item): item is string => typeof item === "string"));
    }
    for (const path of paths) {
      if (!path || path.length > 512) continue;
      const key = `${operation}:${path}`;
      const existing = activities.get(key);
      if (existing) existing.count += 1;
      else activities.set(key, { path, operation, requestId: record.spanId ? requestByTool.get(record.spanId) : undefined, count: 1 });
    }
  }
  return [...activities.values()].sort((a, b) => b.count - a.count || a.path.localeCompare(b.path)).slice(0, 100);
}

/** 按 Agent 执行身份聚合请求；没有身份时不按名称猜。 */
export function deriveAgentUsage(trace: TaskObservabilityTrace | undefined, requests: ContextRequest[]): ContextAgentUsage[] {
  const spans = new Map((trace?.spans ?? []).map((span) => [span.id, span]));
  const agents = new Map<string, ContextAgentUsage>();
  for (const request of requests) {
    const agentId = spans.get(request.requestId)?.agentExecutionId;
    if (!agentId) continue;
    const existing = agents.get(agentId) ?? { agentId, requests: 0, usedTokens: 0 };
    existing.requests += 1;
    existing.usedTokens += request.usedTokens ?? 0;
    agents.set(agentId, existing);
  }
  return [...agents.values()].sort((a, b) => b.requests - a.requests);
}
