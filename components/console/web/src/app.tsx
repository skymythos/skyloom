import { lazyRoute, registerRoutePreloader, type PreloadableLazyComponent } from "./lib/route-loading";
import { type ComponentType, lazy, Suspense, useEffect } from "react";
import { matchPath, Navigate, Route, Routes, useLocation, useParams } from "react-router-dom";
import { ConsoleRouteBoundary } from "./components/console-error-boundary";
import { RequirePermission } from "./components/permission-guard";
import { activeEdition } from "./edition";

const OnboardingGate = lazyRoute(() => import("./components/onboarding-gate").then((module) => ({ default: module.OnboardingGate })));

import { ConsolePreferencesProvider } from "./components/console-preferences";
import { useI18n } from "./components/use-i18n";

import { useCurrentIdentity } from "./lib/auth-api";
import { SessionExpirationGuard } from "./lib/session-expiration";
import { TDesignProvider } from "./components/ui/tdesign-provider";
import { UserGuideProvider } from "./components/user-guide/user-guide-provider";

const LazyToaster = lazy(() => import("./components/ui/sonner").then((module) => ({ default: module.Toaster })));

const ProductShell = lazyRoute(() => import("./components/product-shell").then(module => ({ default: module.ProductShell })));
const ResourceScopeBoundary = lazyRoute(() => import("./pages/resource-scope-boundary").then((module) => ({ default: module.ResourceScopeBoundary })));
const AccountShell = lazyRoute(() => import("./components/account-shell").then(module => ({ default: module.AccountShell })));
const MarketplaceTemplateDetail = lazyRoute(() => import("./pages/marketplace-template-catalog").then((module) => ({ default: module.MarketplaceTemplateDetail })));
const MyAiRoute = lazyRoute(() => import("./pages/my-ai/my-ai-route").then((module) => ({ default: module.MyAiRoute })));
const LegacyAboutMeRedirect = lazyRoute(() => import("./pages/my-ai/my-ai-route").then((module) => ({ default: module.LegacyAboutMeRedirect })));
const SkyBotSettingsPage = lazyRoute(() => import("./pages/my-ai/skybot-settings-page").then((module) => ({ default: module.SkyBotSettingsPage })));
const SkyBotSchedulesPage = lazyRoute(() => import("./pages/skybot-schedules-page").then((module) => ({ default: module.SkyBotSchedulesPage })));
const MarketplaceMCPConnectionPage = lazyRoute(() => import("./pages/marketplace-mcp-detail-page").then((module) => ({ default: module.MarketplaceMCPConnectionPage })));
const ConnectorsPage = lazyRoute(() => import("./pages/connectors-page").then((module) => ({ default: module.ConnectorsPage })));
const FlowsPage = lazyRoute(() => import("./pages/flows-page").then((module) => ({ default: module.FlowsPage })));
const FlowDetailPage = lazyRoute(() => import("./pages/flows-page").then((module) => ({ default: module.FlowDetailPage })));
const MarketplacePage = lazyRoute(() => import("./pages/marketplace-page").then((module) => ({ default: module.MarketplacePage })));
const EmployeeDefinitionRedirect = lazyRoute(() => import("./pages/employee-definition-redirect").then(module => ({ default: module.EmployeeDefinitionRedirect })));
const AgentCreatePage = lazyRoute(() => import("./pages/agent-create-page").then((module) => ({ default: module.AgentCreatePage })));
const MarketplaceAgentDetailPage = lazyRoute(() => import("./pages/marketplace-agent-detail-page").then((module) => ({ default: module.MarketplaceAgentDetailPage })));
const MarketplaceMCPDetailPage = lazyRoute(() => import("./pages/marketplace-mcp-detail-page").then((module) => ({ default: module.MarketplaceMCPDetailPage })));
const MCPCreatePage = lazyRoute(() => import("./pages/mcp-create-page").then((module) => ({ default: module.MCPCreatePage })));
const MarketplaceSkillDetailPage = lazyRoute(() => import("./pages/marketplace-skill-detail-page").then((module) => ({ default: module.MarketplaceSkillDetailPage })));
const LoginPage = lazyRoute(() => import("./pages/login-page").then((module) => ({ default: module.LoginPage })));
const OnboardingPage = lazyRoute(() => import("./pages/onboarding-page").then(module => ({ default: module.OnboardingPage })));
const InvitationPage = lazyRoute(() => import("./pages/invitation-page").then((module) => ({ default: module.InvitationPage })));
const KnowledgeBasePage = lazyRoute(() => import("./pages/knowledge-page").then((module) => ({ default: module.KnowledgeBasePage })));
const KnowledgeDecisionsPage = lazyRoute(() => import("./pages/knowledge-page").then((module) => ({ default: module.KnowledgeDecisionsPage })));
const KnowledgeHomePage = lazyRoute(() => import("./pages/knowledge-page").then((module) => ({ default: module.KnowledgeHomePage })));
const KnowledgeRetrievalPage = lazyRoute(() => import("./pages/knowledge-retrieval-page").then((module) => ({ default: module.KnowledgeRetrievalPage })));
const KnowledgeProjectPage = lazyRoute(() => import("./pages/knowledge-page").then((module) => ({ default: module.KnowledgeProjectPage })));
const KnowledgeDocumentPage = lazyRoute(() => import("./pages/knowledge-document-page").then((module) => ({ default: module.KnowledgeDocumentPage })));
const WorkNodesPage = lazyRoute(() => import("./pages/worknodes-page").then((module) => ({ default: module.WorkNodesPage })));
const WorkNodesDetailPage = lazyRoute(() => import("./pages/worknodes-page").then((module) => ({ default: module.WorkNodesDetailPage })));
const TaskDetailPage = lazyRoute(() => import("./pages/task-detail-page").then((module) => ({ default: module.TaskDetailPage })));
const TaskListPage = lazyRoute(() => import("./pages/task-list-page").then((module) => ({ default: module.TaskListPage })));
const WorkspaceSettingsPage = lazyRoute(() => import("./pages/workspace-settings-page").then(module => ({ default: module.WorkspaceSettingsPage })));
const OpenApiKeysListPage = lazyRoute(() => import("./pages/openapi-keys/list-page").then(module => ({ default: module.OpenApiKeysListPage })));
const OpenApiKeyDetailPage = lazyRoute(() => import("./pages/openapi-keys/detail-page").then(module => ({ default: module.OpenApiKeyDetailPage })));
const OpenApiKeyFormPage = lazyRoute(() => import("./pages/openapi-keys/form-page").then(module => ({ default: module.OpenApiKeyFormPage })));
const SettingsPage = lazyRoute(() => import("./pages/settings-page").then((module) => ({ default: module.SettingsPage })));
const RuntimeInstancesPage = lazyRoute(() => import("./pages/runtime-instances-page").then((module) => ({ default: module.RuntimeInstancesPage })));
const RuntimeSandboxPage = lazyRoute(() => import("./pages/runtime-sandbox-page").then((module) => ({ default: module.RuntimeSandboxPage })));
const ObservabilityRunsPage = lazyRoute(() => import("./pages/observability-runs-page").then((module) => ({ default: module.ObservabilityRunsPage })));
const LegacyTaskObservabilityRedirect = lazyRoute(() => import("./pages/observability-runs-page").then((module) => ({ default: module.LegacyTaskObservabilityRedirect })));
const PersonalEnvironmentPage = lazyRoute(() => import("./pages/personal-environment-page").then(module=>({default:module.PersonalEnvironmentPage})));
const DevelopmentEnvironmentsPage = lazyRoute(() => import("./pages/development-environments-page").then((module) => ({ default: module.DevelopmentEnvironmentsPage })));
const WorkspaceChatPage = lazyRoute(() => import("./pages/workspace-chat-page").then((module) => ({ default: module.WorkspaceChatPage })));

