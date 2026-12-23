import { useQuery } from "@tanstack/react-query";
import { useParams } from "react-router-dom";
import { listAgentRuntimeCatalog, listAllAvailableModels } from "../../lib/http-api";
import { compatibleModelRuntimes } from "../../lib/model-runtimes";
import type { FlowStep } from "../../lib/fusion-agents/contract";
import { AgentRuntimeSelect } from "../agent-runtime-select";
import { PageFormField } from "../product/page";
import { useI18n } from "../use-i18n";
import { useHubAgent } from "./hub-agent-summary";

export function AutomationRuntimeField({ step, onChange }: { step: FlowStep; onChange: (runtimeId: string) => void }) {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const agent = useHubAgent(step);
  const isEmployee = Boolean(step.agentRef);
  const enabled = Boolean(workspaceId && (!isEmployee || agent.data));
  const runtimes = useQuery({
    queryKey: ["agent-runtime-catalog", workspaceId],
    queryFn: () => (typeof listAgentRuntimeCatalog === "function" ? listAgentRuntimeCatalog(workspaceId).then(rows => rows ?? []) : Promise.resolve([])),
    enabled,
    retry: false,
  });
  const models = useQuery({
    queryKey: ["models", "available", "automation", workspaceId],
    queryFn: () => (typeof listAllAvailableModels === "function" ? listAllAvailableModels(workspaceId).then(rows => rows ?? []) : Promise.resolve([])),
    enabled,
    retry: false,
  });
  const targetModelKey = isEmployee
    ? agent.data?.model
    : step.model.trim();
  const model = models.data?.find(item => `${item.gatewayId}::${item.logicalName}` === targetModelKey);
  const candidates = (runtimes.data ?? []).map(runtime => ({ ...runtime, cliId: runtime.runtimeId, supportedProtocols: runtime.modelProtocols }));
  const compatible = model ? compatibleModelRuntimes(model, candidates) : candidates;
  const incompatible = Boolean(step.runtimeOverride && runtimes.isSuccess && (!model || models.isSuccess) && !compatible.some(runtime => runtime.runtimeId === step.runtimeOverride));
  const loading = (isEmployee && agent.isPending) || runtimes.isPending || models.isPending;
  return <PageFormField label={t("automation.hub.runtime")}>
    <AgentRuntimeSelect runtimes={compatible} runtimeId={step.runtimeOverride} automaticLabel={t("automation.hub.runtimeAuto")} ariaLabel={t("automation.hub.runtime")} loading={loading} failed={runtimes.isError || models.isError} disabled={isEmployee ? !model : loading} onChange={onChange} onRetry={() => { void runtimes.refetch(); void models.refetch(); }} />
    {incompatible && <p role="alert" className="text-xs text-destructive">{t("automation.hub.runtimeIncompatible")}</p>}
  </PageFormField>;
}
