import { AgentAvatar } from "../../components/agent-avatar";
import { Badge } from "../../components/ui/badge";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, FileDown } from "lucide-react";
import { lazy, Suspense, useEffect, useRef, useState, type ReactNode } from "react";
import { Link, Navigate, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { useI18n } from "../../components/use-i18n";
import { MyAiPageFrame as PageFrame, PageHeader, PageState } from "../../components/product/page";
import { colleagueQueryKey, type ColleagueApi, type ColleagueScope, type Employee } from "../../store/colleague-store";
import { EmployeeDetail } from "./employee-detail";
import { Button } from "../../components/ui/button";
import { QueryError } from "./query-error";
import { SkyBotScopeGuide } from "./skybot-scope-guide";
import { PersonalSandboxBanner, usePersonalSandboxBanner } from "./personal-sandbox-banner";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "../../components/ui/alert";
import { SkybotInstalledCapabilitiesPanel } from "../../components/skybot-installed-capabilities-panel";
import { readBrowserStorage, writeBrowserStorage } from "../../lib/browser-storage";

const GlobalAgentsPage = lazy(() => import("./global-agents-page").then(module => ({ default: module.GlobalAgentsPage })));
const SkyBotImportPage = lazy(() => import("./skybot-import-page").then(module => ({ default: module.SkyBotImportPage })));
const overviewTabs = ["overview", "about", "memory", "records", "recalls", "import", "capabilities"] as const;

function validOverviewTab(value: string | null): value is typeof overviewTabs[number] {
  return overviewTabs.some(tab => tab === value);
}

export function SkyBotSettingsPage() {
  const { workspaceId = "" } = useParams();
  const [params] = useSearchParams();
  const next = new URLSearchParams(params);
  next.set("section", "skybot");
  const fallback = params.get("section") === "memory" || params.has("memoryId") || params.has("memorySource") || params.has("memoryScope") ? "memory" : "overview";
  const requested = params.get("tab");
  const explicitTab = validOverviewTab(requested) ? requested : undefined;
  next.set("tab", params.get("section") === "about-me" ? "about" : explicitTab ?? fallback);
  return <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/my-ai?${next}`} />;
}

export function SkyBotSettings({ ownerId, workspaceId, api, experiencePanel, recallPanel, onStartCollaboration }: ColleagueScope & { api: ColleagueApi; experiencePanel?: ReactNode; recallPanel?: ReactNode; onStartCollaboration?: (employee: Employee) => void }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [params, setParams] = useSearchParams();
  const guideKey = `skybot-import-guide:${ownerId}`;
  const [dismissedOwner, setDismissedOwner] = useState("");
  const showGuide = Boolean(ownerId) && dismissedOwner !== ownerId && readBrowserStorage("localStorage", guideKey) !== "done";
  function dismissGuide() { writeBrowserStorage("localStorage", guideKey, "done"); setDismissedOwner(ownerId); }
  const fallback = params.has("memoryId") || params.has("memorySource") || params.has("memoryScope") ? "memory" : "overview";
  const requested = params.get("tab");
  const tab = validOverviewTab(requested) ? requested : fallback;
  const pendingTab = useRef<string | null>(null);
  useEffect(() => { pendingTab.current = null; }, [params]);
  const scope = { ownerId, workspaceId };
  const directory = useQuery({
    queryKey: colleagueQueryKey(scope, "skybot-root"),
    enabled: tab !== "about" && tab !== "import",
    queryFn: ({ signal }) => api.list({ ...scope, kind: "root", page: 1, size: 1 }, signal),
    retry: false,
    gcTime: 0,
  });
  const root = directory.data?.items.find(employee => employee.kind === "root");
  const [reportedUnavailable, setReportedUnavailable] = useState(false);
  const sandbox = usePersonalSandboxBanner({
    ownerId,
    workspaceId,
    employee: root,
    reportedUnavailable,
    onReady: () => setReportedUnavailable(false),
  });
  const memorySource = params.has("memoryId")
    ? "personal"
    : params.get("memorySource") === "experience"
      ? "experience"
      : params.get("memorySource") === "project" || params.get("memoryScope") === "project"
        ? "project"
        : "personal";
  const recallView = params.get("recallView") === "personal" ? "personal" : "workspace";
  const showsSessionDependentContent =
    tab === "overview" ||
    tab === "records" ||
    (tab === "memory" && memorySource === "experience") ||
    (tab === "recalls" && recallView !== "personal");
  function openTab(value: string) {
    const next = new URLSearchParams(params);
    next.set("section", "skybot");
    next.set("tab", value);
    setParams(next);
  }
  const fromAccount = params.get("from") === "account";
  const loading = <PageFrame variant="workbench"><PageState kind="loading" title={t("common.loading")} /></PageFrame>;
  if (tab === "about") return <Suspense fallback={loading}><GlobalAgentsPage ownerId={ownerId} workspaceId={workspaceId} fromAccount={fromAccount} onBack={() => openTab("overview")} onImport={() => openTab("import")} onOpenProjectsChat={() => navigate(`/w/${encodeURIComponent(workspaceId)}/chat?mode=agent`)} /></Suspense>;
  if (tab === "import") return <Suspense fallback={loading}><SkyBotImportPage ownerId={ownerId} workspaceId={workspaceId} fromAccount={fromAccount} onBack={() => openTab("about")} /></Suspense>;
  return <PageFrame className="min-h-full space-y-5">
    <PageHeader
      breadcrumb={fromAccount ? <Button variant="link" size="inline" asChild><Link to="/account/profile"><ArrowLeft className="size-3.5" aria-hidden="true" />{t("shell.navigation.backToPersonalSettings")}</Link></Button> : undefined}
      title={<span className="inline-flex items-center gap-2"><AgentAvatar size={32} /><span>{t("product.skybot")}</span><Badge tone="inverse">{t("employee.platform.masterAgent")}</Badge></span>} description={t("product.employees.skybotDescription")} actions={<div className="flex flex-wrap items-center gap-2">
      <SkyBotScopeGuide />
      {root && onStartCollaboration && <Button size="sm" onClick={() => onStartCollaboration(root)}>{t("employee.employeeComponents.startCollaborating")}</Button>}
    </div>} />
    {tab === "overview" && showGuide && <Alert role="region" aria-label={t("skybot.import.guideTitle")} className="max-w-4xl">
      <FileDown aria-hidden="true" />
      <AlertTitle>{t("skybot.import.guideTitle")} <Badge tone="muted">{t("skybot.import.optional")}</Badge></AlertTitle>
      <AlertDescription className="text-xs">{t("skybot.import.guideDescription")}</AlertDescription>
      <AlertAction><Button size="sm" onClick={() => { dismissGuide(); openTab("import"); }}>{t("skybot.import.start")}</Button>
        <Button size="sm" variant="outline" onClick={dismissGuide}>{t("skybot.import.skip")}</Button></AlertAction>
    </Alert>}
    {tab === "capabilities" && (
      <div className="space-y-4">
        <Button variant="link" size="inline" onClick={() => openTab("overview")}>
          {t("employee.overview.back")}
        </Button>
        <SkybotInstalledCapabilitiesPanel workspaceId={workspaceId} />
      </div>
    )}
    {tab !== "capabilities" && directory.isPending && <PageState kind="loading" title={t("chat.myAiPage.loadingEmployees")} />}
    {tab !== "capabilities" && directory.isError && <QueryError error={directory.error} retry={() => void directory.refetch()} />}
    {tab !== "capabilities" && directory.isSuccess && !root && <PageState kind="error" title={t("skybot.settings.rootUnavailable")} />}
    {tab !== "capabilities" && root && showsSessionDependentContent && sandbox.showBanner && (
      <PersonalSandboxBanner
        workspaceId={workspaceId}
        state={sandbox.state}
        canStart={sandbox.canStart}
        starting={sandbox.starting}
        startError={sandbox.startError}
        onStart={sandbox.start}
      />
    )}
    {tab !== "capabilities" && root && <EmployeeDetail key={root.id} employee={{ ...root, name: t("product.skybot") }} scope={scope} api={api} experiencePanel={experiencePanel} recallPanel={recallPanel} sandboxOffline={sandbox.sandboxOffline} onSandboxUnavailable={() => setReportedUnavailable(true)} tab={tab} onTab={value => {
      // Radix 的鼠标与焦点事件可能在路由提交前请求同一页签，只保留一次导航。
      if (value === tab || pendingTab.current === value) return;
      pendingTab.current = value;
      const next = new URLSearchParams(params);
      next.set("section", "skybot");
      next.set("tab", value);
      if (value !== "memory") next.delete("memoryId");
      setParams(next);
    }} />}
  </PageFrame>;
}
