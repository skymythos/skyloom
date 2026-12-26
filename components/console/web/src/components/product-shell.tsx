import { readResourceScope } from "../lib/resource-scope";
import { readBrowserStorage, writeBrowserStorage } from "../lib/browser-storage";
import { loadInboxSummaryCount } from "../api/coordination";
import { preloadRoute } from "../lib/route-loading";
import { RouteLoadingSkeleton, RoutePendingNotice } from "./route-loading";
import { TaskCreationProvider } from "./task-creation-context";
import { RefreshCw as KnowledgeSyncNavigationIcon } from "lucide-react";
import { MarketplaceCreationProvider } from "./marketplace-creation-context";
import { ResourceCreationSessionProvider } from "./resource-creation-session";
import { KnowledgeRetrievalNavigation } from "./knowledge-retrieval-navigation";
import { WorkCoordinationNavigation } from "./work-coordination-navigation";
import { ConsoleStateNotice, ConsoleStateProvider, useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "./console-state-provider";
import type { Translator } from "../lib/i18n";
const StaffNavigation = lazy(() => import("./my-ai-navigation").then((module) => ({ default: module.StaffNavigation })));
import { hasAnyPlatformPermission, hasPlatformPermission } from "../lib/permissions";
import { canManageWorkspaceSettings } from "../lib/workspace-settings-api";
import { formatWorkspaceName } from "../lib/workspace-name";
import { SettingsScopeNavigation } from "./settings-scope-navigation";
import { Input } from "./ui/input";
import { agentEnvironmentState, isSeamlessChatEnvironmentState } from "../lib/agent-environment-readiness";
import { workModeDestinationVisible } from "../lib/work-mode";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type ComponentType, type ReactNode } from "react";
import {
  Activity, ArrowUpRight, BookOpen, Bot, Box, Brain, ChevronDown, CircleGauge, Command,
  Cloud, Globe2, Inbox, KeyRound, Layers3, Laptop,
  LayoutDashboard, ListTodo, LockKeyhole, MessageCircle, Monitor, Moon, PackageOpen, PanelLeftClose, PanelLeftOpen, Pencil, Plus, PlugZap,
  Search, Server, Shield, SlidersHorizontal, Sparkles, Store, Sun, UserRound, Users, Workflow,
} from "lucide-react";
import { activeEdition } from "../edition";
import { Link, Navigate, NavLink, Outlet, useLocation, useNavigate, useParams } from "react-router-dom";
import { ApiClientError } from "../api/errors";
import { logoutCurrentSession } from "../lib/auth";
import {
  getAccountProfile,
  getDevelopmentEnvironmentUpgradePlan,
  listDevelopmentEnvironments,
  listManagedWorkspaces,
} from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { adaptivePollInterval, classifyError } from "../lib/query-feedback";
import { buildLoginRedirectHref, useSessionExpirationRedirect } from "../lib/session-expiration";
import { addExistingWorkspaceMember } from "../lib/workspace-access";
import { cn } from "../lib/utils";
import { sidebarItemVariants, sidebarSectionLabelClassName } from "./ui/sidebar-item";
import { CoworkNavigation } from "./shell/skybot-navigation";
import { chatLocationHref, type ChatLocation } from "../lib/chat-location";
import { ShellSidebarResizer, useShellSidebarWidth } from "./shell-sidebar-resizer";
import { SandboxHealthIndicator } from "./sandbox-health-indicator";
import { AgentAvatarIcon } from "./agent-avatar-icon";
import { WorkspaceChatDraftProvider } from "./workspace-chat-draft-provider";
import { AgentPageContextProvider } from "./agent-page-context";
import { useConsolePreferences } from "./console-preferences";
import { GlobalAssistant } from "./global-assistant";
import { readAssistantPanelWidth } from "./ui/assistant-panel-resizer";
import { AssistantAuthoringProvider } from "./assistant-authoring-context";
import { SelectionPopover, SelectionPopoverContent, PopoverTrigger } from "./ui/popover";
import { RadioGroup, RadioGroupChoice } from "./ui/radio-group";
import { Button } from "./ui/button";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./ui/tooltip";
import { ShellPrimaryRail } from "./shell-primary-rail";
import { ShellCommandPalette, type CommandPaletteEntry } from "./shell-command-palette";
import { useI18n } from "./use-i18n";
import { CoreFeatureTour } from "./core-feature-tour";
import { PersonalSetupNotice } from "./personal-setup-notice";
import { ConsoleRouteBoundary } from "./console-error-boundary";
import {
  contextDestinationActive,
  contextDestinationPath,
  coworkModeFor,
  defaultDisplayRole,
  identityWorkspaces,
  initialsFor,
  isDestinationPermitted,
  productShellGridClass,
  resolveChatLocation,
  resolvePrimaryTab,
  type ContextNavigationGroup,
  type CoworkMode,
  type DisplayRole,
  type PrimaryDestination,
  type PrimaryTab,
  type ShellDestination, hasPlatformGovernanceAccess,
  type WorkspaceOption,
} from "./shell/navigation-helpers";
export type { ContextNavigationGroup, ShellDestination };
/** 用户区通知条目：标题、可选的一行说明、动作词与目标地址。 */
type PendingNotice = { id: string; title: string; description?: string; action: string; to: string };

const RAIL_EXPANDED_STORAGE_KEY = "fusion-shell-rail-expanded";

const memberTabs: (t: Translator) => PrimaryDestination[] = (t: Translator) => ([
  { id: "overview", label: t("workOverview.title"), labelEn: t("workOverview.title"), path: "overview", icon: LayoutDashboard },
  { id: "inbox", label: t("shell.rail.navInbox"), labelEn: t("shell.rail.navInbox"), path: "inbox", icon: Inbox },
  { id: "chat", label: t("product.skybot"), labelEn: t("product.skybot"), path: "chat", icon: AgentAvatarIcon },
  { id: "employees", label: t("shell.rail.navEmployees"), labelEn: t("shell.rail.navEmployees"), path: "my-ai?section=employees", icon: Users, requiredPermissions: ["agent.employee:read"] },
  { id: "managedAgents", label: t("shell.rail.navManagedAgents"), labelEn: t("shell.rail.navManagedAgents"), path: "agents/managed", icon: Bot, requiredPermissions: ["agent.managed:read"] },
  { id: "automations", label: t("shell.rail.navAutomations"), labelEn: t("shell.rail.navAutomations"), path: "agents/flows", icon: Cloud, requiredPermissions: ["automation.schedule:read"] },
  { id: "knowledge", label: t("shell.navigation.knowledge"), labelEn: t("shell.navigation.knowledge"), path: "knowledge", icon: BookOpen, requiredPermissions: ["knowledge.base:read"] },
  { id: "marketplace", label: t("product.marketplace"), labelEn: t("product.marketplace"), path: "marketplace?type=mcp", icon: Store },
  { id: "machines", label: t("shell.rail.navCloudPC"), labelEn: t("shell.rail.navCloudPC"), path: "development-environments", icon: Laptop, requiredPermissions: ["environment.cloud_pc:use", "environment.cloud_pc:manage_any"] },
  { id: "environments", label: t("shell.rail.navEnvironments"), labelEn: t("shell.rail.navEnvironments"), path: "agents/environments", icon: Layers3, requiredPermissions: ["environment.profile:read"] },
  { id: "connectors", label: t("shell.navigation.connectors"), labelEn: t("shell.navigation.connectors"), path: "connectors", icon: PlugZap, requiredPermissions: ["connector.capability:read"] },
  { id: "workflow", label: t("shell.navigation.tasks"), labelEn: t("shell.navigation.tasks"), path: "tasks", icon: Workflow, requiredPermissions: ["workflow.task:read", "workflow.flow:read"] },
  { id: "observability", label: t("shell.navigation.observe"), labelEn: t("shell.navigation.observe"), path: "observability", icon: Activity, requiredPermissions: ["observability.metrics:read"] },
]);
const teamTab: (t: Translator) => PrimaryDestination = (t: Translator) => ({ id: "team", label: t("shell.navigation.team"), labelEn: t("shell.navigation.team"), path: "settings?section=team-overview", icon: Users });
const platformTab: (t: Translator) => PrimaryDestination = (t: Translator) => ({ id: "platform", label: t("shell.navigation.platform"), labelEn: t("shell.navigation.platform"), path: "settings?section=platform-home", icon: Server });

