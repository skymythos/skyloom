import { knowledgeSyncReturn } from "../lib/knowledge-sync-navigation";
import { knowledgeSyncKeys } from "../lib/knowledge-sync-api";
import { useClientDraftScope } from "../lib/client-draft-scope";
import { skybotImportReturn } from "../lib/skybot-import-draft";
import { personalModelConnectorId } from "../lib/skybot-personal-models";
import { RefreshCw } from "lucide-react";
import { useEffect, useRef } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { PageFrame, PageHeader, PageState } from "../components/product/page";
import { Tabs, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { Button } from "../components/ui/button";
import { useCurrentIdentity } from "../lib/auth-api";
import { formatIdentityWorkspaceName } from "../lib/workspace-name";
import type { AuthIdentity } from "../lib/types";
import { ConnectorDraftProvider } from "./connector-drafts";
import { useConnectorCatalog } from "./connector-catalog";
import { ConnectorOAuthProvider, ConnectorOAuthReturn } from "./connector-oauth";
import { useConnectorLabels } from "./connector-presentation";
import { ConnectorBrowser, type ConnectorStatusFilter } from "./connector-browser";
import { ConnectorListDialog } from "./connector-list-dialog";
import type { ConnectorEntry } from "./connector-types";
import { ConnectorWorkspaceShared } from "../components/connectors/connector-workspace-shared";
import { MaaSAccountSection } from "./maas-integration-section";

export function ConnectorsPage() {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const [params] = useSearchParams();
  const identity = useCurrentIdentity();
  if (params.get("authorizationReturn") === "1") return <ConnectorOAuthReturn />;
  if (!identity.data) return <PageFrame><PageHeader title={t("connectors.title")} /><PageState kind={identity.isError ? "error" : "loading"} title={identity.isError ? t("connectors.partialError") : t("common.loading")} action={identity.isError && <Button variant="outline" onClick={() => void identity.refetch()}>{t("common.retry")}</Button>} /></PageFrame>;
  const scope = JSON.stringify([identity.data.userId, workspaceId]);
  return <ConnectorDraftProvider key={scope} scope={scope}><ConnectorOAuthProvider><ConnectorWorkspace identity={identity.data} workspaceId={workspaceId} /></ConnectorOAuthProvider></ConnectorDraftProvider>;
}

function ConnectorWorkspace({ identity, workspaceId }: { identity: AuthIdentity; workspaceId: string }) {
  const { t } = useI18n(); const labels = useConnectorLabels(); const queryClient = useQueryClient();
  const navigation = useConnectorNavigation();
  const [syncParams] = useSearchParams();
  const returnContext = knowledgeSyncReturn(workspaceId, identity.userId, syncParams);
  const navigate = useNavigate();
  const scope = useClientDraftScope(workspaceId);
  const importReturn = skybotImportReturn(scope, identity.userId, workspaceId, syncParams);
  const rawReturnTo = syncParams.get("returnTo") ?? "";
  const employeePrefix = `/w/${encodeURIComponent(workspaceId)}/my-ai`;
  const managedPrefix = `/w/${encodeURIComponent(workspaceId)}/agents/managed`;
  const safeLocalReturn = !rawReturnTo.startsWith("//") && !rawReturnTo.includes("://");
  const employeeReturn = safeLocalReturn && rawReturnTo.startsWith(employeePrefix) ? rawReturnTo : undefined;
  const managedReturn = safeLocalReturn && rawReturnTo.startsWith(managedPrefix) ? rawReturnTo : undefined;
  const activeScope = syncParams.get("scope") === "shared" ? "shared" : "personal";
  const setActiveScope = (value: string) => {
    const next = new URLSearchParams(syncParams);
    if (value === "shared") next.set("scope", "shared");
    else next.delete("scope");
    for (const k of ["connector", "version", "environment", "view"]) next.delete(k);
    navigate({ search: next.toString() ? `?${next}` : "" }, { replace: true });
  };
  const valid = scope.capture();
  const authorizationUpdated = () => {
    if (!returnContext || !valid() || scope.userId !== identity.userId) return;
    void queryClient.invalidateQueries({ queryKey: knowledgeSyncKeys.all });
    navigate(returnContext.to);
  };
  const fallbackFocusRef = useRef<HTMLDivElement>(null);
  const catalog = useConnectorCatalog(identity, workspaceId, navigation.requested);
  const needle = navigation.query.trim().toLocaleLowerCase();
  const entries = catalog.entries.filter(entry => (navigation.type === "all" || (navigation.type === "mcp" ? entry.kind === "mcp" || entry.kind === "registry" : entry.kind === navigation.type)) && `${entry.name} ${entry.description} ${labels.kind(entry)} ${labels.method(entry)}`.toLocaleLowerCase().includes(needle));
  const selected = useSelectedConnector(catalog.entries, navigation.requested);
  const hasAnyMCP = catalog.entries.some(entry => entry.kind === "mcp" || entry.kind === "registry");
  const unavailable = Boolean(navigation.requested && !selected && !catalog.loading);
  const workspaceName = formatIdentityWorkspaceName(t, identity, workspaceId) ?? workspaceId;
  const refresh = () => { void catalog.retry(); void queryClient.invalidateQueries({ queryKey: ["mcp-oauth-status"] }); void queryClient.invalidateQueries({ queryKey: ["connector-mcp-values"] }); };
  const select = (id: string) => { const entry = catalog.entries.find(item => item.id === id); if (entry) navigation.choose(entry); };
  return <PageFrame data-slot="connectors-page">
    <PageHeader back={returnContext ? { label: t("knowledgeSync.returnConfigure"), to: returnContext.to } : importReturn ? { label: t("skybot.import.returnResult"), to: importReturn } : employeeReturn ? { label: t("connectors.returnEmployee"), to: employeeReturn } : managedReturn ? { label: t("connectors.returnManaged"), to: managedReturn } : undefined} title={t("connectors.title")} description={t("connectors.description")} actions={<><Button variant="ghost" size="icon" aria-label={t("connectors.refresh")} onClick={refresh}><RefreshCw className="size-4" /></Button><Button asChild variant="outline"><Link to={`/w/${workspaceId}/marketplace?type=mcp`}>{t("connectors.marketplace")}</Link></Button></>} />
    <Tabs value={activeScope} onValueChange={setActiveScope} className="mb-4">
      <TabsList variant="underline" className="w-full justify-start" aria-label={t("connectors.title")}>
        <TabsTrigger variant="underline" value="personal">{t("connectors.tab.personal")}</TabsTrigger>
        <TabsTrigger variant="underline" value="shared">{t("connectors.tab.shared")}</TabsTrigger>
      </TabsList>
    </Tabs>
    {activeScope === "shared" ? (
      <ConnectorWorkspaceShared workspaceId={workspaceId} identity={identity} />
    ) : (
      <>
        <MaaSAccountSection userId={identity.userId} compact />
        {!catalog.loading && !hasAnyMCP && <p role="status" className="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-surface-subtle px-3 py-2 text-xs text-muted-foreground"><span>{t("skybot.capabilities.connectorsFilteredHint")}</span><Link className="font-medium text-console-action underline" to={`/w/${encodeURIComponent(workspaceId)}/marketplace?type=mcp`}>{t("connectors.marketplace")}</Link></p>}
        {(catalog.error || catalog.entries.some(entry => entry.status === "unknown")) && <p role="alert" className="mb-3 flex items-center justify-between gap-2 text-xs text-warning">{t("connectors.partialError")}<Button variant="ghost" size="sm" onClick={refresh}>{t("common.retry")}</Button></p>}
        <ConnectorBrowser entries={entries} query={navigation.query} onQuery={value => navigation.filter("q", value)} type={navigation.type} onType={value => navigation.filter("type", value)} status={navigation.status} onStatus={value => navigation.filter("status", value)} fallbackFocusRef={fallbackFocusRef} loading={catalog.loading} onClear={navigation.clear} onSelect={select} />
        {unavailable && <PageState kind="error" title={t("connectors.unavailable")} description={t("connectors.unavailableHelp")} action={<Button variant="outline" onClick={navigation.close}>{t("connectors.backToCatalog")}</Button>} />}
        {selected && <ConnectorListDialog key={selected.id} entry={selected} workspaceId={workspaceId} userId={identity.userId} identity={identity} workspaceName={workspaceName} organizationId={catalog.organizationId} importReturn={importReturn} onAuthorizationUpdated={returnContext && selected.id === returnContext.connectorId.replace(/^git-/, "git:").replace(/^enterprise-/, "enterprise:") ? authorizationUpdated : undefined} onClose={navigation.close} fallbackFocusRef={fallbackFocusRef} />}
      </>
    )}
  </PageFrame>;
}

/** 目录刷新失效时保留已打开的目标与输入，只降为 unknown 禁止继续写入。 */
function useSelectedConnector(entries: ConnectorEntry[], requested: string) {
  const snapshot = useRef<{ requested: string; entry: ConnectorEntry } | undefined>(undefined);
  // 旧类型别名只解析一次；刷新目录不能把正在编辑的服务换成另一项。
  const pinnedId = snapshot.current?.requested === requested ? snapshot.current.entry.id : undefined;
  const current = entries.find(entry => pinnedId ? entry.id === pinnedId : entry.id === requested || entry.id === `mcp:${requested}` || entry.id === `registry:${requested}` || requested === "git" && entry.kind === "git" || requested === "model" && entry.kind === "model" && entry.id !== personalModelConnectorId);
  useEffect(() => {
    if (current) snapshot.current = { requested, entry: current };
    else if (snapshot.current?.requested !== requested) snapshot.current = undefined;
  }, [current, requested]);
  if (current) return current;
  return requested && snapshot.current?.requested === requested ? { ...snapshot.current.entry, status: "unknown" as const } : undefined;
}

/** URL 只保留资源与筛选，表单值始终由内存草稿拥有。 */
function useConnectorNavigation() {
  const [params, setParams] = useSearchParams();
  const requested = params.get("connector") ?? "";
  const choose = (entry: ConnectorEntry) => {
    const next = new URLSearchParams(params); next.delete("view"); next.set("connector", entry.id); next.delete("version"); next.delete("environment");
    setParams(next);
  };
  const close = () => { const next = new URLSearchParams(params); for (const key of ["connector", "version", "environment", "view"]) next.delete(key); setParams(next); };
  const filter = (key: string, value: string) => { const next = new URLSearchParams(params); if (value && value !== "all") next.set(key, value); else next.delete(key); setParams(next, { replace: true }); };
  const clear = () => { const next = new URLSearchParams(params); for (const key of ["q", "type", "status"]) next.delete(key); setParams(next, { replace: true }); };
  const status = params.get("status");
  return { requested, choose, close, filter, clear, query: params.get("q") ?? "", type: params.get("type") ?? "all", status: (status === "usable" || status === "setup" || status === "unconfirmed" ? status : "all") as ConnectorStatusFilter };
}
