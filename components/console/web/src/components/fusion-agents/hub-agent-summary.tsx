import { useQueries, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { ChevronsUpDown } from "lucide-react";
import { useAgentsScope } from "../../lib/fusion-agents/api-context";
import type { FlowStep } from "../../lib/fusion-agents/contract";
import { PageField, PageFormField } from "../product/page";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { useModalOverlay } from "../ui/overlay-layer-context";
import { useI18n } from "../use-i18n";

export function useHubAgent(step: FlowStep) {
  const { api, root } = useAgentsScope();
  return useQuery({ queryKey: [...root, "hub-release", step.agentRef], queryFn: () => step.agentRef ? api.getHubAgent(step.agentRef) : Promise.resolve(null), enabled: !!step.agentRef, staleTime: 60_000, retry: false });
}

export function HubAgentSummary({ step, onChange, onConfigure }: { step: FlowStep; onChange?: () => void; onConfigure?: () => void }) {
  const { t } = useI18n();
  const [details, setDetails] = useState(false);
  const nested = useModalOverlay();
  const query = useHubAgent(step);
  const agent = query.data;
  const modelName = agent?.model || step.model;
  const capabilities = agent?.capabilities ?? step.capabilities;
  return <>
    <PageFormField label={t("automation.hub.agent")} aside={<div className="flex gap-3">{onConfigure && <Button variant="link" size="inline" onClick={onConfigure}>{t("automation.hub.create")}</Button>}<Button variant="link" size="inline" disabled={!agent} onClick={() => setDetails(true)}>{t("automation.hub.details")}</Button></div>}>
      <Button variant="outline" className="w-full justify-between" aria-label={t(step.agentRef ? "automation.hub.change" : "automation.hub.select")} disabled={!onChange} onClick={onChange}>
        <span className="flex min-w-0 items-center gap-2"><span className="truncate">{agent?.name || step.agentName || step.agentRef?.employeeId || step.agentRef?.assetId || t("automation.hub.select")}</span></span><ChevronsUpDown className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
      </Button>
      {step.agentRef && modelName && (
        <p data-slot="hub-agent-meta" className="text-xs text-muted-foreground">
          {t("agents.term.model")}: {modelName}
          {capabilities.length > 0 && ` · ${t("agents.flows.canvasTools", { count: capabilities.length })}`}
        </p>
      )}
      {step.agentRef && (query.isError || query.data === null) && <p role="status" className="text-xs text-warning">{t("template.lifecycle.agentUnavailable")} <Button variant="link" size="inline" onClick={() => void query.refetch()}>{t("common.retry")}</Button></p>}
    </PageFormField>
    {details && agent && <Dialog open title={agent.name} layer={nested ? "nested" : "default"} onClose={() => setDetails(false)} footer={<Button onClick={() => setDetails(false)}>{t("agents.action.close")}</Button>}>
      <div className="grid gap-5 text-sm">
        <PageField label={t("automation.hub.instructions")}><p className="whitespace-pre-wrap break-words text-xs">{agent.instructions}</p></PageField>
        <PageField label={t("agents.term.model")}>{agent.model}</PageField>
        <PageField label={t("agents.term.tools")}><span className="break-all">{agent.capabilities.join(", ") || "—"}</span></PageField>
      </div>
    </Dialog>}
  </>;
}

export function useHubSteps(steps: FlowStep[]) {
  const { api, root } = useAgentsScope();
  const queries = useQueries({ queries: steps.map(step => ({ queryKey: [...root, "hub-release", step.agentRef], queryFn: () => step.agentRef ? api.getHubAgent(step.agentRef) : Promise.resolve(null), enabled: !!step.agentRef, staleTime: 60_000, retry: false })) });
  const resolved = steps.map((step, index) => {
    const agent = queries[index].data;
    return agent ? { ...step, agentName: agent.name, model: agent.model, capabilities: agent.capabilities } : step;
  });
  return { steps: resolved, queries: queries.filter((_, index) => !!steps[index].agentRef) };
}
