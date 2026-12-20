// @vitest-environment jsdom
import { act, cleanup, renderHook } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ChatExecutionPreferenceCatalog, ChatExecutionPreferences } from "../api/chat-execution-preferences";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import type { ChatConfiguration } from "../lib/composer-types";
import {
  PROJECT_MAIN_PREFERENCE_KEY,
  mergeExecutionPreferences,
  persistExecutionPreferencesSnapshot,
  useChatExecutionPreferences,
} from "./use-chat-execution-preferences";

const modelA = { gatewayId: "gw", model: "model-a" };
const modelB = { gatewayId: "gw", model: "model-b" };

function createWrapper(owner: ClientDraftScope, client: QueryClient) {
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <ClientDraftScopeContext.Provider value={owner}>{children}</ClientDraftScopeContext.Provider>
    </QueryClientProvider>
  );
}

beforeEach(() => {
  localStorage.clear();
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("useChatExecutionPreferences", () => {
  it("支持 mergeExecutionPreferences 设置、独立 project_main 槽位及清空恢复系统默认", () => {
    const emptySeed = mergeExecutionPreferences(undefined, {
      runtimeId: PROJECT_MAIN_PREFERENCE_KEY,
      modelRef: modelA,
    });
    expect(emptySeed).toEqual({
      revision: 1,
      defaultModelRef: modelA,
      runtimeModels: { [PROJECT_MAIN_PREFERENCE_KEY]: modelA },
    });

    const withClaude = mergeExecutionPreferences(
      { defaultRuntimeId: "claude", defaultModelRef: modelB, runtimeModels: { claude: modelB }, revision: 2 },
      { runtimeId: PROJECT_MAIN_PREFERENCE_KEY, modelRef: modelA },
    );
    expect(withClaude).toEqual({
      revision: 3,
      defaultRuntimeId: "claude",
      defaultModelRef: modelB,
      runtimeModels: { claude: modelB, [PROJECT_MAIN_PREFERENCE_KEY]: modelA },
    });

    const clearedQuickModel = mergeExecutionPreferences(withClaude, {
      runtimeId: "claude",
      clearRuntimeModel: true,
    });
    expect(clearedQuickModel).toEqual({
      revision: 4,
      defaultRuntimeId: "claude",
      runtimeModels: { [PROJECT_MAIN_PREFERENCE_KEY]: modelA },
    });

    const clearedRuntime = mergeExecutionPreferences(clearedQuickModel, { clearDefaultRuntime: true });
    expect(clearedRuntime).toEqual({
      revision: 5,
      runtimeModels: { [PROJECT_MAIN_PREFERENCE_KEY]: modelA },
    });

    const clearedAll = mergeExecutionPreferences(clearedRuntime, {
      runtimeId: PROJECT_MAIN_PREFERENCE_KEY,
      clearRuntimeModel: true,
    });
    expect(clearedAll).toEqual({ revision: 6 });
  });

  it("persistExecutionPreferencesSnapshot 同步全部作用域缓存并覆盖全清空快照，退登时彻底清理", () => {
    const client = new QueryClient();
    const owner = new ClientDraftScope("user-1", "ws-1");
    const personalKey = ["chat-configuration", "ws-1", "user-1", "cloud", "snapshot", "personal_skybot"] as const;
    const sharedKey = ["chat-configuration", "ws-1", "user-1", "cloud", "snapshot"] as const;
    const accountKey = ["account-execution-preferences", "ws-1", "user-1", "pi"] as const;
    client.setQueryData<ChatConfiguration>(personalKey, { availableModels: { models: [] }, runtimes: [] });
    client.setQueryData<ChatConfiguration>(sharedKey, { availableModels: { models: [] }, runtimes: [] });
    client.setQueryData<ChatExecutionPreferenceCatalog>(accountKey, {
      runtimes: [],
      availableModels: { models: [] },
    });

    const saved: ChatExecutionPreferences = {
      defaultRuntimeId: "claude",
      defaultModelRef: modelA,
      runtimeModels: { claude: modelA, codex: modelB },
      revision: 3,
    };
    persistExecutionPreferencesSnapshot(owner, client, "ws-1", saved);

    const hook = renderHook(
      ({ server }: { server?: ChatExecutionPreferences }) => useChatExecutionPreferences("ws-1", server),
      { initialProps: { server: saved }, wrapper: createWrapper(owner, client) },
    );
    expect(hook.result.current.preferences?.defaultRuntimeId).toBe("claude");
    expect(hook.result.current.preferences?.runtimeModels?.claude).toEqual(modelA);
    expect(hook.result.current.preferences?.runtimeModels?.codex).toEqual(modelB);
    expect(client.getQueryData<ChatConfiguration>(personalKey)?.executionPreferences).toEqual(saved);
    expect(client.getQueryData<ChatConfiguration>(sharedKey)?.executionPreferences).toEqual(saved);
    expect(client.getQueryData<ChatExecutionPreferenceCatalog>(accountKey)?.executionPreferences).toEqual(saved);

    // 恢复为全部系统默认（revision > 0 的空快照）应覆盖本地历史。
    const cleared = { revision: 4 };
    act(() => {
      persistExecutionPreferencesSnapshot(owner, client, "ws-1", cleared);
    });
    hook.rerender({ server: cleared });
    expect(hook.result.current.preferences).toEqual({ revision: 4 });
    expect(client.getQueryData<ChatConfiguration>(sharedKey)?.executionPreferences).toEqual({ revision: 4 });

    act(() => {
      owner.clear();
    });
    expect(hook.result.current.preferences).toBeUndefined();
    expect(localStorage.getItem(`fusion:chat-model:${JSON.stringify(["user-1", "ws-1"])}:execution-preferences`)).toBeNull();
  });
});