const CoordinationInboxPage = lazyRoute(() => import("./pages/coordination-inbox-page").then(module => ({ default: module.CoordinationInboxPage })));
const AgentCoworkDashboardPage = lazyRoute(() => import("./pages/agent-cowork-dashboard-page").then((module) => ({ default: module.AgentCoworkDashboardPage })));
const FusionAgentsRoutes = lazyRoute(() => import("./pages/fusion-agents/routes").then((module) => ({ default: module.FusionAgentsRoutes })));
const AccountProfilePage = lazyRoute(() => import("./pages/account-profile-page").then(module => ({ default: module.AccountProfilePage })));
const AccountPreferencesPage = lazyRoute(() => import("./pages/account-preferences-page").then(module => ({ default: module.AccountPreferencesPage })));

export function App() {
  const edition = activeEdition();
  return (
    <ConsolePreferencesProvider><TDesignProvider><ConsoleDocumentMetadata /><SessionExpirationGuard /><UserGuideProvider><ConsoleRouteBoundary><Suspense fallback={<ConsoleRouteLoading />}><Routes>
      <Route path="/" element={<WorkspaceEntryRedirect />} />
      <Route path="/login" element={<LoginPage />} />
      <Route path="/o/:organizationSlug/login" element={<LoginPage />} />
      <Route path="/invite/:token" element={<InvitationPage />} />
      <Route path="/account" element={<AccountShell />}>
        <Route index element={<Navigate replace to="profile" />} />
        <Route path="profile" element={<AccountProfilePage />} />
        <Route path="preferences" element={<AccountPreferencesPage />} />
        <Route path="login-methods" element={<Navigate replace to="/account/profile#login-methods" />} />
        <Route path="ai-work-preferences" element={<LegacyAboutMeRedirect />} />
      </Route>
      <Route path="/w/:workspaceId/onboarding" element={<OnboardingPage />} />
      <Route path="/w/:workspaceId" element={<OnboardingGate><ProductShell /></OnboardingGate>}>
        <Route index element={<Navigate replace to="chat" />} />
        <Route path="overview" element={<LegacyOverviewRedirect />} />
        <Route path="inbox" element={<CoordinationInboxPage />} />
        <Route path="chat" element={<ChatEntry />} />
        <Route path="my-ai" element={<RequirePermission permission="agent.employee:read"><MyAiEntry /></RequirePermission>} />
        <Route element={<ResourceScopeBoundary catalog="employeeMarket" />}>
          <Route path="my-ai/agents/new" element={<RequirePermission permission="agent.employee:write"><AgentCreatePage /></RequirePermission>} />
          <Route path="my-ai/agents/:assetId" element={<MarketplaceAgentDetailPage />} />
        </Route>
        <Route path="skybot" element={<SkyBotSettingsPage />} />
        <Route path="skybot/schedules" element={<SkyBotSchedulesPage />} />
        <Route path="ai-work-preferences" element={<LegacyAboutMeRedirect />} />
        <Route path="local-machine" element={<LegacyWorkspaceRedirect target="development-environments" />} />
        <Route path="tasks" element={<RequirePermission permission="workflow.task:read"><TaskListPage /></RequirePermission>} />
        <Route path="tasks/new" element={<RequirePermission permission="workflow.task:create"><TaskListPage initialCreateOpen /></RequirePermission>} />
        <Route path="tasks/:taskId" element={<RequirePermission permission="workflow.task:read"><TaskDetailPage /></RequirePermission>} />
        <Route path="tasks/:taskId/observability" element={<LegacyTaskObservabilityRedirect />} />
        <Route path="development-environments" element={<RequirePermission anyOf={["environment.cloud_pc:use", "environment.cloud_pc:manage_any"]}><DevelopmentEnvironmentsPage /></RequirePermission>} />
        <Route path="personal-environment" element={<PersonalEnvironmentPage />} />
        <Route path="cowork" element={<LegacyWorkspaceRedirect target="agents/flows" />} />
        <Route path="cowork/events" element={<LegacyWorkspaceRedirect target="agents/runs" />} />
        <Route path="cowork/environments" element={<LegacyWorkspaceRedirect target="agents/environments" />} />
        <Route path="cowork/environments/:environmentId" element={<LegacyWorkspaceRedirect target="agents/environments" />} />
        <Route path="cowork/connectors" element={<ResourceScopeBoundary><CoworkCapabilityRedirect /></ResourceScopeBoundary>} />
        <Route path="agent-runs" element={<LegacyWorkspaceRedirect target="agents/flows" />} />
        <Route path="cowork/dashboard" element={<AgentCoworkDashboardPage />} />
        <Route path="agents/*" element={<FusionAgentsRoutes />} />
        <Route path="observability" element={<RequirePermission permission="observability.metrics:read"><ObservabilityRunsPage /></RequirePermission>} />
        {edition.workspaceRoutes()}
        <Route path="runtimes" element={<RuntimeInstancesPage />} />
        <Route path="runtimes/:taskId" element={<RuntimeInstancesPage />} />
        <Route path="runtimes/:taskId/agent" element={<LegacyRuntimeAgentRedirect />} />
        <Route path="runtimes/:taskId/terminal" element={<RuntimeSandboxPage />} />
        <Route element={<ResourceScopeBoundary catalog="knowledge" />}>
          <Route path="knowledge" element={<KnowledgeHomePage />} />
          <Route path="knowledge/search" element={<KnowledgeRetrievalPage />} />
          {edition.knowledgeRoutes()}
          <Route path="knowledge/bases/:knowledgeBaseId" element={<KnowledgeBasePage />} />
          <Route path="knowledge/bases/:knowledgeBaseId/documents/:documentId" element={<KnowledgeDocumentPage />} />
          <Route path="knowledge/projects/:projectId" element={<KnowledgeProjectPage />} />
          <Route path="knowledge/projects/:projectId/pages/*" element={<KnowledgeProjectPage />} />
          <Route path="knowledge/projects/:projectId/decisions" element={<KnowledgeDecisionsPage />} />
        </Route>
        <Route path="flows" element={<RequirePermission permission="workflow.flow:read"><FlowsPage context="workflow" /></RequirePermission>} />
        <Route path="flows/:flowId" element={<RequirePermission permission="workflow.flow:read"><FlowDetailPage context="workflow" /></RequirePermission>} />
        <Route path="worknodes" element={<RequirePermission permission="workflow.flow:read"><WorkNodesPage context="workflow" /></RequirePermission>} />
        <Route path="worknodes/:worknodeName" element={<RequirePermission permission="workflow.flow:read"><WorkNodesDetailPage context="workflow" /></RequirePermission>} />
        <Route element={<ResourceScopeBoundary />}>
          <Route path="marketplace" element={<MarketplaceEntry />} />
          <Route path="marketplace/templates/:assetId" element={<MarketplaceTemplateDetail />} />
          <Route path="marketplace/flows/:flowId" element={<FlowDetailPage context="marketplace" />} />
          <Route path="marketplace/worknodes/:worknodeName" element={<WorkNodesDetailPage context="marketplace" />} />
          <Route path="marketplace/agents/new" element={<EmployeeDefinitionRedirect />} />
          <Route path="marketplace/agents/:assetId" element={<EmployeeDefinitionRedirect />} />
          <Route path="marketplace/knowledge/:knowledgeBaseId" element={<LegacyKnowledgeBaseRedirect />} />
          <Route path="marketplace/skills/:capabilityId" element={<MarketplaceSkillDetailPage />} />
          <Route path="marketplace/mcps/new" element={<RequirePermission permission="connector.capability:write"><MCPCreatePage /></RequirePermission>} />
          <Route path="marketplace/mcps/:capabilityId" element={<MarketplaceMCPDetailPage />} />
          <Route path="marketplace/environments/:environmentId" element={<LegacyWorkspaceRedirect target="agents/environments" />} />
        </Route>
        <Route path="connectors" element={<RequirePermission permission="connector.capability:read"><ConnectorsPage /></RequirePermission>} />
        <Route path="connectors/mcp/:capabilityId" element={<RequirePermission permission="connector.capability:read"><MarketplaceMCPConnectionPage /></RequirePermission>} />
        <Route path="my-memory" element={<LegacyAboutMeRedirect />} />
        <Route path="workspace-settings" element={<WorkspaceSettingsPage />} />
        <Route path="openapi-keys" element={<RequirePermission anyOf={["openapi.key:manage_own", "openapi.key:manage_any"]}><OpenApiKeysListPage /></RequirePermission>} />
        <Route path="openapi-keys/new" element={<RequirePermission anyOf={["openapi.key:manage_own", "openapi.key:manage_any"]}><OpenApiKeyFormPage /></RequirePermission>} />
        <Route path="openapi-keys/:keyId" element={<RequirePermission anyOf={["openapi.key:manage_own", "openapi.key:manage_any"]}><OpenApiKeyDetailPage /></RequirePermission>} />
        <Route path="openapi-keys/:keyId/edit" element={<RequirePermission anyOf={["openapi.key:manage_own", "openapi.key:manage_any"]}><OpenApiKeyFormPage /></RequirePermission>} />
        <Route path="settings" element={<SettingsPage />} />
        <Route path="settings/environments" element={<LegacyWorkspaceRedirect target="agents/environments" />} />
        <Route path="settings/enterprise-im/:enterpriseProvider" element={<SettingsPage />} />
        <Route path="settings/llm-gateways" element={<LegacyWorkspaceRedirect target="settings" query="section=gateways" />} />
        <Route path="settings/model-credentials" element={<LegacyWorkspaceRedirect target="connectors" />} />
        <Route path="settings/git-services" element={<LegacyWorkspaceRedirect target="settings" query="section=git" />} />
        <Route path="settings/sandbox-runtime" element={<LegacyWorkspaceRedirect target="settings" query="section=sandbox" />} />
      </Route>
      <Route path="*" element={<Navigate replace to="/" />} />
    </Routes></Suspense></ConsoleRouteBoundary><Suspense fallback={null}><LazyToaster /></Suspense></UserGuideProvider></TDesignProvider></ConsolePreferencesProvider>
  );
}

