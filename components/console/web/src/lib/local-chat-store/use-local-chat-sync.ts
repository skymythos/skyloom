import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { QueryClient } from "@tanstack/react-query";
import { mergeChatSnapshot } from "../chat-event-projection";
import { chatQueryKey } from "../execution-environment";
import type { ChatConversationDetail, ChatConversationTurn } from "../types";
import { getLocalChatStore, type LocalChatStoreClient } from "./client";
import { overlayOutboxOnSnapshot } from "./outbox-projection";
import { OutboxRunner, type OutboxDispatchFn } from "./outbox-runner";
import { buildScopeKey, STREAM_CHECKPOINT_INTERVAL_MS, type StoredOutboxMutation } from "./protocol";

const TERMINAL_STATUSES = new Set(["succeeded", "failed", "canceled"]);

function hasActiveTurn(turns?: ChatConversationTurn[]): boolean {
  return Boolean(turns?.some((turn) => turn.status === "running" || turn.status === "queued"));
}

function terminalSignature(turns?: ChatConversationTurn[]): string {
  if (!turns?.length) return "";
  return turns
    .filter((turn) => TERMINAL_STATUSES.has(turn.status))
    .map((turn) => `${turn.id}:${turn.status}:${turn.revision ?? 0}`)
    .join("|");
}

function scheduleIdle(fn: () => void, delayMs: number): () => void {
  const timer = setTimeout(() => {
    const win = typeof window !== "undefined" ? (window as Window & { requestIdleCallback?: (cb: () => void) => number; cancelIdleCallback?: (id: number) => void }) : undefined;
    if (win?.requestIdleCallback) {
      win.requestIdleCallback(fn);
    } else {
      fn();
    }
  }, delayMs);
  return () => clearTimeout(timer);
}

export interface UseLocalChatSyncOptions {
  enabled: boolean;
  userId?: string;
  workspaceId: string;
  environmentKey: string;
  environmentId?: string;
  conversationId: string;
  cloudStopped: boolean;
  queryClient: QueryClient;
  serverDetail?: ChatConversationDetail;
  dispatchOutbox?: OutboxDispatchFn;
  onServerAccepted?: (item: StoredOutboxMutation, detail: ChatConversationDetail) => void;
  storeOverride?: LocalChatStoreClient;
}

