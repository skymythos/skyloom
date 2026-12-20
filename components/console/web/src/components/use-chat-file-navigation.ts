import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef } from "react";
import { listChatSessionFiles, listSessionRepositories } from "../lib/http-api";
import { resolveChatFileTarget, type ChatFileTarget, type ResolvedChatFileTarget } from "../lib/chat-file-target";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import { LocalizedError } from "../lib/i18n-errors";
import type { ConversationFileScope } from "../lib/types";
import type { FileReference } from "./session-editor-state";

export function useOpenChatFile({ workspaceId, conversationId, rootPath, projectId, environment, scopeKey, enabled, onOpen }: {
  workspaceId: string; conversationId: string; rootPath?: string; projectId?: string;
  environment?: ExecutionEnvironment;
  scopeKey: string; enabled: boolean; onOpen: (reference: FileReference, trigger: HTMLElement | null) => void;
}) {
  const identity = `${scopeKey}\0${workspaceId}\0${conversationId}\0${rootPath ?? ""}\0${environment ? JSON.stringify(environment) : ""}`;
  const current = useRef({ identity, sequence: 0 });
  if (current.current.identity !== identity) current.current = { identity, sequence: 0 };
  const onOpenRef = useRef(onOpen);
  onOpenRef.current = onOpen;
  const enabledRef = useRef(enabled);
  enabledRef.current = enabled;
  useEffect(() => () => { current.current.sequence++; }, [identity, enabled]);
  if (!enabled || !workspaceId || !conversationId) return undefined;
  return async (target: ChatFileTarget) => {
    const request = current.current;
    const trigger = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const sequence = ++request.sequence;
    const scopes: ConversationFileScope[] = projectId ? ["repositories", "artifacts", "inputs", "project"] : ["repositories", "artifacts", "inputs"];
    const valid = () => current.current === request && request.sequence === sequence && enabledRef.current;
    try {
      const envArgs = environment ? ([environment] as const) : ([] as const);
      const [repositories, files] = await Promise.all([
        listSessionRepositories(workspaceId, conversationId, ...envArgs),
        Promise.all(scopes.map(async scope => [scope, (await listChatSessionFiles(workspaceId, conversationId, scope, ...envArgs)).files] as const)),
      ]);
      if (!valid()) return;
      const resolved = resolveChatFileTarget(target, { rootPath, repositories: repositories.repositories, files: Object.fromEntries(files) });
      if (!resolved) throw new LocalizedError("chat.sessionFilesPanel.fileNotFoundInSessionDirectories");
      onOpenRef.current({ ...resolved, workspaceId, conversationId, content: "", unsaved: false }, trigger);
    } catch (error) { if (valid()) throw error; }
  };
}

export function useResolveChatFile({ workspaceId, conversationId, rootPath, projectId, environment, scopeKey, enabled }: {
  workspaceId: string; conversationId: string; rootPath?: string; projectId?: string;
  environment?: ExecutionEnvironment;
  scopeKey: string; enabled: boolean;
}) {
  const queryClient = useQueryClient();
  const identity = `${scopeKey}\0${workspaceId}\0${conversationId}\0${rootPath ?? ""}\0${projectId ?? ""}\0${environment ? JSON.stringify(environment) : ""}`;
  const current = useRef({ identity, generation: 0 });
  if (current.current.identity !== identity) current.current = { identity, generation: current.current.generation + 1 };
  const enabledRef = useRef(enabled);
  enabledRef.current = enabled;
  useEffect(() => () => { current.current.generation += 1; }, [identity, enabled]);

  const envKey = environment ? JSON.stringify(environment) : "";
  const resolveTarget = useCallback(async (target: ChatFileTarget): Promise<ResolvedChatFileTarget | undefined> => {
    if (!enabledRef.current || !workspaceId || !conversationId) return undefined;
    const request = current.current;
    const generation = request.generation;
    const scopes: ConversationFileScope[] = projectId ? ["repositories", "artifacts", "inputs", "project"] : ["repositories", "artifacts", "inputs"];
    const valid = () => current.current === request && current.current.generation === generation && enabledRef.current;
    try {
      const envArgs = environment ? ([environment] as const) : ([] as const);
      const [repositories, files] = await Promise.all([
        queryClient.fetchQuery({
          queryKey: ["chat-session-repositories", workspaceId, conversationId, envKey],
          queryFn: () => listSessionRepositories(workspaceId, conversationId, ...envArgs),
          staleTime: 10_000,
        }),
        Promise.all(scopes.map(async (scope) => [
          scope,
          (await queryClient.fetchQuery({
            queryKey: ["chat-session-files", workspaceId, conversationId, scope, envKey],
            queryFn: () => listChatSessionFiles(workspaceId, conversationId, scope, ...envArgs),
            staleTime: 10_000,
          })).files,
        ] as const)),
      ]);
      if (!valid()) return undefined;
      return resolveChatFileTarget(target, { rootPath, repositories: repositories.repositories, files: Object.fromEntries(files) });
    } catch {
      return undefined;
    }
  }, [queryClient, workspaceId, conversationId, rootPath, projectId, environment, envKey]);

  if (!enabled || !workspaceId || !conversationId) return undefined;
  return resolveTarget;
}
