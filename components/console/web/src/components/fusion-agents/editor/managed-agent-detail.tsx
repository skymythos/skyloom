import { useQuery } from "@tanstack/react-query";
import { Bot, CheckCheck, Cpu, FileCheck2, PencilLine, PlugZap, Sparkles, Trash2 } from "lucide-react";
import type { ReactNode } from "react";
import type { AutopilotManagedAgent } from "../../../api/generated/models";
import { activeEdition } from "../../../edition";
import { usePublishedManagedAgents } from "../../../lib/autopilot/queries";
import { useCurrentIdentity } from "../../../lib/auth-api";
import { canDeleteByOwnership } from "../../../lib/permissions";
import { listManagedRoleModels } from "../../../lib/http-api";
import { useAgentCapabilityCatalog } from "../../../pages/agent-capability-data";
import { sameCapabilityReference } from "../../capability-multi-select";
import { PageHeader, PageSection } from "../../product/page";
import { Badge } from "../../ui/badge";
import { Button } from "../../ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../ui/tabs";
import { useI18n } from "../../use-i18n";
import { toManagedAgentCapabilities } from "../managed-agent-step-define";
import { useAgentsHref } from "../primitives";
import { ManagedAgentRecentReleases, ManagedAgentReleases } from "../publication/managed-agent-releases";

const tabKeys = {
  summary: "managedDetail.summary",
  config: "managedDetail.config",
  versions: "managedDetail.versions",
} as const;

export type ManagedAgentTab = keyof typeof tabKeys;

export function managedAgentTab(raw: string | null): ManagedAgentTab {
  return raw === "config" || raw === "versions" ? raw : "summary";
}

function CapabilitySummary({ draft }: { draft: AutopilotManagedAgent }) {
  const { t } = useI18n();
  const catalog = useAgentCapabilityCatalog(draft.workspaceId);
  const models = useQuery({
    queryKey: ["managed-role-default-models", draft.workspaceId],
    queryFn: () => listManagedRoleModels(draft.workspaceId),
    enabled: Boolean(draft.model),
    retry: false,
  });
  const model = models.data?.models?.find(({ modelRef }) => modelRef.gatewayId + "::" + modelRef.model === draft.model);
  const refs = toManagedAgentCapabilities(draft);
  const capabilities = (kind: "skill" | "mcp") => refs.filter(ref => ref.kind === kind).map(ref => {
    const match = catalog.data?.find(option => option.reference && sameCapabilityReference(option.reference, ref));
    return match?.displayName || ref.name;
  });
  const groups = [
    { icon: Cpu, label: t("employee.platform.editor.model"), values: [model?.displayName || draft.model || t("managedDetail.modelEmpty")] },
    { icon: Sparkles, label: t("employee.platform.editor.skills"), values: capabilities("skill") },
    { icon: PlugZap, label: t("managedDetail.mcp"), values: capabilities("mcp") },
  ];
  return (
    <PageSection variant="plain" title={t("managedDetail.abilities")}>
      <dl className="grid min-w-0 divide-y divide-border text-sm">
        {groups.map(({ icon: Icon, label, values }) => (
          <div key={label} className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-4 gap-y-1 py-3">
            <dt className="flex items-center gap-2 text-muted-foreground"><Icon className="size-4" aria-hidden="true" />{label}</dt>
            <dd className="min-w-0 max-w-full break-all font-medium">
              {values.length ? values.join(t("managedDetail.separator")) : <span className="font-normal text-muted-foreground">{t("managedDetail.none")}</span>}
            </dd>
          </div>
        ))}
      </dl>
    </PageSection>
  );
}

