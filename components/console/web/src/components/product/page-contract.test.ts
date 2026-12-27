// @vitest-environment node
/// <reference types="node" />

import { existsSync, readdirSync, readFileSync } from "node:fs";
import { dirname, join, posix, relative } from "node:path";
import { describe, expect, it } from "vitest";

const sourceRoot = join(process.cwd(), "src");

function source(file: string) {
  return readFileSync(join(sourceRoot, file), "utf8");
}

function files(directory: string): string[] {
  return readdirSync(join(sourceRoot, directory), { withFileTypes: true }).flatMap((entry) => {
    const path = join(directory, entry.name);
    if (entry.isDirectory()) return files(path);
    return entry.name.endsWith(".tsx") && !entry.name.endsWith(".test.tsx") ? [path] : [];
  });
}

/** 已迁移到共享页面框架的页面。新迁移的页面加入这里。 */
const PAGE_FRAME_ADOPTERS = [
  "pages/groupchat/group-sandbox-page.tsx",
  "pages/notification-connections-page.tsx",
  "pages/work-overview-page.tsx",
  "pages/team-overview/dashboard-page.tsx",
  "pages/coordination-inbox-page.tsx",
  "pages/onboarding-page.tsx",
  "pages/personal-onboarding-page.tsx",
  "pages/connectors-page.tsx",
  "pages/llm-gateway-settings-page.tsx",
  "pages/embedding-gateway-settings-page.tsx",
  "pages/workspace-settings-page.tsx",
  "pages/account-profile-page.tsx",
  "pages/account-preferences-page.tsx",
  "pages/marketplace-page.tsx",
  "pages/resource-scope-boundary.tsx",
  "pages/agent-create-page.tsx",
  "pages/employee-catalog.tsx",
  "pages/employee-asset-training.tsx",
  "pages/mcp-create-page.tsx",
  "pages/fusion-agents/flows-page.tsx",
  "pages/fusion-agents/run-pages.tsx",
  "pages/fusion-agents/environments-page.tsx",
  "pages/fusion-agents/flow-editor-page.tsx",
  "pages/fusion-agents/flow-run-page.tsx",
  "pages/fusion-agents/managed-agents-page.tsx",
  "pages/fusion-agents/managed-agent-editor-page.tsx",
  "pages/fusion-agents/managed-sessions-page.tsx",
  "pages/fusion-agents/managed-session-detail-page.tsx",
  "pages/knowledge-page.tsx",
  "pages/knowledge-admin-page.tsx",
  "pages/knowledge-base-page.tsx",
  "pages/knowledge-document-page.tsx",
  "pages/knowledge-quality-page.tsx",
  "pages/knowledge-sync/list-page.tsx",
  "pages/knowledge-sync/detail-page.tsx",
  "pages/knowledge-sync/form-page.tsx",
  "pages/marketplace-skill-detail-page.tsx",
  "pages/marketplace-skill-asset-detail.tsx",
  "pages/marketplace-mcp-detail-page.tsx",
  "pages/marketplace-mcp-asset-detail.tsx",
  "pages/marketplace-agent-detail-page.tsx",
  "pages/marketplace-template-catalog.tsx",
  "pages/my-ai/my-ai-page.tsx",
  "pages/my-ai/formation-page.tsx",
  "pages/my-ai/global-agents-page.tsx",
  "pages/my-ai/skybot-import-page.tsx",
  "pages/my-ai/skybot-settings-page.tsx",
  "pages/skybot-schedules-page.tsx",
  "pages/task-list-page.tsx",
  "pages/flows-page.tsx",
  "pages/flow-create-page.tsx",
  "pages/worknodes-page.tsx",
  "pages/worknode-create-page.tsx",
  "pages/development-environments-page.tsx",
  "pages/personal-environment-page.tsx",
  "pages/account-settings-page.tsx",
  "pages/settings-page.tsx",
  "pages/team-settings-pages.tsx",
  "pages/git-services-settings-page.tsx",
  "pages/sandbox-runtime-settings-page.tsx",
  "pages/agent-cowork-dashboard-page.tsx",
  "pages/runtime-instances-page.tsx",
  "pages/skybot-archive-page.tsx",
  "pages/observability-runs-page.tsx",
  "pages/observability-execution-page.tsx",
  "pages/platform-settings-pages.tsx",
  "pages/create-task-page.tsx",
  "pages/runtime-sandbox-page.tsx",
  "pages/connector-oauth.tsx",
  "pages/openapi-keys/list-page.tsx",
  "pages/openapi-keys/detail-page.tsx",
  "pages/openapi-keys/form-page.tsx",
];

