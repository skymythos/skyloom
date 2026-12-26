import { DropdownMenuItem } from "../components/ui/dropdown-menu";
import { employeeMarketPath } from "../lib/employee-market-location";
import { employeeListKeys, useListReturn } from "../lib/list-navigation";
import { AgentAvatar } from "../components/agent-avatar";
import { colleagueQueryKey, type Employee } from "../store/colleague-store";
import { EmployeeDefinitionAvatar } from "./employee-definition-avatar";
import type { Translator } from "../lib/i18n";
import { useI18n } from "../components/use-i18n";
import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { PageBackLink, PageField, MyAiPageFrame as PageFrame, PageHeader, PageSection, PageState } from "../components/product/page";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { getMarketplaceAsset, HTTPClientError } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import type { MarketplaceAsset } from "../lib/types";
import { managedAgentAssetContent } from "./fusion-managed-role";
import { AgentAssetManagement } from "./agent-asset-management";
import { AgentInlineEditor } from "./agent-inline-editor";
import { HireEmployeeDialog } from "../components/employee/hire-employee-dialog";
import { colleagueApi } from "../lib/colleague-api";
import { activeEdition } from "../edition";
import { canMaintainAgentAsset } from "./agent-asset-permissions";
import { EmployeeCultivationFallback, EmployeeTrialPanel, EmployeeWorkspace, type EmployeeEditorTab } from "./my-ai/employee-workspace";
import { EmployeeTeachEditor, teachCapabilities } from "../components/employee/employee-teach-editor";
import { EmployeeMcpEditor } from "../components/employee/employee-mcp-editor";
import { EmployeeCultivation } from "../components/employee/employee-cultivation";

const legacyTabs: Record<string, EmployeeEditorTab> = {
  role: "teach", origin: "teach", usage: "teach", memory: "teach", records: "teach",
  capabilities: "mcp", configuration: "teach", execution: "mcp",
  work: "teach", abilities: "teach", cultivation: "training",
};

export function MarketplaceAgentDetailPage() {
  const { t } = useI18n();
  const { workspaceId = "", assetId = "" } = useParams();
  const assetQuery = useQuery({ queryKey: ["marketplace-asset", assetId], queryFn: () => getMarketplaceAsset(assetId), enabled: assetId !== "skybot", retry: false });
  const [params] = useSearchParams();
  const employeeId = params.get("employee");
  const listPath = `/w/${encodeURIComponent(workspaceId)}/my-ai`;
  const listReturn = useListReturn(listPath, ["section", ...employeeListKeys], employeeMarketPath(workspaceId, params).split("?")[1]);
  const backToAgentHub = employeeId ? `/w/${encodeURIComponent(workspaceId)}/my-ai?section=employees&employee=${encodeURIComponent(employeeId)}` : listReturn.href;
  if (assetId === "skybot") return <BuiltinEmployeeDefinition workspaceId={workspaceId} employeeId={employeeId ?? undefined} />;
  if (assetQuery.isLoading) return <AgentDetailState backTo={backToAgentHub} kind="loading" message={t("agent.marketplaceAgentDetailPage.loadingFusionAgent")} />;
  if (assetQuery.isError) return <AgentDetailState backTo={backToAgentHub} message={assetQuery.error instanceof HTTPClientError && assetQuery.error.status === 404 ? t("agent.marketplaceAgentDetailPage.thisAgentWasNotFoundItMayHaveBeen") : t("agent.marketplaceAgentDetailPage.agentHubIsUnavailableTryAgainLater")} />;
  if (!assetQuery.data || assetQuery.data.kind !== "agent" || !managedAgentAssetContent(assetQuery.data)) return <AgentDetailState backTo={backToAgentHub} message={t("agent.marketplaceAgentDetailPage.thisAgentWasNotFoundItMayHaveBeen")} />;
  return <AgentDetail key={assetId} asset={assetQuery.data} backTo={backToAgentHub} workspaceId={workspaceId} />;
}

