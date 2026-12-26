import type { Translator } from "../lib/i18n";
import { useI18n } from "../components/use-i18n";
import { lastSettingsDestination } from "../components/settings-scope-navigation";
import { lazy, Suspense, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, ArrowRight, Box, Building2, GitBranch, MessagesSquare, Plus, ServerCog, ShieldAlert, ShieldCheck, SlidersHorizontal, UsersRound } from "lucide-react";
import { Navigate, useParams, useSearchParams } from "react-router-dom";
import { PageFrame, PageColumn, PageFormField, PageFormGrid, PageHeader, PageSection, PageState } from "../components/product/page";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { canManageWorkspaceSettings } from "../lib/workspace-settings-api";
import { activeEdition } from "../edition";
import { hasAnyPlatformPermission, hasPlatformPermission, type PermissionKey } from "../lib/permissions";
import { formatIdentityWorkspaceName } from "../lib/workspace-name";
import { AgentActionModeControl, useAgentActionModeSetting } from "../components/agent-action-mode-control";
import { ResourceActionButton, ResourceActions } from "../components/resource-actions";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { createOrganization, getCurrentIdentity, listOrganizations } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import type { AuthIdentity, Organization } from "../lib/types";
import type { TeamSettingsSection } from "./team-settings-pages";
import type { PlatformSettingsSection } from "./platform-settings-pages";
import type { AccountSettingsSection } from "./account-settings-page";

const KnowledgeAdminPage = lazy(() => import("./knowledge-admin-page").then((m) => ({ default: m.KnowledgeAdminPage })));
const EnterpriseConnectorSettingsPage = lazy(() => import("./enterprise-connector-settings-page").then((m) => ({ default: m.EnterpriseConnectorSettingsPage })));
const GitServicesSettingsPage = lazy(() => import("./git-services-settings-page").then((m) => ({ default: m.GitServicesSettingsPage })));
const LLMGatewaySettingsPage = lazy(() => import("./llm-gateway-settings-page").then((m) => ({ default: m.LLMGatewaySettingsPage })));
const RuntimeSettingsPage = lazy(() => import("./runtime-settings-page").then((m) => ({ default: m.RuntimeSettingsPage })));
const WorkspaceMembersSettingsPage = lazy(() => import("./workspace-members-settings-page").then((m) => ({ default: m.WorkspaceMembersSettingsPage })));
const TeamOverviewSettingsPage = lazy(() => import("./team-settings-pages").then((m) => ({ default: m.TeamOverviewSettingsPage })));
const TeamSettingsSectionPage = lazy(() => import("./team-settings-pages").then((m) => ({ default: m.TeamSettingsSectionPage })));
const PlatformSettingsSectionPage = lazy(() => import("./platform-settings-pages").then((m) => ({ default: m.PlatformSettingsSectionPage })));
const AccountSettingsPage = lazy(() => import("./account-settings-page").then((m) => ({ default: m.AccountSettingsPage })));

type SettingsSection = "members" | "agent-actions" | "connectors" | "gateways" | "git" | "sandbox";
const sections: (t: Translator) => { id: SettingsSection; label: string; description: string; icon: typeof ServerCog; systemOnly?: boolean }[] = (t: Translator) => ([
  { id: "members", label: t("settings.settingsPage.member"), description: t("settings.settingsPage.membersInvitationsAndPermissions"), icon: UsersRound },
  { id: "agent-actions", label: t("settings.settingsPage.assistantActions"), description: t("settings.settingsPage.workspaceAutomationCeiling"), icon: ShieldCheck },
  { id: "connectors", label: t("settings.settingsPage.enterpriseConnections"), description: t("settings.settingsPage.identityContentAndCallbacks"), icon: MessagesSquare },
  { id: "gateways", label: t("settings.settingsPage.modelGateway"), description: t("settings.settingsPage.endpointsAndModelCatalog"), icon: ServerCog, systemOnly: true },
  { id: "git", label: t("settings.settingsPage.gitServices"), description: t("settings.settingsPage.providersAndInstances"), icon: GitBranch, systemOnly: true },
  { id: "sandbox", label: t("catalog.final.staticAgentRuntime"), description: t("settings.settingsPage.defaultImagesAndResourcePolicies"), icon: Box, systemOnly: true },
]);

