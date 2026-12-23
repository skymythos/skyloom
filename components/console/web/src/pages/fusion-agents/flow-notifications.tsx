import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import type { CoworkNotification, CoworkNotificationEventsItem, NotificationConnectionOption } from "../../api/generated/models";
import { PageDisclosureSection, PageFormField, PageFormGrid, PageSection } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { MultiSelect } from "../../components/ui/multi-select";
import { SelectControl } from "../../components/ui/select";
import { useI18n } from "../../components/use-i18n";
import { DegradedHint, isDegraded } from "../../components/fusion-agents/degraded-hint";
import { Skeleton } from "../../components/ui/skeleton";
import type { FlowDefinition } from "../../lib/fusion-agents/contract";
import { connectionKeys } from "../../lib/notification-connections";
import { useDeliveryTargets, useFusionAgentsApi } from "../../lib/fusion-agents/api-context";
import { CodeBlock } from "../../components/fusion-agents/primitives";
import { DeliverRow } from "./flow-sections";

const EVENTS: CoworkNotificationEventsItem[] = ["succeeded", "failed", "canceled"];

/** 作者只引用可用连接，成员查询永远不读取管理员的 URL 或密钥。 */
export function FlowNotifications({ flow, update, deliverIssue, collapsible = false }: { flow: FlowDefinition; update: (patch: Partial<FlowDefinition>) => void; deliverIssue?: string; collapsible?: boolean }) {
  const { t } = useI18n();
  const api = useFusionAgentsApi();
  const targetsQuery = useDeliveryTargets();
  const query = useQuery({ queryKey: connectionKeys.usable(flow.workspaceId), queryFn: () => api.listNotificationOptions(), retry: false });
  const rules = flow.notifications;
  const options = query.data ?? [];
  const available = options.filter(option => !rules.some(rule => rule.connectionId === option.id));
  const set = (index: number, next: CoworkNotification) => update({ notifications: rules.map((rule, i) => i === index ? next : rule) });
  const showProgressCheckbox = Boolean(flow.deliverTo) || rules.length > 0 || Boolean(flow.notifyOnProgressOnly);

  const manageLink = (
    <Button asChild size="sm" variant="outline">
      <Link to={`/w/${encodeURIComponent(flow.workspaceId)}/agents/connections?flowId=${encodeURIComponent(flow.id)}`}>{t("automation.notify.manage")}</Link>
    </Button>
  );

  const content = (
    <PageFormGrid>
      <DeliverRow flow={flow} update={update} issue={deliverIssue} targetsQuery={targetsQuery} />
      {showProgressCheckbox && (
        <label className="flex items-center gap-2 text-sm">
          <Checkbox id="flow-progress-notifications" checked={Boolean(flow.notifyOnProgressOnly)} onCheckedChange={on => update({ notifyOnProgressOnly: on === true })} />
          {t("automation.authoring.notifyOnProgressOnly")}
        </label>
      )}
      <div className="grid gap-3">
        <div className="flex items-center justify-between gap-2">
          <p className="text-sm font-medium">{t("automation.notify.connections")}</p>
          {collapsible && manageLink}
        </div>
        {query.isPending && <Skeleton className="h-9 w-full" />}
        {query.isError && <DegradedHint active message={t("automation.authoring.notificationLoadFailed")} onRetry={() => void query.refetch()} />}
        {query.isSuccess && options.length === 0 && <p role="status" className="text-xs text-muted-foreground">{t("automation.notify.empty")}</p>}
        {available.length > 0 && rules.length < 20 && <PageFormField label={t("automation.notify.add")}><SelectControl ariaLabel={t("automation.notify.add")} value="" placeholder={t("automation.notify.choose")} options={available.map(option => ({ value: option.id, label: `${option.name} · ${t(`automation.notify.${option.scope}`)}` }))} onChange={connectionId => update({ notifications: [...rules, { connectionId, events: ["succeeded", "failed"], export: {} }] })} /></PageFormField>}
      </div>
      {rules.map((rule, index) => <NotificationRule key={rule.connectionId} rule={rule} option={options.find(option => option.id === rule.connectionId)} loaded={query.isSuccess} onChange={next => set(index, next)} onRemove={() => update({ notifications: rules.filter((_, i) => i !== index) })} />)}
      {rules.length > 0 && <p className="text-xs text-muted-foreground">{t("automation.notify.retryHint")}</p>}
    </PageFormGrid>
  );

  if (!collapsible) {
    return (
      <PageSection title={t("automation.authoring.notificationsTitle")} description={t("automation.authoring.notificationsHint")} actions={manageLink}>
        {content}
      </PageSection>
    );
  }

  const targetMatch = flow.deliverTo ? targetsQuery.data?.find(target => target.value === flow.deliverTo) : undefined;
  const targetSummary = !flow.deliverTo
    ? t("agents.flows.dontSend")
    : targetMatch?.kind === "platformDirect"
      ? t("agents.flows.platformDirect")
      : targetMatch?.kind === "direct"
        ? t("agents.flows.directChat")
        : targetMatch?.label ?? t("agents.flows.unlinkedTarget");
  const webhooksSummary = rules.length > 0
    ? t("agents.flows.notifySummaryWebhooks", { count: rules.length })
    : t("agents.flows.notifySummaryNoWebhooks");
  const summary = [
    targetSummary,
    webhooksSummary,
    ...(flow.notifyOnProgressOnly ? [t("agents.flows.notifySummaryProgress")] : []),
  ].join(" · ");
  const hasConfigured = Boolean(flow.deliverTo) || rules.length > 0 || Boolean(flow.notifyOnProgressOnly);
  const forceOpen = Boolean(deliverIssue) || isDegraded(targetsQuery) || query.isError;

  return (
    <PageDisclosureSection title={t("automation.authoring.notificationsTitle")} summary={summary} defaultOpen={hasConfigured} forceOpen={forceOpen}>
      <p className="mb-3 text-xs text-muted-foreground">{t("automation.authoring.notificationsHint")}</p>
      {content}
    </PageDisclosureSection>
  );
}