const contextNavigation: (t: Translator) => Record<PrimaryTab, ContextNavigationGroup[]> = (t: Translator) => ({
  overview: [],
  inbox: [],
  employees: [],
  profile: [],
  chat: [{ label: t("shell.navigation.chat"), labelEn: t("shell.navigation.chat"), items: [{ id: "chat-home", label: t("shell.navigation.newChat"), labelEn: t("shell.navigation.newChat"), path: "chat", icon: MessageCircle }] }],
  machines: [
    { label: t("shell.navigation.devMachine"), labelEn: t("shell.navigation.devMachine"), items: [
      { id: "machine-list", label: t("shell.navigation.mySandboxes"), labelEn: t("shell.navigation.mySandboxes"), path: "development-environments", icon: Laptop, requiredPermissions: ["environment.cloud_pc:use", "environment.cloud_pc:manage_any"] },
      { id: "group-sandboxes", label: t("groupSandbox.title"), labelEn: t("groupSandbox.title"), path: "group-chats", icon: Users, requiredPermissions: ["groupchat.session:read"] },
    ] },
  ],
  workflow: [
    { label: t("work.tasks"), labelEn: t("work.tasks"), items: [
      { id: "tasks", label: t("shell.navigation.tasksGroup"), labelEn: t("shell.navigation.tasksGroup"), path: "tasks", icon: ListTodo },
      { id: "flows", label: t("shell.navigation.flowTemplates"), labelEn: t("shell.navigation.flowTemplates"), path: "flows", icon: Workflow },
    ] },
  ],
  managedAgents: activeEdition().autopilotNavigation(t),
  automations: activeEdition().autopilotNavigation(t),
  environments: activeEdition().autopilotNavigation(t),
  serverless: activeEdition().autopilotNavigation(t),
  observability: [{ label: t("shell.navigation.unifiedObservability"), labelEn: t("shell.navigation.unifiedObservability"), items: [
    { id: "observe-overview", label: t("shell.navigation.overview"), labelEn: t("shell.navigation.overview"), path: "observability", icon: LayoutDashboard },
    { id: "observe-runs", label: t("shell.navigation.executions"), labelEn: t("shell.navigation.executions"), path: "observability?scope=runs", icon: Activity },
    { id: "observe-cost", label: t("shell.navigation.usageAndCost"), labelEn: t("shell.navigation.usageAndCost"), path: "observability?scope=cost", icon: Workflow },
    { id: "observe-collection", label: t("shell.navigation.collection"), labelEn: t("shell.navigation.collection"), path: "observability?scope=collection", icon: Laptop, requiredPermissions: ["observability.trace:read"] },
  ] }],
  knowledge: [{ label: t("shell.navigation.knowledgeScope"), labelEn: t("shell.navigation.knowledgeScope"), items: [
    { id: "knowledge-all", label: t("knowledge.navigationAll"), labelEn: t("knowledge.navigationAll"), path: "knowledge", icon: BookOpen },
    { id: "knowledge-workspace", label: t("knowledge.navigationWorkspace"), labelEn: t("knowledge.navigationWorkspace"), path: "knowledge?view=workspace", icon: Layers3 },
    { id: "knowledge-public", label: t("knowledge.navigationPublic"), labelEn: t("knowledge.navigationPublic"), path: "knowledge?view=public", icon: Globe2 },
  ] }, { label: t("shell.navigation.qualityAnalysis"), labelEn: t("shell.navigation.qualityAnalysis"), items: [
    { id: "knowledge-sync", label: t("knowledgeSync.title"), labelEn: t("knowledgeSync.title"), path: "knowledge/sync", icon: KnowledgeSyncNavigationIcon, requiredPermissions: ["knowledge.sync:read"] },
    { id: "knowledge-quality", label: t("shell.navigation.knowledgeQuality"), labelEn: t("shell.navigation.knowledgeQuality"), path: "knowledge/quality", icon: Activity, requiredPermissions: ["knowledge.quality:read"] },
  ] }],
  marketplace: [
    { label: t("shell.navigation.byType"), labelEn: t("shell.navigation.byType"), items: [
      { id: "marketplace-mcp", label: t("shell.navigation.mcp"), labelEn: t("shell.navigation.mcp"), path: "marketplace?type=mcp", icon: PlugZap },
      { id: "marketplace-skill", label: t("shell.navigation.skills"), labelEn: t("shell.navigation.skills"), path: "marketplace?type=skill", icon: Sparkles },
      { id: "marketplace-flow", label: t("shell.navigation.flowTemplates"), labelEn: t("shell.navigation.flowTemplates"), path: "marketplace?type=flow", icon: Workflow },
      { id: "marketplace-worknode", label: t("shell.navigation.worknodes"), labelEn: t("shell.navigation.worknodes"), path: "marketplace?type=worknode", icon: Box },
    ] },
  ],
  connectors: [{ label: t("shell.navigation.connections"), labelEn: t("shell.navigation.connections"), items: [
    { id: "connectors-all", label: t("shell.navigation.allConnectors"), labelEn: t("shell.navigation.allConnectors"), path: "connectors", icon: PlugZap },
  ] }],
  team: [{ label: t("shell.navigation.team"), labelEn: t("shell.navigation.team"), items: [
    { id: "team-overview", label: t("shell.navigation.overview"), labelEn: t("shell.navigation.overview"), path: "settings?section=team-overview", icon: LayoutDashboard },
    { id: "workspace-members", label: t("shell.navigation.members"), labelEn: t("shell.navigation.members"), path: "workspace-settings?section=members", icon: Users, requiredPermissions: ["workspace.members:read"] },
    { id: "workspace-roles", label: t("rbac.nav.roles"), labelEn: t("rbac.nav.roles"), path: "workspace-settings?section=roles", icon: Shield, requiredPermissions: ["workspace.roles:read"] },
    { id: "team-usage", label: t("shell.navigation.memberUsage"), labelEn: t("shell.navigation.memberUsage"), path: "settings?section=team-members", icon: Activity, requiredPermissions: ["observability.metrics:read"] },
    { id: "team-cost", label: t("shell.navigation.costAnalysis"), labelEn: t("shell.navigation.costAnalysis"), path: "settings?section=team-cost", icon: CircleGauge, requiredPermissions: ["workspace.billing_cost:read"] },
    { id: "workspace-models", label: t("shell.navigation.modelsQuota"), labelEn: t("shell.navigation.modelsQuota"), path: "workspace-settings?section=models", icon: Bot, requiredPermissions: ["workspace.settings:read"] },
  ] }, { label: t("catalog.paired.productShell.settings"), labelEn: t("catalog.paired.productShell.settings"), items: [
    { id: "workspace-basic", label: t("workspaceSettings.basic"), labelEn: t("workspaceSettings.basic"), path: "workspace-settings?section=basic", icon: LayoutDashboard, requiredPermissions: ["workspace.settings:read"] },
    { id: "workspace-credentials", label: t("workspaceSettings.credentials"), labelEn: t("workspaceSettings.credentials"), path: "workspace-settings?section=credentials", icon: LockKeyhole, requiredPermissions: ["workspace.settings:manage"] },
    { id: "workspace-openapi-keys", label: t("openApiKeys.navTitle"), labelEn: t("openApiKeys.navTitle"), path: "openapi-keys", icon: KeyRound, requiredPermissions: ["openapi.key:manage_own", "openapi.key:manage_any"] },
    { id: "workspace-policy", label: t("workspaceSettings.policy"), labelEn: t("workspaceSettings.policy"), path: "workspace-settings?section=policy", icon: Shield, requiredPermissions: ["workspace.settings:manage"] },
  ] }],
  platform: [
    { label: t("shell.navigation.platformResources"), labelEn: t("shell.navigation.platformResources"), items: [
      { id: "platform-workspaces", label: t("settings.console.workspace"), labelEn: t("settings.console.workspace"), path: "settings?section=platform-workspaces", icon: LayoutDashboard, requiredPermissions: ["platform.workspaces:read", "platform.workspaces:manage"], requiredScope: "platform" },
    ] },
    { label: t("shell.navigation.runtimeEnvironments"), labelEn: t("shell.navigation.runtimeEnvironments"), items: [
      { id: "platform-sandbox-clusters", label: t("settings.console.sandboxCluster"), labelEn: t("settings.console.sandboxCluster"), path: "settings?section=platform-sandbox&runtimeTab=clusters", icon: Server, requiredPermissions: ["platform.sandbox_infra:manage"], requiredScope: "platform" },
      { id: "platform-sandbox-images", label: t("settings.console.sandboxImage"), labelEn: t("settings.console.sandboxImage"), path: "settings?section=platform-sandbox&runtimeTab=images", icon: PackageOpen, requiredPermissions: ["platform.sandbox_infra:manage"], requiredScope: "platform" },
      { id: "platform-sandbox-skybot", label: t("product.skybot"), labelEn: t("product.skybot"), path: "settings?section=platform-sandbox&runtimeTab=development", icon: Monitor, requiredPermissions: ["platform.sandbox_infra:manage"], requiredScope: "platform" },
      { id: "platform-sandbox-tasks", label: t("settings.console.taskFlow"), labelEn: t("settings.console.taskFlow"), path: "settings?section=platform-sandbox&runtimeTab=workflow", icon: Workflow, requiredPermissions: ["platform.sandbox_infra:manage"], requiredScope: "platform" },
      { id: "platform-sandbox-automations", label: t("product.automations"), labelEn: t("product.automations"), path: "settings?section=platform-sandbox&runtimeTab=agents", icon: Cloud, requiredPermissions: ["platform.sandbox_infra:manage"], requiredScope: "platform" },
    ] },
    { label: t("shell.navigation.modelServices"), labelEn: t("shell.navigation.modelServices"), items: [
      { id: "platform-llm", label: t("settings.console.maasGateway"), labelEn: t("settings.console.maasGateway"), path: "settings?section=platform-ai-gateway", icon: Bot, keywords: t("shell.productShell.maasGatewaySearchKeywords"), requiredPermissions: ["platform.ai_gateway:manage"], requiredScope: "platform" },
      { id: "platform-chat-agent", label: t("settings.console.assistantAgent"), labelEn: t("settings.console.assistantAgent"), path: "settings?section=platform-chat-agent", icon: MessageCircle, requiredPermissions: ["platform.ai_gateway:manage"], requiredScope: "platform" },
      { id: "platform-memory", label: t("settings.modelSettings.memoryTitle"), labelEn: t("settings.modelSettings.memoryTitle"), path: "settings?section=platform-memory", icon: Brain, requiredPermissions: ["platform.capabilities:manage"], requiredScope: "platform" },
      { id: "platform-agent-cli", label: t("settings.modelSettings.agentCLITitle"), labelEn: t("settings.modelSettings.agentCLITitle"), path: "settings?section=platform-agent-cli", icon: Command, requiredPermissions: ["platform.ai_gateway:manage"], requiredScope: "platform" },
    ] },
    { label: t("knowledgeAdmin.title"), labelEn: t("knowledgeAdmin.title"), items: [
      { id: "platform-knowledge", label: t("knowledgeAdmin.title"), labelEn: t("knowledgeAdmin.title"), path: "settings?section=platform-knowledge", icon: BookOpen, requiredPermissions: ["platform.ai_gateway:manage"], requiredScope: "platform" },
    ] },
    { label: t("shell.navigation.organizationIntegrations"), labelEn: t("shell.navigation.organizationIntegrations"), items: [
      { id: "platform-members", label: t("shell.navigation.globalMembers"), labelEn: t("shell.navigation.globalMembers"), path: "settings?section=platform-members", icon: Users, requiredPermissions: ["platform.users:read", "platform.users:manage"], requiredScope: "platform" },
      { id: "platform-roles", label: t("rbac.nav.platformRoles"), labelEn: t("rbac.nav.platformRoles"), path: "settings?section=platform-roles", icon: Shield, requiredPermissions: ["platform.roles:read", "platform.roles:manage"], requiredScope: "platform" },
      { id: "platform-im", label: t("shell.navigation.enterpriseIM"), labelEn: t("shell.navigation.enterpriseIM"), path: "settings?section=platform-im", icon: MessageCircle, requiredPermissions: ["platform.im_connectors:manage"], requiredScope: "platform" },
    ] },
    { label: t("shell.navigation.connectorProviders"), labelEn: t("shell.navigation.connectorProviders"), items: [
      { id: "platform-connectors", label: t("settings.console.connectorCatalog"), labelEn: t("settings.console.connectorCatalog"), path: "settings?section=platform-connectors", icon: PlugZap, requiredPermissions: ["platform.im_connectors:manage", "platform.git_providers:manage"], requiredScope: "platform" },
    ] },
    { label: t("settings.console.monitoring"), labelEn: t("settings.console.monitoring"), items: [
      { id: "platform-resources", label: t("shell.navigation.runtimeInstances"), labelEn: t("shell.navigation.runtimeInstances"), path: "runtimes?view=overview", icon: Activity, requiredPermissions: ["platform.sandbox_infra:manage"], requiredScope: "platform" },
    ] },
  ],
});

