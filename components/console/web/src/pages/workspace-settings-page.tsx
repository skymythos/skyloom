import { useQuery } from "@tanstack/react-query";
import { Navigate, useParams, useSearchParams } from "react-router-dom";
import { PageColumn, PageFrame, PageHeader, PageSection, PageState } from "../components/product/page";
import { Button } from "../components/ui/button";
import { useI18n } from "../components/use-i18n";
import { AgentActionModeControl, useAgentActionModeSetting } from "../components/agent-action-mode-control";
import { useCurrentIdentity } from "../lib/auth-api";
import { activeEdition } from "../edition";
import { ActionGuard, RequirePermission } from "../components/permission-guard";
import { openApiKeysHref } from "../lib/openapi-keys-api";
import { hasAnyWorkspacePermission } from "../lib/permissions";
import type { AuthIdentity } from "../lib/types";
import { canManageWorkspaceSettings, getWorkspaceSettings, type WorkspaceMetadata } from "../lib/workspace-settings-api";
import { formatIdentityWorkspaceName, formatWorkspaceName } from "../lib/workspace-name";
import { WorkspaceMembersSettingsPage } from "./workspace-members-settings-page";
import { WorkspaceMemberInvitation } from "../components/workspace-member-invitation";
import { WorkspaceModelSettings } from "./workspace-model-settings";
import { WorkspaceCredentialSettings } from "./workspace-credential-settings";
import { WorkspaceBasicSettingsForm } from "./workspace-basic-settings-form";

const sections = ["basic", "members", "roles", "models", "credentials", "policy"] as const;
type Section = typeof sections[number];

function canAccessSection(identity: AuthIdentity | undefined, workspaceId: string, section: Section) {
  switch (section) {
    case "members":
      return hasAnyWorkspacePermission(identity, workspaceId, ["workspace.members:read", "workspace.members:manage"]);
    case "roles":
      return hasAnyWorkspacePermission(identity, workspaceId, ["workspace.roles:read", "workspace.roles:manage"]);
    case "models":
      return hasAnyWorkspacePermission(identity, workspaceId, ["workspace.settings:read", "workspace.settings:manage"]);
    case "credentials":
    case "policy":
      return hasAnyWorkspacePermission(identity, workspaceId, ["workspace.settings:manage"]);
    case "basic":
      return hasAnyWorkspacePermission(identity, workspaceId, ["workspace.settings:read", "workspace.settings:manage"]);
  }
}

