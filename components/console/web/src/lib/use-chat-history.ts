import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { QueryClient, QueryKey } from "@tanstack/react-query";
import { useConsoleStateGuard } from "../components/console-state-provider";
import { getChatConversation, getChatEventHistory } from "./http-api";
import { chatHistoryEventBoundary, mergeChatHistoryPage, mergeChatSnapshot } from "./chat-event-projection";
import { applyHistoryEventBatch, historyTurns, readHistoryEventBatches } from "./chat-event-history";
import type { ExecutionEnvironment } from "./execution-environment";
import type { ChatConversationDetail, ChatConversationEventHistoryQuery, ChatConversationHistoryQuery } from "./types";

type Update = (current: ChatConversationDetail) => ChatConversationDetail;
type Options = {
  scope: string; workspaceId: string; conversationId: string; environment: ExecutionEnvironment;
  client: QueryClient; queryKey: QueryKey; detail?: ChatConversationDetail; enabled: boolean;
  messageId?: string; turnId?: string; validate?: (detail: ChatConversationDetail) => void; onLatest?: () => void;
};
type Request = { signal: AbortSignal; valid: () => boolean; assert: () => void; close: () => void; abort: () => void };
type Requests = { create: () => Request };
type Readers = ReturnType<typeof useHistoryReaders>;
type WindowState = { key: string; detail?: ChatConversationDetail; pending: boolean; error?: unknown; baselineIds: string[] };

function useHistoryRequests(scope: string, enabled: boolean): Requests {
  const guard = useConsoleStateGuard();
  const guardRef = useRef(guard); guardRef.current = guard;
  const state = useRef({ scope, enabled, generation: 0 });
  if (state.current.scope !== scope) { state.current.scope = scope; state.current.generation++; }
  state.current.enabled = enabled;
  const controllers = useRef(new Set<AbortController>());
  useEffect(() => () => { state.current.generation++; for (const controller of controllers.current) controller.abort(); controllers.current.clear(); }, [scope, enabled]);
  const create = useCallback(() => {
    const controller = new AbortController(), generation = state.current.generation, access = guardRef.current;
    controllers.current.add(controller);
    const valid = () => {
      if (controller.signal.aborted || !state.current.enabled || state.current.scope !== scope || state.current.generation !== generation) return false;
      try { access(); return true; } catch { return false; }
    };
    return { signal: controller.signal, valid, assert: () => { if (!valid()) throw new DOMException("History request canceled", "AbortError"); },
      close: () => controllers.current.delete(controller), abort: () => controller.abort() };
  }, [scope]);
  return useMemo(() => ({ create }), [create]);
}

function useHistoryReaders(options: Options): { page: (query: ChatConversationHistoryQuery, request: Request) => Promise<ChatConversationDetail>; events: (query: ChatConversationEventHistoryQuery, request: Request) => ReturnType<typeof getChatEventHistory> } {
  const validate = useRef(options.validate); validate.current = options.validate;
  const hosted = options.detail?.conversation.type === "assistant_chat";
  return useMemo(() => ({
    page: async (query, request) => {
      request.assert();
      const page = await getChatConversation(options.workspaceId, options.conversationId, options.environment, query, request.signal);
      request.assert();
      if (page.conversation.id !== options.conversationId || page.conversation.workspaceId !== options.workspaceId) throw new Error("History scope mismatch");
      validate.current?.(page);
      if (query.messageId && !page.messages.some(message => message.id === query.messageId)) throw new Error("History message missing");
      if (query.before && (!page.history || page.history.hasOlderMessages && (!page.history.nextBefore || !historyCursorBefore(page.history.nextBefore, query.before, hosted)))) throw new Error("History page did not advance");
      return mergeChatSnapshot(undefined, page);
    },
    events: async (query, request) => {
      request.assert();
      const page = await getChatEventHistory(options.workspaceId, options.conversationId, query, options.environment, request.signal);
      request.assert();
      if (page.throughCursor !== query.throughCursor) throw new Error("History snapshot mismatch");
      return page;
    },
  }), [options.workspaceId, options.conversationId, options.environment, hosted]);
}

