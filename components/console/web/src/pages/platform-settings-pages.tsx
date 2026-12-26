import { activeEdition } from "../edition";
import type { Translator } from "../lib/i18n";
import { useI18n } from "../components/use-i18n";
import { useSearchDraft } from "../lib/use-search-draft";
import { useSettingsDraftGuard } from "../components/settings-draft-guard";
import { Disclosure } from "../components/ui/disclosure";
import { Dialog } from "../components/ui/dialog";
import { RuntimeSettingsPage } from "./runtime-settings-page";
import { runtimeKindLabel, runtimeTab } from "./runtime-environment-model";
import { useEffect, useId, useRef, useState, type RefObject } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Archive, KeyRound, LogIn, Plus, RotateCcw, SlidersHorizontal, X } from "lucide-react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { PageFrame, PageColumn, PageHeader, PageState, PageFormField } from "../components/product/page";
import { getTrackerOAuthConfig, listAdminTrackerConnectors, saveAdminTrackerConnector, saveTrackerOAuthConfig } from "../api/tracker-connectors";
import { archiveManagedWorkspace, createManagedWorkspace, deleteWorkspaceLLMCredential, getLLMGateways, getWorkspaceLLMCredentials, listAdminGitConnectors, listManagedWorkspaces, listWorkspaceConnectorDefinitions, restoreManagedWorkspace, setWorkspaceLLMCredential } from "../lib/http-api";
import { addExistingWorkspaceMember } from "../lib/workspace-access";
import type { AuthIdentity, ManagedWorkspace, Organization } from "../lib/types";
import { canManageWorkspaceSettings } from "../lib/workspace-settings-api";
import { hasPlatformPermission } from "../lib/permissions";
import { formatWorkspaceName } from "../lib/workspace-name";
import type { TrackerConnector } from "../api/generated/models";
import { ApiClientError } from "../api/errors";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";
import { Input } from "../components/ui/input";
import { Drawer, DrawerContent, DrawerTitle, DrawerDescription, DrawerClose } from "../components/ui/drawer";
import { SelectControl } from "../components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { Table, TableHeader, TableHead, TableRow, TableBody, TableCell, TableActions, TableActionButton, TableMoreButton } from "../components/ui/table";
import { EnterpriseConnectorSettingsPage, isSupportedEnterpriseProvider } from "./enterprise-connector-settings-page";
import { GitConnectorEditor } from "./git-services-settings-page";
import { ConnectorConfigurationCard, type ConnectorConfigurationSummary } from "./platform-connector-card";
import { WebhookConfiguration, WebhookServiceDialog } from "./platform-connector-webhook";
import { ConnectorInfoCard, ConnectorStatusBadge } from "./connectors/connector-dialog-chrome";
import { connectorEventsConnectors } from "../api/generated/connector-events/connector-events";
import { MaaSGatewaySettingsPage } from "./maas-gateway-settings-page";
import { LLMGatewaySettingsPage } from "./llm-gateway-settings-page";
import type { LLMSettingsSection } from "../lib/platform-model-settings";
import { WorkspaceSandboxSettings } from "./workspace-sandbox-settings";
import { WorkspaceMembersSettingsPage } from "./workspace-members-settings-page";
import { WorkspaceRename } from "./workspace-basic-settings-form";
import { AutomationConcurrencySettings } from "./automation-concurrency-settings";

export type PlatformSettingsSection = "workspaces" | "workspace-policy" | "workspace-members" | "workspace-llm" | "workspace-sandbox" | "workspace-provider" | "knowledge-models" | "im" | "ai-gateway" | "chat-agent" | "memory" | "agent-cli" | "git" | "sandbox" | "connectors";

const panelClassName = "min-w-0 border-b border-border";
const panelHeaderClassName = "flex min-h-14 gap-2 border-b border-border py-3 flex-row items-center justify-between";
const formGridClassName = "grid min-w-0 gap-3 grid-cols-2";
const errorClassName = "rounded-xl border border-border bg-muted px-3 py-2 text-sm text-foreground col-span-2";

const metadata: (t: Translator) => Record<PlatformSettingsSection, { title: string; description: string }> = (t: Translator) => ({
  workspaces: { title: t("settings.console.workspace"), description: t("settings.platformSettingsPages.manageWorkspacesTheirMembersAndResources") },
  "workspace-policy": { title: t("agents.flows.runPolicy"), description: t("agents.flows.workspacePolicyDescription") },
  "workspace-members": { title: t("settings.platformSettingsPages.member"), description: t("settings.platformSettingsPages.manageWorkspaceMembersAndRoles") },
  "workspace-llm": { title: t("settings.platformSettingsPages.modelCredentials"), description: t("settings.platformSettingsPages.viewCredentialSourcesForThisWorkspace") },
  "workspace-sandbox": { title: t("settings.platformSettingsPages.runtimeEnvironments"), description: t("settings.platformSettingsPages.runtimeConfigurationIsManagedAtPlatformLevel") },
  "workspace-provider": { title: t("settings.platformSettingsPages.runtimeEnvironments"), description: t("settings.platformSettingsPages.clusterConfigurationIsManagedAtPlatformLevel") },
  "knowledge-models": { title: t("catalog.final.staticKnowledgeModels"), description: t("settings.platformSettingsPages.selectAPlatformDefaultEmbeddingModel") },
  im: { title: t("settings.platformSettingsPages.enterpriseIm"), description: t("settings.platformSettingsPages.connectThePlatformBotEnterpriseLoginAndDocumentAuthorization") },
  "ai-gateway": { title: t("catalog.final.staticAiGateway"), description: t("settings.platformSettingsPages.manageLlmAndEmbeddingIntegrationsTogetherWithIndependentUrls") },
  "chat-agent": { title: t("settings.console.assistantAgent"), description: t("settings.maas.assistantDescription") },
  memory: { title: t("settings.modelSettings.memoryTitle"), description: t("settings.modelSettings.memoryDescription") },
  "agent-cli": { title: t("settings.modelSettings.agentCLITitle"), description: t("settings.modelSettings.agentCLIDescription") },
  git: { title: t("catalog.labels.gitServices"), description: t("settings.platformSettingsPages.codeHostingPlatformIntegrations") },
  sandbox: { title: t("settings.platformSettingsPages.runtimeEnvironments"), description: t("settings.platformSettingsPages.manageProviderClustersAndRuntimeConfiguration") },
  connectors: { title: t("settings.console.connectorCatalog"), description: t("settings.platformSettingsPages.selectActualConnectorsVisibleToWorkspaceAdministratorsAndMembers") },
});