/** 父页面组合领域页头时，合同继续追踪到共享 PageHeader。 */
const PAGE_HEADER_DELEGATES: Record<string, { component: string; file: string }> = {
  "pages/my-ai/my-ai-page.tsx": { component: "EmployeeHeader", file: "components/employee/employee-components.tsx" },
};

/** 路由入口自身不直接渲染 PageHeader，而是委托给已接入 PageFrame 的子页面集合。 */
const PAGE_FRAME_DELEGATES: Record<string, { reason: string; targets: readonly string[] }> = {
  "pages/fusion-agents/routes.tsx": {
    reason: "Fusion Agents sub-router delegating all views to PageFrame-adopted pages",
    targets: [
      "pages/fusion-agents/flows-page.tsx",
      "pages/fusion-agents/flow-editor-page.tsx",
      "pages/fusion-agents/flow-run-page.tsx",
      "pages/fusion-agents/run-pages.tsx",
      "pages/fusion-agents/environments-page.tsx",
      "pages/notification-connections-page.tsx",
      "pages/fusion-agents/managed-agents-page.tsx",
      "pages/fusion-agents/managed-agent-editor-page.tsx",
      "pages/fusion-agents/managed-sessions-page.tsx",
      "pages/fusion-agents/managed-session-detail-page.tsx",
    ],
  },
  "pages/my-ai/my-ai-route.tsx": {
    reason: "MyAI auth gate rendering PageFrame loading/error and delegating to MyAiPage",
    targets: ["pages/my-ai/my-ai-page.tsx"],
  },
};