export function WorkspaceSettingsPage() {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const [params] = useSearchParams();
  if (params.get("section") === "openapi-keys") {
    return <Navigate replace to={openApiKeysHref(workspaceId)} />;
  }
  if (params.get("section") === "credentials") {
    const next = new URLSearchParams();
    next.set("scope", "shared");
    const tab = params.get("tab");
    if (tab) next.set("tab", tab);
    return <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/connectors?${next.toString()}`} />;
  }
  const selected = params.get("section") as Section;
  const section = sections.includes(selected) ? selected : "basic";
  const identity = useCurrentIdentity();
  const allowed = canManageWorkspaceSettings(identity.data, workspaceId);
  const canReadBasic = hasAnyWorkspacePermission(identity.data, workspaceId, ["workspace.settings:read", "workspace.settings:manage"]);
  const sectionAllowed = canAccessSection(identity.data, workspaceId, section);
  const workspace = useQuery({ queryKey: ["workspace-settings", workspaceId], queryFn: () => getWorkspaceSettings(workspaceId), enabled: allowed && canReadBasic && !(section === "roles" && !activeEdition().capabilities.customRbac), retry: false });
  const title = section === "roles" ? t("rbac.title.workspace") : t(`workspaceSettings.${section}`);
  const description = section === "credentials" ? undefined : section === "roles" ? t("rbac.description.workspace") : t(`workspaceSettings.${section}Description`);
  const fallbackName = formatIdentityWorkspaceName(t, identity.data, workspaceId);
  const header = { breadcrumb: (workspace.data ? formatWorkspaceName(t, workspace.data.name, workspace.data.public) : fallbackName) || t("workspaceSettings.title"), title, description };
  const state = resolvePageState(t, { identity, workspace, allowed, section, sectionAllowed });
  return <PageFrame data-slot="workspace-settings-page"><PageColumn variant="settings" className="gap-5">
    <PageHeader {...header} actions={allowed && sectionAllowed && section === "members" ? <ActionGuard mode="hide" scope="workspace" workspaceId={workspaceId} permission="workspace.members:manage"><WorkspaceMemberInvitation workspaceId={workspaceId} /></ActionGuard> : undefined} />
    {state ?? <WorkspaceSettingsContent key={`${workspaceId}:${section}`} section={section} workspaceId={workspaceId} workspace={workspace.data} currentUserId={identity.data!.userId} />}
  </PageColumn></PageFrame>;
}

function resolvePageState(
  t: ReturnType<typeof useI18n>["t"],
  ctx: { identity: ReturnType<typeof useCurrentIdentity>; workspace: ReturnType<typeof useQuery<WorkspaceMetadata>>; allowed: boolean; section: Section; sectionAllowed: boolean },
) {
  if (ctx.identity.isLoading || (ctx.section === "basic" && ctx.sectionAllowed && ctx.workspace.isLoading)) {
    return <PageState kind="loading" title={t("common.loading")} />;
  }
  if (ctx.identity.isError) {
    return <PageState kind="error" title={t("feedback.loadFailed.title")} action={<Button variant="outline" onClick={() => void ctx.identity.refetch()}>{t("common.retry")}</Button>} />;
  }
  if (ctx.section === "roles" && !activeEdition().capabilities.customRbac) {
    return <PageState kind="empty" title={t("rbac.denied.ceUnsupported")} description={t("rbac.denied.ceUnsupportedHint")} />;
  }
  if (!ctx.allowed || !ctx.sectionAllowed) return <PageState kind="error" title={t("workspaceSettings.denied")} />;
  if (ctx.section === "basic" && !ctx.workspace.data) {
    return <PageState kind="error" title={t("workspaceSettings.saveFailed")} action={<Button variant="outline" onClick={() => void ctx.workspace.refetch()}>{t("common.retry")}</Button>} />;
  }
  return null;
}

function WorkspaceSettingsContent({ section, workspaceId, workspace, currentUserId }: { section: Section; workspaceId: string; workspace?: WorkspaceMetadata; currentUserId: string }) {
  if (section === "members") return <WorkspaceMembersSettingsPage scope="workspace" workspaceId={workspaceId} currentUserId={currentUserId} />;
  if (section === "roles") {
    const panel = activeEdition().renderWorkspaceRolesSettings({ workspaceId });
    if (!panel) return <DeniedRolesFallback />;
    return <RequirePermission embedded scope="workspace" workspaceId={workspaceId} anyOf={["workspace.roles:read", "workspace.roles:manage"]}>{panel}</RequirePermission>;
  }
  if (section === "models") return <WorkspaceModelSettings workspaceId={workspaceId} />;
  if (section === "credentials") return <WorkspaceCredentialSettings workspaceId={workspaceId} />;
  if (section === "policy") return <WorkspaceWorkPolicy workspaceId={workspaceId} />;
  return <PageSection><div className="max-w-2xl"><WorkspaceBasicSettingsForm workspace={workspace!} /></div></PageSection>;
}

function DeniedRolesFallback() {
  const { t } = useI18n();
  return <PageState kind="empty" title={t("rbac.denied.ceUnsupported")} description={t("rbac.denied.ceUnsupportedHint")} />;
}

function WorkspaceWorkPolicy({ workspaceId }: { workspaceId: string }) {
  const { t } = useI18n();
  const { query, selected, mutation } = useAgentActionModeSetting(workspaceId, "workspace_maximum");
  // 工作策略复用现有执行确认合同，收紧后约束尚未执行的操作。
  return <PageSection><div className="max-w-4xl">
    <p className="mb-3 text-xs text-muted-foreground">{t("workspaceSettings.policyLimit")}</p>
    {query.isLoading ? <PageState size="compact" kind="loading" title={t("common.loading")} /> : query.isError || !selected ? <PageState size="compact" kind="error" title={t("workspaceSettings.saveFailed")} action={<Button variant="outline" onClick={() => void query.refetch()}>{t("common.retry")}</Button>} /> : <AgentActionModeControl value={selected.mode} disabled={mutation.isPending} onValueChange={mode => mutation.mutate(mode)} />}
    {mutation.isError && <p role="alert" className="mt-4 text-xs text-destructive">{t("workspaceSettings.saveFailed")}</p>}
  </div></PageSection>;
}
