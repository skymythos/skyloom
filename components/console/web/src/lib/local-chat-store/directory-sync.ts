import { useEffect } from "react";
import type { QueryClient, QueryKey } from "@tanstack/react-query";
import { isChatAgentServerUnavailable } from "../agent-conversation-availability";
import { getLocalChatStore } from "./client";
import { buildScopeKey, type DirectoryKind } from "./protocol";

export function useLocalDirectorySync<T>(options: {
  enabled: boolean;
  userId?: string;
  workspaceId: string;
  environmentKey: string;
  kind: DirectoryKind;
  projectId?: string;
  queryKey: QueryKey;
  queryClient: QueryClient;
  data?: T;
}) {
  const { enabled, userId, workspaceId, environmentKey, kind, projectId, queryKey, queryClient, data } = options;
  const serializedKey = JSON.stringify(queryKey);

  useEffect(() => {
    if (!enabled || !userId || !workspaceId) return;
    const store = getLocalChatStore(userId);
    if (!store) return;
    if (queryClient.getQueryData(queryKey) !== undefined) return;
    let canceled = false;
    const scopeKey = buildScopeKey(workspaceId, environmentKey);
    void store.hydrateDirectory<T>(scopeKey, kind, projectId).then((cached) => {
      if (canceled || cached === undefined) return;
      const state = queryClient.getQueryState(queryKey);
      if (state?.status === "error" && !isChatAgentServerUnavailable(state.error)) return;
      if (queryClient.getQueryData(queryKey) === undefined) {
        queryClient.setQueryData(queryKey, cached);
      }
    });
    return () => {
      canceled = true;
    };
  }, [enabled, userId, workspaceId, environmentKey, kind, projectId, serializedKey, queryClient]);

  useEffect(() => {
    if (!enabled || !userId || !workspaceId || data === undefined) return;
    const store = getLocalChatStore(userId);
    if (!store) return;
    const scopeKey = buildScopeKey(workspaceId, environmentKey);
    void store.saveDirectory(scopeKey, kind, data, projectId);
  }, [enabled, userId, workspaceId, environmentKey, kind, projectId, data]);
}