export function SettingsPage() { const { t } = useI18n();
  const { workspaceId: routeWorkspaceId = "", enterpriseProvider = "" } = useParams();
  const [searchParams, setSearchParams] = useSearchParams();
  const identity = useCurrentIdentity();
  const workspaceId = routeWorkspaceId || identity.data?.workspaceMemberships?.[0]?.workspaceId || "";
  const workspaceName = formatIdentityWorkspaceName(t, identity.data, workspaceId);
  const organizationId = searchParams.get("organization") ?? "";
  const rawSection = enterpriseProvider ? "platform-im" : searchParams.get("section");
  const accountSection = normalizeAccountSection(rawSection);
  const teamSection = normalizeTeamSection(rawSection, organizationId);
  const workspaceSection = teamSection === "roster" ? "members" : teamSection === "models" ? "models" : undefined;
  const workspaceManagement = !accountSection && (rawSection === "team-overview" || Boolean(teamSection));
  const platformSection = normalizePlatformSection(rawSection, organizationId);
  const needsOrganizations = Boolean(identity.data) && !workspaceManagement && !accountSection && rawSection !== "platform-knowledge" && rawSection !== "platform-members" && rawSection !== "platform-roles" && (!platformSection || platformSection === "im");
  const organizations = useQuery({ queryKey: ["organizations"], queryFn: listOrganizations, enabled: needsOrganizations });
  const section = normalizeSection(rawSection);
  const selected = organizations.data?.find((organization) => organization.id === organizationId);
  const selectSection = (next: SettingsSection) => setSearchParams({ organization: organizationId, ...(next === "members" ? {} : { section: next }) });
  const clearOrganization = () => setSearchParams({});

  const sectionFallback = <PageFrame data-slot="settings-page"><PageColumn variant="settings"><PageState kind="loading" title={t("common.loading")} /></PageColumn></PageFrame>;
  const lazyPanel = (content: ReactNode) => <Suspense fallback={sectionFallback}>{content}</Suspense>;

  if (rawSection === "profile") return <Navigate replace to="/account/profile" />;
  if (identity.isLoading) return <PageFrame data-slot="settings-page"><PageColumn variant="settings"><PageState kind="loading" title={t("settings.settingsPage.loadingAccountSettings")} /></PageColumn></PageFrame>;
  if (workspaceManagement) {
    if (!canManageWorkspaceSettings(identity.data, workspaceId)) return <PageFrame><PageColumn variant="settings"><PageState kind="error" title={t("workspaceSettings.denied")} /></PageColumn></PageFrame>;
    if (workspaceSection) return <Navigate replace to={`/w/${workspaceId}/workspace-settings?section=${workspaceSection}`} />;
    return lazyPanel(rawSection === "team-overview" ? <TeamOverviewSettingsPage workspaceId={workspaceId} workspaceName={workspaceName} currentUserId={identity.data?.userId ?? ""} /> : <TeamSettingsSectionPage key={`${workspaceId}:${teamSection}`} section={teamSection!} workspaceId={workspaceId} currentUserId={identity.data?.userId ?? ""} />);
  }
  if (["platform-embedding", "embedding", "platform-knowledge-models", "knowledge-models"].includes(rawSection ?? "") || rawSection === "platform-ai-gateway" && searchParams.get("gateway") === "embedding") return <Navigate replace to={{ search: "?section=platform-knowledge&knowledgeTab=embedding" }} />;
  if (rawSection === "platform-knowledge") return lazyPanel(<KnowledgeAdminPage />);
  if (rawSection === "platform-home" && identity.data) return <Navigate replace to={`/w/${workspaceId}/${lastSettingsDestination(workspaceId)}`} />;
  if (rawSection === "platform-members") return hasAnyPlatformPermission(identity.data, ["platform.users:read", "platform.users:manage"]) ? <SettingsShell title={t("settings.settingsPage.platformMembers")} eyebrow={t("settings.settingsPage.organizationsAndIntegrations")}>{lazyPanel(<WorkspaceMembersSettingsPage embedded scope="platform" workspaceId={workspaceId} currentUserId={identity.data!.userId} />)}</SettingsShell> : <PlatformAdminAccessDenied />;
  if (rawSection === "platform-roles") {
    const rolesPanel = activeEdition().renderPlatformRolesSettings({ workspaceId });
    if (!rolesPanel) return <SettingsShell title={t("rbac.title.platform")}><PageState kind="empty" title={t("rbac.denied.ceUnsupported")} description={t("rbac.denied.ceUnsupportedHint")} /></SettingsShell>;
    return hasAnyPlatformPermission(identity.data, ["platform.roles:read", "platform.roles:manage"]) ? <SettingsShell title={t("rbac.title.platform")}>{rolesPanel}</SettingsShell> : <PlatformAdminAccessDenied />;
  }
  if (accountSection && identity.data) return lazyPanel(<AccountSettingsPage section={accountSection} workspaceId={workspaceId} identity={identity.data} />);
  if (platformSection) {
    if (!canAccessPlatformSection(identity.data, platformSection)) {
      return platformSection === "memory" ? <PlatformAdminAccessDenied /> : <PlatformAccessDenied />;
    }
    if (platformSection === "im" && organizations.isLoading) {
      return <PageFrame data-slot="settings-page"><PageColumn variant="settings"><PageState kind="loading" title={t("settings.settingsPage.loadingOrganizationSettings")} /></PageColumn></PageFrame>;
    }
    return lazyPanel(<PlatformSettingsSectionPage section={platformSection} workspaceId={workspaceId} identity={identity.data!} organizations={organizations.data ?? []} />);
  }
  if (organizations.isLoading) return <PageFrame data-slot="settings-page"><PageColumn variant="settings"><PageState kind="loading" title={t("settings.settingsPage.loadingOrganizationSettings")} /></PageColumn></PageFrame>;
  if (!canManageWorkspace(identity.data, workspaceId)) return <SettingsShell title={t("settings.settingsPage.organization")}><AccessNotice title={t("settings.settingsPage.administratorPermissionRequired")}>{t("settings.settingsPage.onlyWorkspaceAdministratorsCanViewOrganizationSettings")}</AccessNotice></SettingsShell>;
  if (organizations.isError) return <SettingsShell title={t("settings.settingsPage.organization")}><AccessNotice title={t("settings.settingsPage.unableToLoadOrganization")}>{t("settings.settingsPage.refreshAndTryAgain")}</AccessNotice></SettingsShell>;

  if (!selected) return <OrganizationDirectory identity={identity.data} organizations={organizations.data ?? []} onSelect={(next) => setSearchParams({ organization: next })} />;

  const activeSection = sections(t).find((item) => item.id === section)!;
  return <PageFrame data-slot="settings-page"><PageColumn variant="settings" className="gap-5">
    <PageHeader breadcrumb={`Administration / ${selected.slug}`} title={selected.name} description={t("settings.settingsPage.organizationSettings", { value0: selected.status === "active" ? t("settings.status.enabled") : t("settings.status.archived") })} actions={<Button variant="outline" onClick={clearOrganization}><ArrowLeft size={14} />{t("settings.settingsPage.backToOrganizations")}</Button>} />
    <div className="grid min-w-0 grid-cols-1 gap-6 border-t border-border pt-5 @2xl:grid-cols-[14rem_minmax(0,1fr)]" data-slot="organization-settings-workbench">
      <nav className="grid h-fit gap-1 border-b border-border pb-4 @2xl:border-b-0 @2xl:border-r @2xl:pb-0 @2xl:pr-4" aria-label={t("settings.settingsPage.organizationSettingsCategories")} data-slot="settings-navigation">{sections(t).map(({ id, label, description, icon: Icon, systemOnly }) => <Button key={id} type="button" variant="ghost" data-state={section === id ? "active" : "inactive"} className="flex h-auto items-start justify-start gap-3 rounded-lg p-3 text-left font-normal whitespace-normal text-muted-foreground transition-colors hover:bg-surface-subtle data-[state=active]:bg-muted data-[state=active]:text-foreground disabled:cursor-not-allowed disabled:opacity-50" aria-current={section === id ? "page" : undefined} disabled={systemOnly && !identity.data?.isAdmin} onClick={() => selectSection(id)}><Icon size={17} className="mt-0.5 shrink-0" /><span className="min-w-0"><strong className="block text-sm font-medium">{label}</strong><small className="mt-1 block text-xs text-muted-foreground">{description}</small></span>{systemOnly && <span className="ml-auto rounded-full bg-muted px-2 py-0.5 text-3xs font-medium text-muted-foreground">{t("settings.settingsPage.platform")}</span>}</Button>)}</nav>
      <section className="min-w-0" aria-label={activeSection.label} data-slot="settings-panel"><div data-slot="page-column" className="min-w-0">{<Suspense fallback={<PageState kind="loading" title={t("common.loading")} />}>{section === "members" ? <WorkspaceMembersSettingsPage workspaceId={workspaceId} currentUserId={identity.data?.userId ?? ""} /> : section === "agent-actions" ? <WorkspaceActionModeSettings workspaceId={workspaceId} /> : section === "connectors" ? <EnterpriseConnectorSettingsPage organization={selected} onChangeOrganization={clearOrganization} embedded /> : !identity.data?.isAdmin ? <AccessNotice title={t("settings.settingsPage.systemAdministratorPermissionRequired")}>{t("settings.settingsPage.onlySystemAdministratorsCanConfigureDeploymentLevelRuntimeServices")}</AccessNotice> : section === "gateways" ? <LLMGatewaySettingsPage embedded /> : section === "git" ? <GitServicesSettingsPage embedded /> : <RuntimeSettingsPage workspaceId={workspaceId} />}</Suspense>}</div></section>
    </div>
  </PageColumn></PageFrame>;
}