function AgentDetail({ asset, backTo, workspaceId }: { asset: MarketplaceAsset; backTo: string; workspaceId: string }) {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const location = useLocation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [hiring, setHiring] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const restoreEditFocus = useRef(false);
  const identity = useCurrentIdentity();
  const viewerId = identity.isError ? undefined : identity.data?.userId || undefined;
  const canMaintain = canMaintainAgentAsset(identity.isError ? undefined : identity.data, asset);
  const managed = managedAgentAssetContent(asset)!;
  const roleName = managed.displayName || asset.displayName || managed.name || asset.name;
  const latestRelease = useMemo(() => asset.releases.find(item => item.version === asset.latestVersion) ?? asset.releases[0], [asset]);
  const editing = searchParams.get("edit") === "1" && Boolean(canMaintain && managed);
  const closeEdit = () => setEditOpen(false);
  function setEditOpen(open: boolean) {
    const next = new URLSearchParams();
    if (open) next.set("edit", "1");
    for (const [key, value] of searchParams) {
      if (key === "edit" || (open && key === "version")) continue;
      next.set(key, value);
    }
    if (!open) restoreEditFocus.current = true;
    setSearchParams(next, { replace: true, state: location.state });
  }
  useEffect(() => {
    if (!editing && restoreEditFocus.current) {
      restoreEditFocus.current = false;
      rootRef.current?.querySelector<HTMLElement>('[data-action="edit-agent"]')?.focus();
    }
  }, [editing]);
  const contextEmployeeId = searchParams.get("employee");
  const contextEmployee = useQuery({
    queryKey: colleagueQueryKey({ ownerId: viewerId ?? "", workspaceId }, "definition-context", contextEmployeeId),
    queryFn: ({ signal }) => colleagueApi.get!({ ownerId: viewerId!, workspaceId, employeeId: contextEmployeeId! }, signal),
    enabled: Boolean(viewerId && contextEmployeeId && colleagueApi.get), retry: false,
  });
  const ownEmployees = useQuery({
    queryKey: colleagueQueryKey({ ownerId: viewerId ?? "", workspaceId }, "template-employees", asset.id),
    queryFn: ({ signal }) => listAllEmployees({ ownerId: viewerId!, workspaceId }, signal),
    enabled: Boolean(viewerId && colleagueApi.list), retry: false,
  });
  const boundEmployee = contextEmployee.data?.templateId === asset.id || contextEmployee.data?.shareAssetId === asset.id ? contextEmployee.data : undefined;
  const associatedEmployees = ownEmployees.data?.filter(item => (item.templateId === asset.id || item.shareAssetId === asset.id) && item.lifecycle === "active");
  const discoveredEmployee = associatedEmployees?.find(item => item.canTrain === true);
  const localEmployee = boundEmployee ?? discoveredEmployee;
  const requestedTab = searchParams.get("tab");
  const activeTab: EmployeeEditorTab = ["teach", "mcp", "training", "trial"].includes(requestedTab ?? "")
    ? (requestedTab as EmployeeEditorTab)
    : legacyTabs[requestedTab ?? ""] ?? "teach";
  const selectTab = (next: EmployeeEditorTab) => {
    const params = new URLSearchParams(searchParams);
    params.set("tab", next);
    setSearchParams(params, { replace: true, state: location.state });
  };
  const viewWork = () => {
    if (!localEmployee) return;
    navigate(`/w/${encodeURIComponent(workspaceId)}/my-ai?section=employees&employee=${encodeURIComponent(localEmployee.id)}&panel=work`);
  };
  const edition = activeEdition();
  if (edition.capabilities.employeeAutonomousTraining && canMaintain && viewerId === asset.authorUserId && searchParams.get("manage") === "train") {
    const training = edition.renderEmployeeAssetTraining({ assetId: asset.id, scope: { ownerId: viewerId, workspaceId } });
    if (training) return training;
  }
  const contextFailed = Boolean(contextEmployeeId && (identity.isError || contextEmployee.isError));
  const contextMismatch = Boolean(contextEmployee.data && contextEmployee.data.templateId !== asset.id && contextEmployee.data.shareAssetId !== asset.id);
  const phase = localEmployee?.configuration
    ? { responsibility: localEmployee.configuration.responsibility, instructions: localEmployee.configuration.instructions, capabilities: teachCapabilities(localEmployee.configuration.capabilities), defaultModel: localEmployee.configuration.defaultModel }
    : { responsibility: managed.description, instructions: managed.instructions, capabilities: managed.capabilityRefs, defaultModel: managed.defaultModel };
  const teach = <EmployeeTeachEditor value={{ name: roleName, responsibility: phase.responsibility, instructions: phase.instructions, capabilities: phase.capabilities, model: phase.defaultModel }} onChange={() => undefined} workspaceId={workspaceId} showIdentity={false} readOnly skillsReadOnly />;
  const mcp = <EmployeeMcpEditor capabilities={phase.capabilities} onChange={() => undefined} workspaceId={workspaceId} readOnly />;
  const training = localEmployee
    ? localEmployee.canTrain
      ? <EmployeeCultivation employee={localEmployee} scope={{ ownerId: viewerId!, workspaceId }} api={colleagueApi} onApplied={() => void queryClient.invalidateQueries({ queryKey: ["marketplace-asset", asset.id] })} />
      : <EmployeeCultivationFallback canTrain={false} hasEmployee onStartTraining={undefined} />
    : <EmployeeCultivationFallback canTrain={false} hasEmployee={false} onHire={viewerId && latestRelease && !contextEmployeeId ? () => setHiring(true) : undefined} />;
  const trial = <EmployeeTrialPanel hasEmployee={Boolean(localEmployee)} onOpenWork={localEmployee ? viewWork : undefined} />;
  return (
    <PageFrame ref={rootRef} className="overflow-auto" data-slot="role-detail-layout">
      <PageHeader
        back={{ label: t("employee.catalog.back"), to: backTo }}
        title={<><EmployeeDefinitionAvatar assetId={asset.id} preset={managed.avatarPreset} employee={boundEmployee ?? associatedEmployees?.[0]} /><span className="min-w-0 break-words">{roleName}</span></>}
        description={managed.description || t("agent.marketplaceAgentDetailPage.thisRoleHasNoDescription")}
        meta={<><span>{t("agent.marketplaceAgentDetailPage.fusionManagedRole")}</span><span>{`${t("resourceLifecycle.visibility")} · ${scopeLabel(t, asset)}`}</span>{asset.authorDisplayName && <span>{t("catalog.sentences.marketplace_agent_detail_page.maintainer46", { value0: asset.authorDisplayName })}</span>}</>}
        actions={<>
          {localEmployee && <Button asChild variant="outline" size="sm"><Link to={`/w/${encodeURIComponent(workspaceId)}/my-ai?section=employees&employee=${encodeURIComponent(localEmployee.id)}`}>{t("employee.catalog.viewEmployee")}</Link></Button>}
          {!localEmployee && latestRelease && !contextEmployeeId && <Button variant="outline" size="sm" disabled={!viewerId} onClick={() => setHiring(true)}>{t("agent.marketplaceAgentDetailPage.hireEmployee")}</Button>}
          {canMaintain && <AgentAssetManagement key={asset.id} asset={asset} identity={viewerId ? identity.data : undefined} workspaceId={workspaceId} compact detail onSaved={() => {}} onEdit={() => setEditOpen(true)} editLabel={t("employee.platform.header.basicInfo")} menuActions={edition.capabilities.employeeAutonomousTraining && viewerId === asset.authorUserId ? <DropdownMenuItem onSelect={() => { const next = new URLSearchParams(searchParams); next.set("manage", "train"); setSearchParams(next, { state: location.state }); }}>{t("employee.catalog.training")}</DropdownMenuItem> : undefined} />}
        </>}
      />
      {!localEmployee && !contextEmployeeId && viewerId && viewerId !== asset.authorUserId && <p className="mb-4 text-xs leading-6 text-muted-foreground">{t("employee.catalog.copyUnavailable")}</p>}
      {contextFailed && <p role="alert" className="mb-4 text-xs text-destructive">{t(identity.isError || contextEmployee.isError ? "employee.catalog.employeeContextUnavailable" : "employee.catalog.employeeContextMismatch")}</p>}
      {contextMismatch && !contextFailed && <p role="alert" className="mb-4 text-xs text-destructive">{t("employee.catalog.employeeContextMismatch")}</p>}
      <EmployeeWorkspace
        tab={activeTab}
        onTab={selectTab}
        teach={teach}
        mcp={mcp}
        training={training}
        trial={trial}
      />
      {editing && <Dialog open title={t("resourceLifecycle.editAgent")} className="w-[min(64rem,calc(100vw-2rem))]" onClose={closeEdit}>
        <AgentInlineEditor key={`${asset.id}:${asset.revision}`} asset={asset} workspaceId={workspaceId} onCancel={closeEdit} onSaved={closeEdit} />
      </Dialog>}
      {hiring && viewerId && latestRelease && <HireEmployeeDialog key={`${viewerId}:${asset.id}:${latestRelease.id}`} scope={{ ownerId: viewerId, workspaceId }} api={colleagueApi} role={{ assetId: asset.id, displayName: roleName }} onClose={() => setHiring(false)} onHired={result => { setHiring(false); navigate(`/w/${encodeURIComponent(workspaceId)}/my-ai?section=employees&employee=${encodeURIComponent(result.employee.id)}`); }} />}
    </PageFrame>
  );
}

