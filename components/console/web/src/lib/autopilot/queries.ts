import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  autopilotAgentReleaseAvailabilitySet,
  autopilotAgentUsageList,
  autopilotAgentsBindIM,
  autopilotAgentsDelete,
  autopilotAgentsGet,
  autopilotAgentsList,
  autopilotAgentsPublish,
  autopilotAgentsPublishPreview,
  autopilotEmployeeImportApply,
  autopilotPublishedAgentsList,
  autopilotAgentsSave,
  autopilotAgentsSetIMState,
  autopilotAgentsUnbindIM,
  autopilotSessionsCreate,
  autopilotSessionsGet,
  autopilotSessionsList,
  autopilotSessionsPostEvent,
  getAutopilotSessionsStreamUrl,
} from "../../api/generated/autopilot/autopilot";
import type {
  AutopilotBindIMRequest,
  AutopilotEmployeeImportApplyRequest,
  AutopilotPublishedAgentSummary,
  AutopilotReleaseAvailabilityRequestAvailability,
  AutopilotManagedAgent,
  AutopilotManagedAgentVersion,
  AutopilotPostSessionEventRequest,
  AutopilotSession,
  AutopilotSessionEvent,
} from "../../api/generated/models";
import { adaptivePollInterval, currentTranslator } from "../query-feedback";
import { useSettingsMutation } from "../settings-mutation";

export type SessionStreamEvent = {
  id?: string;
  seq?: number;
  kind: string;
  data?: unknown;
};

const autopilotKeys = {
  all: (workspaceId: string) => ["autopilot", workspaceId] as const,
  published: (workspaceId: string) => ["autopilot", workspaceId, "published"] as const,
  agents: (workspaceId: string) => ["autopilot", workspaceId, "agents"] as const,
  agent: (workspaceId: string, agentId: string) => ["autopilot", workspaceId, "agent", agentId] as const,
  sessions: (workspaceId: string, agentId?: string) => ["autopilot", workspaceId, "sessions", agentId ?? "all"] as const,
  session: (workspaceId: string, sessionId: string) => ["autopilot", workspaceId, "session", sessionId] as const,
};

export function useAutopilotAgents(workspaceId: string, enabled = true) {
  return useQuery<AutopilotManagedAgent[]>({
    queryKey: autopilotKeys.agents(workspaceId),
    enabled: enabled && Boolean(workspaceId),
    queryFn: async ({ signal }) => (await autopilotAgentsList({ workspaceId }, { signal })).data,
  });
}

export function useAutopilotAgent(workspaceId: string, agentId: string | undefined) {
  return useQuery<AutopilotManagedAgent>({
    queryKey: autopilotKeys.agent(workspaceId, agentId ?? ""),
    enabled: Boolean(workspaceId && agentId),
    queryFn: async ({ signal }) => (await autopilotAgentsGet(agentId ?? "", { workspaceId }, { signal })).data,
  });
}

export function useSaveManagedAgent(workspaceId: string) {
  const client = useQueryClient();
  return useSettingsMutation<AutopilotManagedAgent, Error, { agent: AutopilotManagedAgent; expectedRevision?: number }>({
    meta: { feedback: { error: "inline", success: "autopilot.agents.saved" } },
    mutationFn: async ({ agent, expectedRevision }) =>
      (await autopilotAgentsSave({ workspaceId, expectedRevision: expectedRevision ?? 0, agent: { ...agent, workspaceId } })).data,
    onSuccess: (saved) => {
      client.setQueryData(autopilotKeys.agent(workspaceId, saved.id), saved);
      void client.invalidateQueries({ queryKey: autopilotKeys.agents(workspaceId) });
    },
  });
}

export function usePreviewManagedAgent(workspaceId: string) {
  return useMutation({
    mutationFn: async (agentId: string) => (await autopilotAgentsPublishPreview(agentId, { workspaceId })).data,
    meta: { feedback: { error: "inline" } },
  });
}

export function usePublishManagedAgent(workspaceId: string) {
  const client = useQueryClient();
  return useSettingsMutation<AutopilotManagedAgentVersion, Error, {
    agentId: string;
    expectedDraftRevision: number;
    previewDigest: string;
    idempotencyKey: string;
  }>({
    meta: { feedback: { error: "inline", success: (version: AutopilotManagedAgentVersion) => currentTranslator()("autopilot.agents.published", { version: version.version }) } },
    mutationFn: async ({ agentId, expectedDraftRevision, previewDigest, idempotencyKey }) =>
      (await autopilotAgentsPublish(agentId, { workspaceId, expectedDraftRevision, previewDigest }, { headers: { "Idempotency-Key": idempotencyKey } })).data,
    onSuccess: (version) => {
      void client.invalidateQueries({ queryKey: autopilotKeys.agent(workspaceId, version.agentId) });
      void client.invalidateQueries({ queryKey: autopilotKeys.agents(workspaceId) });
      void client.invalidateQueries({ queryKey: autopilotKeys.published(workspaceId) });
    },
  });
}

