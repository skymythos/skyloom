import { useEffect, useRef } from "react";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useAgentsScope } from "./api-context";
import type { RunDetail, RunToolCall } from "./contract";
import { isRunFinished } from "./query-keys";
import { adaptivePollInterval } from "../query-feedback";
import { POLL_MS } from "./queries";

/** 游标固定在首次入库位置；轮询重新读取已加载页，让并行调用更新同一行。 */
export function useToolCalls(run: RunDetail, nodeId: string, attemptId: string) {
  const { api, root, live } = useAgentsScope();
  const previousStatus = useRef(run.status);
  const query = useInfiniteQuery({
    queryKey: [...root, "tools", run.id, nodeId, attemptId],
    initialPageParam: "",
    queryFn: ({ pageParam }) => api.listToolCalls(run.id, nodeId === "all" ? "" : nodeId, attemptId, pageParam),
    getNextPageParam: (page) => page.nextCursor || undefined,
    refetchInterval: adaptivePollInterval({ baseMs: POLL_MS, maxMs: 30_000, when: (query) => live && !isRunFinished(run.status) && !query.state.error && query.state.data?.pages[0]?.availability !== "unavailable" }),
    refetchIntervalInBackground: false,
  });
  const { refetch } = query;
  useEffect(() => {
    if (previousStatus.current !== run.status) { previousStatus.current = run.status; void refetch(); }
  }, [run.status, refetch]);
  return query;
}

/** 正文只在用户展开且有权限时读取，关闭后立即清理缓存；进行中的结果随状态修订刷新。 */
export function useToolContent(runId: string, call: RunToolCall, enabled: boolean) {
  const { api, root, live } = useAgentsScope();
  return useQuery({
    queryKey: [...root, "tool-content", runId, call.id, call.runtimeGeneration, call.attemptId, call.sequence, call.status],
    queryFn: () => api.getToolCallContent(runId, call.id),
    enabled, retry: false, gcTime: 0,
    refetchInterval: adaptivePollInterval({ baseMs: POLL_MS, maxMs: 30_000, when: () => enabled && live && (call.status === "pending" || call.status === "in_progress") }),
    refetchIntervalInBackground: false,
  });
}

export function toolDuration(call: RunToolCall): number | undefined {
  const start = Date.parse(call.startedAt ?? "");
  const end = Date.parse(call.finishedAt ?? "");
  return Number.isFinite(start) && end >= start ? end - start : undefined;
}

/** ACP 结果同时可能带内容块和原始返回值；文本保留换行，非文本块保留结构。 */
export function readableToolContent(text: string, output = false): string {
  const display = (value: unknown): string => typeof value === "string" ? value : JSON.stringify(value, null, 2);
  try {
    const value: unknown = JSON.parse(text);
    if (output && value && typeof value === "object" && "content" in value && "output" in value && Array.isArray(value.content)) {
      const parts = value.content.map((block: unknown) => {
        if (block && typeof block === "object" && "content" in block && block.content && typeof block.content === "object" && "type" in block.content && block.content.type === "text" && "text" in block.content && typeof block.content.text === "string") return block.content.text;
        return display(block);
      });
      if (value.output !== null && value.output !== undefined) parts.push(display(value.output));
      return parts.length ? parts.join("\n\n") : display(value);
    }
    return display(value);
  } catch { return text; }
}