function NotificationRule({ rule, option, loaded, onChange, onRemove }: { rule: CoworkNotification; option?: NotificationConnectionOption; loaded: boolean; onChange: (rule: CoworkNotification) => void; onRemove: () => void }) {
  const { t } = useI18n();
  const selected = Object.values(rule.export);
  const fields = [...new Set([...(option?.allowedFields ?? []), ...selected])];
  const selectFields = (paths: string[]) => onChange({ ...rule, export: notificationExports(paths, rule.export) });
  return <div className="grid min-w-0 gap-4 border-t border-border py-4">
    <div className="flex items-center justify-between gap-3"><strong className="text-sm">{option?.name ?? rule.connectionId}</strong><Button size="xs" variant="ghost" onClick={onRemove}>{t("automation.notify.remove")}</Button></div>
    {loaded && !option && <p role="alert" className="text-xs text-destructive">{t("automation.notify.unavailable")}</p>}
    <PageFormField label={t("automation.notify.events")}><div className="flex flex-wrap gap-4">{EVENTS.map(event => <label key={event} className="flex items-center gap-2 text-xs"><Checkbox checked={rule.events.includes(event)} disabled={rule.events.length === 1 && rule.events.includes(event)} onCheckedChange={on => onChange({ ...rule, events: on ? [...rule.events, event] : rule.events.filter(item => item !== event) })} />{t(`automation.notify.${event}`)}</label>)}</div></PageFormField>
    <PageFormField label={t("automation.notify.fields")}><MultiSelect placeholder={t("automation.notify.fields")} label={t("automation.notify.fields")} value={selected} display="tags" options={fields.map(value => ({ value, label: value }))} onValueChange={selectFields} disabled={!option} /><p className="text-xs text-muted-foreground">{t("automation.notify.metadata")}</p></PageFormField>
    <details className="text-xs"><summary className="cursor-pointer text-muted-foreground">{t("automation.notify.preview")}</summary><CodeBlock label={t("automation.notify.preview")} code={JSON.stringify({ id: "<event-id>", workspaceId: "<workspace-id>", source: "cowork", type: `cowork.run.${rule.events[0]}`, subject: "<flow-id>", occurredAt: "<RFC3339>", correlationId: "<run-id>", depth: 1, receivedAt: "<RFC3339>", data: Object.fromEntries(Object.entries(rule.export).map(([key, source]) => [key, `<${source}>`])) }, null, 2)} /></details>
  </div>;
}

/** 保留现有对外字段名，长源路径使用短别名，避免超出后端 100 字符限制。 */
export function notificationExports(paths: string[], current: Record<string, string>): Record<string, string> {
  const result = new Map<string, string>();
  for (const [index, path] of paths.entries()) {
    const existing = Object.entries(current).find(([, source]) => source === path)?.[0];
    const base = existing ?? (path.length <= 100 ? path : `field_${index + 1}`);
    let name = base, attempt = 0;
    while (result.has(name)) name = `${base.slice(0, 90)}_${index}_${++attempt}`;
    result.set(name, path);
  }
  return Object.fromEntries(result);
}