export function useImportEmployee(workspaceId: string) {
  const client = useQueryClient();
  return useSettingsMutation<AutopilotManagedAgent, Error, Omit<AutopilotEmployeeImportApplyRequest, "workspaceId">>({
    meta: { feedback: { error: "inline", success: "autopilot.import.saved" } },
    mutationFn: async (input) => (await autopilotEmployeeImportApply({ ...input, workspaceId })).data,
    onSuccess: (saved) => {
      client.setQueryData(autopilotKeys.agent(workspaceId, saved.id), saved);
      void client.invalidateQueries({ queryKey: autopilotKeys.agents(workspaceId) });
    },
  });
}

export async function listPublishedManagedAgents(workspaceId: string, search?: string, signal?: AbortSignal) {
  const items: AutopilotPublishedAgentSummary[] = [];
  let cursor: string | undefined;
  do {
    const page = await autopilotPublishedAgentsList({ workspaceId, search, cursor }, { signal });
    items.push(...page.data);
    cursor = page.nextCursor || undefined;
  } while (cursor);
  return items;
}

export function usePublishedManagedAgents(workspaceId: string, search?: string, enabled = true) {
  return useQuery({
    queryKey: [...autopilotKeys.published(workspaceId), search ?? ""],
    queryFn: ({ signal }) => listPublishedManagedAgents(workspaceId, search, signal),
    enabled: enabled && Boolean(workspaceId),
    retry: false,
  });
}

export function useManagedAgentUsage(workspaceId: string, agentId: string | undefined, version?: number) {
  return useQuery({
    queryKey: [...autopilotKeys.agent(workspaceId, agentId ?? ""), "usage", version ?? "all"],
    queryFn: async ({ signal }) => autopilotAgentUsageList(agentId ?? "", { workspaceId, version }, { signal }),
    enabled: Boolean(workspaceId && agentId),
    staleTime: 0,
    retry: false,
  });
}

export function useManagedAgentAvailability(workspaceId: string, agentId: string) {
  const client = useQueryClient();
  return useSettingsMutation({
    mutationFn: ({ version, availability }: { version: number; availability: AutopilotReleaseAvailabilityRequestAvailability }) =>
      autopilotAgentReleaseAvailabilitySet(agentId, version, { workspaceId, availability }),
    meta: { feedback: { error: "inline", success: "autopilot.publish.availabilitySaved" } },
    onSuccess: () => { void client.invalidateQueries({ queryKey: autopilotKeys.published(workspaceId) }); },
  });
}

export function useDeleteManagedAgent(workspaceId: string) {
  const client = useQueryClient();
  return useSettingsMutation<boolean, Error, { agentId: string }>({
    meta: { feedback: { error: "toast", success: "autopilot.agents.deleted" } },
    mutationFn: async ({ agentId }) => (await autopilotAgentsDelete(agentId, { workspaceId })).data.deleted,
    onSuccess: (_deleted, { agentId }) => {
      client.removeQueries({ queryKey: autopilotKeys.agent(workspaceId, agentId) });
      void client.invalidateQueries({ queryKey: autopilotKeys.agents(workspaceId) });
    },
  });
}

export function useBindManagedAgentIM(workspaceId: string) {
  const client = useQueryClient();
  return useSettingsMutation<AutopilotManagedAgent, Error, { agentId: string; input: Omit<AutopilotBindIMRequest, "workspaceId"> }>({
    meta: { feedback: { error: "inline", success: "autopilot.editor.imBindSuccess" } },
    mutationFn: async ({ agentId, input }) =>
      (await autopilotAgentsBindIM(agentId, { ...input, workspaceId })).data,
    onSuccess: (updated) => {
      client.setQueryData(autopilotKeys.agent(workspaceId, updated.id), updated);
      void client.invalidateQueries({ queryKey: autopilotKeys.agents(workspaceId) });
    },
  });
}

export function useSetManagedAgentIMState(workspaceId: string) {
  const client = useQueryClient();
  return useSettingsMutation<AutopilotManagedAgent, Error, { agentId: string; provider: string; enabled: boolean }>({
    meta: { feedback: { error: "inline", success: "autopilot.editor.imStateUpdated" } },
    mutationFn: async ({ agentId, provider, enabled }) =>
      (await autopilotAgentsSetIMState(agentId, provider, { workspaceId, enabled })).data,
    onSuccess: (updated) => {
      client.setQueryData(autopilotKeys.agent(workspaceId, updated.id), updated);
      void client.invalidateQueries({ queryKey: autopilotKeys.agents(workspaceId) });
    },
  });
}