export function PlatformSettingsSectionPage({ section, workspaceId, identity, organizations }: { section: PlatformSettingsSection; workspaceId: string; identity: AuthIdentity; organizations: Organization[] }) { const { t } = useI18n();
  const page = metadata(t)[section];
  const { enterpriseProvider = "" } = useParams();
  const [searchParams] = useSearchParams();
  const imDetail = section === "im" && isSupportedEnterpriseProvider(enterpriseProvider);
  const targetWorkspaceId = searchParams.get("targetWorkspace") || workspaceId;
  const workspaceDetail = section.startsWith("workspace-") || (section === "workspaces" && searchParams.has("targetWorkspace"));
  if (["ai-gateway", "knowledge-models"].includes(section)) return <PageFrame data-slot="platform-settings-page" data-section="maas-gateway"><PageColumn variant="settings">
    <PageHeader title={t("settings.console.maasGateway")} description={t("knowledgeAdmin.maasDescription")} />
    <MaaSGatewaySettingsPage userId={identity.userId} workspaceId={workspaceId} />
  </PageColumn></PageFrame>;
  const modelSection: LLMSettingsSection | undefined = section === "chat-agent" || section === "memory" || section === "agent-cli" ? section : undefined;
  if (modelSection) return <PageFrame data-slot="platform-settings-page" data-section={section}><PageColumn variant="settings">
    <PageHeader title={page.title} description={page.description} />
    <LLMGatewaySettingsPage key={`${identity.userId}:${workspaceId}`} embedded section={modelSection} />
  </PageColumn></PageFrame>;
  if (section === "connectors" || section === "git") return <ConnectorAdministration identity={identity} workspaceId={workspaceId} />;
  if (section === "sandbox") {
    const tab = runtimeTab(searchParams.get("runtimeTab"));
    const title = tab === "clusters" ? t("settings.console.sandboxCluster") : tab === "images" ? t("settings.console.sandboxImage") : tab === "workflow" ? t("settings.console.taskFlow") : runtimeKindLabel(tab, t);
    return <PageFrame data-slot="platform-settings-page" data-section={section}><PageColumn variant="settings"><PageHeader title={title} /><RuntimeSettingsPage workspaceId={workspaceId} /></PageColumn></PageFrame>;
  }
  if (imDetail) {
    return <PageFrame data-slot="platform-settings-page" data-section={section}><PageColumn><EnterpriseIM identity={identity} workspaceId={workspaceId} organizations={organizations} detail /></PageColumn></PageFrame>;
  }
  return <PageFrame data-slot="platform-settings-page" data-section={section}><PageColumn variant="settings" className="gap-5">
    {!workspaceDetail && <PageHeader title={page.title} description={page.description} />}
    {section === "workspaces" ? workspaceDetail ? <WorkspaceTargetPanel targetWorkspaceId={targetWorkspaceId} currentWorkspaceId={workspaceId}><WorkspaceOverview workspaceId={targetWorkspaceId} canRename={canManageWorkspaceSettings(identity, targetWorkspaceId)} /></WorkspaceTargetPanel> : <WorkspaceManagement identity={identity} workspaceId={workspaceId} /> : section === "workspace-policy" ? <WorkspaceTargetPanel targetWorkspaceId={targetWorkspaceId} currentWorkspaceId={workspaceId}><AutomationConcurrencySettings key={targetWorkspaceId} workspaceId={targetWorkspaceId} /></WorkspaceTargetPanel> : section === "workspace-members" ? <WorkspaceTargetPanel targetWorkspaceId={targetWorkspaceId} currentWorkspaceId={workspaceId}><WorkspaceMembersSettingsPage embedded scope="workspace" key={targetWorkspaceId} workspaceId={targetWorkspaceId} currentUserId={identity.userId} /></WorkspaceTargetPanel> : section === "workspace-llm" ? <WorkspaceLLMSettings targetWorkspaceId={targetWorkspaceId} currentWorkspaceId={workspaceId} /> : section === "workspace-sandbox" ? <WorkspaceTargetPanel targetWorkspaceId={targetWorkspaceId} currentWorkspaceId={workspaceId}><WorkspaceSandboxSettings key={targetWorkspaceId} workspaceId={targetWorkspaceId} /></WorkspaceTargetPanel> : section === "workspace-provider" ? <WorkspaceTargetPanel targetWorkspaceId={targetWorkspaceId} currentWorkspaceId={workspaceId}><WorkspaceSandboxSettings workspaceId={targetWorkspaceId} /></WorkspaceTargetPanel> : section === "im" ? <EnterpriseIM identity={identity} workspaceId={workspaceId} organizations={organizations} /> : null}
  </PageColumn></PageFrame>;
}