export function ProductShell({ personal = false }: { personal?: boolean }) {
  const identity = useCurrentIdentity();
  const { workspaceId: routeWorkspaceId = "" } = useParams();
  const client = useQueryClient();
  const navigationWorkspace = client.getQueryData<string>(["console", "navigation-workspace"]);
  const workspaceId = personal ? (identity.data?.workspaceMemberships?.find(item => item.workspaceId === navigationWorkspace)?.workspaceId ?? identity.data?.workspaceMemberships?.[0]?.workspaceId ?? "") : routeWorkspaceId;
  return <ConsoleStateProvider userId={identity.data?.userId ?? ""} workspaceId={workspaceId}><AgentPageContextProvider><WorkspaceChatDraftProvider><ProductShellContent personal={personal} /></WorkspaceChatDraftProvider></AgentPageContextProvider></ConsoleStateProvider>;
}

function ProductShellContent({ personal }: { personal: boolean }) { const { t } = useI18n();
  useSessionExpirationRedirect();
  const { workspaceId: routeWorkspaceId = "" } = useParams();
  const [personalWorkspaceId, setPersonalWorkspaceId] = useState("");
  const location = useLocation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [contextualAgentPinned, setContextualAgentPinned] = useState(false);
  const [assistantWidth, setAssistantWidth] = useState(readAssistantPanelWidth);
  const identity = useCurrentIdentity();
  const workspaceId = personal ? (identity.data?.workspaceMemberships?.find((item) => item.workspaceId === (personalWorkspaceId || queryClient.getQueryData<string>(["console", "navigation-workspace"])))?.workspaceId ?? identity.data?.workspaceMemberships?.[0]?.workspaceId ?? "") : routeWorkspaceId;
  useEffect(() => {
    if (workspaceId && identity.data?.workspaceMemberships?.some((item) => item.workspaceId === workspaceId)) queryClient.setQueryData(["console", "navigation-workspace"], workspaceId);
  }, [identity.data, queryClient, workspaceId]);
  const sandboxHealth = useQuery({
    queryKey: ["personal-development-environment"],
    queryFn: () => listDevelopmentEnvironments(),
    enabled: Boolean(identity.data && workspaceId),
    retry: false,
    staleTime: 15_000,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, idleMs: 60_000, maxMs: 120_000, when: (query) => agentEnvironmentState(query.state.data?.[0], false, false) !== "ready" }),
  });
  // 与开发机页共用同一 Query key；通知位复用升级计划，不另建探测接口。
  const primaryEnvironment = sandboxHealth.data?.find((item) => !item.deletedAt && item.status !== "deleted");
  const upgradePlan = useQuery({
    queryKey: ["development-environment-upgrade-plan", primaryEnvironment?.id],
    queryFn: getDevelopmentEnvironmentUpgradePlan,
    enabled: Boolean(primaryEnvironment && !["stopped", "recovery_failed", "legacy_unrecoverable", "resizing"].includes(primaryEnvironment.status)),
    retry: false,
    staleTime: 5 * 60_000,
    refetchInterval: adaptivePollInterval({ baseMs: 60_000, idleMs: 5 * 60_000, maxMs: 10 * 60_000, when: (query) => Boolean(query.state.data?.upgradeAvailable || query.state.data?.upgradeInProgress) }),
  });
  const account = useQuery({ queryKey: ["account", "profile"], queryFn: getAccountProfile, enabled: Boolean(identity.data), retry: false, staleTime: 60_000 });
  const logout = useMutation({ mutationFn: logoutCurrentSession, onSuccess: () => { navigate("/login", { replace: true }); window.setTimeout(() => queryClient.clear(), 0); } });
  const { language, setLanguage, theme, setTheme, chatDetailMode, setChatDetailMode } = useConsolePreferences();
  const [railExpanded, setRailExpanded] = useState(() => readBrowserStorage("localStorage", RAIL_EXPANDED_STORAGE_KEY) === "1");
  const [contextCollapsed, setContextCollapsed] = useState(false);
  const [commandOpen, setCommandOpen] = useState(false);
  const toggleRailExpanded = useCallback(() => {
    setRailExpanded((current) => {
      const next = !current;
      writeBrowserStorage("localStorage", RAIL_EXPANDED_STORAGE_KEY, next ? "1" : "0");
      return next;
    });
  }, []);
  const inboxSummary = useQuery({
    queryKey: ["shell-inbox-summary", workspaceId],
    queryFn: ({ signal }) => loadInboxSummaryCount(workspaceId, signal),
    enabled: Boolean(identity.data && workspaceId && !personal),
    retry: false,
    staleTime: 30_000,
    refetchInterval: adaptivePollInterval({ baseMs: 60_000, maxMs: 5 * 60_000 }),
    refetchIntervalInBackground: false,
  });
  const inboxCount = inboxSummary.data ?? 0;

  const en = language === "en";
  const workspaceOptions = useMemo(() => identityWorkspaces(t, identity.data, workspaceId), [identity.data, t, workspaceId]);
  const workspace = workspaceOptions.find((item) => item.id === workspaceId) ?? workspaceOptions[0];
  const canGovernTeam = identity.data?.platformRole ? identity.data.platformRole === "admin" : Boolean(identity.data?.isAdmin || identity.data?.isSystemAdmin);
  const canManagePlatform = hasPlatformGovernanceAccess(identity.data);
  const canManageTeam = canManageWorkspaceSettings(identity.data, workspaceId);
  const displayRole = defaultDisplayRole(canGovernTeam, canManagePlatform);
  const tabs = useMemo(() => [...memberTabs(t), ...(canManageTeam ? [teamTab(t)] : []), ...(canManagePlatform ? [platformTab(t)] : [])].filter((item) =>
    activeEdition().isPrimaryDestinationVisible(item.id) && workModeDestinationVisible(item.id) && isDestinationPermitted(identity.data, workspaceId, item)), [canManageTeam, canManagePlatform, identity.data, workspaceId, t]);
  const activeTab = resolvePrimaryTab(location.pathname, location.search);
  useEffect(() => {
    if (activeTab !== "chat" || !location.pathname.endsWith("/chat")) return;
    if (new URLSearchParams(location.search).get("mode") === "assistant") navigate(`${location.pathname}?mode=agent`, { replace: true });
  }, [activeTab, location.pathname, location.search, navigate]);
  const currentCoworkMode = coworkModeFor(location.pathname);
  const activeChatLocation = useMemo(() => resolveChatLocation(workspaceId, location.pathname, location.search), [workspaceId, location.pathname, location.search]);
  const [lastChatLocations, setLastChatLocations] = useState<Record<string, ChatLocation>>(() => activeChatLocation ? { [workspaceId]: activeChatLocation } : {});
  const chatDestination = workspaceId ? chatLocationHref(workspaceId, activeChatLocation ?? lastChatLocations[workspaceId] ?? {}) : "/account/ai-work-preferences";
  const activeWorkflowDestination = activeTab === "workflow" ? `${location.pathname}${location.search}` : null;
  const [lastWorkflowDestinations, setLastWorkflowDestinations] = useState<Record<string, string>>({});
  const [lastCoworkModes, setLastCoworkModes] = useState<Record<string, "chat" | "workflow">>({});
  const workflowDestination = activeWorkflowDestination ?? lastWorkflowDestinations[workspaceId] ?? `/w/${workspaceId}/tasks`;
  const coworkMode = activeTab === "workflow" || activeTab === "chat" ? activeTab : lastCoworkModes[workspaceId] ?? "chat";
  const coworkDestination = coworkMode === "workflow" && workModeDestinationVisible("workflow") ? workflowDestination : chatDestination;
  useEffect(() => {
    if (activeWorkflowDestination) setLastWorkflowDestinations(current => current[workspaceId] === activeWorkflowDestination ? current : { ...current, [workspaceId]: activeWorkflowDestination });
    if ((currentCoworkMode === "chat" || currentCoworkMode === "workflow") && (activeTab === "chat" || activeTab === "workflow")) setLastCoworkModes(current => current[workspaceId] === activeTab ? current : { ...current, [workspaceId]: activeTab });
  }, [activeTab, activeWorkflowDestination, currentCoworkMode, workspaceId]);
  const personalSettings = personal || activeTab === "profile";
  const visibleActiveTab = !personalSettings && tabs.some((item) => item.id === activeTab) ? activeTab : null;
  const contextActiveTab = visibleActiveTab ?? "chat";
  const initials = initialsFor(identity.data?.displayName);

  const appliedAccountLanguage = useRef("");
  const appliedAccountChatDetailMode = useRef("");
  useEffect(() => {
    if (!account.data) return;
    const version = `${identity.data?.userId}:${account.data.revision}:${account.data.userRevision}:${account.data.language}`;
    if (appliedAccountLanguage.current === version) return;
    appliedAccountLanguage.current = version;
    if (account.data.language !== language) setLanguage(account.data.language);
  }, [account.data, identity.data?.userId, language, setLanguage]);
  useEffect(() => {
    if (!account.data) return;
    const nextMode = account.data.chatDetailMode ?? "verbose";
    const version = `${identity.data?.userId}:${account.data.revision}:${account.data.userRevision}:${nextMode}`;
    if (appliedAccountChatDetailMode.current === version) return;
    appliedAccountChatDetailMode.current = version;
    if (nextMode !== chatDetailMode) setChatDetailMode(nextMode);
  }, [account.data, chatDetailMode, identity.data?.userId, setChatDetailMode]);
  useEffect(() => {
    if (!activeChatLocation || activeChatLocation.view === "archived") return;
    setLastChatLocations(current => JSON.stringify(current[workspaceId]) === JSON.stringify(activeChatLocation) ? current : { ...current, [workspaceId]: activeChatLocation });
  }, [activeChatLocation, workspaceId]);

  const switchWorkspace = (nextId: string) => {
    if (nextId === workspaceId) return;
    if (personal) { setPersonalWorkspaceId(nextId); return; }
    if (currentCoworkMode === "chat" && activeTab === "chat" && new URLSearchParams(location.search).has("groupChat")) { navigate(`/w/${nextId}/chat${location.search}`); return; }
    if (currentCoworkMode === "chat" && activeTab === "chat" && lastChatLocations[nextId]) {
      navigate(chatLocationHref(nextId, { ...lastChatLocations[nextId], new: undefined }));
      return;
    }
    const segments = location.pathname.replace(`/w/${workspaceId}`, "").split("/").filter(Boolean);
    const coworkDestination = segments[1] === "assistants" ? "flows" : segments[1] ?? "flows";
    const suffix = segments[0] === "cowork"
      ? `cowork/${coworkDestination}`
      : segments[0] === "agents"
        ? `agents/${segments[1] ?? "flows"}`
        : segments[0] === "skybot" && segments[1] === "schedules"
          ? "skybot/schedules"
          : segments[0] || "chat";
    // 只携带模块筛选，实体 ID、seed 和待执行动作属于源 Workspace。
    const sourceQuery = new URLSearchParams(location.search);
    const query = new URLSearchParams();
    const allowedFilters: Record<string, string[]> = {
      chat: ["mode", "view", "groupChat", "topic"], "my-ai": ["section", "employee", "tab"], skybot: ["section", "tab"], marketplace: ["type", "scope"], tasks: ["status"],
      settings: ["section", "runtimeTab", "runtimeProfileTab", "imageSearch", "imageStatus", "gateway", "gatewayTab", "gatewayId"], "workspace-settings": ["section"], runtimes: ["view"], connectors: ["view"],
    };
    for (const key of allowedFilters[suffix] ?? []) {
      const value = suffix === "marketplace" && key === "scope" && sourceQuery.has(key) ? readResourceScope(sourceQuery) : sourceQuery.get(key);
      if (value) query.set(key, value);
    }
    navigate(`/w/${nextId}/${suffix}${query.size ? `?${query}` : ""}`);
  };

  const hasContextSidebar = personal || activeTab === "profile" || activeTab !== "connectors";
  const isKnowledgeRetrievalRoute = Boolean(workspaceId && /^\/w\/[^/]+\/knowledge\/search(?:\/|$)/.test(location.pathname));
  const isTaskRoute = Boolean(workspaceId && /^\/w\/[^/]+\/tasks(?:\/|$)/.test(location.pathname));
  const assistantEnabled = Boolean(workspaceId && activeTab !== "chat" && !isKnowledgeRetrievalRoute && !isTaskRoute);

  useEffect(() => {
    const onShortcut = (event: KeyboardEvent) => {
      if (event.isComposing || !(event.metaKey || event.ctrlKey) || event.altKey) return;
      const key = event.key.toLowerCase();
      if (key === "k") {
        event.preventDefault();
        setCommandOpen((current) => !current);
      } else if (key === "b") {
        event.preventDefault();
        toggleRailExpanded();
      } else if (event.key === "\\" && hasContextSidebar) {
        event.preventDefault();
        setContextCollapsed((current) => !current);
      } else if (event.key === "." && assistantEnabled) {
        event.preventDefault();
        window.dispatchEvent(new Event("fusion:open-assistant"));
      }
    };
    document.addEventListener("keydown", onShortcut);
    return () => document.removeEventListener("keydown", onShortcut);
  }, [assistantEnabled, hasContextSidebar, toggleRailExpanded]);
  const sidebar = useShellSidebarWidth();
  const shellStyle = { ...sidebar.style, "--assistant-panel-width": `${assistantWidth}px` };
  useEffect(() => { document.title = `SkyMythos · ${personalSettings ? t("shell.navigation.personalSettings") : (activeTab === "workflow" ? `${t("product.skybot")} · ${t("catalog.final.tasks")}` : primaryLabel(t, activeTab, en))}`; }, [en, activeTab, personalSettings, t, location.pathname, location.search]);

  if (identity.isPending) return <main className="grid min-h-dvh place-items-center bg-background p-6 text-sm text-muted-foreground" aria-live="polite">{t("shell.accountLoading")}</main>;
  if (identity.isError && personal && !identity.data && classifyError(identity.error) !== "unauthorized") return <main className="grid min-h-dvh place-content-center gap-4 bg-canvas p-6 text-sm"><p role="alert">{t("shell.productShell.unableToLoadYourAccountTryAgainLater")}</p><Button variant="outline" onClick={() => void identity.refetch()}>{t("shell.productShell.retryLoadingAccount")}</Button></main>;
  if (identity.isError && (classifyError(identity.error) === "unauthorized" || (!personal && !identity.data))) return <Navigate replace to={buildLoginRedirectHref(location)} />;
  const accessibleWorkspaceIDs = identity.data?.workspaceMemberships?.map((membership) => membership.workspaceId).filter(Boolean) ?? [];
  if (!personal && identity.data && accessibleWorkspaceIDs.length === 0) return <main className="grid min-h-dvh place-items-center bg-background p-6 text-center text-sm text-muted-foreground" role="status">{t("shell.noWorkspace")}</main>;
  if (!personal && identity.data && !accessibleWorkspaceIDs.includes(workspaceId)) {
    const suffix = location.pathname.replace(/^\/w\/[^/]+/, "") || "/chat";
    return <Navigate replace to={`/w/${accessibleWorkspaceIDs[0]}${suffix}${location.search}`} />;
  }

  const context = personalSettings ? <PersonalSettingsNavigation workspaceId={workspaceId} /> : contextActiveTab === "overview" || contextActiveTab === "inbox" ? <WorkCoordinationNavigation workspaceId={workspaceId} inbox={contextActiveTab === "inbox"} /> : contextActiveTab === "employees" ? <div className="flex min-h-0 flex-1 flex-col"><div className="px-4 pb-1 pt-4"><h2 className="text-sm font-semibold">{t("product.employees")}</h2><p className="mt-1 text-xs text-muted-foreground">{t("product.employees.description")}</p></div><Suspense fallback={null}><StaffNavigation workspaceId={workspaceId} ownerId={identity.data?.userId ?? ""} search={location.search} /></Suspense></div> : contextActiveTab === "chat" || contextActiveTab === "workflow" ? <CoworkNavigation mode={currentCoworkMode} en={en} search={location.search} workspaceId={workspaceId} /> : <ContextNavigation activeTab={contextActiveTab} en={en} pathname={location.pathname} search={location.search} workspaceId={workspaceId} />;
  const showContextSidebar = hasContextSidebar && context != null && !contextCollapsed;
  const assistantPinned = contextualAgentPinned && assistantEnabled;
  const effectiveRailExpanded = railExpanded && !(assistantPinned && showContextSidebar);
  const canOpenAssistant = assistantEnabled;
  // 通知位按可扩展列表组织：新增待处理事项只追加条目，不再新增横幅或角标。
  const pendingNotices: PendingNotice[] = workspaceId && primaryEnvironment?.status !== "stopped" && upgradePlan.data?.upgradeAvailable && upgradePlan.data.currentImage !== upgradePlan.data.targetImage ? [{ id: "device-upgrade", title: t("shell.notices.deviceUpgradeTitle"), action: t("shell.notices.deviceUpgradeAction"), to: `/w/${encodeURIComponent(workspaceId)}/development-environments?upgrade=1` }] : [];
  const sandboxHealthNode = <SandboxHealthIndicator variant="dot" environment={sandboxHealth.data?.[0]} pending={sandboxHealth.isPending} failed={sandboxHealth.isError} en={en} />;
  const sandboxState = agentEnvironmentState(sandboxHealth.data?.[0], sandboxHealth.isPending, sandboxHealth.isError);
  const sandboxWarning = !sandboxHealth.isPending && (sandboxHealth.isError || sandboxState === "failed" || sandboxState === "recovering" || sandboxState === "service-unavailable");
  const commandEntries: CommandPaletteEntry[] = [
    ...(workspaceId ? tabs.filter((item) => item.id !== "overview" && item.id !== "workflow").map((item) => ({
      id: `module:${item.id}`,
      group: "module" as const,
      label: en ? item.labelEn : item.label,
      keywords: `${item.label} ${item.labelEn} ${item.keywords ?? ""} ${item.path}`,
      icon: item.icon,
      onSelect: () => navigate(item.id === "chat" ? coworkDestination : `/w/${workspaceId}/${item.path}`),
    })) : []),
    ...(canOpenAssistant ? [{
      id: "action:assistant",
      group: "action" as const,
      label: t("shell.command.actionOpenAssistant"),
      keywords: t("shell.command.keywords.assistant"),
      shortcut: t("shell.shortcut.commandDot"),
      icon: Sparkles,
      onSelect: () => window.dispatchEvent(new Event("fusion:open-assistant")),
    }] : []),
    ...(workspaceId ? [{
      id: "action:new-chat",
      group: "action" as const,
      label: t("shell.command.actionNewChat"),
      keywords: t("shell.command.keywords.newChat"),
      icon: Plus,
      onSelect: () => navigate(`/w/${workspaceId}/chat?new=1`),
    }] : []),
    {
      id: "action:toggle-rail",
      group: "action" as const,
      label: t("shell.command.actionToggleRail"),
      keywords: t("shell.command.keywords.toggleRail"),
      shortcut: t("shell.shortcut.commandB"),
      icon: railExpanded ? PanelLeftClose : PanelLeftOpen,
      onSelect: toggleRailExpanded,
    },
    ...(hasContextSidebar ? [{
      id: "action:toggle-sidebar",
      group: "action" as const,
      label: t("shell.command.actionToggleSidebar"),
      keywords: t("shell.command.keywords.toggleSidebar"),
      shortcut: t("shell.shortcut.commandBackslash"),
      icon: contextCollapsed ? PanelLeftOpen : PanelLeftClose,
      onSelect: () => setContextCollapsed((current) => !current),
    }] : []),
    {
      id: "action:theme",
      group: "action" as const,
      label: t("shell.command.actionToggleTheme"),
      keywords: t("shell.command.keywords.theme"),
      icon: theme === "dark" ? Moon : Sun,
      onSelect: () => setTheme(theme === "light" ? "dark" : theme === "dark" ? "system" : "light"),
    },
  ];
  const wsCanRead = hasAnyPlatformPermission(identity.data, ["platform.workspaces:read", "platform.workspaces:manage"]), wsCanCreate = hasPlatformPermission(identity.data, "platform.workspaces:manage"), wsCanJoin = canGovernTeam || Boolean(identity.data?.globalWorkspacePermissions?.includes("workspace.members:manage"));
  const workspaceSwitcher = workspaceId ? <HeaderWorkspaceSwitcher workspace={workspace} workspaceOptions={workspaceOptions} userId={identity.data?.userId} canJoinWorkspaces={wsCanJoin} canReadWorkspaces={wsCanRead} canCreateWorkspace={wsCanCreate} canManageWorkspaceSettings={canManageTeam} onSwitchWorkspace={switchWorkspace} /> : null;
  const compactWorkspaceSwitcher = workspaceId ? <HeaderWorkspaceSwitcher compact workspace={workspace} workspaceOptions={workspaceOptions} userId={identity.data?.userId} canJoinWorkspaces={wsCanJoin} canReadWorkspaces={wsCanRead} canCreateWorkspace={wsCanCreate} canManageWorkspaceSettings={canManageTeam} onSwitchWorkspace={switchWorkspace} /> : null;
  const sidebarTitle = personalSettings ? t("shell.navigation.personalSettings") : primaryLabel(t, contextActiveTab, en);
  const collapseSidebarButton = (
    <TooltipProvider delayDuration={250}>
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="size-7 min-h-7 shrink-0 text-console-secondary hover:bg-surface-hover hover:text-foreground"
            aria-label={t("shell.sidebar.collapse")}
            onClick={() => setContextCollapsed(true)}
          >
            <PanelLeftClose size={15} aria-hidden="true" />
          </Button>
        </TooltipTrigger>
        <TooltipContent side="right" sideOffset={8}>{t("shell.sidebar.collapse")}</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  );

  return <MarketplaceCreationProvider key={`${identity.data?.userId}:${workspaceId}`} userId={identity.data?.userId ?? ""} workspaceId={workspaceId}><ResourceCreationSessionProvider workspaceId={workspaceId} userId={identity.data?.userId ?? ""}><AssistantAuthoringProvider><TaskCreationProvider><div data-slot="product-shell" data-shell-layout="hig-workspace-shell" className={cn(
    "grid h-dvh min-w-0 grid-rows-[minmax(0,1fr)] overflow-hidden bg-background font-ui text-foreground",
    productShellGridClass(effectiveRailExpanded, showContextSidebar, assistantPinned),
  )} style={shellStyle}>
    <a className="sr-only z-[120] rounded-lg bg-foreground px-3 py-2 text-sm font-semibold text-background focus:not-sr-only focus:absolute focus:left-3 focus:top-3 focus:outline-none focus-visible:ring-3 focus-visible:ring-focus-soft" href="#main-content">{t("shell.skipToContent")}</a>
    <ConsoleRouteBoundary level="panel">
      <ShellPrimaryRail
        expanded={effectiveRailExpanded}
        onToggleExpanded={toggleRailExpanded}
        workspaceSwitcher={effectiveRailExpanded ? workspaceSwitcher : compactWorkspaceSwitcher}
        chatDestination={chatDestination}
        workspaceId={workspaceId}
        tabs={tabs}
        activeNavId={visibleActiveTab === "workflow" ? "chat" : visibleActiveTab}
        activeTab={activeTab}
        inboxCount={inboxCount}
        en={en}
        onOpenCommandPalette={() => setCommandOpen(true)}
        identity={identity.data}
        initials={initials}
        displayRole={displayRole}
        sandboxHealth={sandboxHealthNode}
        sandboxWarning={sandboxWarning}
        logoutPending={logout.isPending}
        logoutError={logout.isError}
        onLogout={() => logout.mutate()}
        notices={pendingNotices}
      />
    </ConsoleRouteBoundary>
    {showContextSidebar && (
      <aside data-slot="role-shell-context-sidebar" className="col-start-2 row-start-1 relative flex min-h-0 flex-col overflow-hidden border-r border-border-soft bg-surface-sidebar">
        <div className="flex h-12 shrink-0 items-center justify-between gap-2 border-b border-border-soft px-3">
          <span className="truncate px-1 text-sm font-semibold">{sidebarTitle}</span>
          {collapseSidebarButton}
        </div>
        <ConsoleRouteBoundary level="panel">{context}</ConsoleRouteBoundary>
        <ShellSidebarResizer width={sidebar.width} onWidthChange={sidebar.setWidth} en={en} />
      </aside>
    )}
    <main id="main-content" className={cn(showContextSidebar ? "col-start-3" : "col-start-2", "row-start-1 min-w-0 min-h-0 overflow-hidden bg-background")}>
      <div className="flex h-full min-h-0 flex-col">
        {!showContextSidebar && hasContextSidebar && (
          <header className="flex h-12 shrink-0 items-center justify-between gap-3 border-b border-border-soft bg-surface-raised px-4">
            <div className="flex min-w-0 items-center gap-2">
              <TooltipProvider delayDuration={250}>
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      className="size-8 min-h-8 shrink-0 text-console-secondary hover:bg-surface-hover hover:text-foreground"
                      aria-label={t("shell.sidebar.expand")}
                      onClick={() => setContextCollapsed(false)}
                    >
                      <PanelLeftOpen size={16} aria-hidden="true" />
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent side="bottom" sideOffset={6}>{t("shell.sidebar.expand")}</TooltipContent>
                </Tooltip>
              </TooltipProvider>
              <span className="truncate text-sm font-semibold">{sidebarTitle}</span>
            </div>
          </header>
        )}
        <ConsoleRouteBoundary level="panel">
          <ConsoleStateNotice />
          {activeTab === "platform" && <SettingsScopeNavigation workspaceId={workspaceId} en={en} />}
          {!personal && workspaceId && identity.data && ["chat", "workflow", "machines"].includes(activeTab) && !location.pathname.includes("/group-chats") && <PersonalSetupNotice key={`${identity.data.userId}:${workspaceId}`} userId={identity.data.userId} workspaceId={workspaceId} />}
        </ConsoleRouteBoundary>
        <div data-slot="product-content" className="shell-slim-scroll @container relative min-h-0 flex-1 overflow-auto scroll-pb-16 has-[>[data-slot=page-frame][data-variant=catalog]]:pb-2">
          <RoutePendingNotice />
          <ConsoleRouteBoundary>
            <Suspense fallback={<RouteLoadingSkeleton />}>
              {!personalSettings && activeTab === "connectors" ? (
                <div className="mx-auto w-full max-w-6xl"><Outlet /></div>
              ) : (
                <Outlet />
              )}
            </Suspense>
          </ConsoleRouteBoundary>
        </div>
      </div>
    </main>
    {assistantEnabled && <ConsoleRouteBoundary level="panel" floating><GlobalAssistant key={`${identity.data?.userId}:${workspaceId}`} workspaceId={workspaceId} userId={identity.data?.userId} onPinnedChange={setContextualAgentPinned} width={assistantWidth} onWidthChange={setAssistantWidth} /></ConsoleRouteBoundary>}
    {!personal && identity.data && <ConsoleRouteBoundary level="panel" floating><CoreFeatureTour userId={identity.data.userId} workspaceId={workspaceId} /></ConsoleRouteBoundary>}
    <ShellCommandPalette open={commandOpen} onOpenChange={setCommandOpen} entries={commandEntries} />
  </div></TaskCreationProvider></AssistantAuthoringProvider></ResourceCreationSessionProvider></MarketplaceCreationProvider>;
}

