import { useLayoutEffect, useRef } from "react";
import { agentEnvironmentHealthMaxAgeMs, type AgentEnvironmentState } from "../lib/agent-environment-readiness";
import type { DevelopmentEnvironment } from "../lib/types";

/** 仅保留已就绪工作台的草稿显示；健康时间过期始终不授予执行权限。 */
export function useEnvironmentRechecking(ownerId: string, workspaceId: string, environmentScope: string, state: AgentEnvironmentState, environment?: DevelopmentEnvironment) {
  const confirmed = useRef<string | undefined>(undefined);
  const scope = ownerId && environment?.ownerId === ownerId
    ? JSON.stringify([ownerId, workspaceId, environmentScope, environment.id, environment.generation])
    : undefined;
  const health = environment?.managedServices.find(service => service.id === "workspace-api")?.health;
  const checkedAt = Date.parse(health?.checkedAt ?? "");
  const staleHealthy = health?.state === "healthy" && Number.isFinite(checkedAt) && Date.now() - checkedAt > agentEnvironmentHealthMaxAgeMs;
  const rechecking = Boolean(scope && confirmed.current === scope && state === "checking" && staleHealthy);
  useLayoutEffect(() => {
    if (scope && state === "ready") confirmed.current = scope;
    else if (!rechecking) confirmed.current = undefined;
  }, [scope, state, rechecking]);
  return rechecking;
}
