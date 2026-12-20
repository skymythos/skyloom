import { useCallback, useContext, useEffect, useLayoutEffect, useReducer, useRef, useSyncExternalStore } from "react";
import { predictComposer } from "../api/composer-prediction";
import { ClientDraftScopeContext, type ClientDraftScope } from "../lib/client-draft-scope";
import { useConsoleStateGuard, useConsoleStateTopicMode } from "./console-state-provider";
import { useConsolePreferences } from "./console-preferences";

type Input = {
  scope: string; workspaceId: string; conversationId: string;
  turn?: { id: string; revision: number; status: string };
  draft: string; enabled: boolean;
};

type PredictionMemory = {
  cached: Map<string, string>;
  dismissed: Set<string>;
};

const scopedMemories = new WeakMap<ClientDraftScope, PredictionMemory>();
const emptySubscribe = () => () => undefined;
const emptySnapshot = () => 0;

function createPredictionMemory(): PredictionMemory {
  return { cached: new Map(), dismissed: new Set() };
}

function clearPredictionMemory(memory: PredictionMemory) {
  memory.cached.clear();
  memory.dismissed.clear();
}

function rememberAttempt(attempted: Set<string>, key: string) {
  if (!key || attempted.has(key)) return;
  attempted.add(key);
  if (attempted.size > 64) attempted.delete(attempted.values().next().value!);
}

function rememberCached(cached: Map<string, string>, key: string, text: string) {
  if (!key) return;
  if (cached.has(key)) cached.delete(key);
  cached.set(key, text);
  if (cached.size > 64) cached.delete(cached.keys().next().value!);
}

function usePredictionMemory() {
  const draftScope = useContext(ClientDraftScopeContext);
  useSyncExternalStore(draftScope?.subscribe ?? emptySubscribe, draftScope?.getSnapshot ?? emptySnapshot);
  const localMemory = useRef<PredictionMemory | undefined>(undefined);
  if (!draftScope && !localMemory.current) localMemory.current = createPredictionMemory();
  let memory: PredictionMemory;
  if (draftScope) {
    let existing = scopedMemories.get(draftScope);
    if (!existing) {
      existing = createPredictionMemory();
      scopedMemories.set(draftScope, existing);
    }
    memory = existing;
  } else {
    memory = localMemory.current!;
  }
  useEffect(() => {
    if (!draftScope) return;
    let wasActive = draftScope.isActive;
    const unsubscribeScope = draftScope.subscribe(() => {
      if (wasActive && !draftScope.isActive) clearPredictionMemory(memory);
      wasActive = draftScope.isActive;
    });
    const unsubscribeClear = draftScope.onClear(() => clearPredictionMemory(memory));
    return () => {
      unsubscribeScope();
      unsubscribeClear();
    };
  }, [draftScope, memory]);
  return { draftScope, memory };
}

export function useComposerPrediction({ scope, workspaceId, conversationId, turn, draft, enabled }: Input) {
  const { composerPredictionsEnabled } = useConsolePreferences();
  const access = useConsoleStateTopicMode("chat.conversations");
  const guard = useConsoleStateGuard();
  const { draftScope, memory } = usePredictionMemory();
  const key = turn ? JSON.stringify([scope, workspaceId, conversationId, turn.id, turn.revision]) : "";
  const eligible = Boolean(
    composerPredictionsEnabled && enabled && access.enabled && draft === ""
    && turn?.status === "succeeded" && workspaceId && conversationId && (!draftScope || draftScope.isActive),
  );
  const latest = useRef({ key, eligible });
  latest.current = { key, eligible };
  const memoryRef = useRef(memory);
  memoryRef.current = memory;
  const active = useRef<AbortController | undefined>(undefined);
  const [, bump] = useReducer((count: number) => count + 1, 0);

  const dismiss = useCallback(() => {
    const currentKey = latest.current.key;
    if (currentKey) {
      rememberAttempt(memoryRef.current.dismissed, currentKey);
      memoryRef.current.cached.delete(currentKey);
    }
    active.current?.abort();
    active.current = undefined;
    bump();
  }, []);

  useLayoutEffect(() => {
    // 显式关闭后再开启允许重新取得本轮预测；服务端仍按轮次缓存，避免重复推理。
    if (!composerPredictionsEnabled) {
      clearPredictionMemory(memory);
      active.current?.abort();
      active.current = undefined;
      return;
    }
    if (draft && key && !memory.cached.has(key)) rememberAttempt(memory.dismissed, key);
    if (!eligible || !turn || !key || memory.dismissed.has(key) || memory.cached.has(key)) return;
    const controller = new AbortController();
    active.current = controller;
    const timer = window.setTimeout(() => {
      if (controller.signal.aborted) return;
      try { guard(); } catch { clearPredictionMemory(memory); return; }
      void predictComposer({ workspaceId, conversationId, turnId: turn.id, revision: turn.revision }, controller.signal)
        .then(result => {
          try { guard(); } catch { clearPredictionMemory(memory); return; }
          if (controller.signal.aborted || result.turnId !== turn.id || result.revision !== turn.revision) return;
          rememberCached(memory.cached, key, result.text);
          if (latest.current.key === key && latest.current.eligible) bump();
        })
        .catch(() => {
          if (!controller.signal.aborted && latest.current.key === key) {
            rememberCached(memory.cached, key, "");
          }
        });
    }, 300);
    return () => { window.clearTimeout(timer); controller.abort(); if (active.current === controller) active.current = undefined; };
  }, [key, eligible, draft, composerPredictionsEnabled, workspaceId, conversationId, turn?.id, turn?.revision, memory]);

  const cached = eligible && key && !memory.dismissed.has(key) ? memory.cached.get(key) : undefined;
  return { text: cached || undefined, dismiss };
}