export function useLocalChatSync(options: UseLocalChatSyncOptions) {
  const {
    enabled,
    userId,
    workspaceId,
    environmentKey,
    environmentId,
    conversationId,
    cloudStopped,
    queryClient,
    serverDetail,
    dispatchOutbox,
    onServerAccepted,
    storeOverride,
  } = options;

  const store = useMemo(
    () => (enabled ? storeOverride ?? getLocalChatStore(userId) : undefined),
    [enabled, storeOverride, userId],
  );
  const scopeKey = useMemo(() => buildScopeKey(workspaceId, environmentKey), [workspaceId, environmentKey]);
  const [outboxItems, setOutboxItems] = useState<StoredOutboxMutation[]>([]);
  const [hydratedState, setHydratedState] = useState<{ key: string; detail?: ChatConversationDetail }>();
  const currentKey = `${scopeKey}\0${conversationId}`;

  const hydratedDetailRef = useRef<{ key: string; detail: ChatConversationDetail } | undefined>(undefined);
  hydratedDetailRef.current = hydratedState?.detail
    ? { key: hydratedState.key, detail: hydratedState.detail }
    : undefined;
  const settledRenderKeysRef = useRef<{ key: string; map: Map<string, string> }>({ key: "", map: new Map() });
  if (settledRenderKeysRef.current.key !== currentKey) {
    settledRenderKeysRef.current = { key: currentKey, map: new Map() };
  }
  const latestDetailRef = useRef<ChatConversationDetail | undefined>(undefined);
  latestDetailRef.current = serverDetail;
  const lastSavedCursorRef = useRef<{ key: string; signature: string }>({ key: "", signature: "" });
  const prevTerminalSigRef = useRef<string>("");
  const dispatchRef = useRef(dispatchOutbox);
  dispatchRef.current = dispatchOutbox;
  const onAcceptedRef = useRef(onServerAccepted);
  onAcceptedRef.current = onServerAccepted;

  const refreshOutbox = useCallback(async () => {
    if (!store || !workspaceId) {
      setOutboxItems([]);
      return;
    }
    const list = await store.listOutbox(scopeKey, conversationId || undefined);
    setOutboxItems(conversationId ? list : list.filter((item) => item.conversationId.startsWith("draft-conv:")));
  }, [store, scopeKey, workspaceId, conversationId]);

  // 1. 切换会话或挂载时先从 IndexedDB 秒级水合历史快照与 Outbox
  useEffect(() => {
    if (!store || !workspaceId) {
      setHydratedState(undefined);
      setOutboxItems([]);
      return;
    }
    let canceled = false;
    void refreshOutbox();
    if (!conversationId) {
      setHydratedState(undefined);
      return;
    }
    const queryKey = chatQueryKey(workspaceId, conversationId, environmentKey);
    const existingMemory = queryClient.getQueryData<ChatConversationDetail>(queryKey);
    if (existingMemory) {
      setHydratedState({ key: currentKey, detail: existingMemory });
    }
    void store.hydrateConversation(scopeKey, workspaceId, conversationId).then((snapshot) => {
      if (canceled) return;
      if (!snapshot) {
        setHydratedState((prev) => (prev?.key === currentKey ? prev : { key: currentKey, detail: undefined }));
        return;
      }
      const healedDetail = snapshot.detail;
      const queryState = queryClient.getQueryState<ChatConversationDetail>(queryKey);
      let effectiveHydrated = healedDetail;
      if (queryState?.data) {
        effectiveHydrated = mergeChatSnapshot(healedDetail, queryState.data);
        queryClient.setQueryData<ChatConversationDetail>(queryKey, (current) =>
          current ? mergeChatSnapshot(healedDetail, current) : healedDetail,
        );
      } else if (queryState?.status !== "error") {
        queryClient.setQueryData(queryKey, healedDetail);
      }
      setHydratedState((prev) => (prev?.key === currentKey && prev.detail ? prev : { key: currentKey, detail: effectiveHydrated }));
    });
    return () => {
      canceled = true;
    };
  }, [store, scopeKey, workspaceId, environmentKey, conversationId, currentKey, queryClient, refreshOutbox]);

  // 2. 订阅跨标签页同步通知
  useEffect(() => {
    if (!store) return;
    return store.subscribe((notice) => {
      if (notice.kind === "purged") {
        setOutboxItems([]);
        setHydratedState(undefined);
        return;
      }
      if (notice.scopeKey !== scopeKey) return;
      if (notice.kind === "outbox") {
        void refreshOutbox();
      } else if (notice.kind === "snapshot" && notice.conversationId === conversationId) {
        void store.hydrateConversation(scopeKey, workspaceId, conversationId).then((snap) => {
          if (!snap) return;
          const queryKey = chatQueryKey(workspaceId, conversationId, environmentKey);
          const queryState = queryClient.getQueryState<ChatConversationDetail>(queryKey);
          if (queryState?.status !== "error" || queryState.data) {
            queryClient.setQueryData<ChatConversationDetail>(queryKey, (current) =>
              mergeChatSnapshot(current, snap.detail),
            );
          }
          setHydratedState((prev) => ({
            key: currentKey,
            detail: prev?.key === currentKey ? mergeChatSnapshot(prev.detail, snap.detail) : snap.detail,
          }));
        });
      }
    });
  }, [store, scopeKey, workspaceId, environmentKey, conversationId, currentKey, queryClient, refreshOutbox]);

  // 3. OutboxRunner 单写者后台投递
  const runnerRef = useRef<OutboxRunner | undefined>(undefined);
  useEffect(() => {
    if (!store || !workspaceId || !dispatchRef.current) {
      runnerRef.current?.dispose();
      runnerRef.current = undefined;
      return;
    }
    const runner = new OutboxRunner(store, scopeKey, (req) => dispatchRef.current!(req), {
      onMutationUpdated: () => {
        void refreshOutbox();
      },
      onServerAccepted: async (item, detail) => {
        const targetKey = chatQueryKey(workspaceId, detail.conversation.id, environmentKey);
        const targetSyncKey = `${scopeKey}\0${detail.conversation.id}`;
        const memoryBase = queryClient.getQueryData<ChatConversationDetail>(targetKey);
        const hydratedBase = hydratedDetailRef.current?.key === targetSyncKey ? hydratedDetailRef.current.detail : undefined;
        const storedBase = memoryBase ?? hydratedBase ?? (await store.hydrateConversation(scopeKey, workspaceId, detail.conversation.id))?.detail;
        const merged = mergeChatSnapshot(storedBase, detail);
        if (item.acceptedMessageId) {
          if (settledRenderKeysRef.current.key === targetSyncKey) {
            settledRenderKeysRef.current.map.set(item.acceptedMessageId, item.clientRenderKey);
          }
        }
        queryClient.setQueryData(targetKey, merged);
        if (targetSyncKey === currentKey) {
          setHydratedState({ key: targetSyncKey, detail: merged });
        }
        await store.saveConversationSnapshot(scopeKey, merged, environmentId);
        onAcceptedRef.current?.(item, merged);
        void refreshOutbox();
      },
    });
    runnerRef.current = runner;
    void runner.flush();
    return () => {
      runner.dispose();
      if (runnerRef.current === runner) runnerRef.current = undefined;
    };
  }, [store, scopeKey, workspaceId, environmentKey, environmentId, queryClient, refreshOutbox]);

  // 4. 低频检查点落盘（热路径 60fps rAF 期间绝不触发磁盘 I/O）
  const flushCheckpoint = useCallback(
    (detail: ChatConversationDetail | undefined) => {
      if (!store || !detail || !detail.conversation.id || detail.conversation.workspaceId !== workspaceId) return;
      const sig = `${detail.conversation.id}:${detail.messages.length}:${detail.history?.snapshotCursor ?? 0}:${detail.history?.liveCursor ?? 0}:${Boolean(detail.history?.eventsComplete)}:${detail.events?.length ?? 0}:${terminalSignature(detail.turns)}`;
      if (lastSavedCursorRef.current.key === currentKey && lastSavedCursorRef.current.signature === sig) return;
      lastSavedCursorRef.current = { key: currentKey, signature: sig };
      void store.saveConversationSnapshot(scopeKey, detail, environmentId);
    },
    [store, scopeKey, workspaceId, environmentId, currentKey],
  );

  useEffect(() => {
    if (!store || !serverDetail || !conversationId) return;
    const isInitialForConversation = lastSavedCursorRef.current.key !== currentKey;
    const nextTerminalSig = terminalSignature(serverDetail.turns);
    const active = hasActiveTurn(serverDetail.turns);
    const terminalAdvanced = nextTerminalSig !== prevTerminalSigRef.current;
    prevTerminalSigRef.current = nextTerminalSig;

    if (isInitialForConversation || !active || terminalAdvanced) {
      flushCheckpoint(serverDetail);
      return;
    }
    return scheduleIdle(() => {
      flushCheckpoint(latestDetailRef.current);
    }, STREAM_CHECKPOINT_INTERVAL_MS);
  }, [store, serverDetail, conversationId, currentKey, flushCheckpoint]);

  // 切换会话或隐藏页面时补存最后一次快照
  useEffect(() => {
    if (!store) return;
    const onHidden = () => {
      if (document.visibilityState === "hidden") flushCheckpoint(latestDetailRef.current);
    };
    document.addEventListener("visibilitychange", onHidden);
    return () => {
      document.removeEventListener("visibilitychange", onHidden);
      flushCheckpoint(latestDetailRef.current);
    };
  }, [store, currentKey, flushCheckpoint]);

  const effectiveBase = serverDetail ?? (hydratedState?.key === currentKey ? hydratedState.detail : undefined);
  const hydrating = Boolean(store && workspaceId && conversationId && hydratedState?.key !== currentKey);
  const overlay = useMemo(
    () => overlayOutboxOnSnapshot(effectiveBase, outboxItems, { cloudStopped }),
    [effectiveBase, outboxItems, cloudStopped],
  );

  useEffect(() => {
    if (store && overlay.ackedKeys.length > 0 && conversationId) {
      void store.ackOutbox(scopeKey, conversationId, overlay.ackedKeys).then(refreshOutbox);
    }
  }, [store, scopeKey, conversationId, overlay.ackedKeys, refreshOutbox]);

  const enqueueOutbox = useCallback(
    async (mutation: StoredOutboxMutation) => {
      if (!store) return;
      setOutboxItems((prev) => [...prev.filter((item) => item.idempotencyKey !== mutation.idempotencyKey), mutation]);
      await store.putOutbox(mutation);
      void runnerRef.current?.flush();
    },
    [store],
  );

  const retryOutbox = useCallback(
    async (mutation: StoredOutboxMutation) => {
      if (!store) return;
      const reset: StoredOutboxMutation = {
        ...mutation,
        status: "local_pending",
        nextRetryAt: Date.now(),
        failureCode: undefined,
        failureMessage: undefined,
        updatedAt: Date.now(),
      };
      await store.putOutbox(reset);
      await refreshOutbox();
      void runnerRef.current?.flush();
    },
    [store, refreshOutbox],
  );

  const removeOutbox = useCallback(
    async (mutation: StoredOutboxMutation) => {
      if (!store) return;
      await store.removeOutbox(scopeKey, mutation.conversationId, mutation.idempotencyKey);
      await refreshOutbox();
    },
    [store, scopeKey, refreshOutbox],
  );

  const renderKeyByMessageId = useMemo(() => {
    if (!settledRenderKeysRef.current.map.size) return overlay.renderKeyByMessageId;
    const merged = new Map(overlay.renderKeyByMessageId);
    for (const [messageId, renderKey] of settledRenderKeysRef.current.map) {
      if (!merged.has(messageId)) merged.set(messageId, renderKey);
    }
    return merged;
  }, [overlay.renderKeyByMessageId]);

  return {
    detail: overlay.detail,
    renderKeyByMessageId,
    outboxByMessageId: overlay.outboxByMessageId,
    hasDormantRunningTurn: Boolean(!serverDetail && overlay.hasDormantRunningTurn),
    hasLocalSnapshot: Boolean(effectiveBase),
    hydrating,
    enqueueOutbox,
    retryOutbox,
    removeOutbox,
  };
}