export function ManagedAgentDetail({
  draft, dirty, busy, tab, onTab, onDelete, actions, feedback, configuration, deployment,
}: {
  draft: AutopilotManagedAgent;
  dirty: boolean;
  busy: boolean;
  tab: ManagedAgentTab;
  onTab: (tab: ManagedAgentTab) => void;
  onDelete: () => void;
  actions: ReactNode;
  feedback: ReactNode;
  configuration: ReactNode;
  deployment: ReactNode;
}) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const canDelete = canDeleteByOwnership(identity.data, draft.workspaceId, "agent.managed:delete_any", "agent.managed:delete_own", draft.createdBy).allowed;
  const href = useAgentsHref();
  const pending = draft.hasDraftChanges || !draft.publishedVersion;
  const StateIcon = dirty ? PencilLine : pending ? FileCheck2 : CheckCheck;
  const releases = { workspaceId: draft.workspaceId, agentId: draft.id, publishedVersion: draft.publishedVersion };
  const publishedCatalog = usePublishedManagedAgents(draft.workspaceId);
  const currentRelease = draft.publishedVersion
    ? (publishedCatalog.data ?? []).find((item) => item.agentId === draft.id && item.version === draft.publishedVersion)
    : undefined;
  const legacyRelease = currentRelease?.reason === "execution_spec_unavailable";
  return (
    <>
      <PageHeader
        back={{ label: t("autopilot.agents.title"), to: href("managed") }}
        title={<>
          <Bot className="size-6 shrink-0 text-console-action" aria-hidden="true" />
          <span className="min-w-0 break-all">{draft.name.trim() || t("managedDetail.untitled")}</span>
          <Badge tone={draft.publishedVersion ? "success" : "muted"}>
            {draft.publishedVersion ? t("managedDetail.published", { version: draft.publishedVersion }) : t("managedDetail.unpublished")}
          </Badge>
        </>}
        description={draft.responsibility && <span className="break-all">{draft.responsibility}</span>}
        actions={<>
          {canDelete && (
            <Button type="button" variant="destructive-ghost" size="sm" disabled={busy} onClick={onDelete}>
              <Trash2 className="size-4" aria-hidden="true" />
              {t("autopilot.agents.actionDelete")}
            </Button>
          )}
          {tab === "config" || dirty || pending ? actions : (
            <Button type="button" disabled={busy} onClick={() => onTab("config")}>
              <PencilLine className="size-4" aria-hidden="true" />{t("managedDetail.edit")}
            </Button>
          )}
        </>}
      />
      <Tabs activationMode="manual" value={tab} onValueChange={value => onTab(managedAgentTab(value))}>
        <div className="flex flex-wrap items-center justify-between gap-x-4 border-b border-border">
          <TabsList variant="underline" className="border-0" aria-label={t("autopilot.agents.title")}>
            {Object.entries(tabKeys).map(([id, key]) => (
              <TabsTrigger key={id} value={id} variant="underline" disabled={busy}>{t(key)}</TabsTrigger>
            ))}
          </TabsList>
          <span role="status" className="flex items-center gap-1.5 py-2 text-xs text-muted-foreground">
            <StateIcon aria-hidden="true" className={dirty ? "size-4 text-warning" : "size-4"} />
            {t(dirty ? "managedDetail.unsaved" : pending ? "managedDetail.pending" : "managedDetail.synced")}
          </span>
        </div>
        {feedback}
        {legacyRelease && (
          <div role="status" className="mt-4 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-warning/30 bg-warning/10 px-4 py-2.5 text-xs text-foreground">
            <span>{t("managedDetail.legacyReleaseHint")}</span>
            {tab !== "config" && (
              <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => onTab("config")}>
                {t("managedDetail.republishAction")}
              </Button>
            )}
          </div>
        )}
        <TabsContent value="summary" className="pt-6">
          <PageSection variant="plain" sectionId="agent-overview" className="grid items-start gap-8 @4xl:grid-cols-5 @4xl:gap-10">
            <div className="min-w-0 @4xl:col-span-3">{deployment}</div>
            <div className="grid min-w-0 gap-7 @4xl:col-span-2 @4xl:border-l @4xl:border-border @4xl:pl-8">
              <CapabilitySummary draft={draft} />
              {activeEdition().renderManagedAgentGroupBindings({ workspaceId: draft.workspaceId, agentId: draft.id })}
              <ManagedAgentRecentReleases {...releases} onViewAll={() => onTab("versions")} />
            </div>
          </PageSection>
        </TabsContent>
        <TabsContent value="config" className="pt-6">
          <PageSection variant="plain" sectionId="agent-config">{configuration}</PageSection>
        </TabsContent>
        <TabsContent value="versions" className="pt-6"><ManagedAgentReleases {...releases} /></TabsContent>
      </Tabs>
    </>
  );
}