function WorkspaceManagement({ identity, workspaceId }: { identity: AuthIdentity; workspaceId: string }) { const { t } = useI18n();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const workspaces = useQuery({ queryKey: ["admin", "workspaces"], queryFn: listManagedWorkspaces, retry: false });
  const [creating, setCreating] = useState(false);
  const [confirmArchive, setConfirmArchive] = useState<{ id: string; revision: number; name: string } | null>(null);
  const [draft, setDraft] = useState({ organizationId: identity.organizations?.find((item) => item.status === "active")?.id ?? "", name: "", region: "" });
  const joinedWorkspaceIds = new Set((identity.workspaceMemberships ?? []).map((membership) => membership.workspaceId));
  const canManageWorkspaces = hasPlatformPermission(identity, "platform.workspaces:manage");
  const canJoinWorkspace = identity.platformRole === "admin" || Boolean(identity.globalWorkspacePermissions?.includes("workspace.members:manage"));
  const refresh = () => Promise.all([
    queryClient.invalidateQueries({ queryKey: ["admin", "workspaces"] }),
    queryClient.invalidateQueries({ queryKey: ["auth", "me"] }),
  ]);
  const joinAndEnter = useMutation({
    mutationFn: async (targetWorkspaceId: string) => {
      try {
        await addExistingWorkspaceMember(targetWorkspaceId, identity.userId, "workspace_admin");
      } catch (cause) {
        if (!(cause instanceof ApiClientError && cause.status === 409)) throw cause;
      }
      await queryClient.invalidateQueries({ queryKey: ["auth", "me"] });
      await queryClient.refetchQueries({ queryKey: ["auth", "me"] });
      navigate(`/w/${encodeURIComponent(targetWorkspaceId)}/chat`);
    },
  });
  const create = useMutation({ mutationFn: () => createManagedWorkspace({ organizationId: draft.organizationId, name: draft.name.trim(), region: draft.region.trim() }), onSuccess: () => { setCreating(false); setDraft({ ...draft, name: "" }); return refresh(); } });
  const archive = useMutation({ mutationFn: ({ id, revision }: { id: string; revision: number }) => archiveManagedWorkspace(id, revision), onSuccess: () => { setConfirmArchive(null); return refresh(); } });
  const restore = useMutation({ mutationFn: ({ id, revision }: { id: string; revision: number }) => restoreManagedWorkspace(id, revision), onSuccess: refresh });
  const rows = workspaces.data ?? [];
  const [searchParams, setSearchParams] = useSearchParams();
  const appliedSearch = searchParams.get("workspaceSearch") ?? "";
  const [search, setSearch] = useSearchDraft(appliedSearch, value => setSearchParams(current => {
    const params = new URLSearchParams(current);
    if (value) params.set("workspaceSearch", value); else params.delete("workspaceSearch");
    return params;
  }, { replace: true }), `${identity.userId}:${workspaceId}:workspaces`);
  const detailLink = (id: string) => { const params = new URLSearchParams(searchParams); params.set("section", "platform-workspaces"); params.set("targetWorkspace", id); return `?${params}`; };
  const visible = rows.filter(row => `${formatWorkspaceName(t, row.name, row.public)} ${row.name} ${row.id} ${row.region}`.toLowerCase().includes(appliedSearch.toLowerCase()));


  return <>
    <section data-slot="workspace-management" className={panelClassName}>
      <header className={panelHeaderClassName}>
        <Input className="max-w-xs" aria-label={t("settings.platformSettingsPages.searchWorkspaces")} placeholder={t("settings.platformSettingsPages.searchWorkspaceNamesOrIds")} value={search} onChange={event => setSearch(event.target.value)} />
        <Button size="sm" disabled={!canManageWorkspaces || workspaces.isLoading || workspaces.isError} onClick={() => { setDraft({ organizationId: identity.organizations?.find(item => item.status === "active")?.id ?? "", name: "", region: rows.find(item => item.id === workspaceId)?.region ?? "" }); create.reset(); setCreating(true); }}>{t("settings.platformSettingsPages.newWorkspace")}</Button>
      </header>
      <SettingsEditor open={creating} onOpenChange={open => { setCreating(open); if (!open) setDraft(value => ({ ...value, name: "", region: "" })); }} title={t("settings.platformSettingsPages.newWorkspace")} description={t("settings.platformSettingsPages.enterANameAndConfirmTheWorkspaceSRuntime")} dirty={!!draft.name || draft.region !== (rows.find(item => item.id === workspaceId)?.region ?? "")} pending={create.isPending}>
        <form data-slot="workspace-create-form" className="grid gap-5" onSubmit={(event) => { event.preventDefault(); if (draft.organizationId && draft.name.trim() && draft.region.trim()) create.mutate(); }}>
          {(identity.organizations ?? []).filter(item => item.status === "active").length > 1 && <label className="grid gap-2 text-sm font-medium">{t("settings.platformSettingsPages.organization")}<SelectControl ariaLabel={t("catalog.labels.workspaceOrganization")} value={draft.organizationId} placeholder={t("settings.platformSettingsPages.selectOrganization")} options={(identity.organizations ?? []).filter((item) => item.status === "active").map((item) => ({ value: item.id, label: item.name }))} onChange={(organizationId) => setDraft({ ...draft, organizationId })} /><span className="text-xs font-normal text-muted-foreground">{t("settings.platformSettingsPages.onlyActiveOrganizationsYouCanManageAreAvailable")}</span></label>}
          <label className="grid gap-2 text-sm font-medium">{t("settings.platformSettingsPages.workspaceName")}<Input required aria-label={t("settings.platformSettingsPages.workspaceNameText")} value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} placeholder="Platform Engineering" /></label>
          <Disclosure title={t("settings.platformSettingsPages.runtimeRegion")} defaultOpen={!draft.region}><label className="grid gap-2 text-sm font-medium">{t("settings.platformSettingsPages.runtimeRegion")}<Input required aria-label={t("settings.platformSettingsPages.workspaceRegion")} value={draft.region} onChange={(event) => setDraft({ ...draft, region: event.target.value })} placeholder="ap-southeast-1" /><span className="text-xs font-normal text-muted-foreground">{t("settings.platformSettingsPages.useARegionIdProvidedByThisDeployment")}</span></label></Disclosure>
          {create.isError && <p role="alert" data-slot="workspace-create-error" className={errorClassName}>{t("settings.platformSettingsPages.workspaceCreationFailedCheckTheNameOrganizationAndRegion")}</p>}
          <div className="flex justify-end border-t border-border pt-4"><Button type="submit" disabled={!draft.organizationId || !draft.name.trim() || !draft.region.trim() || create.isPending}>{create.isPending ? t("settings.platformSettingsPages.creating") : t("settings.platformSettingsPages.createWorkspace")}</Button></div>
        </form>
      </SettingsEditor>
      {rows.length ? <Table aria-label={t("settings.platformSettingsPages.workspaceList")} data-slot="workspace-list"><TableHeader><TableRow><TableHead>{t("settings.platformSettingsPages.workspace")}</TableHead><TableHead className="table-cell">{t("settings.platformSettingsPages.region")}</TableHead><TableHead>{t("settings.platformSettingsPages.status")}</TableHead><TableHead className="text-right">{t("settings.platformSettingsPages.actions")}</TableHead></TableRow></TableHeader><TableBody>
        {visible.map(value => {
          const canRestore = value.status === "archived" && Boolean(value.archivedAt) && Date.now() - Date.parse(value.archivedAt!) <= 7 * 24 * 60 * 60 * 1000;
          const displayName = formatWorkspaceName(t, value.name, value.public);
          return <TableRow data-slot="workspace-row" data-state={value.status} key={value.id}>
            <TableCell className="max-w-40"><Button asChild variant="link" className="h-auto max-w-full justify-start p-0"><Link to={detailLink(value.id)}><span className="truncate">{displayName}</span></Link></Button><p className="mt-1 truncate text-xs text-muted-foreground">{value.id}</p>{value.id === workspaceId && <span data-slot="workspace-current" className="text-xs text-muted-foreground">{t("settings.platformSettingsPages.current")}</span>}</TableCell>
            <TableCell className="table-cell">{value.region}</TableCell><TableCell><span data-slot="workspace-status" data-state={value.status} className="text-xs text-muted-foreground">{value.status === "active" ? t("settings.platformSettingsPages.running") : t("settings.platformSettingsPages.archived")}</span>{value.status === "active" && !joinedWorkspaceIds.has(value.id) && <span data-slot="workspace-membership-state" className="ml-2 text-xs text-muted-foreground">· {t("settings.platformSettingsPages.notJoined")}</span>}</TableCell>
            <TableCell className="text-right"><TableActions>
            {value.status === "active" && (joinedWorkspaceIds.has(value.id)
              ? <TableActionButton asChild><Link to={`/w/${encodeURIComponent(value.id)}/chat`}><LogIn aria-hidden="true" />{t("settings.platformSettingsPages.enterWorkspace")}</Link></TableActionButton>
              : canJoinWorkspace && <TableActionButton disabled={joinAndEnter.isPending} onClick={() => joinAndEnter.mutate(value.id)}><LogIn aria-hidden="true" />{t("settings.platformSettingsPages.joinAndEnterWorkspace")}</TableActionButton>)}
            <TableActionButton asChild><Link to={detailLink(value.id)}><SlidersHorizontal aria-hidden="true" />{t("settings.platformSettingsPages.manage")}</Link></TableActionButton>
            {canManageWorkspaces && !value.public && value.status === "active" && value.id !== workspaceId && (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <TableMoreButton aria-label={`${displayName} ${t("settings.platformSettingsPages.actions")}`} />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuItem variant="destructive" onSelect={() => setConfirmArchive({ id: value.id, revision: value.revision, name: displayName })}>
                    <Archive className="size-4" aria-hidden="true" />
                    {t("settings.platformSettingsPages.archive")}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            )}
            {canManageWorkspaces && !value.public && canRestore && <TableActionButton disabled={restore.isPending} onClick={() => restore.mutate({ id: value.id, revision: value.revision })}><RotateCcw aria-hidden="true" />{t("settings.platformSettingsPages.restore")}</TableActionButton>}</TableActions></TableCell>
          </TableRow>;
        })}
        {!visible.length && <TableRow><TableCell colSpan={4} className="py-8 text-center text-muted-foreground">{t("settings.platformSettingsPages.noMatchingWorkspaces")}</TableCell></TableRow>}
      </TableBody></Table> : <div data-slot="workspace-empty" data-state={workspaces.isLoading ? "loading" : workspaces.isError ? "error" : "empty"} className="py-8 text-center text-sm text-muted-foreground">{workspaces.isLoading ? t("settings.platformSettingsPages.loadingWorkspaces") : workspaces.isError ? t("settings.platformSettingsPages.unableToLoadWorkspacesRefreshAndTryAgain") : t("settings.platformSettingsPages.noWorkspaces")}</div>}
      {joinAndEnter.isError && <p role="alert" className="m-4 text-xs text-destructive">{t("settings.platformSettingsPages.joinWorkspaceFailed")}</p>}
      {(archive.isError || restore.isError) && <div data-slot="workspace-mutation-error" data-state="error" className="m-4 rounded-xl border border-border bg-muted px-3 py-2 text-sm text-foreground">{t("settings.platformSettingsPages.workspaceStatusChangedOrTheRecoveryWindowExpiredRefresh")}</div>}
    </section>
    <Dialog open={!!confirmArchive} title={t("settings.platformSettingsPages.archiveWorkspace")} onClose={() => { if (!archive.isPending) setConfirmArchive(null); }} footer={<><Button variant="outline" disabled={archive.isPending} onClick={() => setConfirmArchive(null)}>{t("settings.platformSettingsPages.cancel")}</Button><Button variant="outline" disabled={archive.isPending} onClick={() => confirmArchive && archive.mutate(confirmArchive)}>{archive.isPending ? t("settings.platformSettingsPages.archiving") : t("settings.platformSettingsPages.confirmArchive")}</Button></>}><p className="text-sm leading-6">{t("catalog.sentences.platform_settings_pages.archiving67", { value0: confirmArchive?.name ?? "" })}</p>{archive.isError && <p role="alert" className="text-sm text-destructive">{t("settings.platformSettingsPages.archivingDidNotCompleteReloadWorkspaceStatusAndTry")}</p>}</Dialog>
    <p data-slot="workspace-retention-note" className="text-sm leading-6 text-muted-foreground">{t("settings.platformSettingsPages.workspacesCanBeRestoredWithin7DaysOfArchiving")}</p>
  </>;
}

