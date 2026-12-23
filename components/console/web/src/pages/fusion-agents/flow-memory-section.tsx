import { useId, useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { CoworkFlowMemoryItem } from "../../api/generated/models";
import { useAgentsHref } from "../../components/fusion-agents/primitives";
import { PageSection } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { Switch } from "../../components/ui/switch";
import { useI18n } from "../../components/use-i18n";
import { useAgentsScope } from "../../lib/fusion-agents/api-context";
import type { FlowDefinition, FusionAgentsApi, RunDetail } from "../../lib/fusion-agents/contract";

type MemoryApi = NonNullable<FusionAgentsApi["flowMemory"]>;
type Decision = { item: CoworkFlowMemoryItem; value: "approved" | "rejected" };

export function FlowMemorySection({ flow }: { flow: FlowDefinition }) {
  const { api } = useAgentsScope();
  return api.flowMemory && flow.publishedRevision ? <FlowMemoryReview flow={flow} api={api.flowMemory} /> : null;
}

function FlowMemoryReview({ flow, api }: { flow: FlowDefinition; api: MemoryApi }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const toggleId = useId();
  const [cursors, setCursors] = useState([""]);
  const key = ["automation-memory", flow.workspaceId, flow.id];
  const page = useQuery({ queryKey: [...key, cursors.at(-1)], queryFn: ({ signal }) => api.list(flow.id, cursors.at(-1) ?? "", signal), retry: false });
  const update = () => client.invalidateQueries({ queryKey: key });
  const settings = useMutation({ mutationFn: (enabled: boolean) => api.settings(flow.id, enabled), onSuccess: update, meta: { feedback: { error: "inline" } } });
  const review = useMutation({ mutationFn: (d: Decision) => api.review(flow.id, d.item.id, d.item.revision, d.value), onSuccess: update, onError: update, meta: { feedback: { error: "inline" } } });
  const data = page.data;
  if (data && !data.available) return null;
  return (
    <PageSection title={t("agents.memory.title")} description={t("agents.memory.description")} actions={data?.canEdit && <>
      <label htmlFor={toggleId} className="text-sm">{t("agents.memory.enable")}</label>
      <Switch id={toggleId} checked={data.enabled} disabled={settings.isPending} onCheckedChange={(enabled) => settings.mutate(enabled)} />
    </>}>
      {(page.isError || settings.isError || review.isError) && <p role="alert" className="text-sm text-destructive">{t("agents.memory.error")}</p>}
      {(data?.canEdit || page.isError) && (
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={() => { settings.reset(); review.reset(); void page.refetch(); }}>{t("agents.memory.refresh")}</Button>
          {cursors.length > 1 && <Button size="sm" variant="outline" onClick={() => setCursors((old) => old.slice(0, -1))}>{t("agents.memory.previous")}</Button>}
          {data?.nextCursor && <Button size="sm" variant="outline" onClick={() => setCursors((old) => [...old, data.nextCursor])}>{t("agents.memory.next")}</Button>}
        </div>
      )}
      {data?.canEdit && <>
        {data.items.length === 0 ? <p className="mt-3 text-sm text-muted-foreground" role="status">{t("agents.memory.empty")}</p> : (
          <ul role="list" className="divide-y divide-border">
            {data.items.map((item) => <MemoryReviewRow key={item.id} item={item} steps={flow.steps} busy={review.isPending} onReview={review.mutate} />)}
          </ul>
        )}
      </>}
    </PageSection>
  );
}

function MemoryReviewRow({ item, steps, busy, onReview }: { item: CoworkFlowMemoryItem; steps: FlowDefinition["steps"]; busy: boolean; onReview: (d: Decision) => void }) {
  const { t } = useI18n();
  const href = useAgentsHref();
  const contentId = useId();
  return (
    <li className="grid min-w-0 gap-2 py-3 text-sm">
      <p id={contentId} className="whitespace-pre-wrap break-words">{item.content}</p>
      <div className="flex flex-wrap items-center gap-3 text-xs">
        <span role="status">{t(`agents.memory.status.${item.status}`)}</span>
        <span>{steps.find((step) => step.id === item.nodeId)?.name ?? item.nodeId}</span>
        <Link className="text-console-action underline-offset-4 hover:underline" to={href(`runs/${item.sourceRunId}`)}>{t("agents.memory.sourceRun")}</Link>
        {item.status === "candidate" && <Button size="sm" aria-describedby={contentId} disabled={busy} onClick={() => onReview({ item, value: "approved" })}>{t("agents.memory.approve")}</Button>}
        {item.status !== "rejected" && <Button size="sm" aria-describedby={contentId} variant="outline" disabled={busy} onClick={() => onReview({ item, value: "rejected" })}>{t(item.status === "approved" ? "agents.memory.disable" : "agents.memory.reject")}</Button>}
      </div>
    </li>
  );
}

export function RunMemorySection({ run }: { run: RunDetail }) {
  const { t } = useI18n();
  const href = useAgentsHref();
  if (!run.memory) return null;
  return (
    <PageSection title={t("agents.memory.runTitle")} description={t("agents.memory.runHint")}>
      {run.memory.entries.length === 0 ? <p className="text-sm text-muted-foreground">{t("agents.memory.runEmpty")}</p> : (
        <ul role="list" className="divide-y divide-border">
          {run.memory.entries.map((item) => <li key={item.id} className="space-y-2 py-3 text-sm">
            <p className="whitespace-pre-wrap break-words">{item.content}</p>
            <p className="flex flex-wrap gap-2 text-xs text-muted-foreground">
              <span>{run.steps.find((step) => step.id === item.nodeId)?.name ?? item.nodeId}</span>
              <span>{t("agents.memory.revision", { revision: String(item.revision) })}</span>
              <Link className="text-console-action underline-offset-4 hover:underline" to={href(`runs/${item.sourceRunId}`)}>{t("agents.memory.sourceRun")}</Link>
            </p>
          </li>)}
        </ul>
      )}
    </PageSection>
  );
}