function historyCursorBefore(next: { ordinal: number; id: string }, before: { ordinal: number; id: string }, hosted: boolean) {
  // PG 的极旧/极远日期以 0 表示按 ID 定位，ID 字典序不代表交付时间顺序。
  if (hosted && (next.ordinal === 0 || before.ordinal === 0)) return next.id !== before.id;
  return next.ordinal < before.ordinal || next.ordinal === before.ordinal && next.id < before.id;
}

function useHistoryWindow(options: Options, readers: Readers, requests: Requests) {
  const [state, setState] = useState<WindowState>();
  const [forced, setForced] = useState<{ scope: string; id: string; revision: number }>();
  const [dismissed, setDismissed] = useState("");
  const [retry, setRetry] = useState(0);
  const forcedId = forced?.scope === options.scope ? forced.id : undefined;
  const id = forcedId ?? options.messageId;
  const turnId = id ? undefined : options.turnId;
  const externalKey = JSON.stringify([options.scope, options.messageId, options.turnId]);
  const key = JSON.stringify([options.scope, id, turnId, forcedId ? forced?.revision : 0]);
  const sourceId = id ?? options.detail?.turns?.find(turn => turn.id === turnId)?.messageId;
  const wanted = Boolean(options.enabled && options.detail?.history && (id || turnId) && (forcedId || dismissed !== externalKey)
    && (!sourceId || !options.detail.history.pageMessageIds.includes(sourceId)));
  const active = wanted && state?.key === key ? state : undefined;
  useEffect(() => {
    if (!wanted || !id && !turnId || active?.detail) return;
    const request = requests.create();
    setState({ key, pending: true, baselineIds: options.detail?.messages.map(message => message.id) ?? [] });
    void readers.page({ limit: 50, ...(id ? { messageId: id } : { turnId }) }, request).then(detail => {
      if (request.valid()) setState(current => current?.key === key ? { ...current, detail, pending: false } : current);
    }).catch(error => {
      if (request.valid()) setState(current => current?.key === key ? { ...current, pending: false, error } : current);
    }).finally(request.close);
    return request.abort;
  }, [wanted, key, id, turnId, retry, readers, requests]);
  const write = useCallback((update: Update) => setState(current => current?.key === key && current.detail ? { ...current, detail: update(current.detail) } : current), [key]);
  return { key: wanted ? key : undefined, detail: active?.detail, pending: wanted && (!active || active.pending), error: active?.error, write,
    retry: () => setRetry(value => value + 1),
    open: (messageId: string) => { setForced(current => ({ scope: options.scope, id: messageId, revision: (current?.revision ?? 0) + 1 })); },
    latest: () => { setDismissed(externalKey); setForced(undefined); setState(undefined); options.onLatest?.(); },
    hasNewMessages: Boolean(active?.detail && options.detail?.messages.some(message => !active.baselineIds.includes(message.id))),
    dismissed: Boolean((id || turnId) && !wanted && dismissed === externalKey),
  };
}

function usePageEvents(detail: ChatConversationDetail | undefined, key: string, readers: Readers, requests: Requests, write: (update: Update) => void, enabled: boolean) {
  const [failure, setFailure] = useState<{ key: string; error: unknown }>();
  const [retry, setRetry] = useState(0);
  const boundary = detail ? chatHistoryEventBoundary(detail) : 0;
  const turns = detail ? historyTurns(detail).join("\0") : "";
  const jobKey = JSON.stringify([key, boundary, turns]);
  const incomplete = Boolean(detail?.history && !detail.history.eventsComplete);
  useEffect(() => {
    if (!enabled || !detail || !incomplete) return;
    const request = requests.create();
    setFailure(undefined);
    void readHistoryEventBatches(detail, query => readers.events(query, request), batch => {
      if (request.valid()) write(current => historyTurns(current).join("\0") === turns ? applyHistoryEventBatch(current, batch) : current);
    }).catch(error => { if (request.valid()) setFailure({ key: jobKey, error }); }).finally(request.close);
    return request.abort;
  }, [enabled, incomplete, jobKey, retry, readers, requests, write]);
  return { incomplete, error: failure?.key === jobKey ? failure.error : undefined, retry: () => setRetry(value => value + 1) };
}