function WorkspaceLLMSettings({ targetWorkspaceId, currentWorkspaceId }: { targetWorkspaceId: string; currentWorkspaceId: string }) {
  const workspaces = useQuery({ queryKey: ["admin", "workspaces"], queryFn: listManagedWorkspaces, retry: false });
  const active = (workspaces.data ?? []).filter((item) => item.status === "active");
  return <WorkspaceTargetPanel targetWorkspaceId={targetWorkspaceId} currentWorkspaceId={currentWorkspaceId}>
    <WorkspaceGatewayCredentialPanel key={targetWorkspaceId} workspaces={active} targetWorkspaceId={targetWorkspaceId} />
  </WorkspaceTargetPanel>;
}

function WorkspaceGatewayCredentialPanel({ workspaces, targetWorkspaceId }: { workspaces: ManagedWorkspace[]; targetWorkspaceId: string }) { const { t } = useI18n();
  const queryClient = useQueryClient();
  const gateways = useQuery({ queryKey: ["admin", "llm-gateways"], queryFn: getLLMGateways, retry: false });
  const [searchParams, setSearchParams] = useSearchParams();
  const selectedGatewayId = searchParams.get("credentialGateway") ?? "";
  const setSelectedGatewayId = (id: string) => setSearchParams(current => {
    const params = new URLSearchParams(current);
    params.set("credentialGateway", id);
    return params;
  });
  const [apiKey, setAPIKey] = useState("");
  const [clearPending, setClearPending] = useState(false);
  const [editing, setEditing] = useState(false);
  const workspaceId = targetWorkspaceId;
  const targetAvailable = workspaces.some(item => item.id === targetWorkspaceId);
  const [credentialRevision, setCredentialRevision] = useState(0);
  const gateway = selectedGatewayId ? gateways.data?.find(item => item.id === selectedGatewayId) : gateways.data?.[0];
  const status = useQuery({ queryKey: ["admin", "workspace-llm-credential", workspaceId, gateway?.id], queryFn: () => getWorkspaceLLMCredentials(workspaceId, gateway!.id), enabled: Boolean(workspaceId && gateway?.id), retry: false });
  const current = status.data?.[0];
  const [confirmDelete, setConfirmDelete] = useState(false);
  useEffect(() => { setAPIKey(""); setClearPending(false); setEditing(false); setConfirmDelete(false); }, [gateway?.id, targetWorkspaceId]);
  const refresh = async () => { await queryClient.invalidateQueries({ queryKey: ["admin", "workspace-llm-credential", workspaceId, gateway?.id] }); };
  const save = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: () => setWorkspaceLLMCredential({ workspaceId, gatewayId: gateway!.id, apiKey, expectedRevision: credentialRevision }), onSuccess: async () => { setAPIKey(""); setClearPending(false); setEditing(false); await refresh(); } });
  const remove = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: () => deleteWorkspaceLLMCredential({ workspaceId, gatewayId: gateway!.id, expectedRevision: credentialRevision }), onSuccess: async () => { setConfirmDelete(false); setClearPending(false); setEditing(false); setAPIKey(""); await refresh(); } });
  const casFailed = save.isError || remove.isError;
  const reloadCredentialSnapshot = async () => {
    const result = await status.refetch();
    if (!result.isError) {
      setCredentialRevision(result.data?.[0]?.revision ?? 0);
      save.reset();
      remove.reset();
    }
  };

  return <section data-slot="workspace-gateway-credential" data-kind="llm" className={panelClassName} aria-label={t("catalog.labels.workspaceLlmGatewayCredentials")}>
    <header className={panelHeaderClassName}>
      <div className="flex min-w-0 items-start gap-3">
        <KeyRound aria-hidden="true" size={17} className="mt-0.5 shrink-0 text-muted-foreground" />
        <div className="min-w-0"><h2 className="text-base font-semibold text-foreground">{t("settings.platformSettingsPages.llmGatewayCredentials")}</h2><p className="mt-1 text-xs leading-5 text-muted-foreground">{t("settings.platformSettingsPages.workspaceKeyPurpose")}</p></div>
      </div>
      <span data-slot="credential-source" data-state={status.isError || gateways.isError ? "unknown" : current?.configured ? "workspace" : "missing"} className="shrink-0 rounded-full bg-muted px-2 py-1 text-xs font-medium text-foreground">{status.isError || gateways.isError ? t("settings.platformSettingsPages.unknownSource") : status.isLoading || gateways.isLoading ? t("settings.platformSettingsPages.loading") : current?.configured ? t("settings.platformSettingsPages.useDedicatedKey") : t("settings.platformSettingsPages.workspaceKeyMissing")}</span>
    </header>
    {((gateways.data?.length ?? 0) > 1 || Boolean(selectedGatewayId && !gateway)) && <div className="max-w-sm pt-4"><SelectControl ariaLabel={t("settings.modelSettings.gatewayTitle")} value={gateway?.id ?? ""} placeholder={t("settings.modelSettings.gatewayTitle")} options={(gateways.data ?? []).map(item => ({ value: item.id, label: item.name }))} onChange={setSelectedGatewayId} /></div>}
    <div className="flex items-center justify-between gap-4 py-4"><p className="text-sm text-muted-foreground">{status.isError || gateways.isError ? t("settings.platformSettingsPages.unableToConfirmCredentialSource") : !gateway ? t(selectedGatewayId ? "settings.console.gatewayUnavailable" : "settings.platformSettingsPages.configureThePlatformLlmGatewayFirst") : current?.configured ? t("settings.platformSettingsPages.dedicatedCredentialsAreConfiguredForThisWorkspace") : t("settings.platformSettingsPages.configureWorkspaceKeyHint")}</p><Button variant="outline" disabled={!targetAvailable || status.isLoading || status.isError || gateways.isError || !gateway} onClick={() => { setCredentialRevision(current?.revision ?? 0); save.reset(); remove.reset(); setEditing(true); }}>{t("settings.platformSettingsPages.configureCredentials")}</Button></div>
    {(status.isError || gateways.isError) && <p role="alert" className="pb-4 text-sm text-destructive">{t("settings.platformSettingsPages.unableToLoadCredentialStatusRefreshAndTryAgain")}</p>}
    <SettingsEditor open={editing} onOpenChange={(open) => { setEditing(open); if (!open) { setAPIKey(""); setClearPending(false); setConfirmDelete(false); } }} title={t("settings.platformSettingsPages.configureModelCredentials")} description={t("settings.platformSettingsPages.workspaceKeyPurpose")} dirty={!!apiKey || clearPending} pending={save.isPending || remove.isPending}>
      <form className="grid gap-5" onSubmit={(event) => { event.preventDefault(); if (!gateway || casFailed) return; if (clearPending) remove.mutate(); else if (apiKey.trim()) save.mutate(); }}>
        <label className="grid gap-2 text-sm font-medium">{t("settings.platformSettingsPages.dedicatedApiKey")}<Input aria-label={t("catalog.labels.workspaceLlmGatewayApiKey")} type="password" autoComplete="new-password" value={apiKey} onChange={(event) => { setAPIKey(event.target.value); setClearPending(false); }} placeholder={current?.configured ? t("settings.platformSettingsPages.enterANewKeyToRotate") : t("settings.platformSettingsPages.enterWorkspaceKey")} /><span className="text-xs font-normal text-muted-foreground">{t("settings.platformSettingsPages.keysAreWriteOnlyClosingTheDrawerClearsUnsaved")}</span></label>
        {clearPending && <p role="status" className="text-sm text-muted-foreground">{t("settings.console.clearKeyPending")}</p>}
        <div className="flex flex-wrap gap-2 border-t border-border pt-4"><Button type="button" variant="outline" disabled={save.isPending || remove.isPending} onClick={() => { setAPIKey(""); setClearPending(false); setEditing(false); }}>{t("common.cancel")}</Button><SaveButton pending={save.isPending || remove.isPending} disabled={!workspaceId || !gateway || (!apiKey.trim() && !clearPending) || casFailed}>{clearPending ? t("common.save") : current?.configured ? t("settings.platformSettingsPages.rotateDedicatedKey") : t("settings.platformSettingsPages.setDedicatedKey")}</SaveButton>{current?.configured && !clearPending && <Button type="button" variant="outline" disabled={remove.isPending || save.isPending || casFailed} onClick={() => setConfirmDelete(true)}>{t("settings.platformSettingsPages.deleteWorkspaceKey")}</Button>}</div>
        {casFailed && <div role="alert" data-slot="credential-error" className="flex flex-wrap items-center gap-2 text-sm text-destructive"><span>{t("settings.platformSettingsPages.operationFailedTheCurrentInputHasNotBeenSaved")}</span><Button type="button" variant="outline" size="sm" disabled={status.isFetching} onClick={reloadCredentialSnapshot}>{status.isFetching ? t("settings.platformSettingsPages.loadingText") : t("settings.platformSettingsPages.reloadStatusAndPreserveInput")}</Button></div>}
      </form>
    </SettingsEditor>
    <Dialog open={confirmDelete} layer="nested" title={t("settings.platformSettingsPages.deleteWorkspaceKeyConfirm")} onClose={() => { if (!remove.isPending) setConfirmDelete(false); }} footer={<><Button variant="outline" disabled={remove.isPending} onClick={() => setConfirmDelete(false)}>{t("settings.platformSettingsPages.cancel")}</Button><Button disabled={remove.isPending || remove.isError} onClick={() => { setAPIKey(""); setClearPending(true); setConfirmDelete(false); }}>{t("settings.platformSettingsPages.confirmDeleteKey")}</Button></>}><p className="text-sm leading-6">{t("settings.platformSettingsPages.workspaceKeyDeletedHint")}</p>{remove.isError && <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-destructive"><span>{t("settings.platformSettingsPages.workspaceKeyDeleteFailed")}</span><Button variant="outline" size="sm" disabled={status.isFetching} onClick={reloadCredentialSnapshot}>{status.isFetching ? t("settings.platformSettingsPages.loadingText") : t("settings.platformSettingsPages.reloadStatusAndPreserveInput")}</Button></div>}</Dialog>
  </section>;
}