export function useUnbindManagedAgentIM(workspaceId: string) {
  const client = useQueryClient();
  return useSettingsMutation<AutopilotManagedAgent, Error, { agentId: string; provider: string }>({
    meta: { feedback: { error: "inline", success: "autopilot.editor.imUnbindSuccess" } },
    mutationFn: async ({ agentId, provider }) =>
      (await autopilotAgentsUnbindIM(agentId, provider, { workspaceId })).data,
    onSuccess: (updated) => {
      client.setQueryData(autopilotKeys.agent(workspaceId, updated.id), updated);
      void client.invalidateQueries({ queryKey: autopilotKeys.agents(workspaceId) });
    },
  });
}

export function useAutopilotSessions(workspaceId: string, agentId?: string) {
  return useQuery<AutopilotSession[]>({
    queryKey: autopilotKeys.sessions(workspaceId, agentId),
    enabled: Boolean(workspaceId),
    queryFn: async ({ signal }) => (await autopilotSessionsList({ workspaceId, agentId: agentId || undefined }, { signal })).data,
  });
}

export function useAutopilotSessionDetail(workspaceId: string, sessionId: string | undefined) {
  return useQuery<{ session: AutopilotSession; events: AutopilotSessionEvent[] }>({
    queryKey: autopilotKeys.session(workspaceId, sessionId ?? ""),
    enabled: Boolean(workspaceId && sessionId),
    queryFn: async ({ signal }) => (await autopilotSessionsGet(sessionId ?? "", { workspaceId }, { signal })).data,
    refetchInterval: adaptivePollInterval({
      baseMs: 1_500,
      maxMs: 10_000,
      when: (query) => {
        const st = query.state.data?.session.status;
        return st === "queued" || st === "running";
      },
    }),
  });
}

export function useCreateAutopilotSession(workspaceId: string) {
  const client = useQueryClient();
  return useSettingsMutation<AutopilotSession, Error, {
    slug: string;
    initialMessage?: string;
    channel?: string;
    agentVersion?: number;
    triggerId?: string;
    eventPayload?: Record<string, unknown>;
  }>({
    meta: { feedback: { error: "inline", success: "autopilot.sessions.created" } },
    mutationFn: async ({ slug, initialMessage, channel, agentVersion, triggerId, eventPayload }) =>
      (await autopilotSessionsCreate(slug, {
        workspaceId,
        ...(initialMessage ? { initialMessage } : {}),
        ...(triggerId ? { triggerId } : { channel: channel || "console" }),
        ...(channel && triggerId ? { channel } : {}),
        ...(eventPayload ? { eventPayload } : {}),
        agentVersion,
      })).data,
    onSuccess: (session) => {
      void client.invalidateQueries({ queryKey: autopilotKeys.all(workspaceId) });
      void client.invalidateQueries({ queryKey: autopilotKeys.session(workspaceId, session.id) });
    },
  });
}

export function usePostAutopilotSessionEvent(workspaceId: string, sessionId: string) {
  const client = useQueryClient();
  return useSettingsMutation<AutopilotSession, Error, Omit<AutopilotPostSessionEventRequest, "workspaceId">>({
    meta: { feedback: { error: "inline", success: undefined } },
    mutationFn: async (input) => (await autopilotSessionsPostEvent(sessionId, { ...input, workspaceId })).data,
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: autopilotKeys.session(workspaceId, sessionId) });
      void client.invalidateQueries({ queryKey: autopilotKeys.all(workspaceId) });
    },
  });
}

function parseStreamData(raw: string): unknown {
  try {
    return JSON.parse(raw) as unknown;
  } catch {
    return raw;
  }
}

export function subscribeAutopilotSession(
  workspaceId: string,
  sessionId: string,
  handlers: {
    onSnapshot?: (session: AutopilotSession) => void;
    onEvent?: (event: SessionStreamEvent) => void;
    onTerminal?: () => void;
    onError?: () => void;
  },
): () => void {
  if (typeof EventSource === "undefined" || !workspaceId || !sessionId) {
    return () => undefined;
  }
  const source = new EventSource(getAutopilotSessionsStreamUrl(sessionId, { workspaceId }), { withCredentials: true });
  const liveKinds = ["assistant.delta", "assistant.message", "tool.approval_requested", "tool.approval_resolved", "session.resumed", "state.changed", "user.message"];

  source.addEventListener("snapshot", (msg) => {
    const data = parseStreamData((msg as MessageEvent<string>).data);
    if (data && typeof data === "object" && "id" in data) {
      handlers.onSnapshot?.(data as AutopilotSession);
    }
  });
  for (const kind of liveKinds) {
    source.addEventListener(kind, (msg) => {
      const m = msg as MessageEvent<string>;
      handlers.onEvent?.({ id: m.lastEventId || undefined, kind, data: parseStreamData(m.data) });
    });
  }
  source.addEventListener("run.terminal", (msg) => {
    const m = msg as MessageEvent<string>;
    handlers.onEvent?.({ id: m.lastEventId || undefined, kind: "run.terminal", data: parseStreamData(m.data) });
    handlers.onTerminal?.();
    source.close();
  });
  source.onerror = () => {
    handlers.onError?.();
  };
  return () => {
    source.close();
  };
}
