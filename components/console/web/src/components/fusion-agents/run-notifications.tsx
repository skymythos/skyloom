import { useMutation, useQuery } from "@tanstack/react-query";
import { adaptivePollInterval } from "../../lib/query-feedback";
import { useParams } from "react-router-dom";
import { useFusionAgentsApi } from "../../lib/fusion-agents/api-context";
import { connectionKeys } from "../../lib/notification-connections";
import { QueryState } from "../query-state";
import { PageSection } from "../product/page";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../ui/table";
import { useI18n } from "../use-i18n";
import type { MessageKey } from "../../lib/i18n";

const deliveryErrorKeys: Record<string, MessageKey> = {
  message_template_invalid: "automation.notify.failure.template",
  authentication_failed: "automation.notify.failure.authentication",
  permission_denied: "automation.notify.failure.permission",
  rate_limited: "automation.notify.failure.rateLimit",
  invalid_response: "automation.notify.failure.response",
  destination_unavailable: "automation.notify.failure.unavailable",
};

/** 投递是独立于 DAG 的状态；重新投递不会创建或重跑 Run。 */
export function RunNotifications({ runId, expected }: { runId: string; expected: string[] }) {
  const { workspaceId = "" } = useParams();
  const { t, formatError, locale } = useI18n();
  const api = useFusionAgentsApi();
  const query = useQuery({ queryKey: ["notification-deliveries", workspaceId], queryFn: () => api.listNotificationDeliveries(), refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: query => !expected.every(id => query.state.data?.some((delivery: { runId: string; connectionId: string; status: string }) => delivery.runId === runId && delivery.connectionId === id && delivery.status !== "pending")) }), retry: false });
  const connections = useQuery({ queryKey: connectionKeys.usable(workspaceId), queryFn: () => api.listNotificationOptions(), retry: false });
  const retry = useMutation({ mutationFn: (id: string) => api.retryNotificationDelivery(id), onSuccess: () => query.refetch(), meta: { feedback: { error: "inline" } } });
  const rows = (query.data ?? []).filter(delivery => delivery.runId === runId);
  return <PageSection title={t("automation.notify.deliveries")} description={t("automation.notify.deliveryHint")}>
    <QueryState query={query} isEmpty={rows.length === 0} empty={{ title: t("automation.notify.noDeliveries") }}>
      <Table className="text-xs"><TableHeader><TableRow><TableHead>{t("automation.notify.connection")}</TableHead><TableHead>{t("automation.notify.status")}</TableHead><TableHead>{t("automation.notify.attempts")}</TableHead><TableHead>{t("automation.notify.nextAt")}</TableHead><TableHead /></TableRow></TableHeader><TableBody>
        {rows.map(delivery => <TableRow key={delivery.id}><TableCell className="whitespace-normal break-all">{connections.data?.find(connection => connection.id === delivery.connectionId)?.name ?? delivery.connectionId}{delivery.lastError && <p className="mt-1 text-destructive">{t("automation.notify.error")}: {deliveryErrorKeys[delivery.lastError] ? t(deliveryErrorKeys[delivery.lastError]) : delivery.lastError}</p>}</TableCell><TableCell><Badge tone={delivery.status === "dead" ? "warning" : "muted"}>{delivery.status === "dead" || delivery.status === "pending" || delivery.status === "delivered" ? t(`automation.notify.${delivery.status}`) : delivery.status}</Badge></TableCell><TableCell>{delivery.attempts}</TableCell><TableCell>{delivery.status === "pending" ? new Date(delivery.nextAt).toLocaleString(locale) : "—"}</TableCell><TableCell>{delivery.status === "dead" && <Button size="xs" variant="outline" disabled={retry.isPending} onClick={() => retry.mutate(delivery.id)}>{t("automation.notify.retry")}</Button>}</TableCell></TableRow>)}
      </TableBody></Table>
    </QueryState>
    {retry.isError && <p role="alert" className="text-xs text-destructive">{formatError(retry.error)}</p>}
  </PageSection>;
}