function ConsoleRouteLoading() {
  const { t } = useI18n();
  return <div className="grid min-h-dvh place-items-center text-sm text-muted-foreground" role="status">{t("shell.accountLoading")}</div>;
}

type PreloadEntry = {
  pattern: string;
  targets: (search: string) => PreloadableLazyComponent<ComponentType<any>>[];
};

const TOP_LEVEL_PRELOAD_ROUTES: PreloadEntry[] = [
  { pattern: "/", targets: () => [ProductShell, WorkspaceChatPage] },
  { pattern: "/login", targets: () => [LoginPage] },
  { pattern: "/o/:organizationSlug/login", targets: () => [LoginPage] },
  { pattern: "/invite/:token", targets: () => [InvitationPage] },
  { pattern: "/account", targets: () => [AccountShell, AccountProfilePage] },
  { pattern: "/account/profile", targets: () => [AccountShell, AccountProfilePage] },
  { pattern: "/account/preferences", targets: () => [AccountShell, AccountPreferencesPage] },
  { pattern: "/account/login-methods", targets: () => [AccountShell, AccountProfilePage] },
  { pattern: "/account/ai-work-preferences", targets: () => [AccountShell, LegacyAboutMeRedirect] },
  { pattern: "/w/:workspaceId/onboarding", targets: () => [OnboardingPage] },
];