async function listAllEmployees(scope: { ownerId: string; workspaceId: string }, signal: AbortSignal): Promise<Employee[]> {
  const items: Employee[] = [];
  for (let page = 1; ; page++) {
    const result = await colleagueApi.list({ ...scope, kind: "professional", page, size: 100 }, signal);
    items.push(...result.items);
    if (items.length >= result.total || !result.items.length) return items;
  }
}

function AgentDetailState({ backTo, message, kind = "error" }: { backTo: string; message: string; kind?: "loading" | "error" }) {
  const { t } = useI18n();
  return <PageFrame className="overflow-auto"><PageBackLink to={backTo}>{t("employee.catalog.back")}</PageBackLink><PageState kind={kind} title={message} /></PageFrame>;
}

function scopeLabel(t: Translator, asset: MarketplaceAsset) {
  return t(asset.scope === "public" ? "catalog.labels.public" : "catalog.labels.workspace");
}

/** 内置定义仍在同一个详情入口读取 Employee API；不构造虚假的 MarketplaceAsset。 */
function BuiltinEmployeeDefinition({ workspaceId, employeeId }: { workspaceId: string; employeeId?: string }) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const scope = { ownerId: identity.data?.userId ?? "", workspaceId };
  const roots = useQuery({ queryKey: colleagueQueryKey(scope, "builtin-definition-root"), queryFn: ({ signal }) => colleagueApi.list({ ...scope, kind: "root", page: 1, size: 100 }, signal), enabled: Boolean(scope.ownerId), retry: false });
  const root = roots.data?.items.find(item => item.kind === "root" && (!employeeId || item.id === employeeId));
  const definition = useQuery({ queryKey: colleagueQueryKey(scope, "definition", root?.id, root?.revision), queryFn: ({ signal }) => colleagueApi.definition!({ ...scope, employeeId: root!.id }, signal), enabled: Boolean(root && colleagueApi.definition), retry: false });
  const backTo = `/w/${encodeURIComponent(workspaceId)}/my-ai?section=skybot`;
  if (identity.isError || identity.isSuccess && !scope.ownerId || roots.isError || definition.isError || roots.isSuccess && (!root || !colleagueApi.definition)) return <AgentDetailState backTo={backTo} message={t("employee.workbench.unavailable")} />;
  if (!definition.data) return <AgentDetailState backTo={backTo} kind="loading" message={t("employee.catalog.loading")} />;
  const role = definition.data.configuration;
  return <PageFrame>
    <PageHeader back={{ to: backTo, label: t("employee.catalog.back") }} title={<><AgentAvatar size={32} />{t("product.skybot")}<Badge tone="inverse">{t("employee.platform.masterAgent")}</Badge></>} description={role.responsibility} />
    <PageSection variant="plain" title={t("employee.workbench.definition")}>
      <p className="mb-4 text-xs leading-6 text-muted-foreground">{t("employee.catalog.builtinInstructionsHint")}</p>
      <PageField variant="plain" label={t("employee.catalog.builtinInstructions")} alignTop><p className="whitespace-pre-wrap break-words text-sm">{role.instructions}</p></PageField>
      <PageField variant="plain" label={t("employee.workbench.dependencies")} alignTop>{role.capabilities.length ? <ul className="space-y-2">{role.capabilities.map(item => <li key={`${item.kind}:${item.name}:${item.version}`} className="break-words text-sm">{item.kind} · {item.name} · {item.version}</li>)}</ul> : t("employee.workbench.noDependencies")}</PageField>
    </PageSection>
  </PageFrame>;
}