function useEarlierPage(detail: ChatConversationDetail | undefined, key: string, readers: Readers, requests: Requests, write: (update: Update) => void) {
  const [state, setState] = useState<{ key: string; pending?: boolean; error?: unknown }>();
  const busy = useRef<Request | undefined>(undefined);
  const prepared = useRef<{ key: string; before: string; detail: ChatConversationDetail } | undefined>(undefined);
  const progressKey = JSON.stringify([key, detail?.history?.snapshotCursor]);
  const accepted = useRef({ key: progressKey, cursors: new Set<string>() });
  if (accepted.current.key !== progressKey) accepted.current = { key: progressKey, cursors: new Set() };
  useEffect(() => {
    if (prepared.current?.key !== key) prepared.current = undefined;
    setState(current => current?.key === key && current.pending ? { key } : current);
    // Activity隐藏只取消在途读取；同scope重新显示仍可续读已确认页，真正卸载由React释放ref。
    return () => { busy.current?.abort(); busy.current = undefined; };
  }, [key]);
  const load = async () => {
    const before = detail?.history?.nextBefore;
    if (!detail?.history?.hasOlderMessages || !before || busy.current?.valid()) return;
    const request = requests.create();
    busy.current = request;
    setState({ key, pending: true });
    try {
      const cursor = JSON.stringify(before);
      const progress = accepted.current;
      const page = prepared.current?.key === key && prepared.current.before === cursor ? prepared.current
        : { key, before: cursor, detail: await readers.page({ limit: 50, before }, request) };
      request.assert();
      if (detail.conversation.type === "assistant_chat" && (before.ordinal === 0 || page.detail.history?.nextBefore?.ordinal === 0)) {
        const ids = page.detail.history?.pageMessageIds ?? [], next = page.detail.history?.nextBefore;
        // SSE/HTTP 可以提前送达本页消息；用已接受的请求边界防循环，允许正文去重。
        if (page.detail.history?.hasOlderMessages && (!ids.length || next?.id !== ids[0] || progress.cursors.has(JSON.stringify(next)))) throw new Error("History page did not advance");
      }
      prepared.current = page;
      await readHistoryEventBatches(page.detail, query => readers.events(query, request), batch => {
        request.assert();
        page.detail = applyHistoryEventBatch(page.detail, batch);
      });
      request.assert();
      write(current => JSON.stringify(current.history?.nextBefore) === cursor ? mergeChatHistoryPage(current, page.detail) : current);
      progress.cursors.add(cursor);
      prepared.current = undefined;
      if (request.valid()) setState({ key });
    } catch (error) { if (request.valid()) setState({ key, error }); }
    finally { if (busy.current === request) busy.current = undefined; request.close(); }
  };
  return { load, pending: state?.key === key && Boolean(state.pending), error: state?.key === key ? state.error : undefined };
}

/** canonical 最近页与来源历史窗口分开；历史读取永远不推进 SSE 实时 cursor。 */
export function useChatHistory(options: Options) {
  const requests = useHistoryRequests(options.scope, options.enabled);
  const readers = useHistoryReaders(options);
  const window = useHistoryWindow(options, readers, requests);
  const detail = window.detail ?? options.detail;
  const keyHash = JSON.stringify(options.queryKey);
  const queryKey = useMemo(() => options.queryKey, [keyHash]);
  const canonicalWrite = useCallback((update: Update) => options.client.setQueryData<ChatConversationDetail>(queryKey, current => current ? update(current) : current), [options.client, queryKey]);
  const write = window.detail ? window.write : canonicalWrite;
  const key = window.key ?? options.scope;
  const events = usePageEvents(detail, key, readers, requests, write, options.enabled);
  const earlier = useEarlierPage(detail, key, readers, requests, write);
  return { detail, windowKey: window.key, viewingPast: Boolean(window.key), loading: window.pending || earlier.pending, error: window.error ?? earlier.error,
    loadOlder: earlier.load, hasOlder: Boolean(detail?.history?.hasOlderMessages), eventsIncomplete: events.incomplete,
    eventsError: events.error, retryEvents: events.retry, retry: window.error ? window.retry : earlier.load,
    openMessage: window.open, returnLatest: window.latest, hasNewMessages: window.hasNewMessages, dismissedSource: window.dismissed,
  };
}
