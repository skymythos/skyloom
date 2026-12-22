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
import { canManageWorkspaceSettings, getWorkspaceSettings, type WorkspaceMetadata } from "../lib/workspace-settings-api";
import { formatWorkspaceName } from "../lib/workspace-name";
import { WorkspaceMembersSettingsPage } from "./workspace-members-settings-page";
import { WorkspaceMemberInvitation } from "../components/workspace-member-invitation";
import { WorkspaceModelSettings } from "./workspace-model-settings";
import { WorkspaceCredentialSettings } from "./workspace-credential-settings";
import { WorkspaceBasicSettingsForm } from "./workspace-basic-settings-form";

const sections = ["basic", "members", "roles", "models", "credentials", "policy"] as const;
type Section = typeof sections[number];

export function WorkspaceSettingsPage() {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const [params] = useSearchParams();
  if (params.get("section") === "openapi-keys") {
    return <Navigate replace to={openApiKeysHref(workspaceId)} />;
  }
  const selected = params.get("section") as Section;
  const section = sections.includes(selected) ? selected : "basic";
  const identity = useCurrentIdentity();
  const allowed = canManageWorkspaceSettings(identity.data, workspaceId);
  const workspace = useQuery({ queryKey: ["workspace-settings", workspaceId], queryFn: () => getWorkspaceSettings(workspaceId), enabled: allowed, retry: false });
  const title = section === "roles" ? t("rbac.title.workspace") : t(`workspaceSettings.${section}`);
  const description = section === "credentials" ? undefined : section === "roles" ? t("rbac.description.workspace") : t(`workspaceSettings.${section}Description`);
  const header = { breadcrumb: (workspace.data ? formatWorkspaceName(t, workspace.data.name, workspace.data.public) : "") || t("workspaceSettings.title"), title, description };
  const state = identity.isLoading || allowed && workspace.isLoading ? <PageState kind="loading" title={t("common.loading")} /> : identity.isError ? <PageState kind="error" title={t("feedback.loadFailed.title")} action={<Button variant="outline" onClick={() => void identity.refetch()}>{t("common.retry")}</Button>} /> : !allowed ? <PageState kind="error" title={t("workspaceSettings.denied")} /> : !workspace.data ? <PageState kind="error" title={t("workspaceSettings.saveFailed")} action={<Button variant="outline" onClick={() => void workspace.refetch()}>{t("common.retry")}</Button>} /> : null;
  return <PageFrame data-slot="workspace-settings-page"><PageColumn variant="settings" className="gap-5">
    <PageHeader {...header} actions={allowed && section === "members" ? <ActionGuard mode="hide" scope="workspace" workspaceId={workspaceId} permission="workspace.members:manage"><WorkspaceMemberInvitation workspaceId={workspaceId} /></ActionGuard> : undefined} />
    {state ?? <WorkspaceSettingsContent key={`${workspaceId}:${section}`} section={section} workspace={workspace.data!} currentUserId={identity.data!.userId} />}
  </PageColumn></PageFrame>;
}

function WorkspaceSettingsContent({ section, workspace, currentUserId }: { section: Section; workspace: WorkspaceMetadata; currentUserId: string }) {
  if (section === "members") return <WorkspaceMembersSettingsPage scope="workspace" workspaceId={workspace.id} currentUserId={currentUserId} />;
  if (section === "roles") {
    const panel = activeEdition().renderWorkspaceRolesSettings({ workspaceId: workspace.id });
    if (!panel) return <DeniedRolesFallback />;
    return <RequirePermission embedded scope="workspace" workspaceId={workspace.id} anyOf={["workspace.roles:read", "workspace.roles:manage"]}>{panel}</RequirePermission>;
  }
  if (section === "models") return <WorkspaceModelSettings workspaceId={workspace.id} />;
  if (section === "credentials") return <WorkspaceCredentialSettings workspaceId={workspace.id} />;
  if (section === "policy") return <WorkspaceWorkPolicy workspaceId={workspace.id} />;
  return <PageSection><div className="max-w-2xl"><WorkspaceBasicSettingsForm workspace={workspace} /></div></PageSection>;
}

function DeniedRolesFallback() {
  const { t } = useI18n();
  return <PageState kind="empty" title={t("rbac.denied.title")} />;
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
