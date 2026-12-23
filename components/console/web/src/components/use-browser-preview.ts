import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { adaptivePollInterval } from "../lib/query-feedback";
import { browserPreviewAPI, browserPreviewScope, type BrowserPreviewAPI, type BrowserPreviewCommand, type BrowserPreviewEnvironment, type BrowserPreviewFile, type BrowserPreviewStatus } from "../lib/browser-preview-api";
import { createRequestId } from "../lib/request-id";
import { LocalizedError } from "../lib/i18n-errors";

type Intent = Omit<BrowserPreviewCommand, "operationId" | "expectedRevision" | "sessionId" | "generation">;
type Request = { environment: BrowserPreviewEnvironment; key: readonly unknown[]; scope: string; contextScope: string; command: BrowserPreviewCommand };
const isStarting = (status?: BrowserPreviewStatus) => status?.state === "starting" || status?.state === "downloading";

function useVisiblePage() {
  const [visible, setVisible] = useState(() => document.visibilityState !== "hidden");
  useEffect(() => {
    const update = () => setVisible(document.visibilityState !== "hidden");
    document.addEventListener("visibilitychange", update);
    return () => document.removeEventListener("visibilitychange", update);
  }, []);
  return visible;
}

export function useBrowserPreview(environment: BrowserPreviewEnvironment, active: boolean, context: { workspaceId: string; conversationId: string }, file?: BrowserPreviewFile, api: BrowserPreviewAPI = browserPreviewAPI) {
  const client = useQueryClient();
  const visible = useVisiblePage();
  const scope = browserPreviewScope(environment);
  const contextScope = JSON.stringify([scope, context.workspaceId, context.conversationId]);
  const scopeRef = useRef(scope);
  scopeRef.current = scope;
  const key = useMemo(() => ["browser-preview", scope] as const, [scope]);
  const status = useQuery({ queryKey: key, queryFn: ({ signal }) => api.status(environment.id, signal), enabled: active && visible, retry: false, refetchInterval: adaptivePollInterval({ baseMs: 2_000, maxMs: 20_000, when: () => active && visible }) });
  const [pendingFile, setPendingFile] = useState<BrowserPreviewFile>();
  const seenFile = useRef<number | undefined>(undefined);
  const current = useRef(status.data);
  current.current = status.data;
  const command = useMutation({
    mutationFn: async (request: Request) => {
      await client.cancelQueries({ queryKey: request.key });
      return api.control(request.environment.id, request.command);
    },
    onSuccess: (next, request) => {
      if (request.scope === scopeRef.current) client.setQueryData(request.key, next);
    },
    onError: (_error, request) => {
      if (request.scope === scopeRef.current) void client.invalidateQueries({ queryKey: request.key });
    },
    retry: false,
  });
  const mutate = command.mutateAsync;
  const reset = command.reset;
  const run = useCallback((intent: Intent) => {
    if (!current.current || current.current.generation !== environment.generation || scope !== scopeRef.current) return Promise.reject(new LocalizedError("browserPreview.changed"));
    const request: Request = { environment, key, scope, contextScope, command: { ...intent, generation: current.current.generation, operationId: createRequestId(), expectedRevision: current.current.revision, sessionId: current.current.sessionId } };
    return mutate(request);
  }, [environment, key, scope, contextScope, mutate]);
  useEffect(() => {
    if (status.data && status.data.generation !== environment.generation) void client.invalidateQueries({ queryKey: ["personal-development-environment"] });
  }, [client, status.data, environment.generation]);
  useEffect(() => { setPendingFile(undefined); seenFile.current = undefined; reset(); }, [scope, context.workspaceId, context.conversationId, reset]);
  usePreviewHeartbeat({ api, environment, active: active && visible && !command.isPending, status: status.data, current, scopeRef, scope, update: next => client.setQueryData(key, next) });
  useEffect(() => {
    if (!active || !visible || !status.data || command.isPending || !file || seenFile.current === file.nonce) return;
    if (file.environmentScope !== scope || file.workspaceId !== context.workspaceId || file.conversationId !== context.conversationId) return;
    seenFile.current = file.nonce;
    setPendingFile(file);
    if (!isStarting(status.data) && status.data.state !== "running") void run({ action: "start", workspaceId: context.workspaceId, conversationId: context.conversationId }).catch(() => {});
  }, [active, visible, file, status.data, command.isPending, context.workspaceId, context.conversationId, run, scope]);
  useEffect(() => {
    if (!active || !visible || !pendingFile || status.data?.state !== "running" || command.isPending) return;
    if (pendingFile.environmentScope !== scope || pendingFile.workspaceId !== context.workspaceId || pendingFile.conversationId !== context.conversationId) return;
    const target = pendingFile;
    setPendingFile(undefined);
    void run({ action: "file", workspaceId: target.workspaceId, conversationId: target.conversationId, scope: target.scope, path: target.path }).catch(() => {});
  }, [active, visible, pendingFile, status.data, command.isPending, run, scope, context.workspaceId, context.conversationId]);
  const error = command.variables?.contextScope === contextScope && command.variables.command.action !== "text" ? command.error : undefined;
  return { status, pendingFile, error, busy: command.isPending, stopping: command.isPending && command.variables?.command.action === "stop", start: () => run({ action: "start", ...context }), stop: () => { setPendingFile(undefined); return run({ action: "stop" }); }, enableAgent: () => run({ action: "agent-enable", ...context }), disableAgent: () => run({ action: "agent-disable" }), sendText: (text: string) => run({ action: "text", text }) };
}

function usePreviewHeartbeat({ api, environment, active, status, current, scopeRef, scope, update }: {
  api: BrowserPreviewAPI; environment: BrowserPreviewEnvironment; active: boolean; status?: BrowserPreviewStatus;
  current: { current: BrowserPreviewStatus | undefined }; scopeRef: { current: string }; scope: string; update: (status: BrowserPreviewStatus) => void;
}) {
  const updateRef = useRef(update);
  updateRef.current = update;
  useEffect(() => {
    if (!active || status?.state !== "running" || !status.sessionId) return;
    const controller = new AbortController();
    const timer = window.setInterval(() => {
      const snapshot = current.current;
      if (snapshot?.state !== "running" || snapshot.sessionId !== status.sessionId || snapshot.generation !== environment.generation) return;
      void api.control(environment.id, { action: "heartbeat", generation: snapshot.generation, operationId: createRequestId(), expectedRevision: snapshot.revision, sessionId: snapshot.sessionId }, controller.signal).then(next => {
        if (!controller.signal.aborted && scopeRef.current === scope && current.current?.revision === snapshot.revision && current.current?.sessionId === snapshot.sessionId) updateRef.current(next);
      }).catch(() => {});
    }, 15000);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, [api, environment.id, environment.generation, active, status?.state, status?.sessionId, scope, scopeRef, current]);
}