const workspaceSections = (t: Translator) => ([
  { section: "workspaces", label: t("settings.platformSettingsPages.overview") }, { section: "workspace-members", label: t("settings.platformSettingsPages.member") },
  { section: "workspace-policy", label: t("agents.flows.runPolicy") },
  { section: "workspace-llm", label: t("settings.platformSettingsPages.modelCredentials") },
]);

function WorkspaceTargetPanel({ targetWorkspaceId, currentWorkspaceId, children }: { targetWorkspaceId: string; currentWorkspaceId: string; children: React.ReactNode }) { const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const workspaces = useQuery({ queryKey: ["admin", "workspaces"], queryFn: listManagedWorkspaces, retry: false });
  const selected = workspaces.data?.find(item => item.id === targetWorkspaceId);
  const selectedName = selected ? formatWorkspaceName(t, selected.name, selected.public) : undefined;
  const options = (workspaces.data ?? []).map(item => ({ value: item.id, label: formatWorkspaceName(t, item.name, item.public) }));
  const section = searchParams.get("section")?.replace(/^platform-/, "") ?? "workspaces";
  const update = (key: string, value: string) => { const params = new URLSearchParams(searchParams); params.set(key, value); params.set("targetWorkspace", key === "targetWorkspace" ? value : targetWorkspaceId); setSearchParams(params); };
  return <div className="grid min-w-0 gap-5" data-slot="workspace-target-panel">
    <nav aria-label={t("settings.platformSettingsPages.workspacePath")} className="flex min-w-0 items-center gap-2 text-xs text-muted-foreground"><Button asChild variant="link" size="sm" className="h-auto p-0 text-xs"><Link to={searchParams.has("workspaceSearch") ? `?${new URLSearchParams({ section: "platform-workspaces", workspaceSearch: searchParams.get("workspaceSearch")! })}` : "?section=platform-workspaces"}>{t("settings.console.workspace")}</Link></Button><span>/</span><span className="truncate">{selectedName ?? t("settings.platformSettingsPages.workspace")}</span></nav>
    <PageHeader title={selectedName ?? t("settings.platformSettingsPages.workspace")} description={`${targetWorkspaceId}${targetWorkspaceId === currentWorkspaceId ? t("settings.platformSettingsPages.currentWorkspace") : ""}`} actions={<SelectControl ariaLabel={t("settings.platformSettingsPages.workspaceToManage")} value={targetWorkspaceId} placeholder={t("settings.platformSettingsPages.selectWorkspace")} options={options} onChange={value => update("targetWorkspace", value)} triggerClassName="w-56" />} />
    <Tabs activationMode="manual" value={section} onValueChange={value => update("section", `platform-${value}`)}><TabsList variant="underline" aria-label={t("settings.platformSettingsPages.workspaceSettings")} className="w-full justify-start overflow-x-auto">{workspaceSections(t).map(item => <TabsTrigger variant="underline" key={item.section} value={item.section}>{item.label}</TabsTrigger>)}</TabsList><TabsContent value={section} className="pt-5">
    {workspaces.isLoading ? <p role="status" className="py-6 text-sm text-muted-foreground">{t("settings.platformSettingsPages.loadingWorkspaces")}</p> : workspaces.isError ? <p role="alert">{t("settings.platformSettingsPages.unableToLoadTheWorkspaceRefreshAndTryAgain")}</p> : !selected ? <p role="alert">{t("settings.platformSettingsPages.theWorkspaceDoesNotExistOrYouDoNot")}</p> : children}</TabsContent></Tabs>
  </div>;
}