function PlatformAccessDenied() { const { t } = useI18n();
  return <SettingsShell eyebrow={t("catalog.final.platform")} title={t("settings.settingsPage.platform")}><AccessNotice title={t("settings.settingsPage.platformOperationsPermissionRequired")}>{t("settings.settingsPage.onlyAdminAndOperationsCanAccessPlatformResourcesAnd")}</AccessNotice></SettingsShell>;
}

function PlatformAdminAccessDenied() { const { t } = useI18n();
  return <SettingsShell eyebrow={t("catalog.final.platform")} title={t("settings.settingsPage.platform")}><AccessNotice title={t("settings.settingsPage.adminPermissionRequired")}>{t("settings.settingsPage.onlyAdminCanManageTeamMembersPlatformRolesAnd")}</AccessNotice></SettingsShell>;
}

function SettingsShell({ title, children }: { eyebrow?: string; title: string; children: ReactNode }) { return <PageFrame data-slot="settings-page"><PageColumn variant="settings" className="gap-5"><PageHeader title={title} />{children}</PageColumn></PageFrame>; }
function AccessNotice({ title, children }: { title: string; children: ReactNode }) { return <div className="flex gap-3 rounded-xl border border-border bg-muted p-4 text-sm text-foreground" data-slot="access-denied"><ShieldAlert size={19} /><div><strong className="block font-semibold">{title}</strong><span className="mt-1 block text-xs text-muted-foreground">{children}</span></div></div>; }