const WORKSPACE_PRELOAD_ROUTES: PreloadEntry[] = [
  { pattern: "/w/:workspaceId", targets: () => [WorkspaceChatPage] },
  { pattern: "/w/:workspaceId/overview", targets: () => [SettingsPage] },
  { pattern: "/w/:workspaceId/inbox", targets: () => [CoordinationInboxPage] },
  { pattern: "/w/:workspaceId/chat", targets: () => [WorkspaceChatPage] },
  { pattern: "/w/:workspaceId/my-ai", targets: () => [MyAiRoute] },
  { pattern: "/w/:workspaceId/my-ai/agents/new", targets: () => [AgentCreatePage] },
  { pattern: "/w/:workspaceId/my-ai/agents/:assetId", targets: () => [MarketplaceAgentDetailPage] },
  { pattern: "/w/:workspaceId/skybot/schedules", targets: () => [SkyBotSchedulesPage] },
  { pattern: "/w/:workspaceId/skybot", targets: () => [SkyBotSettingsPage] },
  { pattern: "/w/:workspaceId/ai-work-preferences", targets: () => [LegacyAboutMeRedirect] },
  { pattern: "/w/:workspaceId/local-machine", targets: () => [DevelopmentEnvironmentsPage] },
  { pattern: "/w/:workspaceId/tasks/new", targets: () => [TaskListPage] },
  { pattern: "/w/:workspaceId/tasks/:taskId/observability", targets: () => [LegacyTaskObservabilityRedirect] },
  { pattern: "/w/:workspaceId/tasks/:taskId", targets: () => [TaskDetailPage] },
  { pattern: "/w/:workspaceId/tasks", targets: () => [TaskListPage] },
  { pattern: "/w/:workspaceId/development-environments", targets: () => [DevelopmentEnvironmentsPage] },
  { pattern: "/w/:workspaceId/personal-environment", targets: () => [PersonalEnvironmentPage] },
  { pattern: "/w/:workspaceId/cowork/events", targets: () => [FusionAgentsRoutes] },
  { pattern: "/w/:workspaceId/cowork/dashboard", targets: () => [AgentCoworkDashboardPage] },
  { pattern: "/w/:workspaceId/cowork/connectors", targets: () => [MarketplacePage] },
  { pattern: "/w/:workspaceId/cowork/*", targets: () => [FusionAgentsRoutes] },
  { pattern: "/w/:workspaceId/cowork", targets: () => [FusionAgentsRoutes] },
  { pattern: "/w/:workspaceId/agent-runs", targets: () => [FusionAgentsRoutes] },
  { pattern: "/w/:workspaceId/agents/*", targets: () => [FusionAgentsRoutes] },
  { pattern: "/w/:workspaceId/observability", targets: () => [ObservabilityRunsPage] },
  { pattern: "/w/:workspaceId/runtimes/:taskId/agent", targets: () => [TaskDetailPage] },
  { pattern: "/w/:workspaceId/runtimes/:taskId/terminal", targets: () => [RuntimeSandboxPage] },
  { pattern: "/w/:workspaceId/runtimes/:taskId", targets: () => [RuntimeInstancesPage] },
  { pattern: "/w/:workspaceId/runtimes", targets: () => [RuntimeInstancesPage] },
  { pattern: "/w/:workspaceId/knowledge/bases/:knowledgeBaseId/documents/:documentId", targets: () => [KnowledgeDocumentPage] },
  { pattern: "/w/:workspaceId/knowledge/bases/:knowledgeBaseId", targets: () => [KnowledgeBasePage] },
  { pattern: "/w/:workspaceId/knowledge/projects/:projectId/pages/*", targets: () => [KnowledgeProjectPage] },
  { pattern: "/w/:workspaceId/knowledge/projects/:projectId/decisions", targets: () => [KnowledgeDecisionsPage] },
  { pattern: "/w/:workspaceId/knowledge/projects/:projectId", targets: () => [KnowledgeProjectPage] },
  { pattern: "/w/:workspaceId/knowledge/search", targets: () => [KnowledgeRetrievalPage] },
  { pattern: "/w/:workspaceId/knowledge", targets: () => [KnowledgeHomePage] },
  { pattern: "/w/:workspaceId/flows/:flowId", targets: () => [FlowDetailPage] },
  {
    pattern: "/w/:workspaceId/flows",
    targets: (search) => new URLSearchParams(search).get("tab") === "nodes" ? [FlowsPage, WorkNodesPage] : [FlowsPage],
  },
  { pattern: "/w/:workspaceId/worknodes/:worknodeName", targets: () => [WorkNodesDetailPage] },
  { pattern: "/w/:workspaceId/worknodes", targets: () => [FlowsPage, WorkNodesPage] },
  { pattern: "/w/:workspaceId/marketplace/templates/:assetId", targets: () => [MarketplaceTemplateDetail] },
  { pattern: "/w/:workspaceId/marketplace/flows/:flowId", targets: () => [FlowDetailPage] },
  { pattern: "/w/:workspaceId/marketplace/worknodes/:worknodeName", targets: () => [WorkNodesDetailPage] },
  { pattern: "/w/:workspaceId/marketplace/agents/new", targets: () => [EmployeeDefinitionRedirect] },
  { pattern: "/w/:workspaceId/marketplace/agents/:assetId", targets: () => [EmployeeDefinitionRedirect] },
  { pattern: "/w/:workspaceId/marketplace/knowledge/:knowledgeBaseId", targets: () => [KnowledgeBasePage] },
  { pattern: "/w/:workspaceId/marketplace/skills/:capabilityId", targets: () => [MarketplaceSkillDetailPage] },
  { pattern: "/w/:workspaceId/marketplace/mcps/new", targets: () => [MCPCreatePage] },
  { pattern: "/w/:workspaceId/marketplace/mcps/:capabilityId", targets: () => [MarketplaceMCPDetailPage] },
  { pattern: "/w/:workspaceId/marketplace/environments/:environmentId", targets: () => [FusionAgentsRoutes] },
  {
    pattern: "/w/:workspaceId/marketplace",
    targets: (search) => [new URLSearchParams(search).get("type") === "knowledge" ? KnowledgeHomePage : MarketplacePage],
  },
  { pattern: "/w/:workspaceId/connectors/mcp/:capabilityId", targets: () => [MarketplaceMCPConnectionPage] },
  { pattern: "/w/:workspaceId/connectors", targets: () => [ConnectorsPage] },
  { pattern: "/w/:workspaceId/my-memory", targets: () => [LegacyAboutMeRedirect] },
  { pattern: "/w/:workspaceId/workspace-settings", targets: () => [WorkspaceSettingsPage] },
  { pattern: "/w/:workspaceId/openapi-keys/new", targets: () => [OpenApiKeyFormPage] },
  { pattern: "/w/:workspaceId/openapi-keys/:keyId/edit", targets: () => [OpenApiKeyFormPage] },
  { pattern: "/w/:workspaceId/openapi-keys/:keyId", targets: () => [OpenApiKeyDetailPage] },
  { pattern: "/w/:workspaceId/openapi-keys", targets: () => [OpenApiKeysListPage] },
  { pattern: "/w/:workspaceId/settings/enterprise-im/:enterpriseProvider", targets: () => [SettingsPage] },
  { pattern: "/w/:workspaceId/settings/environments", targets: () => [FusionAgentsRoutes] },
  { pattern: "/w/:workspaceId/settings/llm-gateways", targets: () => [SettingsPage] },
  { pattern: "/w/:workspaceId/settings/model-credentials", targets: () => [ConnectorsPage] },
  { pattern: "/w/:workspaceId/settings/git-services", targets: () => [SettingsPage] },
  { pattern: "/w/:workspaceId/settings/sandbox-runtime", targets: () => [SettingsPage] },
  { pattern: "/w/:workspaceId/settings", targets: () => [SettingsPage] },
];