function WorkspaceOverview({ workspaceId, canRename }: { workspaceId: string; canRename: boolean }) { const { t } = useI18n();
  const workspaces = useQuery({ queryKey: ["admin", "workspaces"], queryFn: listManagedWorkspaces, retry: false });
  const workspace = workspaces.data?.find(item => item.id === workspaceId);
  if (!workspace) return null;
  const fields = [
    [t("settings.platformSettingsPages.name"), formatWorkspaceName(t, workspace.name, workspace.public)],
    [t("settings.platformSettingsPages.status"), workspace.status === "active" ? t("settings.platformSettingsPages.running") : t("settings.platformSettingsPages.archived")],
    [t("settings.platformSettingsPages.region"), workspace.region],
    [t("settings.platformSettingsPages.workspaceId"), workspace.id],
  ];
  return <section aria-label={t("settings.platformSettingsPages.workspaceOverview")} className="min-w-0">
    <header className="flex items-center justify-between gap-3 border-b border-border pb-3">
      <h2 className="text-sm font-semibold">{t("settings.platformSettingsPages.basicInformation")}</h2>
      {canRename && workspace.status === "active" && <WorkspaceRename key={workspace.id} workspaceId={workspace.id} />}
    </header>
    <dl className="grid grid-cols-2 gap-x-12">{fields.map(([label, value]) => <div key={label} className="grid min-w-0 grid-cols-[6rem_minmax(0,1fr)] gap-3 border-b border-border py-4 text-sm"><dt className="text-muted-foreground">{label}</dt><dd className="break-all">{value || "—"}</dd></div>)}</dl>
    <p className="mt-5 text-xs text-muted-foreground">{t("settings.platformSettingsPages.manageMembersAndModelCredentialsWithinEachWorkspaceRuntime")}</p>
  </section>;
}

function EnterpriseIM({ identity, workspaceId, organizations, detail = false }: { identity: AuthIdentity; workspaceId: string; organizations: Organization[]; detail?: boolean }) { const { t } = useI18n();
  const organizationId = identity.workspaceMemberships?.find((membership) => membership.workspaceId === workspaceId)?.organizationId;
  const organization = organizations.find((item) => item.id === organizationId) ?? organizations.find((item) => item.status === "active");
  if (!organization) return <section data-slot="enterprise-im-empty" data-state="empty" className={detail ? "min-w-0" : panelClassName}><p className="p-5 text-center text-sm text-muted-foreground">{t("settings.platformSettingsPages.thisWorkspaceIsNotLinkedToAManageableOrganization")}</p></section>;
  if (detail) return <div data-slot="enterprise-im-settings" className="min-w-0"><EnterpriseConnectorSettingsPage organization={organization} onChangeOrganization={() => undefined} embedded /></div>;
  return <section data-slot="enterprise-im-settings" className={panelClassName}><EnterpriseConnectorSettingsPage organization={organization} onChangeOrganization={() => undefined} embedded /></section>;
}