function WorkspaceActionModeSettings({ workspaceId }: { workspaceId: string }) { const { t } = useI18n();
  const { query, selected, mutation } = useAgentActionModeSetting(workspaceId, "workspace_maximum");
  return <PageSection variant="plain" title={t("settings.settingsPage.assistantAutomationCeiling")} description={t("settings.settingsPage.membersCanSelectMoreConservativeModesForTheirSessions")}>
    {query.isLoading || !selected ? <PageState kind="loading" title={t("settings.settingsPage.loadingWorkspacePolicy")} /> : <AgentActionModeControl value={selected.mode} disabled={mutation.isPending} onValueChange={(mode) => mutation.mutate(mode)} />}
    {(query.isError || mutation.isError) && <div role="alert" className="mt-4 rounded-md bg-destructive-soft p-3 text-sm text-destructive">{t("settings.settingsPage.policyWasNotSavedAnotherAdministratorMayHaveChanged")}</div>}
  </PageSection>;
}

function OrganizationDirectory({ identity, organizations, onSelect }: { identity: AuthIdentity | undefined; organizations: Organization[]; onSelect: (organizationId: string) => void }) { const { locale, t } = useI18n();
  const queryClient = useQueryClient();
  const [creating, setCreating] = useState(false);
  const [draft, setDraft] = useState({ name: "", slug: "" });
  const create = useMutation({
    mutationFn: () => createOrganization({ name: draft.name.trim(), slug: draft.slug.trim() }),
    onSuccess: (value) => {
      queryClient.setQueryData<Organization[]>(["organizations"], [...organizations, value]);
      setDraft({ name: "", slug: "" });
      setCreating(false);
      onSelect(value.id);
    },
  });

  return <PageFrame data-slot="organization-directory"><PageColumn variant="settings" className="gap-5">
    <PageHeader breadcrumb={t("catalog.final.administration")} title={t("settings.settingsPage.organization")} description={t("settings.settingsPage.organizations", { value0: organizations.length })} actions={identity?.isSystemAdmin ? <Button onClick={() => setCreating((value) => !value)}><Plus size={14} />{t("settings.settingsPage.newOrganization")}</Button> : undefined} />
    {creating && <PageSection title={t("settings.settingsPage.newOrganization")}><div className="grid gap-4" aria-label={t("settings.settingsPage.newOrganization")} data-slot="organization-create-form"><PageFormGrid columns={2}><PageFormField label={t("settings.settingsPage.organizationName")} htmlFor="new-org-name"><Input id="new-org-name" autoFocus aria-label={t("settings.settingsPage.newOrganizationName")} value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} placeholder="Acme China" /></PageFormField><PageFormField label={t("catalog.final.slug")} htmlFor="new-org-slug"><Input id="new-org-slug" aria-label={t("settings.settingsPage.newOrganizationSlug")} value={draft.slug} onChange={(event) => setDraft({ ...draft, slug: event.target.value.toLowerCase() })} placeholder="acme-cn" /></PageFormField></PageFormGrid><div className="flex flex-wrap gap-2"><Button variant="outline" onClick={() => setCreating(false)}>{t("settings.settingsPage.cancel")}</Button><Button disabled={create.isPending || !draft.name.trim() || !draft.slug.trim()} onClick={() => create.mutate()}>{create.isPending ? t("settings.settingsPage.creating") : t("settings.settingsPage.createAndOpen")}</Button></div></div></PageSection>}
    {create.isError && <div className="flex items-center gap-2 text-xs text-destructive" data-slot="save-error"><ShieldAlert size={15} />{t("settings.settingsPage.organizationCreationFailedCheckForAnExistingNameOr")}</div>}
    <div className="min-w-0 border-t border-border" data-slot="organization-directory-table">
      {organizations.length ? <Table className="min-w-168 text-xs" aria-label={t("settings.settingsPage.organizationList")}>
        <colgroup><col className="w-[30%]" /><col /><col /><col /><col /><col className="w-28" /></colgroup>
        <TableHeader><TableRow><TableHead>{t("settings.settingsPage.organization")}</TableHead><TableHead>{t("settings.settingsPage.member")}</TableHead><TableHead>{t("settings.settingsPage.enterpriseIm")}</TableHead><TableHead>SSO</TableHead><TableHead>{t("settings.settingsPage.createdAt")}</TableHead><TableHead className="text-right">{t("settings.settingsPage.actions")}</TableHead></TableRow></TableHeader>
        <TableBody>
          {organizations.map((organization) => {
            const canAdmin = canAdminOrganization(identity, organization.id);
            const disabled = organization.status !== "active" || !canAdmin;
            const activeProvider = organization.enterpriseProviders?.find((provider) => provider.active);
            const ssoEnabled = organization.enterpriseProviders?.some((provider) => provider.loginEnabled) ?? false;
            return <TableRow key={organization.id} data-state={disabled ? "disabled" : "active"} className="text-console-secondary">
              <TableCell><div className="flex items-center gap-3"><span className="grid size-8 place-items-center rounded-lg bg-muted text-muted-foreground"><Building2 size={16} /></span><span className="min-w-0"><strong className="block truncate font-medium text-foreground">{organization.name}</strong><small className="block text-xs text-muted-foreground">{organization.slug}</small></span></div></TableCell>
              <TableCell data-label={t("settings.settingsPage.member")}><span className="font-mono text-xs">{canAdmin ? organization.memberCount ?? 0 : "—"}</span></TableCell>
              <TableCell data-label={t("settings.settingsPage.enterpriseIm")}><OrganizationStatus enabled={Boolean(activeProvider?.enabled)} label={activeProvider ? activeProvider.name : t("settings.settingsPage.notConfigured")} /></TableCell>
              <TableCell data-label="SSO"><OrganizationStatus enabled={ssoEnabled} label={ssoEnabled ? t("settings.settingsPage.enabled") : t("settings.settingsPage.disabled")} /></TableCell>
              <TableCell data-label={t("settings.settingsPage.createdAt")}><time dateTime={organization.createdAt}>{formatOrganizationDate(locale, organization.createdAt)}</time></TableCell>
              <TableCell className="text-right"><TableActions><TableActionButton disabled={disabled} aria-label={t("settings.settingsPage.manageOrganization", { value0: organization.name })} onClick={() => onSelect(organization.id)}><SlidersHorizontal aria-hidden="true" />{organization.status === "archived" ? t("settings.settingsPage.archived") : canAdmin ? t("settings.settingsPage.manage") : t("settings.settingsPage.noPermission")}</TableActionButton></TableActions></TableCell>
            </TableRow>;
          })}
        </TableBody>
      </Table> : <div data-slot="empty-state"><PageState kind="empty" title={t("settings.settingsPage.noOrganizationsYetCreateOneToManageMembersIdentity")} /></div>}
    </div>
  </PageColumn></PageFrame>;
}