/** 在外壳鉴权与引导门控查询期间并行预取当前路由对应的模块。 */
export function preloadMatchedRouteModules(pathname: string, search = "") {
  for (const entry of TOP_LEVEL_PRELOAD_ROUTES) {
    if (matchPath(entry.pattern, pathname)) {
      const targets = entry.targets(search);
      for (const target of targets) void target.preload();
      return targets.length;
    }
  }
  for (const entry of [...activeEdition().preloadRoutes, ...WORKSPACE_PRELOAD_ROUTES]) {
    if (matchPath(entry.pattern, pathname)) {
      const resolved = entry.targets(search);
      if (resolved.length === 0) continue;
      const targets = [ProductShell, ...resolved];
      for (const target of targets) void target.preload();
      return targets.length;
    }
  }
  return 0;
}

registerRoutePreloader(preloadMatchedRouteModules);

function ConsoleDocumentMetadata() {
  const { t } = useI18n();
  const { pathname, search } = useLocation();
  useEffect(() => { document.title = t("shell.documentTitle"); }, [pathname, t]);
  useEffect(() => { preloadMatchedRouteModules(pathname, search); }, [pathname, search]);
  return null;
}

function WorkspaceEntryRedirect() {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  if (identity.isPending) return <main className="grid min-h-dvh min-w-0 place-items-center bg-canvas px-4 text-center text-sm text-muted-foreground" aria-live="polite">{t("shell.accountLoading")}</main>;
  if (identity.isError) return <Navigate replace to="/login" />;
  const workspaceID = identity.data.workspaceMemberships?.find((membership) => membership.workspaceId)?.workspaceId;
  if (!workspaceID) return <main className="grid min-h-dvh min-w-0 place-items-center bg-canvas px-4 text-center text-sm text-muted-foreground" role="status">{t("shell.noWorkspace")}</main>;
  return <Navigate replace to={`/w/${encodeURIComponent(workspaceID)}/chat`} />;
}