/** 允许渲染全出血工作区、独立认证壳、重定向包装或嵌套子组件的页面目录模块（须附原因）。 */
const FULL_BLEED_OR_SHELL_EXEMPT_PAGES: Record<string, string> = {
  // 全出血聊天 / 群聊 / 任务执行工作台
  "pages/workspace-chat-page.tsx": "Full-bleed workspace chat workbench (PageFrame used only in machine-mode error fallback)",
  "pages/knowledge-retrieval-page.tsx": "Full-bleed dual-mode knowledge retrieval workbench (Assistant chat and direct RAG search)",
  "pages/task-detail-page.tsx": "Full-bleed task execution workbench (PageFrame used only in personal-subscription fallback)",
  "pages/groupchat/groupchat-page.tsx": "Full-bleed multi-agent group chat workspace",
  "pages/groupchat/groupchat-route.tsx": "Route wrapper delegating to full-bleed GroupChatPage and PageFrame GroupSandboxRoute",
  // 独立认证 / 邀请落地页（ProductShell 外）
  "pages/login-page.tsx": "Standalone authentication shell outside ProductShell (AuthPageShell)",
  "pages/invitation-page.tsx": "Standalone workspace invitation acceptance page outside ProductShell",
  // 纯路由重定向包装
  "pages/employee-definition-redirect.tsx": "Legacy marketplace agent URL redirect wrapper (<Navigate>)",
  "pages/observability-context-page.tsx": "Legacy observability context URL redirect wrapper (<Navigate>)",
  // 宿主 PageFrame 页面内部复用的子面板、表单区块、弹窗与抽屉组件
  "pages/account-identity-link-section.tsx": "Embedded enterprise IM binding section/dialog inside AccountProfilePage",
  "pages/account-login-methods-page.tsx": "Embedded PageSection inside AccountProfilePage",
  "pages/account-password-section.tsx": "Embedded password section/dialog inside AccountProfilePage",
  "pages/agent-asset-management.tsx": "Shared agent asset lifecycle panel/dialog inside employee detail",
  "pages/agent-create-capabilities.tsx": "Embedded capability selector fields inside AgentCreatePage",
  "pages/agent-create-learning.tsx": "Embedded learning configuration fields inside AgentCreatePage",
  "pages/agent-inline-editor.tsx": "Inline agent field editor subcomponent inside MyAI/agent pages",
  "pages/agent-role-fields.tsx": "Embedded agent role form fields inside AgentCreatePage",
  "pages/autopilot-usage-panels.tsx": "Embedded usage KPI, leaderboard, and Managed Sessions tables inside AgentCoworkDashboardPage",
  "pages/automation-concurrency-settings.tsx": "Embedded concurrency section inside RuntimeSettingsPage and PlatformSettingsSectionPage",
  "pages/builtin-mcp-policy-manager.tsx": "Dialog manager triggered from MarketplacePage header actions",
  "pages/capability-delete-actions.tsx": "Shared capability delete action menu/dialog inside Marketplace detail pages and SkillWorkspace",
  "pages/connector-browser.tsx": "Embedded connector directory browser inside ConnectorsPage",
  "pages/connector-credential-dialog.tsx": "Modal dialog for connector credentials inside ConnectorsPage",
  "pages/connector-drafts.tsx": "Embedded connector draft helpers/sections inside ConnectorsPage",
  "pages/connector-events-section.tsx": "Embedded connector events section inside connector detail",
  "pages/connector-list-dialog.tsx": "Modal dialog for connector listing inside ConnectorsPage",
  "pages/connector-mcp-detail.tsx": "Embedded MCP connector detail panel inside MarketplaceMCPDetailPage",
  "pages/connector-mcp-parameters.tsx": "Embedded MCP parameter editor inside connector detail",
  "pages/connector-mcp-tools.tsx": "Embedded MCP tools inspection section inside connector detail",
  "pages/connector-personal-detail.tsx": "Embedded personal connector detail panel inside ConnectorsPage",
  "pages/connector-presentation.tsx": "Shared connector presentation helper UI inside ConnectorsPage",
  "pages/connectors/connector-dialog-chrome.tsx": "Shared presentation for connector dialogs and detail panels",
  "pages/connectors/tracker-oauth-dialog.tsx": "Embedded OAuth dialog inside TrackerCredentialDialog",
  "pages/employee-catalog-actions.tsx": "Shared action menu/dialogs inside EmployeeCatalog",
  "pages/employee-catalog-card.tsx": "Card item subcomponent inside EmployeeCatalog",
  "pages/employee-definition-avatar.tsx": "Avatar picker subcomponent inside AgentCreatePage/EmployeeDetail",
  "pages/enterprise-bot-permissions.tsx": "Embedded enterprise bot permission fields inside EnterpriseConnectorSettingsPage",
  "pages/enterprise-connector-settings-page.tsx": "Embedded enterprise IM settings panel inside SettingsPage and PlatformSettingsSectionPage",
  "pages/enterprise-connectors/platform-bot-credentials.tsx": "Embedded platform bot credential fields inside EnterpriseMessageChannelSettings",
  "pages/enterprise-message-channel-settings.tsx": "Embedded message channel fields inside EnterpriseConnectorSettingsPage",
  "pages/fusion-agents/authoring/flow-conversion-controls.tsx": "FlowEditorPage 内的流程转换和恢复操作",
  "pages/fusion-agents/authoring/flow-editor-dialogs.tsx": "FlowEditorPage 内的操作确认弹窗",
  "pages/fusion-agents/authoring/flow-editor-workbench.tsx": "FlowEditorPage 内的流程配置表单主体与顶部操作栏",
  "pages/fusion-agents/authoring/inline-direct-agent-creator.tsx": "StepFields 内的内联通用指令执行器创建组件",
  "pages/fusion-agents/authoring/managed-step-io.tsx": "StepSheet 内的输入输出字段编辑器",
  "pages/fusion-agents/automation-creation-assistant.tsx": "Embedded assistant panel inside FlowEditorPage",
  "pages/fusion-agents/environment-sheet.tsx": "Drawer/sheet subcomponent inside EnvironmentsPage",
  "pages/fusion-agents/event-repository-field.tsx": "Form field subcomponent inside FlowEditorPage",
  "pages/fusion-agents/event-trigger-fields.tsx": "Form fields subcomponent inside FlowEditorPage",
  "pages/fusion-agents/flow-actions.tsx": "Action bar/dialogs subcomponent inside FlowsPage",
  "pages/fusion-agents/flow-api-section.tsx": "Embedded API trigger section inside FlowEditorPage",
  "pages/fusion-agents/flow-bulk-delete.tsx": "Bulk delete dialog inside FlowsPage",
  "pages/fusion-agents/flow-draft.tsx": "Draft status/actions subcomponent inside FlowEditorPage",
  "pages/fusion-agents/flow-limit-fields.tsx": "Form fields subcomponent inside FlowEditorPage",
  "pages/fusion-agents/flow-memory-section.tsx": "Embedded memory section inside FlowEditorPage",
  "pages/fusion-agents/flow-notifications.tsx": "Embedded notifications section inside FlowEditorPage",
  "pages/fusion-agents/flow-repositories.tsx": "Embedded repositories dialog/section inside FlowEditorPage",
  "pages/fusion-agents/flow-run-result.tsx": "Embedded run result panel inside FlowRunPage",
  "pages/fusion-agents/flow-sections.tsx": "Shared form sections inside FlowEditorPage",
  "pages/fusion-agents/flow-state-section.tsx": "Embedded state section inside FlowEditorPage",
  "pages/fusion-agents/flow-work-material-dialog.tsx": "Work material dialog inside FlowRunPage",
  "pages/fusion-agents/flow-work-material-list.tsx": "Work material list subcomponent inside FlowRunPage",
  "pages/fusion-agents/managed-session-trace.tsx": "Embedded observability Trace waterfall tab inside ManagedSessionDetailPage",
  "pages/fusion-agents/run-input-fields.tsx": "Input fields subcomponent inside FlowRunPage",
  "pages/fusion-agents/run-output-view.tsx": "Output view subcomponent inside RunPages",
  "pages/fusion-agents/run-result-source.tsx": "Result source section inside RunPages",
  "pages/fusion-agents/run-state-source.tsx": "State source section inside RunPages",
  "pages/fusion-agents/run-step-attempts.tsx": "Step attempts list inside RunPages",
  "pages/fusion-agents/run-steps-section.tsx": "Steps section inside RunPages",
  "pages/fusion-agents/run-tool-call.tsx": "Tool call view inside RunPages",
  "pages/fusion-agents/run-trace-section.tsx": "Trace section inside RunPages",
  "pages/fusion-agents/run-trigger-source-card.tsx": "Trigger source card inside RunPages",
  "pages/fusion-agents/schedule-fields.tsx": "Schedule trigger fields inside FlowEditorPage",
  "pages/fusion-agents/step-fields.tsx": "Step fields inside StepSheet",
  "pages/fusion-agents/step-sheet.tsx": "Step editor drawer/sheet inside FlowEditorPage",
  "pages/fusion-managed-role-form.tsx": "Embedded managed role form inside AgentCreatePage/EmployeeDetail",
  "pages/fusion-managed-role-models.tsx": "Embedded managed role model picker inside FusionManagedRoleForm",
  "pages/gateway-manual-model-input.tsx": "Embedded gateway manual model input inside LLMGatewaySettingsPage",
  "pages/knowledge-admin-catalog.tsx": "Embedded catalog panel inside KnowledgeAdminPage",
  "pages/knowledge-admin-common.tsx": "Shared subcomponents inside KnowledgeAdminPage",
  "pages/knowledge-admin-embedding.tsx": "Embedded embedding panel inside KnowledgeAdminPage",
  "pages/knowledge-admin-reader.tsx": "Embedded reader panel inside KnowledgeAdminPage",
  "pages/knowledge-sync/api-guide.tsx": "Embedded API guide section inside KnowledgeSyncDetailPage",
  "pages/knowledge-sync/capability-control.tsx": "Embedded capability toggle inside KnowledgeSyncFormPage",
  "pages/knowledge-sync/common.tsx": "Shared subcomponents inside knowledge-sync pages",
  "pages/knowledge-sync/create-base-dialog.tsx": "Modal dialog inside KnowledgeSyncFormPage",
  "pages/knowledge-sync/form-fields.tsx": "Form fields inside KnowledgeSyncFormPage",
  "pages/knowledge-sync/source-picker.tsx": "Source picker subcomponent inside KnowledgeSyncFormPage",
  "pages/knowledge-sync/task-actions.tsx": "Task action buttons inside KnowledgeSyncDetailPage",
  "pages/knowledge-base-openapi-tab.tsx": "Embedded OpenAPI endpoint catalog and keys summary tab inside KnowledgeBasePage",
  "pages/openapi-keys/scope-workbench.tsx": "Embedded Feishu-style split scope selector inside OpenApiKeyFormPage",
  "pages/openapi-keys/dialogs.tsx": "Modal dialogs for OpenApiKeyDetailPage and OpenApiKeyFormPage",
  "pages/llm-gateway-address-field.tsx": "Embedded gateway address field inside LLMGatewaySettingsPage",
  "pages/llm-gateway-connection-editor.tsx": "Connection editor dialog inside LLMGatewaySettingsPage",
  "pages/llm-gateway-key-contract.tsx": "Key contract subcomponent inside LLMGatewaySettingsPage",
  "pages/llm-gateway-key-settings.tsx": "Key settings dialog inside LLMGatewaySettingsPage",
  "pages/llm-gateway-long-context.tsx": "Long-context config section inside LLMGatewaySettingsPage",
  "pages/llm-gateway-management-settings.tsx": "Embedded gateway management panel inside LLMGatewaySettingsPage/MaaSGatewaySettingsPage",
  "pages/llm-gateway-source-picker.tsx": "Source picker subcomponent inside LLMGatewaySettingsPage",
  "pages/maas-gateway-settings-page.tsx": "Embedded MaaS gateway panel inside PlatformSettingsSectionPage",
  "pages/maas-integration-section.tsx": "Embedded integration section inside MaaS settings",
  "pages/marketplace-template-create.tsx": "Modal dialog for creating marketplace template",
  "pages/mcp-access-guide.tsx": "Embedded MCP access guide inside MarketplaceMCPDetailPage",
  "pages/mcp-asset-actions.tsx": "Asset action buttons/dialogs inside MarketplacePage/detail",
  "pages/mcp-create-drawer.tsx": "Drawer subcomponent inside MCPCreatePage",
  "pages/mcp-definition-workbench.tsx": "Embedded MCP workbench inside MCPCreatePage/detail",
  "pages/mcp-environment-requirements.tsx": "Embedded environment requirements section inside MCP pages",
  "pages/mcp-openapi-document.tsx": "Embedded OpenAPI document panel inside MCP pages",
  "pages/mcp-source-editor.tsx": "Embedded MCP source editor inside MCP pages",
  "pages/mcp-source-fields.tsx": "Embedded MCP source fields inside MCP pages",
  "pages/mcp-tool-definition.tsx": "Embedded MCP tool definition panel inside MCP pages",
  "pages/mcp-value-field.tsx": "Embedded MCP key-value field inside MCP pages",
  "pages/member-account-actions.tsx": "Member action menu/dialogs inside WorkspaceMembersSettingsPage",
  "pages/member-details-drawer.tsx": "Member details drawer inside WorkspaceMembersSettingsPage",
  "pages/memory-distillation-settings.tsx": "Embedded memory distillation section inside settings",
  "pages/my-ai/employee-detail.tsx": "Embedded employee detail view inside MyAiPage",
  "pages/my-ai/employee-overview-records.tsx": "Embedded overview records list inside EmployeeOverview",
  "pages/my-ai/employee-overview.tsx": "Embedded employee overview panel inside MyAiPage",
  "pages/my-ai/employee-recall-panel.tsx": "Embedded employee recall panel inside MyAiPage",
  "pages/my-ai/employee-workspace.tsx": "Embedded employee workspace panel inside MyAiPage",
  "pages/my-ai/formation-preview.tsx": "Embedded formation preview inside FormationPage",
  "pages/my-ai/formation-progress.tsx": "Embedded formation progress inside FormationPage",
  "pages/my-ai/formation-source-details.tsx": "Embedded formation source details inside FormationPage",
  "pages/my-ai/formation-sources.tsx": "Embedded formation sources inside FormationPage",
  "pages/my-ai/formation-steps.tsx": "Embedded formation steps inside FormationPage",
  "pages/my-ai/memory-entry-dialogs.tsx": "Memory entry dialogs inside MyAI memory panels",
  "pages/my-ai/personal-recall-panel.tsx": "Embedded personal recall panel inside MyAiPage",
  "pages/my-ai/personal-sandbox-banner.tsx": "Banner subcomponent inside MyAiPage",
  "pages/my-ai/project-memory-panel.tsx": "Embedded project memory panel inside MyAiPage",
  "pages/my-ai/query-error.tsx": "Shared query error alert inside MyAI pages",
  "pages/my-ai/recall-inspector.tsx": "Recall inspector drawer/dialog inside MyAI pages",
  "pages/my-ai/root-memory-panel.tsx": "Embedded root memory panel inside MyAiPage",
  "pages/my-ai/skybot-import-download.tsx": "Embedded download card inside SkyBotImportPage",
  "pages/my-ai/skybot-import-mcp.tsx": "Embedded MCP import section inside SkyBotImportPage",
  "pages/my-ai/skybot-import-preview.tsx": "Embedded preview section inside SkyBotImportPage",
  "pages/my-ai/skybot-import-workbench.tsx": "Embedded workbench inside SkyBotImportPage",
  "pages/my-ai/skybot-scope-guide.tsx": "Embedded scope guide inside SkyBotImportPage",
  "pages/notification-connection-form.tsx": "Modal dialog form inside NotificationConnectionsPage",
  "pages/onboarding-connectors.tsx": "Embedded connector step inside OnboardingPage",
  "pages/onboarding-gateway-catalog.tsx": "Embedded gateway catalog step inside OnboardingPage",
  "pages/onboarding-personal-connectors.tsx": "Embedded personal connectors step inside PersonalOnboardingPage",
  "pages/onboarding-sandbox-setup.tsx": "Embedded sandbox setup step inside OnboardingPage",
  "pages/personal-environment-table.tsx": "Table subcomponent inside PersonalEnvironmentPage",
  "pages/platform-connector-card.tsx": "Card subcomponent inside PlatformSettingsSectionPage",
  "pages/platform-connector-webhook.tsx": "Webhook dialog/form inside PlatformSettingsSectionPage",
  "pages/platform-webhook-service.tsx": "Webhook service section inside PlatformSettingsSectionPage",
  "pages/runtime-category-inventory.tsx": "Embedded inventory tabs inside RuntimeInstancesPage",
  "pages/runtime-cluster-members.tsx": "Embedded cluster members section inside RuntimeSettingsPage",
  "pages/runtime-configuration.tsx": "Embedded runtime configuration section inside RuntimeSettingsPage",
  "pages/runtime-e2b-cluster-fields.tsx": "Embedded E2B cluster fields inside RuntimeSettingsPage",
  "pages/runtime-image-catalog.tsx": "Embedded runtime image catalog inside RuntimeSettingsPage",
  "pages/runtime-image-defaults.tsx": "Embedded runtime image defaults inside RuntimeSettingsPage",
  "pages/runtime-image-dialogs.tsx": "Modal dialogs inside RuntimeImageCatalog",
  "pages/runtime-provider-catalog.tsx": "Embedded provider catalog/drawer inside RuntimeSettingsPage",
  "pages/runtime-settings-page.tsx": "Embedded runtime workbench inside OnboardingPage, SettingsPage, and PlatformSettingsSectionPage",
  "pages/skill-create-dialog.tsx": "Modal dialog triggered from MarketplacePage",
  "pages/skill-system-settings.tsx": "Embedded skill system settings section inside SettingsPage",
  "pages/skill-workspace.tsx": "Embedded skill workspace panel inside MarketplaceSkillDetailPage",
  "pages/skybot-provider-key-section.tsx": "Embedded provider key section inside SkyBotSettingsPage",
  "pages/skybot-subscription-dialog.tsx": "Modal dialog inside SkyBotSettingsPage",
  "pages/team-overview/dashboard-panels.tsx": "Embedded dashboard panels inside TeamOverview DashboardPage",
  "pages/team-overview/dashboard-records.tsx": "Embedded dashboard records table inside TeamOverview DashboardPage",
  "pages/team-overview/dashboard-ui.tsx": "Shared UI blocks inside TeamOverview DashboardPage",
  "pages/tracker-credential-dialog.tsx": "Modal dialog inside PlatformSettingsSectionPage",
  "pages/worknode-definition-form.tsx": "Embedded definition form inside WorkNodeCreatePage/WorkNodesPage",
  "pages/workspace-basic-settings-form.tsx": "Embedded form/rename dialog inside WorkspaceSettingsPage and PlatformSettingsSectionPage",
  "pages/workspace-credential-settings.tsx": "Embedded credential panel inside WorkspaceSettingsPage",
  "pages/workspace-members-settings-page.tsx": "Embedded members panel inside WorkspaceSettingsPage, SettingsPage, TeamSettingsPages, and PlatformSettingsSectionPage",
  "pages/workspace-model-settings.tsx": "Embedded model settings panel inside WorkspaceSettingsPage",
  "pages/workspace-sandbox-settings.tsx": "Embedded sandbox settings panel inside PlatformSettingsSectionPage",
};

