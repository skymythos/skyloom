import {
  useConsoleStateMutation as useMutation,
  useConsoleStateQuery as useQuery,
  useConsoleStateQueryClient as useQueryClient,
} from "../components/console-state-provider";
import {
  skybotCapabilitiesList,
  skybotCapabilitiesSync,
  skybotCapabilityInstall,
  skybotCapabilityToggle,
  skybotCapabilityUninstall,
} from "../api/generated/skybot-capabilities/skybot-capabilities";
import type {
  SkybotCapabilitiesSnapshot,
  SkybotCapabilityKind,
  SkybotInstalledCapability,
} from "../api/generated/models";
import { createRequestId } from "./request-id";

export type {
  SkybotCapabilitiesSnapshot,
  SkybotCapabilityKind,
  SkybotInstalledCapability,
};

const skybotCapabilitiesQueryKey = (workspaceId = "") =>
  ["skybot-capabilities", workspaceId] as const;

function fetchSkybotCapabilities(workspaceId = "", signal?: AbortSignal) {
  return skybotCapabilitiesList(
    workspaceId ? { workspaceId } : undefined,
    signal ? { signal } : undefined,
  ).then((response) => response.data);
}

export function useSkybotCapabilities(
  workspaceId = "",
  options?: { enabled?: boolean; refetchInterval?: number | false },
) {
  return useQuery({
    queryKey: skybotCapabilitiesQueryKey(workspaceId),
    queryFn: ({ signal }) => fetchSkybotCapabilities(workspaceId, signal),
    enabled: options?.enabled ?? true,
    retry: false,
    staleTime: 30_000,
    refetchInterval: options?.refetchInterval,
  });
}

async function installSkybotCapability(input: {
  kind: SkybotCapabilityKind;
  id: string;
  workspaceId?: string;
  enabled?: boolean;
}): Promise<SkybotCapabilitiesSnapshot> {
  const response = await skybotCapabilityInstall(
    {
      kind: input.kind,
      id: input.id,
      ...(input.workspaceId ? { workspaceId: input.workspaceId } : {}),
      ...(input.enabled !== undefined ? { enabled: input.enabled } : {}),
    },
    { headers: { "Idempotency-Key": createRequestId() } },
  );
  return response.data;
}

async function toggleSkybotCapability(input: {
  kind: SkybotCapabilityKind;
  id: string;
  enabled: boolean;
}): Promise<SkybotCapabilitiesSnapshot> {
  const response = await skybotCapabilityToggle(
    { kind: input.kind, id: input.id, enabled: input.enabled },
    { headers: { "Idempotency-Key": createRequestId() } },
  );
  return response.data;
}

async function uninstallSkybotCapability(input: {
  kind: SkybotCapabilityKind;
  id: string;
}): Promise<SkybotCapabilitiesSnapshot> {
  const response = await skybotCapabilityUninstall(
    { kind: input.kind, id: input.id },
    { headers: { "Idempotency-Key": createRequestId() } },
  );
  return response.data;
}

async function syncSkybotCapabilities(): Promise<SkybotCapabilitiesSnapshot> {
  const response = await skybotCapabilitiesSync(
    {},
    { headers: { "Idempotency-Key": createRequestId() } },
  );
  return response.data;
}

export async function tryAutoInstallSkybotSkill(
  workspaceId: string,
  capabilityId: string,
): Promise<boolean> {
  if (!workspaceId || !capabilityId) return false;
  try {
    await installSkybotCapability({
      kind: "skill",
      id: capabilityId,
      workspaceId,
      enabled: true,
    });
    return true;
  } catch {
    return false;
  }
}

export function useSkybotCapabilityMutations(workspaceId = "") {
  const queryClient = useQueryClient();
  const applySnapshot = (snapshot: SkybotCapabilitiesSnapshot) => {
    queryClient.setQueryData(skybotCapabilitiesQueryKey(workspaceId), snapshot);
    void queryClient.invalidateQueries({ queryKey: ["skybot-capabilities"] });
    void queryClient.invalidateQueries({ queryKey: ["capabilities"] });
    void queryClient.invalidateQueries({ queryKey: ["skybot-marketplace-skills"] });
    void queryClient.invalidateQueries({ queryKey: ["connector-mcp-catalog"] });
  };
  const install = useMutation({
    mutationFn: (input: { kind: SkybotCapabilityKind; id: string; enabled?: boolean }) =>
      installSkybotCapability({ ...input, workspaceId }),
    onSuccess: applySnapshot,
  });
  const toggle = useMutation({
    mutationFn: toggleSkybotCapability,
    onSuccess: applySnapshot,
  });
  const uninstall = useMutation({
    mutationFn: uninstallSkybotCapability,
    onSuccess: applySnapshot,
  });
  const sync = useMutation({
    mutationFn: syncSkybotCapabilities,
    onSuccess: applySnapshot,
  });
  return { install, toggle, uninstall, sync };
}