function LegacyWorkspaceRedirect({ target, query }: { target: string; query?: string }) {
  const { workspaceId = "" } = useParams();
  return <Navigate replace to={`/w/${workspaceId}/${target}${query ? `?${query}` : ""}`} />;
}

function LegacyRuntimeAgentRedirect() {
  const { workspaceId = "", taskId = "" } = useParams();
  return <Navigate replace to={`/w/${workspaceId}/tasks/${taskId}`} />;
}

function LegacyKnowledgeBaseRedirect() {
  const { workspaceId = "", knowledgeBaseId = "" } = useParams();
  return <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/knowledge/bases/${encodeURIComponent(knowledgeBaseId)}`} />;
}

function MyAiEntry() {
  const { search } = useLocation();
  const section = new URLSearchParams(search).get("section");
  if (section === "market" || section === "creations") return <ResourceScopeBoundary catalog="employeeMarket"><MyAiRoute /></ResourceScopeBoundary>;
  return <MyAiRoute />;
}

function MarketplaceEntry() {
  const { workspaceId = "" } = useParams();
  const { search } = useLocation();
  const params = new URLSearchParams(search);
  if (params.get("type") !== "knowledge") return <MarketplacePage />;
  const view = knowledgeViewFromLegacyParams(params);
  return <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/knowledge${view ? `?view=${view}` : ""}`} />;
}

function knowledgeViewFromLegacyParams(params: URLSearchParams) {
  const view = params.get("view");
  if (["mine", "workspace", "shared", "public", "recent", "favorites", "fav"].includes(view ?? "")) return view;
  const scope = params.get("scope");
  return scope === "workspace" || scope === "public" ? scope : "";
}

function CoworkCapabilityRedirect() {
  const { workspaceId = "" } = useParams();
  const { search } = useLocation();
  const scope = new URLSearchParams(search).get("scope");
  const params = new URLSearchParams({ type: "mcp" });
  if (scope) params.set("scope", scope);
  return <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/marketplace?${params}`} />;
}

function ChatEntry() {
  const { workspaceId = "" } = useParams();
  const { search } = useLocation();
  if (new URLSearchParams(search).has("groupChat")) {
    return activeEdition().renderGroupChat() ?? <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/chat`} />;
  }
  return <WorkspaceChatPage />;
}

export function LegacyOverviewRedirect() {
  const { workspaceId } = useParams();
  const location = useLocation();
  const params = new URLSearchParams(location.search);
  params.set("section", "team-overview");
  return <Navigate replace to={`/w/${workspaceId}/settings?${params.toString()}${location.hash}`} />;
}
