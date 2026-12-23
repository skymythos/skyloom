import { ChevronDown, ChevronRight } from "lucide-react";
import { useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import type { AutopilotPublishedAgentSummary, AutopilotReleaseAvailabilityRequestAvailability } from "../../../api/generated/models";
import { useManagedAgentAvailability, useManagedAgentUsage, usePublishedManagedAgents } from "../../../lib/autopilot/queries";
import { describeError } from "../../../lib/query-feedback";
import { PageSection } from "../../product/page";
import { Badge } from "../../ui/badge";
import { Button } from "../../ui/button";
import { Dialog } from "../../ui/dialog";
import { Disclosure, DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../../ui/disclosure";
import { SelectControl } from "../../ui/select";
import { useI18n } from "../../use-i18n";
import { useAgentsHref } from "../primitives";

type ReleaseProps = { workspaceId: string; agentId: string; publishedVersion?: number };
type ReleaseAction = { version: AutopilotPublishedAgentSummary; availability: AutopilotReleaseAvailabilityRequestAvailability };

const actionLabels = {
  available: "autopilot.publish.openBindings",
  draining: "autopilot.publish.closeBindings",
  revoked: "autopilot.publish.revoke",
} as const;

const usageLabels = {
  draft: "autopilot.publish.draftUsage",
  published: "autopilot.publish.publishedUsage",
  run: "autopilot.publish.runUsage",
  trial: "autopilot.publish.trialUsage",
  session: "autopilot.publish.sessionUsage",
  pending_trigger: "autopilot.publish.pendingTriggerUsage",
  subscription: "autopilot.publish.subscriptionUsage",
} as const;

function releaseStatus(item: AutopilotPublishedAgentSummary) {
  if (item.reason === "version_closed_to_new_bindings") return "managedReleases.closed";
  if (item.reason === "version_revoked") return "managedReleases.revoked";
  return item.compatibility === "available" ? "managedReleases.available" : "managedReleases.unavailable";
}

export function releaseReason(item: AutopilotPublishedAgentSummary) {
  if (!item.reason) return undefined;
  if (item.reason === "version_closed_to_new_bindings") return "managedReleases.closed";
  if (item.reason === "version_revoked") return "managedReleases.revoked";
  if (item.reason === "execution_spec_unavailable") return "managedReleases.specUnavailable";
  if (item.reason === "execution_dependency_unavailable") return "managedReleases.dependencyUnavailable";
  return undefined;
}

function useAgentReleases(workspaceId: string, agentId: string) {
  const catalog = usePublishedManagedAgents(workspaceId);
  const items = (catalog.data ?? []).filter((item) => item.agentId === agentId).sort((left, right) => right.version - left.version);
  return { catalog, items };
}

function QueryError({ error, retry, stale = false }: { error: unknown; retry: () => void; stale?: boolean }) {
  const { t } = useI18n();
  return <div role="alert" className="flex flex-wrap items-center gap-2 text-xs text-destructive">
    {describeError(error, { t }).message}
    {stale && <span>{t("managedReleases.stale")}</span>}
    <Button type="button" variant="outline" size="sm" onClick={retry}>{t("common.retry")}</Button>
  </div>;
}

function ReleaseHeading({ item, current }: { item: AutopilotPublishedAgentSummary; current: boolean }) {
  const { t } = useI18n();
  return <div className="min-w-0">
    <div className="flex flex-wrap items-center gap-2">
      <strong className="text-sm">{t("autopilot.common.versionTag", { version: item.version })}</strong>
      {current && <Badge tone="success">{t("managedReleases.current")}</Badge>}
    </div>
    <p className="mt-1 text-xs text-muted-foreground">{t(releaseStatus(item))}</p>
  </div>;
}

export function ManagedAgentRecentReleases({ workspaceId, agentId, publishedVersion, onViewAll }: ReleaseProps & { onViewAll: () => void }) {
  const { t } = useI18n();
  const { catalog, items } = useAgentReleases(workspaceId, agentId);
  return <PageSection variant="plain" title={t("managedReleases.recent")}
    actions={<Button type="button" variant="ghost" size="sm" onClick={onViewAll}>{t("managedReleases.viewAll")}<ChevronRight /></Button>}>
    {catalog.isPending && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
    {catalog.isError && <QueryError error={catalog.error} stale={Boolean(catalog.data)} retry={() => void catalog.refetch()} />}
    {catalog.isSuccess && !items.length && <p className="text-xs text-muted-foreground">{t("autopilot.publish.noVersions")}</p>}
    {!!items.length && <ul className="divide-y divide-border-soft">
      {items.slice(0, 2).map((item) => <li key={item.version} className="py-3 first:pt-0 last:pb-0">
        <ReleaseHeading item={item} current={item.version === publishedVersion} />
      </li>)}
    </ul>}
  </PageSection>;
}

export function ManagedAgentReleases(props: ReleaseProps) {
  return <ReleaseHistory key={JSON.stringify([props.workspaceId, props.agentId])} {...props} />;
}

function ReleaseHistory({ workspaceId, agentId, publishedVersion }: ReleaseProps) {
  const { t } = useI18n();
  const href = useAgentsHref();
  const { catalog, items } = useAgentReleases(workspaceId, agentId);
  const [params] = useSearchParams();
  const [version, setVersion] = useState(0);
  const usage = useManagedAgentUsage(workspaceId, agentId, version || undefined);
  const update = useManagedAgentAvailability(workspaceId, agentId);
  const [action, setAction] = useState<ReleaseAction>();
  const releaseName = (item: AutopilotPublishedAgentSummary) => t("automation.managedAgent.versionLabel", { name: item.name, version: item.version });

  return <PageSection variant="plain" title={t("autopilot.publish.history")}>
    <div className="grid gap-4">
      {catalog.isPending && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
      {catalog.isError && <QueryError error={catalog.error} stale={Boolean(catalog.data)} retry={() => void catalog.refetch()} />}
      {catalog.isSuccess && !items.length && <p className="text-xs text-muted-foreground">{t("autopilot.publish.noVersions")}</p>}
      {!!items.length && <ul className="divide-y divide-border-soft border-y border-border-soft">
        {items.map((item) => {
          const reason = releaseReason(item);
          return <li key={item.version} className="py-4">
            <DisclosureRoot className="group">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <ReleaseHeading item={item} current={item.version === publishedVersion} />
                <DisclosureTrigger asChild>
                  <Button type="button" variant="ghost" size="sm" aria-label={t("managedReleases.detailsVersion", { version: item.version })}>
                    {t("managedReleases.details")}<ChevronDown className="size-4 transition-transform group-data-[state=open]:rotate-180" />
                  </Button>
                </DisclosureTrigger>
              </div>
              <DisclosureContent className="mt-4 grid gap-4">
                <dl className="grid gap-3 text-sm">
                  <div><dt className="text-xs text-muted-foreground">{t("managedReleases.name")}</dt><dd className="mt-1 break-words">{item.name}</dd></div>
                  {item.environmentId && <div><dt className="text-xs text-muted-foreground">{t("managedReleases.environment")}</dt><dd className="mt-1 break-all">{item.environmentId}</dd></div>}
                  {item.executionDigest && <div><dt className="text-xs text-muted-foreground">{t("automation.managedAgent.executionDigest")}</dt><dd className="mt-1 break-all font-mono text-xs">{item.executionDigest}</dd></div>}
                  {item.reason && <div><dt className="text-xs text-muted-foreground">{t("managedReleases.reason")}</dt><dd className="mt-1 break-words">{reason ? t(reason) : item.reason}</dd></div>}
                </dl>
                {item.executionDigest && <div className="grid gap-2">
                  <span className="text-xs font-medium text-muted-foreground">{t("managedReleases.manageAvailability")}</span>
                  <div className="flex flex-wrap gap-2">
                    {item.reason !== "version_closed_to_new_bindings" && item.reason !== "version_revoked" ? (
                      <Button type="button" size="sm" variant="outline" disabled={catalog.isError} onClick={() => setAction({ version: item, availability: "draining" })}>{t(actionLabels.draining)}</Button>
                    ) : (
                      <Button type="button" size="sm" variant="outline" disabled={catalog.isError} onClick={() => setAction({ version: item, availability: "available" })}>{t(actionLabels.available)}</Button>
                    )}
                    {item.reason !== "version_revoked" && <Button type="button" size="sm" variant="outline" disabled={catalog.isError} onClick={() => setAction({ version: item, availability: "revoked" })}>{t(actionLabels.revoked)}</Button>}
                  </div>
                </div>}
              </DisclosureContent>
            </DisclosureRoot>
          </li>;
        })}
      </ul>}
      <Disclosure key={params.get("usage")} title={t("autopilot.publish.usage")} defaultOpen={params.get("usage") === "open"}>
        <div className="grid gap-3">
          <SelectControl ariaLabel={t("autopilot.publish.usageVersion")} placeholder={t("autopilot.publish.usageVersion")} value={String(version)}
            options={[{ value: "0", label: t("autopilot.publish.allVersions") }, ...items.map((item) => ({ value: String(item.version), label: releaseName(item) }))]}
            onChange={(value) => setVersion(Number(value))} />
          {usage.isPending && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
          {usage.isError && <QueryError error={usage.error} stale={Boolean(usage.data)} retry={() => void usage.refetch()} />}
          {usage.isSuccess && !usage.data.total && <p className="text-xs text-muted-foreground">{t("autopilot.publish.usageEmpty")}</p>}
          {usage.isSuccess && usage.data.total > usage.data.data.length && <p className="text-xs text-muted-foreground">{t("autopilot.publish.usageTotal", { count: usage.data.total })}</p>}
          <ul className="grid gap-2 text-xs">
            {(usage.data?.data ?? []).map((item, index) => {
              const id = item.runId || item.sessionId || item.definitionId;
              const to = item.runId ? href(`runs/${encodeURIComponent(item.runId)}`) : item.sessionId
                ? href(`sessions/${encodeURIComponent(item.sessionId)}`) : item.definitionId
                  ? href(`flows/${encodeURIComponent(item.definitionId)}`) : null;
              return <li key={`${id}-${item.kind}-${item.nodeId}-${index}`} className="flex flex-wrap items-center gap-2">
                <span>{t(usageLabels[item.kind])}</span>
                <span>{t("autopilot.common.versionTag", { version: item.agentVersion })}</span>
                {to && <Link to={to} className="break-all underline">{id}</Link>}
                {item.nodeId && <span>{item.nodeId}</span>}
              </li>;
            })}
          </ul>
        </div>
      </Disclosure>
    </div>
    {action && <Dialog open title={t(actionLabels[action.availability])} description={releaseName(action.version)}
      tone={action.availability === "revoked" ? "danger" : "default"} closeDisabled={update.isPending} busy={update.isPending}
      onClose={() => { setAction(undefined); update.reset(); }}
      footer={<>
        <Button type="button" variant="outline" disabled={update.isPending} onClick={() => { setAction(undefined); update.reset(); }}>{t("agents.action.cancel")}</Button>
        <Button type="button" disabled={update.isPending || catalog.isError} onClick={() => {
          update.mutate({ version: action.version.version, availability: action.availability }, { onSuccess: () => setAction(undefined) });
        }}>{t("autopilot.publish.availabilityConfirm")}</Button>
      </>}>
      <p className="text-sm">{t(action.availability === "revoked" ? "autopilot.publish.revokeDescription" : action.availability === "draining" ? "autopilot.publish.closeDescription" : "autopilot.publish.openDescription")}</p>
      {update.isError && <p role="alert" className="text-xs text-destructive">{describeError(update.error, { t }).message}</p>}
    </Dialog>}
  </PageSection>;
}