function HeaderWorkspaceSwitcher({ compact = false, workspace, workspaceOptions, userId, canJoinWorkspaces, canReadWorkspaces, canCreateWorkspace, canManageWorkspaceSettings, onSwitchWorkspace }: {
  compact?: boolean; workspace: WorkspaceOption; workspaceOptions: WorkspaceOption[]; userId?: string; canJoinWorkspaces: boolean; canReadWorkspaces: boolean; canCreateWorkspace: boolean; canManageWorkspaceSettings: boolean; onSwitchWorkspace: (workspaceId: string) => void;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const selectedRef = useRef<HTMLButtonElement>(null);
  const label = t("catalog.paired.productShell.switchWorkspace");
  const managedWorkspaces = useQuery({ queryKey: ["admin", "workspaces"], queryFn: listManagedWorkspaces, enabled: canReadWorkspaces && open, retry: false, staleTime: 30_000 });
  const joinAndSwitch = useMutation({
    mutationFn: async (targetWorkspaceId: string) => {
      if (!userId) return;
      try {
        await addExistingWorkspaceMember(targetWorkspaceId, userId, "workspace_admin");
      } catch (cause) {
        if (!(cause instanceof ApiClientError && cause.status === 409)) throw cause;
      }
      await queryClient.invalidateQueries({ queryKey: ["auth", "me"] });
      await queryClient.refetchQueries({ queryKey: ["auth", "me"] });
      onSwitchWorkspace(targetWorkspaceId);
      setOpen(false);
    },
  });
  const joinedIds = new Set(workspaceOptions.map((item) => item.id));
  const otherWorkspaces = (managedWorkspaces.data ?? [])
    .filter((item) => item.status === "active" && !joinedIds.has(item.id))
    .map((item) => {
      const name = formatWorkspaceName(t, item.name, item.public) || item.id;
      return { id: item.id, name, initials: initialsFor(name) };
    });
  return <SelectionPopover open={open} onOpenChange={(next) => { setOpen(next); if (!next) joinAndSwitch.reset(); }}>
    <PopoverTrigger asChild>
      <Button
        variant="ghost"
        data-shell-slot="role-shell-workspace-trigger"
        size={compact ? "icon" : "default"}
        className={compact
          ? "size-8 min-h-8 rounded-lg px-0 text-foreground hover:bg-surface-hover"
          : "h-8 w-full min-w-0 justify-start gap-2 rounded-lg px-2 text-left text-sm font-medium text-foreground hover:bg-surface-hover"}
        aria-label={t("shell.accessibility.switchWorkspaceNamed", { name: workspace.name })}
        title={workspace.name}
      >
        <span aria-hidden="true" className="grid size-5 shrink-0 place-items-center rounded-md bg-surface-selected text-3xs font-bold text-console-action">
          {workspace.initials}
        </span>
        {!compact && (
          <>
            <span className="min-w-0 flex-1 truncate" data-allow-truncate="">{workspace.name}</span>
            <ChevronDown className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
          </>
        )}
      </Button>
    </PopoverTrigger>
    <SelectionPopoverContent className="flex max-h-[min(28rem,var(--radix-popover-content-available-height))] w-64 flex-col overflow-hidden p-1.5" aria-label={label} side="bottom" align="start" onOpenAutoFocus={(event) => { event.preventDefault(); selectedRef.current?.focus(); }}>
      <RadioGroup className="min-h-0 gap-0.5 overflow-y-auto overscroll-contain" aria-label={label} value={workspace.id} onValueChange={(nextId) => { onSwitchWorkspace(nextId); setOpen(false); }}>
        {workspaceOptions.map((item) => <RadioGroupChoice key={item.id} value={item.id} aria-label={item.name} title={item.name} ref={item.id === workspace.id ? selectedRef : undefined} className="min-h-9">
          <span className="flex min-w-0 items-center gap-2.5"><span aria-hidden="true" className="grid size-6 shrink-0 place-items-center rounded-md bg-muted text-2xs font-semibold">{item.initials}</span><span className="min-w-0 truncate text-sm">{item.name}</span></span>
        </RadioGroupChoice>)}
      </RadioGroup>
      {otherWorkspaces.length > 0 && <>
        <div role="separator" className="my-1 h-px bg-border" />
        <p className="px-2 py-1 text-2xs font-medium text-muted-foreground">{t("catalog.paired.productShell.otherWorkspaces")}</p>
        <div className="flex max-h-40 flex-col gap-0.5 overflow-y-auto overscroll-contain" data-slot="unjoined-workspace-options">
          {otherWorkspaces.map((item) => canJoinWorkspaces && userId ? (
            <Button key={item.id} type="button" variant="ghost" disabled={joinAndSwitch.isPending} title={item.name} className="min-h-9 w-full justify-between gap-2 px-2 font-normal" onClick={() => joinAndSwitch.mutate(item.id)}>
              <span className="flex min-w-0 items-center gap-2.5"><span aria-hidden="true" className="grid size-6 shrink-0 place-items-center rounded-md bg-muted text-2xs font-semibold">{item.initials}</span><span className="min-w-0 truncate text-sm">{item.name}</span></span>
              <span className="shrink-0 text-xs text-muted-foreground">{t("catalog.paired.productShell.joinWorkspace")}</span>
            </Button>
          ) : (
            <Button key={item.id} asChild variant="ghost" title={item.name} className="min-h-9 w-full justify-between gap-2 px-2 font-normal">
              <Link to={`/w/${encodeURIComponent(workspace.id)}/settings?section=platform-workspaces&targetWorkspace=${encodeURIComponent(item.id)}`} onClick={() => setOpen(false)}>
                <span className="flex min-w-0 items-center gap-2.5"><span aria-hidden="true" className="grid size-6 shrink-0 place-items-center rounded-md bg-muted text-2xs font-semibold">{item.initials}</span><span className="min-w-0 truncate text-sm">{item.name}</span></span>
                <span className="shrink-0 text-xs text-muted-foreground">{t("settings.platformSettingsPages.manage")}</span>
              </Link>
            </Button>
          ))}
        </div>
        {joinAndSwitch.isError && <p role="alert" className="px-2 pt-1 text-xs text-destructive">{t("catalog.paired.productShell.joinWorkspaceFailed")}</p>}
      </>}
      {(canManageWorkspaceSettings || canCreateWorkspace) && <div role="separator" className="my-1 h-px bg-border" />}
      {canManageWorkspaceSettings && <Button asChild variant="ghost" className="min-h-9 shrink-0 justify-start gap-2.5 px-2 text-xs text-muted-foreground"><Link to={`/w/${encodeURIComponent(workspace.id)}/workspace-settings?section=basic`} onClick={() => setOpen(false)}><span aria-hidden="true" className="grid size-6 shrink-0 place-items-center"><Pencil size={14} /></span>{t("workspaceSettings.rename")}</Link></Button>}
      {canCreateWorkspace && <Link className="flex min-h-9 shrink-0 items-center gap-2.5 rounded-lg px-2 text-xs text-muted-foreground outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring" to={`/w/${encodeURIComponent(workspace.id)}/settings?section=platform-workspaces`} onClick={() => setOpen(false)}><span aria-hidden="true" className="grid size-6 shrink-0 place-items-center"><Plus size={14} /></span>{t("catalog.paired.productShell.createWorkspace")}</Link>}
    </SelectionPopoverContent>
  </SelectionPopover>;
}

function PersonalSettingsNavigation({ workspaceId }: { workspaceId: string }) {
  const { t } = useI18n();
  const personalEnvironmentTo = `/w/${encodeURIComponent(workspaceId)}/personal-environment`;
  const skybotTo = "/account/ai-work-preferences?from=account";
  return <nav aria-label={t("catalog.paired.productShell.personalAccountNavigation")} className="shell-slim-scroll min-h-0 flex-1 overflow-auto px-2 py-4">
    <p className={sidebarSectionLabelClassName}>{t("shell.navigation.personalSettings")}</p>
    <div className="grid gap-1">
      <NavLink to="/account/profile" onMouseEnter={() => preloadRoute("/account/profile")} onFocus={() => preloadRoute("/account/profile")} className={sidebarItemVariants()}><UserRound aria-hidden="true" />{t("catalog.paired.productShell.profile")}</NavLink>
      {workspaceId && <NavLink to={personalEnvironmentTo} onMouseEnter={() => preloadRoute(personalEnvironmentTo)} onFocus={() => preloadRoute(personalEnvironmentTo)} className={sidebarItemVariants()}><PlugZap aria-hidden="true" />{t("shell.navigation.personalEnvironment")}</NavLink>}
      <NavLink to="/account/preferences" onMouseEnter={() => preloadRoute("/account/preferences")} onFocus={() => preloadRoute("/account/preferences")} className={sidebarItemVariants()}><SlidersHorizontal aria-hidden="true" />{t("account.personalPreferences")}</NavLink>
    </div>
    <div className="mt-4 border-t border-border pt-3">
      <p className={sidebarSectionLabelClassName}>{t("shell.navigation.personalAIWorkspace")}</p>
      <NavLink to={skybotTo} onMouseEnter={() => preloadRoute(skybotTo)} onFocus={() => preloadRoute(skybotTo)} className={sidebarItemVariants()}>
        <Sparkles aria-hidden="true" />
        <span className="min-w-0 flex-1 truncate">{t("shell.navigation.skybotInstructionsAndMemory")}</span>
        <ArrowUpRight className="ml-auto size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
      </NavLink>
      <p className="mt-1 px-2 text-2xs leading-4 text-muted-foreground">{t("shell.navigation.skybotJumpHint")}</p>
    </div>
  </nav>;
}

function ContextNavigation({ activeTab, en, pathname, search, workspaceId }: { activeTab: PrimaryTab; en: boolean; pathname: string; search: string; workspaceId: string }) { const { t } = useI18n();
  const [settingsSearch, setSettingsSearch] = useState("");
  const identity = useCurrentIdentity();
  const canGovern = identity.data?.platformRole ? identity.data.platformRole === "admin" : Boolean(identity.data?.isAdmin || identity.data?.isSystemAdmin);
  const groups = contextNavigation(t)[activeTab]
    .map(group => ({ ...group, items: group.items.filter(item => {
      if (!activeEdition().isContextNavItemVisible(item.id)) return false;
      if (item.id === "platform-knowledge" && !canGovern) return false;
      if (!isDestinationPermitted(identity.data, workspaceId, item)) return false;
      return activeTab !== "platform" || `${item.label} ${item.labelEn} ${item.keywords ?? ""}`.toLowerCase().includes(settingsSearch.toLowerCase());
    }) })).filter(group => group.items.length);
  return <nav data-slot="role-shell-context-nav" className={cn("shell-slim-scroll min-h-0 flex-1 overflow-y-auto px-2 py-3", activeTab === "platform" && "py-5")} aria-label={`${contextNavigationLabel(t, activeTab, en)} ${t("catalog.paired.productShell.contextNavigation")}`}>
    {activeTab === "knowledge" && /^\/w\/[^/]+\/knowledge\/search(?:\/|$)/.test(pathname) && <KnowledgeRetrievalNavigation workspaceId={workspaceId} pathname={pathname} search={search} />}
    {activeTab === "platform" && <div className="mb-4 px-1"><h2 className="mb-3 px-2 text-sm font-semibold">{t("catalog.paired.productShell.settings")}</h2><Input aria-label={t("catalog.paired.productShell.searchSettings")} placeholder={t("catalog.paired.productShell.searchSettingsText")} value={settingsSearch} onChange={event => setSettingsSearch(event.target.value)} /></div>}
    {groups.length === 0 && activeTab === "platform" && <p role="status" className="px-3 text-xs text-muted-foreground">{t("catalog.paired.productShell.noMatchingSettings")}</p>}
    {groups.map((group) => <section className={cn("mt-4 first:mt-0", activeTab === "platform" && "mt-5 first:mt-0")} key={group.labelEn} data-slot={activeTab === "platform" ? "platform-navigation-group" : undefined}>
      <h2 className={cn(sidebarSectionLabelClassName, activeTab === "platform" && "flex h-6 items-center")} title={en ? group.descriptionEn : group.description}>{en ? group.labelEn : group.label}</h2>
      <div className="grid gap-1">{group.items.map(({ id, label, labelEn, path, icon: Icon }) => {
        const active = contextDestinationActive(pathname, search, path);
        const destination = contextDestinationPath(activeTab, path, search);
        const to = `/w/${workspaceId}/${destination}`;
        return <Link key={id} className={sidebarItemVariants()} to={to} onMouseEnter={() => preloadRoute(to)} onFocus={() => preloadRoute(to)} title={en ? labelEn : label} aria-current={active ? "page" : undefined}><Icon /><span className="min-w-0 flex-1 truncate">{en ? labelEn : label}</span></Link>;
      })}</div>
    </section>)}
  </nav>;
}

function contextNavigationLabel(t: Translator, tab: PrimaryTab, en: boolean) {
  if (tab === "knowledge") return t("product.knowledge");
  if (tab === "managedAgents" || tab === "automations" || tab === "environments" || tab === "serverless") {
    return t("product.autopilot");
  }
  if (tab === "employees") return t("product.employees");
  if (tab === "inbox") return t("workOverview.inbox");
  return primaryLabel(t, tab, en);
}
function primaryLabel(t: Translator, tab: PrimaryTab, en: boolean) { if (tab === "profile") return t("shell.navigation.personalSettings"); const item = [...memberTabs(t), teamTab(t), platformTab(t)].find((entry) => entry.id === tab)!; return en ? item.labelEn : item.label; }