function ConnectorAdministration({ identity, workspaceId }: { identity: AuthIdentity; workspaceId: string }) { const { t } = useI18n();
  const queryClient = useQueryClient();
  const canManageGit = hasPlatformPermission(identity, "platform.git_providers:manage");
  const canManageIM = hasPlatformPermission(identity, "platform.im_connectors:manage");
  const git = useQuery({ queryKey: ["admin", "git-connectors"], queryFn: listAdminGitConnectors, retry: false });
  const governed = useQuery({ queryKey: ["governance", workspaceId, "connectors"], queryFn: () => listWorkspaceConnectorDefinitions(workspaceId), retry: false });
  const tracker = useQuery({ queryKey: ["admin", "tracker-connectors"], queryFn: listAdminTrackerConnectors, enabled: canManageIM, retry: false });
  const eventSources = useQuery({ queryKey: ["connector-events", "connectors", workspaceId], queryFn: async () => (await connectorEventsConnectors({ workspaceId })).data.connectors, enabled: canManageIM && Boolean(workspaceId), retry: false });
  const [webhook, setWebhook] = useState<{ id: string; name: string } | null>(null);
  const [webhookService, setWebhookService] = useState(false);
  const policies = new Map((governed.data ?? []).map((item) => [item.id, item]));
  const builtins = (git.data ?? []).map((item) => ({
    id: `git-${item.id}`,
    name: item.name,
    category: "git",
    description: item.provider,
    exposed: item.enabled,
    summary: {
      kind: "git",
      provider: item.provider,
      type: t("settings.connector.git"),
      fields: [
        { label: t("settings.connector.serviceUrl"), value: item.baseUrl },
        { label: t("settings.connector.apiUrl"), value: item.apiBaseUrl },
      ],
    } satisfies ConnectorConfigurationSummary,
  }));
  const rows = builtins.map((item) => ({ ...item, workspaceId, custom: false, revision: 0, updatedBy: "", updatedAt: "", ...policies.get(item.id) }));
  const toggleTracker = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: (item: TrackerConnector) => saveAdminTrackerConnector({ connector: { ...item, enabled: !item.enabled }, expectedRevision: item.revision }), onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["admin", "tracker-connectors"] }) });
  const [oauthEditor, setOauthEditor] = useState<TrackerConnector | null>(null);
  const loading = git.isLoading || governed.isLoading || (canManageIM && tracker.isLoading);
  const trackerFailed = canManageIM && tracker.isError;
  const catalogError = git.isError || governed.isError;
  const trackerRows = canManageIM ? tracker.data ?? [] : [];
  const webhookStatus = (id: string) => {
    if (eventSources.isPending) return t("common.loading");
    if (eventSources.isError) return t("connectors.personal.statusUnavailable");
    const source = eventSources.data?.find(item => item.id === id);
    return t(!source ? "connectors.webhook.unsupported" : source.ready ? "connectors.webhook.verified" : source.reason === "disabled" ? "connectors.webhook.connectorDisabled" : source.reason === "webhook_disabled" ? "connectors.webhook.disabled" : "connectors.webhook.waiting");
  };
  const directory = [...rows, ...trackerRows];

  return <GitConnectorEditor key={workspaceId} workspaceId={workspaceId}>{(openGitEditor) => <PageFrame data-slot="platform-settings-page" data-section="connectors"><PageColumn variant="settings">
    <PageHeader title={t("settings.console.connectorCatalog")} description={t("settings.connector.description")} actions={(canManageIM || canManageGit) && <Button variant="outline" onClick={() => setWebhookService(true)}>{t("connectors.webhook.service")}</Button>} />
    <div data-slot="connector-administration" className="grid min-w-0 gap-5">
      {directory.length ? <div data-slot="connector-list" role="list" aria-label={t("settings.connector.list")} className="grid min-w-0 grid-cols-2 gap-5">
        {rows.map((item) => {
          const gitConnector = git.data?.find((connector) => `git-${connector.id}` === item.id);
          return <ConnectorConfigurationCard key={item.id} capabilityControl={gitConnector?.provider === "github" ? activeEdition().renderKnowledgeSyncCapabilityControl({ workspaceId, connectorId: item.id, userId: identity.userId }) : undefined} item={item} summary={gitConnector && canManageGit ? { ...item.summary, fields: [...item.summary.fields, { label: "Webhook", value: webhookStatus(gitConnector.id) }] } : item.summary} pending={governed.isLoading || governed.isError} onConfigure={gitConnector && canManageGit ? (trigger) => openGitEditor(trigger, gitConnector) : undefined} onWebhook={gitConnector && canManageGit ? () => setWebhook({ id: gitConnector.id, name: gitConnector.name }) : undefined} />;
        })}
        {trackerRows.map((item) => <ConnectorConfigurationCard key={`tracker-${item.id}`} item={item} summary={{ kind: "tracker", provider: item.provider, type: t("settings.platformSettingsPages.trackerServices"), fields: [
          { label: t("settings.connector.serviceUrl"), value: item.baseUrl },
          { label: t("settings.connector.apiUrl"), value: item.apiBaseUrl },
          { label: "Webhook", value: webhookStatus(item.id) },
        ] }} pending={toggleTracker.isPending} onToggle={() => toggleTracker.mutate(item)} onConfigure={item.provider === "jira" ? () => setOauthEditor(item) : undefined} configureLabel={t("settings.platformSettingsPages.configureJiraOAuthNamed", { name: item.name })} onWebhook={() => setWebhook({ id: item.id, name: item.name })} />)}
      </div> : <PageState kind={loading ? "loading" : catalogError || trackerFailed ? "error" : "empty"} title={loading ? t("settings.platformSettingsPages.loadingConnectorCatalog") : trackerFailed ? t("settings.platformSettingsPages.trackerServicesLoadFailed") : catalogError ? t("settings.platformSettingsPages.someConnectorCatalogRequestsFailedTheCatalogMayBe") : t("settings.platformSettingsPages.noManageableConnectors")} />}
      <p data-slot="connector-relocated-note" className="text-xs leading-5 text-muted-foreground">
        {t("settings.connector.relocatedPrefix")}{" "}
        <Link className="font-medium text-foreground underline underline-offset-4 hover:text-primary" to="?section=platform-im">{t("settings.platformSettingsPages.enterpriseIm")}</Link>{" "}
        {t("settings.connector.relocatedConjunction")}{" "}
        <Link className="font-medium text-foreground underline underline-offset-4 hover:text-primary" to="?section=platform-ai-gateway">{t("settings.console.maasGateway")}</Link>
        {t("settings.connector.relocatedSuffix")}
      </p>
    {canManageIM && tracker.isLoading && directory.length > 0 && <p role="status" className="text-sm text-muted-foreground">{t("settings.platformSettingsPages.loadingTrackerServices")}</p>}
    {trackerFailed && directory.length > 0 && <p role="alert" className="text-sm text-destructive">{t("settings.platformSettingsPages.trackerServicesLoadFailed")}</p>}
    {toggleTracker.isError && <p role="alert" className="text-sm text-destructive">{t("settings.platformSettingsPages.trackerServiceUpdateFailed")}</p>}
    {webhook && <WebhookConfiguration key={webhook.id} id={webhook.id} name={webhook.name} onClose={() => setWebhook(null)} />}
    {webhookService && <WebhookServiceDialog onClose={() => setWebhookService(false)} />}
    {oauthEditor && <TrackerOAuthConfigDialog connector={oauthEditor} onClose={() => setOauthEditor(null)} />}
    {catalogError && directory.length > 0 && <p role="alert" className="text-sm text-destructive">{t("settings.platformSettingsPages.someConnectorCatalogRequestsFailedTheCatalogMayBe")}</p>}
    </div>
  </PageColumn></PageFrame>}</GitConnectorEditor>;
}