function OrganizationStatus({ enabled, label }: { enabled: boolean; label: string }) {
  return <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground" data-state={enabled ? "enabled" : "disabled"}><i className={enabled ? "size-1.5 rounded-full bg-success" : "size-1.5 rounded-full bg-surface-selected"} aria-hidden="true" />{label}</span>;
}

function formatOrganizationDate(locale: string, value?: string) {
  if (!value) return "—";
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) return "—";
  return new Intl.DateTimeFormat(locale, { year: "numeric", month: "2-digit", day: "2-digit" }).format(parsed);
}

function canAdminOrganization(identity: AuthIdentity | undefined, organizationId: string) {
  return Boolean(identity?.isSystemAdmin || identity?.organizationMemberships?.some((membership) => membership.organizationId === organizationId && membership.role === "organization_admin"));
}

function normalizeSection(value: string | null): SettingsSection {
  if (value === "enterprise" || value === "identity" || value === "content") return "connectors";
  return value === "agent-actions" || value === "connectors" || value === "gateways" || value === "git" || value === "sandbox" ? value : "members";
}

function normalizeTeamSection(value: string | null, organizationId: string): TeamSettingsSection | undefined {
  if (value === "team-roster" || value === "members" && !organizationId) return "roster";
  if (value === "team-members" || value === "usage") return "members";
  if (value === "team-cost" || value === "cost") return "cost";
  if (value === "team-models" || value === "models") return "models";
  return undefined;
}

