import { managedChannelMessages } from "./managed-agents/managed-channels";
import { managedReleaseMessages } from "./managed-agents/managed-releases";
import { managedDetailMessages } from "./managed-agents/managed-detail";
import { knowledgeAdminMessages } from "./knowledge-admin";
import { autopilotMessages } from "./autopilot";
import { autopilotFeedbackMessages } from "./autopilot/feedback";
import { marketplaceRedesignMessages } from "./marketplace-redesign";
import { resourceCreationUxMessages } from "./resource-creation-ux";
import { skybotMemoryUxMessages } from "./skybot-memory-ux";
import { historyNavigationMessages } from "./history-navigation";
import { taskCreationMessages } from "./task-creation";
import { knowledgeSyncMessages } from "./knowledge-sync";
import { personalEnvironmentMessages } from "./personal-environment";
import { personalVariableBatchMessages } from "./personal-variable-batch";
import { browserPreviewMessages } from "./browser-preview";
import {environmentBindingsMessages} from "./environment-bindings";
import { marketplaceCreationMessages } from "./marketplace-creation";
import { resourceReferenceMessages } from "./resource-references";
import { connectorLifecycleMessages } from "./connector-lifecycle";
import { templateLifecycleMessages } from "./template-lifecycle";
import { skillLifecycleMessages } from "./skill-lifecycle";
import { catalogLifecycleMessages } from "./catalog-lifecycle";
import { resourceLifecycleMessages } from "./resource-lifecycle";
import { settingsModelsMessages } from "./settings-models";
import { llmGatewayKeyManagementMessages } from "./llm-gateway-key-management";
import { maasIntegrationMessages } from "./maas-integration";
import { settingsConsoleMessages } from "./settings-console";
import { settingsRuntimeMessages } from "./settings-runtime";
import { assetPublishMessages } from "./asset-publish";
import { builtinMCPPolicyMessages } from "./builtin-mcp-policy";
import { chatExecutionMessages } from "./chat-execution";
import { dashboardMessages } from "./dashboard";
import { chatHistoryMessages } from "./chat-history";
import { chatModelSettingsMessages } from "./chat-model-settings";
import { composerProjectPickerMessages } from "./composer-project-picker";
import { quickChatRepositoryMessages } from "./quick-chat-repositories";
import { projectThreadRuntimeMessages } from "./project-thread-runtime";
import { projectThreadHubMessages } from "./project-thread-hub";
import { projectMainA2uiMessages } from "./project-main-a2ui";
import { projectConversationTabsMessages } from "./project-conversation-tabs";
import { projectRepositoriesMessages } from "./project-repositories";
import { groupSandboxMessages } from "./group-sandbox";
import { assistantRouteMessages } from "./assistant-routes";
import { sidebarNavigationMessages } from "./sidebar-navigation";
import { automationHubMessages } from "./automation-hub";
import { automationParameterMessages } from "./automation-parameters";
import { automationRunMessages } from "./automation-run";
import { automationTraceMessages } from "./automation-traces";
import { workOverviewMessages } from "./work-overview";
import { employeeChatMessages } from "./employee-chat";
import { developmentResourceUpgradeMessages } from "./development-resource-upgrade";
import { employeeCatalogMessages } from "./employee-catalog";
import { skybotAgentsMessages } from "./skybot-agents";
import { skybotCapabilitiesMessages } from "./skybot-capabilities";
import { skybotSchedulesMessages } from "./skybot-schedules";
import { skybotImportMessages } from "./skybot-import";
import { skybotLocalConnectorMessages } from "./local-connector";
import { employeeOverviewMessages } from "./employee-overview";
import { employeePlatformMessages } from "./employee-platform";
import { employeeCultivationMessages } from "./employee-cultivation";
import { employeeWorkbenchMessages } from "./employee-workbench";
import { runtimeFeatureMessages } from "./runtime-features";
import { runtimeImageMessages } from "./runtime-images";
import { authoringMessages } from "./authoring";
import { contextObservationMessages } from "./context-observation";
import { connectorMessages } from "./connectors";
import { connectorPersonalMessages } from "./connector-personal";
import { connectorMCPMessages } from "./connector-mcp";
import { mcpGatewayMessages } from "./mcp-gateway";
import { mcpToolMessages } from "./mcp-tools";
import { workspaceSettingsMessages } from "./workspace-settings";
import { workMessages } from "./work";
import { taskDeletionMessages } from "./task-deletion";
import { accountProfileMessages } from "./account-profile";
import { onboardingMessages } from "./onboarding";
import { openApiKeysMessages } from "./openapi-keys";
import { onboardingGatewayMessages } from "./onboarding-gateway";
import { modelSettingsMessages } from "./model-settings";
import { coreFeatureTourMessages } from "./core-feature-tour";
import { userGuideMessages } from "./user-guide";
import { chatMessages } from "./chat";
import { workflowMessages } from "./workflow";
import { catalogMessages } from "./catalog";
import { commonMessages } from "./common";
import { recallGraphMessages } from "./recall-graph";
import { employeeRecallMessages } from "./employee-recall";
import { rbacMessages } from "./rbac/messages";
import type { MessageCatalog } from "../i18n-types";