/**
 * 部署级 Jira OAuth app 配置：clientId 回显、client secret 只写不读、revision CAS。
 * 未配置时 GET 返回 404，按 revision=0 创建；409 提示重新加载后再保存。
 */
function TrackerOAuthConfigDialog({ connector, onClose }: { connector: TrackerConnector; onClose: () => void }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const clientIdInputId = useId();
  const secretInputId = useId();
  const queryKey = ["admin", "tracker-oauth-config", connector.id];
  const config = useQuery({ queryKey, queryFn: () => getTrackerOAuthConfig(connector.id), retry: false });
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  useEffect(() => { if (config.data) setClientId(config.data.clientId); }, [config.data]);
  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: () => saveTrackerOAuthConfig({ connectorId: connector.id, clientId: clientId.trim(), clientSecret, expectedRevision: config.data?.revision ?? 0 }),
    onSuccess: (status) => { queryClient.setQueryData(queryKey, status); setClientSecret(""); },
  });
  const missing = config.isError && config.error instanceof ApiClientError && config.error.status === 404;
  const loadFailed = config.isError && !missing;
  const conflict = save.error instanceof ApiClientError && save.error.status === 409;
  const ready = !config.isPending && !loadFailed;
  return <Dialog open title={t("settings.platformSettingsPages.jiraOAuthConfigNamed", { name: connector.name })} closeDisabled={save.isPending}
    headerLeading={
      <span className="grid size-10 shrink-0 place-items-center rounded-xl border border-border-card bg-surface-subtle text-muted-foreground">
        <KeyRound className="size-5" aria-hidden="true" />
      </span>
    }
    titleAside={ready ? <ConnectorStatusBadge tone={config.data?.secretConfigured ? "success" : "muted"} label={t(config.data?.secretConfigured ? "connectors.mcp.configured" : "connectors.mcp.unconfigured")} /> : undefined}
    description={t("settings.platformSettingsPages.jiraOAuthConfigHelp")}
    onClose={() => { if (!save.isPending) onClose(); }}
    footer={<>
      <Button variant="outline" disabled={save.isPending} onClick={onClose}>{t("settings.platformSettingsPages.cancel")}</Button>
      <SaveButton type="button" pending={save.isPending} disabled={!ready || !clientId.trim() || !clientSecret} onClick={() => save.mutate()}>{t("settings.platformSettingsPages.jiraOAuthSave")}</SaveButton>
    </>}>
    {config.isPending ? <p role="status" className="text-sm text-muted-foreground">{t("settings.platformSettingsPages.loadingJiraOAuthConfig")}</p>
      : loadFailed ? <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-destructive"><span>{t("settings.platformSettingsPages.jiraOAuthLoadFailed")}</span><Button variant="outline" size="sm" onClick={() => void config.refetch()}>{t("common.retry")}</Button></div>
        : <div className="grid gap-4">
          {missing && <p role="status" className="text-xs leading-5 text-muted-foreground">{t("settings.platformSettingsPages.jiraOAuthNotConfigured")}</p>}
          <PageFormField htmlFor={clientIdInputId} label={t("settings.platformSettingsPages.jiraClientId")}>
            <Input id={clientIdInputId} autoComplete="off" value={clientId} onChange={(event) => setClientId(event.target.value)} />
          </PageFormField>
          <PageFormField htmlFor={secretInputId} label={t("settings.platformSettingsPages.jiraClientSecret")} hint={t(config.data?.secretConfigured ? "settings.platformSettingsPages.jiraSecretConfiguredHint" : "settings.platformSettingsPages.jiraSecretMissingHint")}>
            <Input id={secretInputId} type="password" autoComplete="new-password" value={clientSecret} onChange={(event) => setClientSecret(event.target.value)} />
          </PageFormField>
          <ConnectorInfoCard items={[{ text: t("settings.platformSettingsPages.jiraRedirectUriHelp") }]} />
          {save.isError && <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-destructive">
            <span>{t(conflict ? "settings.platformSettingsPages.jiraOAuthConflict" : "settings.platformSettingsPages.jiraOAuthSaveFailed")}</span>
            {conflict && <Button variant="outline" size="sm" onClick={() => { save.reset(); void config.refetch(); }}>{t("common.retry")}</Button>}
          </div>}
        </div>}
  </Dialog>;
}

function SettingsEditor({ open, onOpenChange, title, description, pending, dirty = false, triggerRef, children }: { open: boolean; onOpenChange: (open: boolean) => void; title: string; description: string; pending?: boolean; dirty?: boolean; triggerRef?: RefObject<HTMLElement | null>; children: React.ReactNode }) { const { t } = useI18n();
  const returnFocus = useRef<HTMLElement | null>(null);
  const guard = useSettingsDraftGuard(open && dirty, !!pending, () => onOpenChange(false));
  return <><Drawer open={open} onOpenChange={(next) => { if (!next) guard.requestClose(); else if (!pending) onOpenChange(true); }}><DrawerContent className="flex flex-col" onOpenAutoFocus={() => { returnFocus.current = triggerRef?.current ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null); }} onCloseAutoFocus={(event) => { if (returnFocus.current?.isConnected) { event.preventDefault(); returnFocus.current.focus(); } }}><header className="flex shrink-0 items-start justify-between gap-4 border-b border-border p-6"><div><DrawerTitle className="text-lg font-semibold">{title}</DrawerTitle><DrawerDescription className="mt-2 text-sm leading-6 text-muted-foreground">{description}</DrawerDescription></div><DrawerClose asChild><Button variant="ghost" size="icon" disabled={pending} aria-label={t("settings.platformSettingsPages.closeText", { value0: title })}><X size={18} /></Button></DrawerClose></header><div className="min-h-0 flex-1 overflow-y-auto p-6">{children}</div></DrawerContent></Drawer>{guard.confirmation}</>;
}