function normalizeAccountSection(value: string | null): AccountSettingsSection | undefined {
  if (value === "organization" || value === "usage" || value === "preferences") return value;
  return undefined;
}

function normalizePlatformSection(value: string | null, organizationId: string): PlatformSettingsSection | undefined {
  if (value === "platform-workspaces" || value === "workspaces") return "workspaces";
  if (value === "platform-workspace-policy") return "workspace-policy";
  if (value === "platform-workspace-members") return "workspace-members";
  if (value === "platform-workspace-llm") return "workspace-llm";
  if (value === "platform-workspace-sandbox") return "workspace-sandbox";
  if (value === "platform-workspace-provider") return "workspace-provider";
  if (value === "platform-knowledge-models" || value === "knowledge-models") return "knowledge-models";
  if (value === "platform-im" || (value === "enterprise-connectors" || value === "connectors") && !organizationId) return "im";
  if (value === "platform-ai-gateway" || value === "platform-llm" || value === "platform-embedding" || value === "embedding" || value === "gateways" && !organizationId) return "ai-gateway";
  if (value === "platform-chat-agent") return "chat-agent";
  if (value === "platform-memory") return "memory";
  if (value === "platform-agent-cli") return "agent-cli";
  if (value === "platform-voice") return "ai-gateway";
  if (value === "platform-git" || value === "git" && !organizationId) return "git";
  if (value === "platform-sandbox" || value === "sandbox" && !organizationId) return "sandbox";
  if (value === "platform-connectors") return "connectors";
  return undefined;
}