const coreMessages = {
  ...rbacMessages,
  ...knowledgeAdminMessages,
  ...historyNavigationMessages,
  ...taskCreationMessages,
  ...knowledgeSyncMessages,
  ...personalEnvironmentMessages,
  ...personalVariableBatchMessages,
  ...browserPreviewMessages,
  ...marketplaceCreationMessages,
  ...resourceReferenceMessages,
  ...connectorLifecycleMessages,
  ...resourceLifecycleMessages,
  ...catalogLifecycleMessages,
  ...templateLifecycleMessages,
  ...skillLifecycleMessages,
  ...settingsConsoleMessages,
  ...settingsModelsMessages,
  ...maasIntegrationMessages,
  ...llmGatewayKeyManagementMessages,
  ...settingsRuntimeMessages,
  ...assetPublishMessages,
  ...dashboardMessages,
  ...chatHistoryMessages,
  ...chatExecutionMessages,
  ...chatModelSettingsMessages,
  ...composerProjectPickerMessages,
  ...quickChatRepositoryMessages,
  ...projectThreadRuntimeMessages,
  ...projectThreadHubMessages,
  ...projectMainA2uiMessages,
  ...projectConversationTabsMessages,
  ...projectRepositoriesMessages,
  ...groupSandboxMessages,
  ...assistantRouteMessages,
  ...builtinMCPPolicyMessages,
  ...sidebarNavigationMessages,
  ...automationHubMessages,
  ...automationParameterMessages,
  ...automationRunMessages,
  ...automationTraceMessages,
  ...workOverviewMessages,
  ...employeeCatalogMessages,
  ...employeeWorkbenchMessages,
  ...employeeChatMessages,
  ...skybotAgentsMessages,
  ...skybotImportMessages,
  ...skybotLocalConnectorMessages,
  ...employeeOverviewMessages,
  ...employeePlatformMessages,
  ...employeeCultivationMessages,
  ...contextObservationMessages,
  ...runtimeImageMessages,
  ...runtimeFeatureMessages,
  ...authoringMessages,
  "consoleState.delayed": { "zh-CN": "同步暂不可用，数据可能延迟。", en: "Synchronization is unavailable. Data may be delayed." },
  "consoleState.incompatible": { "zh-CN": "同步协议已更新，请刷新页面。", en: "The synchronization protocol has changed. Refresh this page." },
  "consoleState.legacy": { "zh-CN": "状态通知暂不可用，已使用兼容刷新。", en: "State notifications are unavailable. Compatibility refresh is active." },
  "consoleState.unauthorized": { "zh-CN": "访问权限已变更，请重新登录或选择可访问的工作区。", en: "Access has changed. Sign in again or choose an accessible workspace." },
  "common.loading": { "zh-CN": "正在加载…", en: "Loading…" },
  "common.save": { "zh-CN": "保存设置", en: "Save settings" },
  "common.saving": { "zh-CN": "正在保存…", en: "Saving…" },
  "common.view": { "zh-CN": "查看", en: "View" },
  "chat.status.refreshFailed": { "zh-CN": "状态更新失败，显示上次数据 · 最近更新", en: "Status update failed. Showing previous data · Last updated" },
  "chat.status.refresh": { "zh-CN": "刷新状态", en: "Refresh status" },
  "chat.sidebar.reload": { "zh-CN": "重新加载", en: "Reload" },
  "common.retry": { "zh-CN": "重试", en: "Retry" },
  "language.label": { "zh-CN": "语言", en: "Language" },
  "language.loading": { "zh-CN": "正在准备界面语言…", en: "Preparing interface language…" },
  "language.loadFailed": { "zh-CN": "界面语言加载失败，已保留当前语言。", en: "Unable to load the interface language. Your current language is retained." },
  "language.zhCN": { "zh-CN": "简体中文", en: "Simplified Chinese" },
  "language.en": { "zh-CN": "English", en: "English" },
  "theme.label": { "zh-CN": "外观模式", en: "Appearance" },
  "theme.light": { "zh-CN": "明亮", en: "Light" },
  "theme.dark": { "zh-CN": "暗黑", en: "Dark" },
  "theme.system": { "zh-CN": "自动", en: "Auto" },
  "theme.systemDescription": { "zh-CN": "跟随系统外观", en: "Follow system appearance" },
  "account.preferences": { "zh-CN": "偏好设置", en: "Preferences" },
  "account.platformPreferences": { "zh-CN": "平台偏好", en: "Platform preferences" },
  "account.language": { "zh-CN": "账号语言", en: "Account language" },
  "account.theme": { "zh-CN": "账号外观", en: "Account appearance" },
  "account.timezone": { "zh-CN": "时区", en: "Time zone" },
  "account.selectLanguage": { "zh-CN": "选择语言", en: "Select language" },
  "account.selectTheme": { "zh-CN": "选择外观模式", en: "Select appearance" },
  "account.taskNotifications": { "zh-CN": "Task 完成或失败时通知我", en: "Notify me when a Task completes or fails" },
  "account.approvalNotifications": { "zh-CN": "审批到达时通知我", en: "Notify me when an approval arrives" },
  "account.loadFailed": { "zh-CN": "无法读取账号资料。", en: "Unable to load account settings." },
  "account.loading": { "zh-CN": "正在读取账号资料…", en: "Loading account settings…" },
  "account.saveFailed": { "zh-CN": "保存失败：资料可能已在其他页面更新，请刷新后重试。", en: "Unable to save. The profile may have changed elsewhere; refresh and try again." },
  "consoleError.application": { "zh-CN": "应用暂时无法显示", en: "The application could not be displayed" },
  "consoleError.page": { "zh-CN": "当前页面暂时无法显示", en: "This page could not be displayed" },
  "consoleError.panel": { "zh-CN": "当前区域暂时无法显示", en: "This area could not be displayed" },
  "consoleError.help": { "zh-CN": "请重试或切换页面。若问题持续，可重新加载页面；尚未保存的输入可能丢失。", en: "Try again or open another page. If the issue persists, reload the page; unsaved input may be lost." },
  "consoleError.reload": { "zh-CN": "重新加载页面", en: "Reload page" },
  "consoleError.home": { "zh-CN": "返回首页", en: "Go to home" },
  "shell.contextNavigation": { "zh-CN": "{{name}} 上下文导航", en: "{{name}} context navigation" },
  "shell.skipToContent": { "zh-CN": "跳到主要内容", en: "Skip to main content" },
  "shell.accountMenu": { "zh-CN": "用户配置", en: "User settings" },
  "shell.signOut": { "zh-CN": "退出登录", en: "Sign out" },
  "shell.signingOut": { "zh-CN": "正在退出…", en: "Signing out…" },
  "shell.signOutFailed": { "zh-CN": "退出失败，请重试。", en: "Unable to sign out. Try again." },
  "shell.accountLoading": { "zh-CN": "正在读取当前账号与 Workspace…", en: "Loading your account and Workspace…" },
  "shell.noWorkspace": { "zh-CN": "当前账号尚未加入任何 Workspace，请联系管理员添加成员权限。", en: "Your account has not joined a Workspace. Ask an administrator for access." },
  "knowledge.navigationAll": { "zh-CN": "全部", en: "All" },
  "knowledge.navigationWorkspace": { "zh-CN": "工作区", en: "Workspace" },
  "knowledge.navigationPublic": { "zh-CN": "公开", en: "Public" },
  "knowledge.owned": { "zh-CN": "自有", en: "Owned" },
  "knowledge.sharedWorkspaces": { "zh-CN": "其他工作区分享", en: "Shared by other workspaces" },
  "knowledge.workspaceGroup": { "zh-CN": "工作区知识分组", en: "Workspace knowledge groups" },
  "knowledge.category": { "zh-CN": "知识类别", en: "Knowledge category" },
  "knowledge.categoryAll": { "zh-CN": "全部类别", en: "All categories" },
  "knowledge.categoryPersonal": { "zh-CN": "个人知识", en: "Personal knowledge" },
  "knowledge.categoryTeam": { "zh-CN": "团队知识", en: "Team knowledge" },
  "knowledge.activity": { "zh-CN": "使用记录", en: "Activity" },
  "knowledge.activityAll": { "zh-CN": "全部记录", en: "All activity" },
  "knowledge.workspace": { "zh-CN": "Workspace 知识库", en: "Workspace knowledge" },
  "knowledge.shared": { "zh-CN": "共享给我的", en: "Shared with me" },
  "knowledge.public": { "zh-CN": "组织公开", en: "Public knowledge" },
  "knowledge.recent": { "zh-CN": "我最近使用", en: "Recent" },
  "knowledge.favorites": { "zh-CN": "收藏", en: "Favorites" },
  "knowledge.documentConflict": { "zh-CN": "保存冲突或索引尚未完成。最新状态已重新读取，未保存内容已保留。索引完成后可重试；若文档版本已变化，请复制内容并重新编辑。", en: "The document changed or indexing is still in progress. Latest status is reloaded and your edits are retained. Retry after indexing, or copy your edits and reopen the editor if the version changed." },
  "knowledge.currentVersion": { "zh-CN": "当前版本", en: "Current version" },
  "knowledge.noVersion": { "zh-CN": "尚无版本", en: "No version yet" },
  "knowledge.documentSavedIndexing": { "zh-CN": "已保存，索引状态请查看下方。", en: "Saved. See the index status below." },
  "knowledge.documentRestoredIndexing": { "zh-CN": "已恢复为新版本，索引状态请查看下方。", en: "Restored as a new version. See the index status below." },
  "knowledge.continueUnsavedEdit": { "zh-CN": "继续未保存的编辑", en: "Continue unsaved edits" },
  "knowledge.documentEditor": { "zh-CN": "文档编辑器", en: "Document editor" },
  "knowledge.unsavedEdit": { "zh-CN": "修改尚未保存。", en: "Changes are not saved." },
  "knowledge.savedContent": { "zh-CN": "当前内容已保存。", en: "Current content is saved." },
  "knowledge.saveDocument": { "zh-CN": "保存", en: "Save" },
  "knowledge.restoreVersion": { "zh-CN": "恢复此版本", en: "Restore this version" },
  "knowledge.restoreVersionExplanation": { "zh-CN": "恢复后将创建并发布新版本，索引完成后可检索。", en: "Restoring creates and publishes a new version, searchable after indexing." },
  "knowledge.editAndSavePublishes": { "zh-CN": "在此编辑并保存，保存后提交索引。", en: "Edit and save here. Saving submits the content for indexing." },
  "knowledge.documentContent": { "zh-CN": "正文", en: "Content" },
  "knowledge.syncLabel": { "zh-CN": "知识索引同步", en: "Knowledge index synchronization" },
  "knowledge.syncUnknown": { "zh-CN": "同步状态待确认", en: "Synchronization unconfirmed" },
  "knowledge.syncPending": { "zh-CN": "等待处理", en: "Queued" },
  "knowledge.syncProcessing": { "zh-CN": "正在建立索引", en: "Indexing" },
  "knowledge.syncReady": { "zh-CN": "同步完成", en: "Synchronized" },
  "knowledge.syncFailed": { "zh-CN": "同步失败", en: "Synchronization failed" },
  "knowledge.syncUnpublished": { "zh-CN": "未索引", en: "Not indexed" },
  "knowledge.syncRefresh": { "zh-CN": "刷新同步状态", en: "Refresh synchronization status" },
  "knowledge.syncRefreshing": { "zh-CN": "正在核对…", en: "Checking\u2026" },
  "knowledge.syncCheckedAt": { "zh-CN": "最近核对 {{time}}", en: "Last checked {{time}}" },
  "knowledge.syncRevision": { "zh-CN": "核对版本", en: "Verified revision" },
  "knowledge.syncUnknownHelp": { "zh-CN": "尚未取得该版本的处理结果；发布记录不能替代同步确认。", en: "No processing result is available for this revision. A publication record does not confirm synchronization." },
  "knowledge.syncReadyHelp": { "zh-CN": "该发布版本已完成索引，可用于知识检索。", en: "This published revision has been indexed and is available for retrieval." },
  "knowledge.syncFailedHelp": { "zh-CN": "知识索引未能完成此版本的处理，请查看原因并重试发布。", en: "Knowledge indexing could not finish processing this revision. Review the cause and retry publication." },
  "knowledge.syncRefreshFailed": { "zh-CN": "暂时无法核对知识索引状态，请稍后刷新。", en: "Unable to verify knowledge index status. Refresh again later." },
  "knowledge.indexRetry": { "zh-CN": "重试索引", en: "Retry indexing" },
  "knowledge.indexResync": { "zh-CN": "重新同步", en: "Resynchronize" },
  "knowledge.indexResyncing": { "zh-CN": "正在重新同步…", en: "Resynchronizing…" },
  "knowledge.title": { "zh-CN": "知识库", en: "Knowledge" },
  "knowledge.description": { "zh-CN": "集中管理可供 Chat 与任务检索的知识", en: "Manage knowledge available to Chat and task retrieval" },
  "knowledge.create": { "zh-CN": "新建知识库", en: "New knowledge base" },
  "knowledge.contentSearch": { "zh-CN": "检索知识内容", en: "Search knowledge content" },
  "knowledge.graphExplore": { "zh-CN": "探索知识", en: "Explore knowledge" },
  "knowledge.graphLocalDepth": { "zh-CN": "局部关系层数", en: "Local graph depth" },
  "knowledge.graphExpandNeighbors": { "zh-CN": "展开外围邻居", en: "Expand neighbors" },
  "knowledge.graphLoadedScope": { "zh-CN": "仅在已加载范围内探索", en: "Explore within the loaded graph" },
  "knowledge.graphFilterEmpty": { "zh-CN": "当前条件下没有节点", en: "No nodes match these filters" },
  "knowledge.graphClearFilters": { "zh-CN": "清除筛选", en: "Clear filters" },
  "knowledge.graphLegend": { "zh-CN": "节点类型图例", en: "Node type legend" },
  "knowledge.graphConcept": { "zh-CN": "概念", en: "Concept" },
  "knowledge.graphDocument": { "zh-CN": "文档", en: "Document" },
  "knowledge.graphFilterLabel": { "zh-CN": "筛选已加载节点", en: "Filter loaded nodes" },
  "knowledge.graphFilterPlaceholder": { "zh-CN": "名称、类型或描述", en: "Name, type or description" },
  "knowledge.graphType": { "zh-CN": "节点类型", en: "Node type" },
  "knowledge.graphAllTypes": { "zh-CN": "全部类型", en: "All types" },
  "knowledge.graphUnknownType": { "zh-CN": "未分类实体", en: "Unclassified entity" },
  "knowledge.graphRelationCount": { "zh-CN": "{{count}} 条关系", en: "{{count}} relations" },
  "knowledge.graphSourceCount": { "zh-CN": "{{count}} 份来源文档", en: "{{count}} source documents" },
  "knowledge.graphExploreFrom": { "zh-CN": "以此节点探索", en: "Explore from this node" },
  "knowledge.graphDetailTabs": { "zh-CN": "图谱详情页签", en: "Graph detail tabs" },
  "knowledge.graphOverview": { "zh-CN": "概览", en: "Overview" },
  "knowledge.graphMoreSources": { "zh-CN": "共 {{count}} 个引用片段，可在来源页签查看全部。", en: "View all {{count}} source excerpts in the Sources tab." },
  "knowledge.graphNoRelations": { "zh-CN": "已加载范围内没有关联关系。", en: "No relations in the loaded graph." },
  "knowledge.graphFrom": { "zh-CN": "起点", en: "From" },
  "knowledge.graphTo": { "zh-CN": "终点", en: "To" },
  "knowledge.graphSourceRevision": { "zh-CN": "查看引用版本与原文", en: "View source revision and text" },
  "knowledge.graphTitle": { "zh-CN": "知识图谱", en: "Knowledge graph" },
  "knowledge.graphSearchLabel": { "zh-CN": "搜索图谱实体", en: "Search graph entities" },
  "knowledge.graphSearchPlaceholder": { "zh-CN": "搜索实体名称", en: "Search entity names" },
  "knowledge.graphSearchAction": { "zh-CN": "搜索", en: "Search" },
  "knowledge.graphDepth": { "zh-CN": "展开深度", en: "Expansion depth" },
  "knowledge.graphDepthValue": { "zh-CN": "{{value}} 层关系", en: "{{value}} hops" },
  "knowledge.graphMaxNodes": { "zh-CN": "节点上限", en: "Node limit" },
  "knowledge.graphMaxNodesValue": { "zh-CN": "最多 {{value}} 个节点", en: "Up to {{value}} nodes" },
  "knowledge.graphTruncated": { "zh-CN": "结果已截断", en: "Results truncated" },
  "knowledge.graphLoading": { "zh-CN": "正在读取知识图谱…", en: "Loading knowledge graph…" },
  "knowledge.graphUnavailable": { "zh-CN": "知识图谱当前不可用", en: "Knowledge graph is unavailable" },
  "knowledge.graphRetry": { "zh-CN": "请稍后重试。", en: "Please try again later." },
  "knowledge.graphNoMatch": { "zh-CN": "未找到匹配的知识关系", en: "No matching knowledge relations" },
  "knowledge.graphNoMatchHelp": { "zh-CN": "调整关键词或扩大展开深度后重试。", en: "Try another keyword or a deeper expansion." },
  "knowledge.graphEmpty": { "zh-CN": "还没有可展示的知识关系", en: "No knowledge relations to show" },
  "knowledge.graphEmptyHelp": { "zh-CN": "文档完成索引后，实体与关系会显示在这里。", en: "Entities and relations appear after documents are indexed." },
  "knowledge.graphCanvas": { "zh-CN": "知识图谱画布", en: "Knowledge graph canvas" },
  "knowledge.graphCanvasHelp": { "zh-CN": "点击实体或关系，查看来源文档和版本", en: "Select an entity or relation to inspect its source document and version" },
  "knowledge.graphDragHelp": { "zh-CN": "拖动空白移动 · 滚轮缩放 · 拖动实体调整", en: "Drag canvas to pan · Scroll to zoom · Drag entities to arrange" },
  "knowledge.graphFit": { "zh-CN": "适配视图", en: "Fit view" },
  "knowledge.graphRelayout": { "zh-CN": "重新布局", en: "Reset layout" },
  "knowledge.graphViewControls": { "zh-CN": "图谱视图操作", en: "Graph view controls" },
  "knowledge.graphFocused": { "zh-CN": "聚焦 {{count}} 个实体", en: "Focusing on {{count}} entities" },
  "knowledge.graphFocusZoom": { "zh-CN": "放大查看", en: "Zoom to selection" },
  "knowledge.graphClearSelection": { "zh-CN": "取消选中", en: "Clear selection" },
  "knowledge.graphZoomOut": { "zh-CN": "缩小图谱", en: "Zoom out" },
  "knowledge.graphZoomIn": { "zh-CN": "放大图谱", en: "Zoom in" },
  "knowledge.graphSelect": { "zh-CN": "选择一个实体或关系", en: "Select an entity or relation" },
  "knowledge.graphUnnamedEdge": { "zh-CN": "未命名关系", en: "Unnamed relation" },
  "knowledge.graphRelation": { "zh-CN": "关系", en: "Relation" },
  "knowledge.graphEntity": { "zh-CN": "实体", en: "Entity" },
  "knowledge.graphCloseInspector": { "zh-CN": "关闭图谱详情", en: "Close graph details" },
  "knowledge.graphNoDescription": { "zh-CN": "该图谱元素没有可展示的说明。", en: "This graph item has no description to display." },
  "knowledge.graphSources": { "zh-CN": "来源文档", en: "Source documents" },
  "knowledge.graphNoSources": { "zh-CN": "图谱服务没有为此元素返回可跳转的来源。", en: "The graph service returned no source for this item." },
  "knowledge.graphNetwork": { "zh-CN": "实体关系网络", en: "Entity relation network" },
  "knowledge.graphNode": { "zh-CN": "实体：{{label}}", en: "Entity: {{label}}" },
  "knowledge.graphEdge": { "zh-CN": "关系：{{label}}", en: "Relation: {{label}}" },
  "knowledge.graphUnsupported": { "zh-CN": "图谱服务尚未启用", en: "Graph service is not enabled" },
  "knowledge.graphBackendUnavailable": { "zh-CN": "图谱后端当前不可用", en: "Graph backend is unavailable" },
  "knowledge.graphForbidden": { "zh-CN": "你没有查看此知识图谱的权限", en: "You do not have permission to view this knowledge graph" },
  "knowledge.graphRetryAction": { "zh-CN": "重试", en: "Retry" },
  "knowledge.metadata.label": { "zh-CN": "文档元数据", en: "Document metadata" },
  "knowledge.metadata.updated": { "zh-CN": "更新于 {{value}}", en: "Updated {{value}}" },
  "knowledge.metadata.more": { "zh-CN": "其他元数据", en: "More metadata" },
  "knowledge.creating": { "zh-CN": "正在创建…", en: "Creating…" },
  "knowledge.createAction": { "zh-CN": "创建知识库", en: "Create knowledge base" },
  "knowledge.cancel": { "zh-CN": "取消", en: "Cancel" },
  "knowledge.listLabel": { "zh-CN": "知识库列表", en: "Knowledge base list" },
  "knowledge.searchLabel": { "zh-CN": "搜索知识库", en: "Search knowledge" },
  "knowledge.searchPlaceholder": { "zh-CN": "搜索名称或描述", en: "Search by name or description" },
  "knowledge.count": { "zh-CN": "{{count}} 个知识库", en: { one: "{{count}} knowledge base", other: "{{count}} knowledge bases" } },
  "knowledge.emptyNamed": { "zh-CN": "当前没有{{name}}。", en: "No {{name}} yet." },
  "knowledge.workspaceEmpty": { "zh-CN": "当前 Workspace 还没有知识库。", en: "This Workspace does not have a knowledge base yet." },
  "knowledge.sharedEmpty": { "zh-CN": "当前没有其他 Workspace 共享的知识库。", en: "No knowledge bases have been shared by another Workspace." },
  "knowledge.publicEmpty": { "zh-CN": "当前 Org 没有可访问的 Public 知识库。", en: "No public knowledge is available in this organization." },
  "knowledge.visibility": { "zh-CN": "可见范围", en: "Visibility" },
  "knowledge.selectVisibility": { "zh-CN": "选择可见范围", en: "Select visibility" },
  "knowledge.scopeLabelSelf": { "zh-CN": "个人", en: "Personal" },
  "knowledge.scopeLabelWorkspace": { "zh-CN": "工作区", en: "Workspace" },
  "knowledge.scopeLabelPublic": { "zh-CN": "组织公开", en: "Organization public" },
  "knowledge.scopeWorkspace": { "zh-CN": "Workspace · 当前空间", en: "Workspace · Current space" },
  "knowledge.scopePublic": { "zh-CN": "Public · Org 内成员", en: "Public · Organization members" },
  "knowledge.name": { "zh-CN": "名称", en: "Name" },
  "knowledge.namePlaceholder": { "zh-CN": "例如 Platform Runbooks", en: "For example, Platform Runbooks" },
  "knowledge.summary": { "zh-CN": "描述", en: "Description" },
  "knowledge.summaryPlaceholder": { "zh-CN": "说明内容范围与维护责任", en: "Describe the content scope and maintenance owner" },
  "knowledge.hybridInputLabel": { "zh-CN": "检索已发布知识", en: "Search published knowledge" },
  "knowledge.searchAction": { "zh-CN": "检索", en: "Search" },
  "knowledge.searching": { "zh-CN": "检索中…", en: "Searching…" },
  "knowledge.searchClear": { "zh-CN": "清空检索词", en: "Clear search query" },
  "knowledge.searchFailed": { "zh-CN": "检索失败：{{detail}}", en: "Search failed: {{detail}}" },
  "knowledge.untitledDocument": { "zh-CN": "未命名文档", en: "Untitled document" },
  "knowledge.noDescription": { "zh-CN": "暂无描述", en: "No description" },
  "knowledge.favorite": { "zh-CN": "收藏 {{name}}", en: "Favorite {{name}}" },
  "knowledge.unfavorite": { "zh-CN": "取消收藏 {{name}}", en: "Remove {{name}} from favorites" },
  "knowledge.open": { "zh-CN": "打开", en: "Open" },
  "knowledge.openNamed": { "zh-CN": "查看 {{name}}", en: "View {{name}}" },
  "knowledge.createFailed": { "zh-CN": "创建失败：{{detail}}", en: "Unable to create: {{detail}}" },
  "knowledge.loadingBases": { "zh-CN": "正在读取 Knowledge Base…", en: "Loading knowledge bases…" },
  "knowledge.loadWorkspaceFailed": { "zh-CN": "无法读取 Workspace Knowledge", en: "Unable to load Workspace knowledge" },
  "marketplace.flow": { "zh-CN": "Flow Template", en: "Flow Templates" },
  "marketplace.worknode": { "zh-CN": "WorkNode", en: "WorkNodes" },
  "marketplace.skill": { "zh-CN": "Skill", en: "Skills" },
  "marketplace.mcp": { "zh-CN": "MCP 工具", en: "MCP tools" },
  "marketplace.agent": { "zh-CN": "Agent Hub", en: "Agent Hub" },
  "marketplace.flowDescription": { "zh-CN": "管理工作区与组织内部已导入或发布的流程模板，可在 Workflow 中直接使用。", en: "Manage Flow templates imported or published for your workspace and organization, ready to use in Workflow." },
  "marketplace.worknodeDescription": { "zh-CN": "管理工作区与组织内部已导入或发布的工作节点，可直接组合进 Agent Workflow。", en: "Manage WorkNodes imported or published for your workspace and organization, ready to compose into Agent Workflow." },
  "marketplace.skillDescription": { "zh-CN": "管理工作区与组织内部已导入或发布的 Agent Skill（创建后自动安装到 SkyBot，也可在此按需安装或卸载；同步或团队新增的 Skill 点击「安装到 SkyBot」后即可在对话中通过 / 引用）。", en: "Manage workspace and organization Agent Skills (newly created or imported Skills install to SkyBot automatically; click \"Install to SkyBot\" for synced or shared Skills to reference them via / in chat)." },
  "marketplace.mcpDescription": { "zh-CN": "管理工作区与组织内部已导入或发布的 MCP 工具与数据服务，供 Agent 直接调用。", en: "Manage MCP tools and data services imported or published for your workspace and organization for Agents." },
  "marketplace.unavailable": { "zh-CN": "能力市场目录当前不可用，请确认控制面数据源已就绪。", en: "The Capability Library catalog is unavailable. Check that the control-plane data source is ready." },
  "marketplace.directory": { "zh-CN": "能力目录", en: "Capability catalog" },
  "marketplace.scope": { "zh-CN": "能力市场范围", en: "Catalog scope" },
  "marketplace.invalidScope": { "zh-CN": "能力市场范围无效", en: "Invalid catalog scope" },
  "knowledge.invalidScope": { "zh-CN": "Knowledge 范围无效", en: "Invalid Knowledge scope" },
  "resourceScope.invalidDescription": { "zh-CN": "链接中的 scope 只能指定一次，值必须为 workspace（工作区）或 public（公开）。", en: "The link can specify scope once, using workspace or public." },
  "resourceScope.openCatalog": { "zh-CN": "打开目录", en: "Open catalog" },
  "marketplace.search": { "zh-CN": "搜索 {{resource}}", en: "Search {{resource}}" },
  "marketplace.view": { "zh-CN": "查看", en: "View" },
  "marketplace.capabilityNoDescription": { "zh-CN": "暂无描述，可进入详情查看文件与使用说明。", en: "No description yet. Open details to inspect files and instructions." },
  "marketplace.backToPrevious": { "zh-CN": "返回上一页", en: "Back" },
  "skill.skillCreateDialog.zipOnlyDropError": { "zh-CN": "仅支持 .zip 压缩包，请先压缩后再拖入。", en: "Only .zip archives are supported. Compress folders into a .zip file before dropping." },
  "skill.marketplaceSkillDetailPage.publishPreviewAction": { "zh-CN": "发布正式版本", en: "Publish version" },
  "knowledge.retrieval.newChat": { "zh-CN": "新建检索对话", en: "New retrieval chat" },
  "knowledge.retrieval.methods": { "zh-CN": "检索方式", en: "Retrieval mode" },
  "knowledge.retrieval.recent": { "zh-CN": "最近检索", en: "Recent retrievals" },
  "knowledge.retrieval.recentLoading": { "zh-CN": "正在读取最近检索…", en: "Loading recent retrievals…" },
  "knowledge.retrieval.recentEmpty": { "zh-CN": "暂无最近检索会话", en: "No recent retrieval chats" },
  "knowledge.retrieval.backCatalog": { "zh-CN": "知识库目录", en: "Knowledge catalog" },
  "knowledge.retrieval.backBase": { "zh-CN": "返回知识库", en: "Back to knowledge base" },
  "knowledge.retrieval.scopeAria": { "zh-CN": "选择检索知识库范围", en: "Select knowledge retrieval scope" },
  "knowledge.retrieval.scopeAll": { "zh-CN": "全部可访问知识库 ({{count}})", en: "All accessible knowledge bases ({{count}})" },
  "knowledge.retrieval.scopeSingle": { "zh-CN": "单库：{{name}}", en: "Single KB: {{name}}" },
  "knowledge.retrieval.modeSwitcher": { "zh-CN": "知识检索模式切换", en: "Knowledge retrieval mode switcher" },
  "knowledge.retrieval.modeChat": { "zh-CN": "Assistant 对话检索", en: "Assistant Chat Retrieval" },
  "knowledge.retrieval.modeDirect": { "zh-CN": "直接片段检索", en: "Direct Chunk Retrieval" },
  "knowledge.retrieval.sourcesPill": { "zh-CN": "引用来源", en: "Sources" },
  "knowledge.retrieval.hitsPill": { "zh-CN": "命中片段", en: "Matched chunks" },
  "knowledge.retrieval.toggleSourcesPane": { "zh-CN": "切换右侧原文分栏预览", en: "Toggle side-by-side source preview" },
  "knowledge.retrieval.emptyTitle": { "zh-CN": "你想检索什么知识？", en: "What knowledge would you like to search?" },
  "knowledge.retrieval.emptySubtitle": { "zh-CN": "由平台 Assistant 检索已发布且索引就绪的文档，支持跨库多轮追问与原文溯源。", en: "Search published and indexed knowledge via Assistant with multi-turn follow-up and revision citations." },
  "knowledge.retrieval.scopeBadge": { "zh-CN": "检索范围：{{scope}}", en: "Scope: {{scope}}" },
  "knowledge.retrieval.readyOnlyHint": { "zh-CN": "仅检索已发布且索引就绪文档", en: "Searches published and ready-indexed documents only" },
  "knowledge.retrieval.switchToDirect": { "zh-CN": "切换直接片段检索", en: "Switch to direct chunk retrieval" },
  "knowledge.retrieval.suggestSandbox": { "zh-CN": "当前工作区里有哪些已就绪的知识库和文档规范？", en: "Which ready knowledge bases and specs are available in this workspace?" },
  "knowledge.retrieval.suggestAuthz": { "zh-CN": "跨工作区授权的知识库在检索时如何校验权限？", en: "How is cross-workspace authorization verified during knowledge retrieval?" },
  "knowledge.retrieval.suggestPublish": { "zh-CN": "为什么文档保存后要等索引就绪才能被检索命中？", en: "Why must a saved document finish indexing before retrieval can hit it?" },
  "knowledge.retrieval.directFormAria": { "zh-CN": "直接调用 RAG 混合检索接口", en: "Call hybrid RAG search API directly" },
  "knowledge.retrieval.directInputPlaceholder": { "zh-CN": "输入关键词或问题直调混合检索接口（不经过大模型生成）…", en: "Enter keywords or a question to call hybrid search API directly (no LLM generation)…" },
  "knowledge.retrieval.directTopK": { "zh-CN": "返回片段上限", en: "Max returned chunks" },
  "knowledge.retrieval.directTopKOption": { "zh-CN": "Top {{count}}", en: "Top {{count}}" },
  "knowledge.retrieval.directStatusCount": { "zh-CN": "命中 {{count}} 个已发布片段 · 混合检索接口直调（不经过大模型生成）", en: "{{count}} published chunks · Direct hybrid search API (no LLM)" },
  "knowledge.retrieval.directIdleHint": { "zh-CN": "输入关键词并点击检索，直接查看按相关性得分排序的原始切片。", en: "Enter keywords and search to inspect raw chunks ranked by relevance score." },
  "knowledge.retrieval.directAskAssistant": { "zh-CN": "用当前词发起 Assistant 问答", en: "Ask Assistant with this query" },
  "knowledge.retrieval.directRank": { "zh-CN": "#{{rank}}", en: "#{{rank}}" },
  "knowledge.retrieval.directScore": { "zh-CN": "得分 {{score}}", en: "score: {{score}}" },
  "knowledge.retrieval.directOpenSource": { "zh-CN": "查看原文", en: "View source" },
  "knowledge.retrieval.directPreviewActive": { "zh-CN": "正在右侧对照原文", en: "Viewing source on right" },
  "knowledge.retrieval.directNoHitsTitle": { "zh-CN": "当前范围下没有匹配的已发布片段", en: "No matching published chunks in this scope" },
  "knowledge.retrieval.directNoHitsHelp": { "zh-CN": "可尝试调整关键词、切换为全部可访问知识库，或交由 Assistant 进行语义归纳检索。", en: "Try adjusting keywords, switching to all accessible knowledge bases, or asking Assistant." },
  "knowledge.retrieval.directBroadenScope": { "zh-CN": "切换为全部知识库", en: "Switch to all knowledge bases" },
  "knowledge.retrieval.splitAria": { "zh-CN": "引用来源原文预览", en: "Cited source document preview" },
  "knowledge.retrieval.splitTitle": { "zh-CN": "原文预览", en: "Source preview" },
  "knowledge.retrieval.splitChunkTag": { "zh-CN": "命中片段：{{chunkId}}", en: "Matched chunk: {{chunkId}}" },
  "knowledge.retrieval.splitOpenDocument": { "zh-CN": "打开完整文档页", en: "Open full document" },
  "knowledge.retrieval.splitClose": { "zh-CN": "关闭原文分栏", en: "Close source preview" },
  "knowledge.retrieval.splitLoading": { "zh-CN": "正在读取原文版本…", en: "Loading document revision…" },
  "knowledge.retrieval.splitError": { "zh-CN": "无法读取原文版本", en: "Unable to load source revision" },
  "knowledge.retrieval.pageTitle": { "zh-CN": "知识库检索", en: "Knowledge Retrieval" },
  "knowledge.retrieval.pageDescription": { "zh-CN": "通过 Assistant Bot 对话检索或直调片段检索接口查阅已发布且索引就绪的知识资料。", en: "Search published indexed knowledge via Assistant Bot chat or direct chunk retrieval API." },
} as const satisfies MessageCatalog;