/**
 * 冻结的存量未迁移独立页面基线（只减不增）。
 * 一旦完成向 PageFrame 迁移或删除，必须立即从此处移除。
 */
const LEGACY_UNMIGRATED_PAGE_FILES: Record<string, string> = {};

const HYBRID_FULL_BLEED_PAGE_FILES = new Set([
  "pages/task-detail-page.tsx",
  "pages/workspace-chat-page.tsx",
]);

function extractMountedPageFiles(routerFile: string): string[] {
  const content = source(routerFile);
  const routerDir = posix.dirname(routerFile);
  const resolved = new Set<string>();
  const importPattern = /(?:import\s*\(|from\s+)(["'])([^"']+)\1/g;
  for (const match of content.matchAll(importPattern)) {
    const specifier = match[2];
    if (!specifier.startsWith(".")) continue;
    const candidate = posix.normalize(posix.join(routerDir === "." ? "" : routerDir, specifier));
    const tsxCandidate = candidate.endsWith(".tsx") ? candidate : `${candidate}.tsx`;
    if (tsxCandidate.startsWith("pages/") && existsSync(join(sourceRoot, tsxCandidate))) {
      resolved.add(tsxCandidate);
    }
  }
  return [...resolved].sort();
}

/** 这些目录已经完全使用语义令牌：不写任意字号、任意圆角，不用 var() 直接取色（仅保留运行时几何变量）。 */
const STRICT_TOKEN_DIRECTORIES: string[] = ["pages", "components"];

const ALLOWED_RUNTIME_VAR =
  /^var\(--(?:radix-|shell-sidebar-|assistant-panel-|split-left\b|workspace-main\b|workspace-sidecar\b|workspace-inspector|spacing\b)/;

const LEGACY_PAGE_HEADER_IMPORT = ["product", "page-header"].join("/");

describe("Console page frame contract", () => {
  it("keeps the Marketplace frame as the shared standard", () => {
    const page = source("components/product/page.tsx");
    expect(page).toContain('cva("w-full min-w-0 px-7 xl:px-10"');
    expect(page).toContain('catalog: "py-6 pb-14"');
    expect(page).toContain('className={cn("m-0 flex min-w-0 flex-wrap items-center gap-2 text-xl font-semibold text-foreground"');
    expect(source("components/ui/table.tsx")).toContain('cn("bg-muted/40 [&_tr]:border-b", className)');
    expect(page).toContain('size = "default"');
    expect(page).toContain('size === "compact" ? "py-8" : "py-16"');
  });

  it("builds adopted pages from PageFrame and PageHeader", () => {
    const hasEE = existsSync(join(sourceRoot, "edition/ee.tsx"));
    for (const file of PAGE_FRAME_ADOPTERS) {
      if (!hasEE && !existsSync(join(sourceRoot, file))) continue;
      const value = source(file);
      expect(value, `${file} must render PageFrame`).toContain("<PageFrame");
      const delegate = PAGE_HEADER_DELEGATES[file];
      if (delegate) expect(value, `${file} must render its delegated header`).toContain(`<${delegate.component}`);
      expect(delegate ? source(delegate.file) : value, `${file} must render the title through PageHeader`).toContain("<PageHeader");
      expect(value, `${file} must not render its own h1`).not.toMatch(/<h1\b/);
      expect(value, `${file} must not nest a second <main>`).not.toMatch(/<main\b/);
    }
  });

  it("centers Marketplace pages on the same content track as Settings", () => {
    for (const file of [
      "pages/marketplace-page.tsx", "pages/marketplace-template-catalog.tsx",
      "pages/marketplace-skill-detail-page.tsx", "pages/marketplace-skill-asset-detail.tsx",
      "pages/marketplace-mcp-detail-page.tsx",
      "pages/marketplace-mcp-asset-detail.tsx", "pages/mcp-create-page.tsx",
    ]) expect(source(file), file).toContain("MarketplacePageFrame as PageFrame");
    for (const file of ["pages/flows-page.tsx", "pages/worknodes-page.tsx"]) {
      expect(source(file), file).toContain('column={marketplaceContext ? "settings" : undefined}');
    }
  });

  it("keeps MyAI details centered and gives employee catalogs the wider track", () => {
    const hasEE = existsSync(join(sourceRoot, "edition/ee.tsx"));
    for (const file of [
      "pages/my-ai/my-ai-page.tsx", "pages/my-ai/my-ai-route.tsx",
      "pages/my-ai/skybot-settings-page.tsx", "pages/my-ai/global-agents-page.tsx",
      "pages/my-ai/formation-page.tsx", "pages/agent-create-page.tsx",
      "pages/marketplace-agent-detail-page.tsx", "pages/employee-catalog.tsx",
      "pages/skybot-schedules-page.tsx",
    ]) {
      if (!hasEE && !existsSync(join(sourceRoot, file))) continue;
      expect(source(file), file).toContain("MyAiPageFrame as PageFrame");
    }
    expect(source("pages/employee-catalog.tsx")).toContain('<PageFrame width="catalog"');
    expect(source("pages/my-ai/employee-detail.tsx")).not.toContain("max-w-5xl");
  });

  it("retires legacy components/product/page-header.tsx", () => {
    expect(existsSync(new URL("./page-header.tsx", import.meta.url))).toBe(false);
    const legacyImports = STRICT_TOKEN_DIRECTORIES.flatMap(files).flatMap((file) => {
      const value = source(file);
      return [...value.matchAll(new RegExp(LEGACY_PAGE_HEADER_IMPORT, "g"))]
        .map((match) => `${relative(".", file)}:${value.slice(0, match.index).split("\n").length} ${match[0]}`);
    });
    expect(legacyImports).toEqual([]);
  });

  it("keeps strict directories on semantic tokens", () => {
    const violations = STRICT_TOKEN_DIRECTORIES.flatMap(files).flatMap((file) => {
      const value = source(file);
      const tokenMatches = [
        ...value.matchAll(/text-\[\d[^\]]*\]|rounded-\[[^\]]+\]/g),
      ].map((match) => `${relative(".", file)}:${value.slice(0, match.index).split("\n").length} ${match[0]}`);
      const varMatches = [...value.matchAll(/\[[^\]]*var\(--[^\]]*\]/g)]
        .filter((match) => {
          const vars = [...match[0].matchAll(/var\(--[a-zA-Z0-9-]+/g)];
          return vars.length === 0 || vars.some((v) => !ALLOWED_RUNTIME_VAR.test(v[0]));
        })
        .map((match) => `${relative(".", file)}:${value.slice(0, match.index).split("\n").length} ${match[0]}`);
      return [...tokenMatches, ...varMatches];
    });
    expect(violations).toEqual([]);
  });

  it("does not declare unnamed @container and unnamed container queries on the same element", () => {
    const violations = STRICT_TOKEN_DIRECTORIES.flatMap(files).flatMap((file) => {
      const value = source(file);
      return [...value.matchAll(/(["'`])((?:\\.|(?!\1)[^\\])*)\1/g)]
        .filter((match) => /(?:^|\s)@container(?=\s|$)/.test(match[2])
          && /(?:^|\s)@(?:2xs|xs|sm|md|lg|xl|2xl|3xl|4xl|5xl|6xl|7xl|min-\[|max-\[)[^/\s]*:/.test(match[2]))
        .map((match) => `${relative(".", file)}:${value.slice(0, match.index).split("\n").length} ${match[2]}`);
    });
    expect(violations).toEqual([]);
  });

  it("covers all src/pages modules and mounted route modules with explicit opt-out reasons", () => {
    const normalize = (file: string) => file.replaceAll("\\", "/");
    const hasEE = existsSync(join(sourceRoot, "edition/ee.tsx"));
    const allPageFiles = files("pages").map(normalize);
    const mountedFiles = [
      ...extractMountedPageFiles("app.tsx"),
      ...extractMountedPageFiles("pages/fusion-agents/routes.tsx"),
      ...(hasEE ? extractMountedPageFiles("edition/ee.tsx") : []),
    ];
    expect(mountedFiles.length).toBeGreaterThan(0);

    const adopters = new Set(PAGE_FRAME_ADOPTERS);
    const delegates = new Set(Object.keys(PAGE_FRAME_DELEGATES));
    const exempt = new Set(Object.keys(FULL_BLEED_OR_SHELL_EXEMPT_PAGES));
    const legacy = new Set(Object.keys(LEGACY_UNMIGRATED_PAGE_FILES));

    for (const [file, meta] of Object.entries(PAGE_FRAME_DELEGATES)) {
      if (!hasEE && !existsSync(join(sourceRoot, file))) continue;
      expect(existsSync(join(sourceRoot, file)), `${file} must exist`).toBe(true);
      expect(meta.reason.trim().length, `${file} delegate must document reason`).toBeGreaterThan(0);
      expect(adopters.has(file), `${file} cannot be in both adopters and delegates`).toBe(false);
      expect(exempt.has(file), `${file} cannot be in both exempt and delegates`).toBe(false);
      expect(legacy.has(file), `${file} cannot be in both legacy and delegates`).toBe(false);
      for (const target of meta.targets) {
        expect(adopters.has(target), `${file} delegate target ${target} must be in PAGE_FRAME_ADOPTERS`).toBe(true);
      }
    }

    for (const [file, reason] of Object.entries(FULL_BLEED_OR_SHELL_EXEMPT_PAGES)) {
      if (!hasEE && !existsSync(join(sourceRoot, file))) continue;
      expect(existsSync(join(sourceRoot, file)), `${file} must exist`).toBe(true);
      expect(reason.trim().length, `${file} exempt entry must document reason`).toBeGreaterThan(0);
      expect(adopters.has(file), `${file} cannot be in both adopters and exempt`).toBe(false);
      expect(legacy.has(file), `${file} cannot be in both exempt and legacy`).toBe(false);
      if (!HYBRID_FULL_BLEED_PAGE_FILES.has(file)) {
        expect(source(file), `${file} renders <PageFrame and should move to PAGE_FRAME_ADOPTERS`).not.toMatch(/<PageFrame\b/);
      }
    }

    const uncovered = [...new Set([...allPageFiles, ...mountedFiles])]
      .filter((file) => !adopters.has(file) && !delegates.has(file) && !exempt.has(file) && !legacy.has(file))
      .sort();
    expect(uncovered, "All src/pages/*.tsx and mounted route modules must adopt PageFrame or declare an exempt/legacy entry").toEqual([]);
  });

  it("keeps LEGACY_UNMIGRATED_PAGE_FILES strictly shrink-only", () => {
    for (const [file, reason] of Object.entries(LEGACY_UNMIGRATED_PAGE_FILES)) {
      expect(reason.trim().length, `${file} legacy entry must document reason`).toBeGreaterThan(0);
      expect(existsSync(join(sourceRoot, file)), `${file} was deleted and must be removed from LEGACY_UNMIGRATED_PAGE_FILES`).toBe(true);
      expect(source(file), `${file} adopted <PageFrame and must move from LEGACY_UNMIGRATED_PAGE_FILES to PAGE_FRAME_ADOPTERS`).not.toMatch(/<PageFrame\b/);
    }
  });
});