const PLATFORM_SECTION_PERMISSIONS: Record<PlatformSettingsSection, readonly PermissionKey[]> = {
  "workspaces": ["platform.workspaces:read", "platform.workspaces:manage"],
  "workspace-policy": ["platform.workspaces:manage"],
  "workspace-members": ["platform.workspaces:manage", "platform.users:manage"],
  "workspace-llm": ["platform.ai_gateway:manage"],
  "workspace-sandbox": ["platform.sandbox_infra:manage"],
  "workspace-provider": ["platform.sandbox_infra:manage"],
  "knowledge-models": ["platform.ai_gateway:manage"],
  "ai-gateway": ["platform.ai_gateway:manage"],
  "chat-agent": ["platform.ai_gateway:manage"],
  "memory": ["platform.capabilities:manage"],
  "agent-cli": ["platform.ai_gateway:manage"],
  "im": ["platform.im_connectors:manage"],
  "git": ["platform.git_providers:manage"],
  "sandbox": ["platform.sandbox_infra:manage"],
  "connectors": ["platform.im_connectors:manage", "platform.git_providers:manage"],
};

function canAccessPlatformSection(identity: AuthIdentity | undefined, section: PlatformSettingsSection) {
  return hasAnyPlatformPermission(identity, PLATFORM_SECTION_PERMISSIONS[section]);
}

function canManageWorkspace(identity: Awaited<ReturnType<typeof getCurrentIdentity>> | undefined, workspaceId: string) {
  const workspace = identity?.workspaceMemberships?.find((membership) => membership.workspaceId === workspaceId);
  return Boolean(hasPlatformPermission(identity, "platform.workspaces:manage") || workspace?.role === "workspace_admin" || workspace?.organizationId && identity?.organizationMemberships?.some((membership) => membership.organizationId === workspace.organizationId && membership.role === "organization_admin"));
}