export const messages = { ...autopilotMessages, ...managedChannelMessages, ...managedReleaseMessages, ...managedDetailMessages, ...autopilotFeedbackMessages, ...skybotCapabilitiesMessages, ...skybotSchedulesMessages, ...openApiKeysMessages, ...environmentBindingsMessages, ...developmentResourceUpgradeMessages, ...connectorMessages, ...connectorPersonalMessages, ...connectorMCPMessages, ...mcpToolMessages, ...mcpGatewayMessages, ...workspaceSettingsMessages, ...accountProfileMessages, ...onboardingMessages, ...onboardingGatewayMessages, ...modelSettingsMessages, ...coreFeatureTourMessages, ...userGuideMessages, ...coreMessages, ...commonMessages, ...chatMessages, ...workflowMessages, ...catalogMessages, ...workMessages, ...taskDeletionMessages, ...recallGraphMessages, ...employeeRecallMessages, ...skybotMemoryUxMessages, ...resourceCreationUxMessages, ...marketplaceRedesignMessages } as const;
export const messageCatalogs = [autopilotMessages, managedChannelMessages, managedReleaseMessages, managedDetailMessages, autopilotFeedbackMessages, skybotCapabilitiesMessages, skybotSchedulesMessages, openApiKeysMessages, environmentBindingsMessages,developmentResourceUpgradeMessages, connectorMessages, connectorPersonalMessages, connectorMCPMessages, workspaceSettingsMessages, accountProfileMessages, onboardingMessages, onboardingGatewayMessages, modelSettingsMessages, coreFeatureTourMessages, userGuideMessages, coreMessages, commonMessages, chatMessages, workflowMessages, catalogMessages, workMessages, taskDeletionMessages, recallGraphMessages, employeeRecallMessages, skybotMemoryUxMessages, resourceCreationUxMessages, marketplaceRedesignMessages] as const;

export type MessageKey = keyof typeof messages;
