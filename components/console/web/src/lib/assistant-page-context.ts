import { fallbackTranslator } from "./i18n";
import { translate, type Translator, type MessageKey } from "./i18n";
import type { AssistantFeature } from "./types";

type AssistantResourceKind =
  | "task" | "conversation" | "project" | "cowork_definition" | "cowork_run" | "cowork_service"
  | "knowledge_base" | "knowledge_project" | "flow" | "worknode" | "skill" | "mcp" | "agent"
  | "employee" | "environment" | "observability_run" | "observability_session" | "openapi_key" | "autopilot_agent" | "autopilot_session";

export type AssistantPageContext = {
  pageId: string;
  title: string;
  feature: AssistantFeature;
  description: string;
  suggestions: string[];
  help: string[];
  resources: Array<{ kind: AssistantResourceKind; id: string }>;
  view: Record<string, string>;
  links: Array<{ label: string; path: string }>;
};

type ContextInput = Omit<AssistantPageContext, "resources" | "view" | "links"> & Partial<Pick<AssistantPageContext, "resources" | "view" | "links">>;

const identifierPattern = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/;

function decoded(value: string | undefined) {
  if (!value) return "";
  try {
    const result = decodeURIComponent(value);
    return identifierPattern.test(result) ? result : "";
  } catch {
    return "";
  }
}

function resource(kind: AssistantResourceKind, value: string | undefined) {
  const id = decoded(value);
  return id ? [{ kind, id }] : [];
}

function workspaceLocation(pathname: string) {
  const match = /^\/w\/([^/]+)(?:\/(.*))?$/.exec(pathname);
  const workspaceId = decoded(match?.[1]);
  return { workspaceId, rest: match?.[2] ?? "" };
}

function workspacePath(workspaceId: string, suffix: string) {
  return workspaceId ? `/w/${encodeURIComponent(workspaceId)}/${suffix}` : "";
}

function link(label: string, path: string) {
  return path ? [{ label, path }] : [];
}

function mergeLinks(...groups: Array<Array<{ label: string; path: string }>>) {
  return groups.flat();
}

function page(input: ContextInput): AssistantPageContext {
  return { resources: [], view: {}, links: [], ...input, help: input.help ?? [] };
}

function readView(search: string, names: string[]) {
  const values: Record<string, string> = {};
  try {
    const params = new URLSearchParams(search);
    for (const name of names) {
      const value = params.get(name);
      if (value && isSafeViewValue(name, value)) values[name] = value;
    }
  } catch {
    // URLSearchParams is normally tolerant; keep page context usable on malformed input.
  }
  return values;
}

function isSafeViewValue(name: string, value: string) {
  if (["page", "depth", "maxNodes"].includes(name)) return /^\d{1,3}$/.test(value);
  if (["from", "to"].includes(name)) return /^\d{4}-\d{2}-\d{2}(?:T[0-9:.+-]+Z?)?$/.test(value);
  return identifierPattern.test(value);
}

const settingsHelp = (t: Translator = fallbackTranslator) => ([t("chat.assistantPageContext.afterMakingChangesInTheCorrespondingCategory"), t("chat.assistantPageContext.whenSavingOrLoadingFailsFirstCheck")]);
const taskHelp = (t: Translator = fallbackTranslator) => ([t("chat.assistantPageContext.firstFilterTheListByStatusAnd"), t("chat.assistantPageContext.theExecutionProgressRetryResultsAndFailure")]);
const coworkHelp = (t: Translator = fallbackTranslator) => ([t("chat.assistantPageContext.firstCheckTheDefinitionOnTheProcess"), t("chat.assistantPageContext.savingTheProcessDoesNotMeanSuccessful")]);
const observabilityHelp = (t: Translator = fallbackTranslator) => ([t("chat.assistantPageContext.firstFilterByScopeStatusAndWorkload"), t("chat.assistantPageContext.observedDataAreQueryResultsMissingOr")]);
const runtimeHelp = (t: Translator = fallbackTranslator) => ([t("chat.assistantPageContext.locateTheTargetTaskFromTheTask"), t("chat.assistantPageContext.whenTheEnvironmentIsNotReadyOr")]);
const knowledgeHelp = (t: Translator = fallbackTranslator) => ([t("chat.assistantPageContext.switchDocumentOrMapTagsInThe"), t("chat.assistantPageContext.publishingIndexingAndQualityIssuesAreSubject")]);
const workflowHelp = (t: Translator = fallbackTranslator) => ([t("chat.assistantPageContext.openASpecificWorkflowOrWorkNodeFrom"), t("chat.assistantPageContext.afterModifyingTheDefinitionPleaseSaveIt")]);
const marketplaceHelp = (t: Translator = fallbackTranslator) => ([t("chat.assistantPageContext.firstNarrowTheDirectoryByAssetType"), t("chat.assistantPageContext.theAvailabilityAndPublishingStatusOfMarket")]);
const connectorHelp = (t: Translator = fallbackTranslator) => ([t("chat.assistantPageContext.firstConfirmTheAuthorizationAndConfigurationOf"), t("chat.assistantPageContext.whenTheConnectionFailsPleaseCheckThe")]);

function unknown(pathname: string, t: Translator = fallbackTranslator) {
  return page({
    pageId: "unknown", title: t("chat.assistantPageContext.unrecognizedPage"), feature: "workspace",
    description: t("chat.assistantPageContext.theSpecificFusionConsolePageCannotBe"),
    suggestions: [t("chat.assistantPageContext.isThisAddressAValidConsoleRoute"), t("chat.assistantPageContext.whichWorkspacePageShouldIGoBack")],
    help: [t("chat.assistantPageContext.pleaseNavigateToAKnownPageFrom"), t("chat.assistantPageContext.thisContextDoesNotInferTheResource")],
    view: readView("", []),
    links: [],
  });
}

const settingsSections = (t: Translator = fallbackTranslator): Record<string, { pageId: string; title: string; description: string }> => ({
  "platform-members": { pageId: "settings.platform.members", title: t("assistant.routes.platformMembers"), description: t("chat.assistantPageContext.manageTeamMembersAndRoles") },
  profile: { pageId: "settings.account.profile", title: t("chat.assistantPageContext.profileSettings"), description: t("chat.assistantPageContext.maintainProfileAndDefaultPreferences") },
  organization: { pageId: "settings.account.organization", title: t("chat.assistantPageContext.personalOrganizationSettings"), description: t("chat.assistantPageContext.viewTheOrganizationsAPersonHasAccess") },
  usage: { pageId: "settings.account.usage", title: t("chat.assistantPageContext.personalUsageSettings"), description: t("chat.assistantPageContext.viewPersonalUsageAndQuotaInformation") },
  preferences: { pageId: "settings.account.preferences", title: t("chat.assistantPageContext.personalPreferences"), description: t("chat.assistantPageContext.setPersonalNotificationsAndAssistantDefaultBehavior") },
  "team-overview": { pageId: "settings.team.overview", title: t("chat.assistantPageContext.teamOverview"), description: t("chat.assistantPageContext.viewTeamMembersUsageAndModelGovernance") },
  "team-roster": { pageId: "settings.team.roster", title: t("chat.assistantPageContext.teamRoster"), description: t("chat.assistantPageContext.manageTeamMembersAndRoles") },
  "team-members": { pageId: "settings.team.members", title: t("chat.assistantPageContext.teamMemberSettings"), description: t("chat.assistantPageContext.viewTeamMemberPermissionsAndUsageAttribution") },
  "team-cost": { pageId: "settings.team.cost", title: t("chat.assistantPageContext.teamCostSettings"), description: t("chat.assistantPageContext.viewTeamUsageAndCostManagementInformation") },
  "team-models": { pageId: "settings.team.models", title: t("chat.assistantPageContext.teamModelSettings"), description: t("chat.assistantPageContext.modelStrategiesAvailableToTheManagementTeam") },
  "platform-workspace-policy": { pageId: "settings.platform.workspace-policy", title: t("agents.flows.runPolicy"), description: t("agents.flows.workspacePolicyDescription") },
  "platform-workspaces": { pageId: "settings.platform.workspaces", title: t("chat.assistantPageContext.platformWorkspaceManagement"), description: t("chat.assistantPageContext.managePlatformWorkspacesAndTheirLifecycle") },
  "platform-workspace-members": { pageId: "settings.platform.workspace-members", title: t("chat.assistantPageContext.platformWorkspaceMembers"), description: t("chat.assistantPageContext.manageMembersAndRolesInTheTarget") },
  "platform-workspace-llm": { pageId: "settings.platform.workspace-llm", title: t("chat.assistantPageContext.platformWorkspaceModelCredentials"), description: t("chat.assistantPageContext.viewTheSourceOfModelCredentialsFor") },
  "platform-workspace-sandbox": { pageId: "settings.platform.workspace-sandbox", title: t("chat.assistantPageContext.platformWorkspaceOperatingSpecifications"), description: t("chat.assistantPageContext.theRunningConfigurationIsManagedUniformlyIn") },
  "platform-workspace-provider": { pageId: "settings.platform.workspace-provider", title: t("chat.assistantPageContext.platformWorkspaceClusterAllocation"), description: t("chat.assistantPageContext.clusterConfigurationIsManagedUniformlyInThe") },
  "platform-knowledge-models": { pageId: "settings.platform.knowledge-models", title: t("chat.interface.knowledgeModels"), description: t("chat.assistantPageContext.configureThePlatformDefaultEmbeddingModel") },
  "platform-chat-agent": { pageId: "settings.platform.chat-agent", title: t("settings.modelSettings.chatAgentTitle"), description: t("settings.modelSettings.chatAgentDescription") },
  "platform-memory": { pageId: "settings.platform.memory", title: t("settings.modelSettings.memoryTitle"), description: t("settings.modelSettings.memoryDescription") },
  "platform-agent-cli": { pageId: "settings.platform.agent-cli", title: t("settings.modelSettings.agentCLITitle"), description: t("settings.modelSettings.agentCLIDescription") },
  "knowledge-models": { pageId: "settings.platform.knowledge-models", title: t("chat.interface.knowledgeModels"), description: t("chat.assistantPageContext.configureThePlatformDefaultEmbeddingModel") },
  "platform-im": { pageId: "settings.platform.im", title: t("chat.assistantPageContext.platformEnterpriseIM"), description: t("chat.assistantPageContext.configurePlatformBotsEnterpriseLoginsAndDocument") },
  "platform-ai-gateway": { pageId: "settings.platform.ai-gateway", title: t("chat.interface.aiGateway"), description: t("chat.assistantPageContext.unifiedManagementOfLLMAndEmbeddingAccess") },
  "platform-llm": { pageId: "settings.platform.ai-gateway", title: t("chat.interface.aiGateway"), description: t("chat.assistantPageContext.unifiedManagementOfLLMAndEmbeddingAccess") },
  "platform-embedding": { pageId: "settings.platform.ai-gateway", title: t("chat.interface.aiGateway"), description: t("chat.assistantPageContext.unifiedManagementOfLLMAndEmbeddingAccess") },
  embedding: { pageId: "settings.platform.ai-gateway", title: t("chat.interface.aiGateway"), description: t("chat.assistantPageContext.unifiedManagementOfLLMAndEmbeddingAccess") },
  "platform-git": { pageId: "settings.platform.git", title: t("chat.assistantPageContext.platformGitService"), description: t("chat.assistantPageContext.configureCodeHostingPlatformAccess") },
  "platform-sandbox": { pageId: "settings.platform.sandbox", title: t("chat.assistantPageContext.platformOperatingEnvironment"), description: t("chat.assistantPageContext.manageProviderClustersAndIndependentConfigurationsOf") },
  "platform-connectors": { pageId: "settings.platform.connectors", title: t("chat.assistantPageContext.platformConnectorManagement"), description: t("chat.assistantPageContext.manageConnectorsExposedToWorkspaces") },
  members: { pageId: "settings.members", title: t("chat.assistantPageContext.workspaceMembers"), description: t("chat.assistantPageContext.manageWorkspaceMembersInvitationsAndPermissions") },
  "agent-actions": { pageId: "settings.agent-actions", title: t("chat.assistantPageContext.fusionBotOperations"), description: t("chat.assistantPageContext.setTheMaximumAutomationLimitForThe") },
  connectors: { pageId: "settings.connectors", title: t("chat.assistantPageContext.enterpriseConnectivity"), description: t("chat.assistantPageContext.configureEnterpriseIdentityContentAndCallbackConnections") },
  gateways: { pageId: "settings.gateways", title: t("chat.assistantPageContext.modelGateway"), description: t("chat.assistantPageContext.configureEndpointsAndModelDirectories") },
  git: { pageId: "settings.git", title: t("chat.assistantPageContext.gitService"), description: t("chat.assistantPageContext.configureProviderAndInstanceDirectories") },
  sandbox: { pageId: "settings.sandbox", title: t("chat.interface.agentRuntime"), description: t("chat.assistantPageContext.configureDefaultImageAndResourcePolicies") },
});

function settingsHelpFor(pageId: string, t: Translator = fallbackTranslator) {
  if (pageId === "settings.platform.workspace-llm") return [t("chat.assistantPageContext.selectTheTargetWorkspaceFirstAndThen"), t("chat.assistantPageContext.whenTheCredentialSourceOrModelIs")];
  if (pageId === "settings.platform.knowledge-models") return [t("chat.assistantPageContext.firstMaintainAvailableEmbeddingModelsInAI"), t("chat.assistantPageContext.whenKnowledgeBaseIndexingFailsCheckThe")];
  if (pageId === "settings.platform.ai-gateway" || pageId === "settings.gateways") return [t("chat.assistantPageContext.configureTheEndpointsModelsAndCredentialsOf"), t("chat.assistantPageContext.whenAModelCallFailsCheckThe")];
  if (pageId.startsWith("settings.platform.workspace-")) return [t("chat.assistantPageContext.confirmTheOperationObjectThroughTheTarget"), t("chat.assistantPageContext.platformAdministratorsManageCrossWorkspaceConfigurationsOrdinary")];
  if (pageId.startsWith("settings.platform.")) return [t("chat.assistantPageContext.completeTheConfigurationInThePlatformCategory"), t("chat.assistantPageContext.whenThePlatformPermissionsAreInsufficientThe")];
  if (pageId.startsWith("settings.team.")) return [t("chat.assistantPageContext.firstSelectMembersCostsOrModelCategories"), t("chat.assistantPageContext.teamManagementRequiresTeamAdministratorPermissionsPlease")];
  if (pageId.startsWith("settings.account.")) return [t("chat.assistantPageContext.afterModifyingTheInformationPreferencesOrDefault"), t("chat.assistantPageContext.personalSettingsDoNotReplaceWorkspaceAnd")];
  if (pageId === "settings.members") return [t("chat.assistantPageContext.useMemberAndInvitationOperationsToMaintain"), t("chat.assistantPageContext.membersCannotBeManagedWithoutWorkspaceAdministrator")];
  if (pageId === "settings.agent-actions") return [t("chat.assistantPageContext.setTheUpperLimitOfFusionBot"), t("chat.assistantPageContext.pageSetupDoesNotReplaceSequentialConfirmations")];
  if (pageId === "settings.connectors") return connectorHelp(t);
  return settingsHelp(t);
}

function settingsContext(workspaceId: string, rest: string, search: string, t: Translator = fallbackTranslator) {
  const view = readView(search, ["section", "organization", "targetWorkspace", "tab", "version", "gateway", "runtimeTab"]);
  if (rest.startsWith("settings/environments")) return page({ pageId: "settings.environments", title: t("chat.assistantPageContext.environmentVariableSettings"), feature: "settings", description: t("chat.assistantPageContext.manageTheEnvironmentVariableConfigurationOfThe"), suggestions: [t("chat.assistantPageContext.howToAddEnvironmentVariables"), t("chat.assistantPageContext.whatToCheckWhenTheEnvironmentVariable")], help: [t("chat.assistantPageContext.saveTheVariableAfterAddingOrModifying"), t("chat.assistantPageContext.whenTheVariableIsNotValidCheck")], view, links: link(t("chat.assistantPageContext.settings"), workspacePath(workspaceId, "settings")) });
  const im = /^settings\/enterprise-im\/([^/]+)$/.exec(rest);
  if (im) return page({ pageId: "settings.enterprise-im", title: t("chat.assistantPageContext.enterpriseIMSettings"), feature: "settings", description: t("chat.assistantPageContext.configureEnterpriseIMProviderApplicationsCallbacksAnd"), suggestions: [t("chat.assistantPageContext.whatConfigurationIsRequiredForThisProvider"), t("chat.assistantPageContext.whatToCheckFirstWhenEnterpriseIM")], help: [t("chat.assistantPageContext.checkTheApplicationIdentityCallbackAddressAnd"), t("chat.assistantPageContext.savingTheConfigurationDoesNotMeanThat")], view: { ...view, ...(decoded(im[1]) ? { provider: decoded(im[1]) } : {}) }, links: link(t("chat.assistantPageContext.settings"), workspacePath(workspaceId, "settings")) });
  const aliases: Record<string, string> = { workspaces: "platform-workspaces", "enterprise-connectors": view.organization ? "members" : "platform-im", cost: "team-cost", models: "team-models", enterprise: "connectors", identity: "connectors", content: "connectors" };
  if (!view.organization) Object.assign(aliases, { connectors: "platform-im", gateways: "platform-ai-gateway", git: "platform-git", sandbox: "platform-sandbox", members: "team-roster" });
  const section = aliases[view.section] ?? (view.section || (view.organization ? "members" : ""));
  if (!section || section === "platform-home") return routePage("settings.organizations", "assistant.routes.organizationDirectory", "assistant.routes.organizationHelp", "assistant.routes.organizationHelp", "settings", t, { view });
  const definition = settingsSections(t)[section] ?? (view.organization ? settingsSections(t).members : undefined);
  if (definition) return page({ ...definition, feature: "settings", suggestions: [t("chat.assistantPageContext.whatCanBeConfiguredWith", { value1: definition.title }), t("chat.assistantPageContext.howToConfirmThatTheConfigurationTakes")], help: settingsHelpFor(definition.pageId, t), view, links: link(t("chat.assistantPageContext.setUpHomePage"), workspacePath(workspaceId, "settings")) });
  return page({ pageId: "settings.home", title: t("chat.assistantPageContext.settings"), feature: "settings", description: t("chat.assistantPageContext.goToWorkspacesTeamsPlatformsAndPersonal"), suggestions: [t("chat.assistantPageContext.inWhichSettingsCategoryShouldIComplete"), t("chat.assistantPageContext.isThisConfigurationManagedByTheWorkspace")], help: settingsHelp(t), view, links: link(t("chat.interface.fusionBot"), workspacePath(workspaceId, "chat")) });
}

/**
 * 将已知 Console 路由投影为助手可发送的最小页面语境。
 * 只保留页面定义的查询参数，避免把搜索文本、密钥或任意 URL 内容带入助手会话。
 */
export function resolveAssistantPageContext(pathname: string, search = "", t: Translator = fallbackTranslator): AssistantPageContext {
  const { workspaceId, rest } = workspaceLocation(pathname);
  if (!workspaceId) {
    if (pathname === "/login" || /^\/o\/[^/]+\/login$/.test(pathname)) return page({ pageId: "login", title: t("chat.assistantPageContext.login"), feature: "workspace", description: t("chat.assistantPageContext.logInToTheFusionConsole"), suggestions: [t("chat.assistantPageContext.howToTroubleshootWhenUnableToLog"), t("chat.assistantPageContext.whatOrganizationalLoginAddressDoINeed")], help: [t("chat.assistantPageContext.confirmTheOrganizationLoginAddressAndAccount"), t("chat.assistantPageContext.pleaseReferToThePagePromptsAnd")] });
    if (/^\/invite\/[^/]+$/.test(pathname)) return page({ pageId: "invite", title: t("chat.assistantPageContext.workspaceInvitation"), feature: "workspace", description: t("chat.assistantPageContext.acceptTheWorkspaceInvitation"), suggestions: [t("chat.assistantPageContext.whatDoINeedToConfirmBefore"), t("chat.assistantPageContext.whatToDoWhenTheInvitationLink")], help: [t("chat.assistantPageContext.checkTheOrganizationAndWorkspaceTheInvitation"), t("chat.assistantPageContext.theInvitationStatusIsSubjectToThe")] });
    if (pathname === "/account" || pathname === "/account/profile" || pathname === "/account/login-methods") return routePage("account.profile", "account.profileForm", "account.profileDescription", "assistant.routes.profileHelp", "settings", t, { links: [{ label: t("account.profileForm"), path: "/account/profile" }] });
    if (pathname === "/account/preferences") return page({ pageId: "account.preferences", title: t("account.personalPreferences"), feature: "settings", description: t("account.personalPreferencesDescription"), suggestions: [t("chat.assistantPageContext.howToAdjustAIWorkPreferences"), t("account.chatDetailModeHint")], help: [t("chat.assistantPageContext.preferencesOnlyAffectTheCurrentPersonalAccount"), t("account.preferencesDescription")], links: [{ label: t("account.personalPreferences"), path: "/account/preferences" }] });
    if (pathname === "/account" || pathname === "/account/ai-work-preferences") return page({ pageId: "account.ai-work-preferences", title: t("chat.assistantPageContext.aiWorkPreferences"), feature: "settings", description: t("chat.assistantPageContext.managePersonalAIWorkPreferences"), suggestions: [t("chat.assistantPageContext.howToAdjustAIWorkPreferences")], help: [t("chat.assistantPageContext.preferencesOnlyAffectTheCurrentPersonalAccount")], links: [{ label: t("chat.assistantPageContext.aiWorkPreferences"), path: "/account/ai-work-preferences" }] });
    return unknown(pathname, t);
  }

  const base = (suffix: string) => workspacePath(workspaceId, suffix);
  const additional = additionalPageContext(workspaceId, rest, search, t);
  if (additional) return additional;
  if (rest === "skybot/schedules") {
    return page({
      pageId: "skybot.schedules",
      title: t("skybot.schedules.pageTitle"),
      feature: "agentbot",
      description: t("skybot.schedules.pageDesc"),
      suggestions: [t("skybot.schedules.createWithChat"), t("skybot.schedules.detailLatestUpdate")],
      help: [t("skybot.schedules.pageDesc"), t("skybot.schedules.unattendedNote")],
      view: readView(search, ["schedule", "create", "conversation"]),
      links: link(t("chat.interface.fusionBot"), base("chat")),
    });
  }
  if (rest === "skybot") {
    const params = new URLSearchParams(search);
    params.set("section", "skybot");
    return employeeContext(workspaceId, "my-ai", params.toString(), t);
  }

  if (rest === "my-ai" || /^my-ai\/agents\/[^/]+$/.test(rest)) return employeeContext(workspaceId, rest, search, t);
  if (rest === "" || rest === "chat") {
    const view = readView(search, ["conversation", "project", "environment", "mode", "groupChat", "thread", "workspace", "employeeId", "projectRole", "panel", "threadView", "threadsView"]);
    if (view.groupChat) return routePage("groupchat.detail", "assistant.routes.groups", "assistant.routes.groupsDescription", "assistant.routes.groupHelp", "agentbot", t, { view, links: link(t("assistant.routes.groups"), base("group-chats")) });
    if (view.workspace === "1") return routePage("fusion-bot.thread", "assistant.routes.thread", "assistant.routes.threadDescription", "assistant.routes.chatHelp", "agentbot", t, { view, resources: [...resource("conversation", view.conversation), ...resource("project", view.project)] });
    return page({ pageId: "fusion-bot.chat", title: t("chat.interface.fusionBot"), feature: "agentbot", description: t("chat.assistantPageContext.talkToFusionBotAndCollaborateIn"), suggestions: [t("chat.assistantPageContext.helpMeSortOutTheNextSteps"), t("chat.assistantPageContext.whatTasksCanIDelegateToFusion")], help: [t("chat.assistantPageContext.theConversationWillBeSentOnlyAfter"), t("chat.assistantPageContext.limitTheSessionScopeThroughProjectAnd")], resources: [...resource("conversation", view.conversation), ...resource("project", view.project)], view, links: link(t("chat.assistantPageContext.task"), base("tasks")) });
  }

  if (rest === "tasks/new") return page({ pageId: "tasks.new", title: t("chat.assistantPageContext.createNewTask"), feature: "workflow", description: t("chat.assistantPageContext.createANewWorkspaceTask"), suggestions: [t("chat.assistantPageContext.helpMeWriteGoalsIntoActionableTasks"), t("chat.assistantPageContext.whatInputsAreRequiredForTheNew")], help: [t("chat.assistantPageContext.theNewPageDoesNotYetContain"), t("chat.assistantPageContext.donTIncludePasswordsTokensOrPrivate")], view: readView(search, ["tab", "projectId", "environment"]), links: link(t("chat.assistantPageContext.taskList"), base("tasks")) });
  let match = /^tasks\/([^/]+)\/observability$/.exec(rest);
  if (match) return page({ pageId: "tasks.observability", title: t("chat.assistantPageContext.taskObservability"), feature: "workflow", description: t("chat.assistantPageContext.viewObservabilityInformationAssociatedWithTheCurrent"), suggestions: [t("chat.assistantPageContext.whereDoesTheRunningLinkForThis"), t("chat.assistantPageContext.whichExecutionLogShouldILookAt")], help: observabilityHelp(t), resources: resource("task", match[1]), view: readView(search, ["tab", "range", "stage", "attempt"]), links: link(t("chat.assistantPageContext.taskDetails"), base(`tasks/${encodeURIComponent(decoded(match[1]))}`)) });
  match = /^tasks\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "tasks.detail", title: t("chat.assistantPageContext.taskDetails"), feature: "workflow", description: t("chat.assistantPageContext.viewTheInputExecutionProgressAndResults"), suggestions: [t("chat.assistantPageContext.atWhichStepIsThisTaskCurrently"), t("chat.assistantPageContext.howDoIContinueOrRerunThis")], help: taskHelp(t), resources: resource("task", match[1]), view: readView(search, ["tab", "version", "stage"]), links: mergeLinks(link(t("chat.assistantPageContext.taskList"), base("tasks")), link(t("chat.assistantPageContext.taskObservability"), base(`tasks/${encodeURIComponent(decoded(match[1]))}/observability`))) });
  if (rest === "tasks") return page({ pageId: "tasks.list", title: t("chat.assistantPageContext.task"), feature: "workflow", description: t("chat.assistantPageContext.browseAndCreateWorkspaceTasks"), suggestions: [t("chat.assistantPageContext.howToCreateAClearTask"), t("chat.assistantPageContext.howDoIFindFailedTasks")], help: taskHelp(t), view: readView(search, ["tab", "status", "page", "scope"]), links: link(t("chat.assistantPageContext.createNewTask"), base("tasks/new")) });

  if (rest === "development-environments" || rest === "local-machine") return page({ pageId: "development-environments.list", title: t("chat.assistantPageContext.developmentEnvironment"), feature: "workspace", description: t("chat.assistantPageContext.managesTheCurrentUserSPersistentDevelopment"), suggestions: [t("chat.assistantPageContext.howToStartTheDevelopmentEnvironment"), t("chat.assistantPageContext.howToTroubleshootWhenEnvironmentRecoveryFails")], help: [t("chat.assistantPageContext.eachUserUsesAPersistentDevelopmentEnvironment"), t("chat.assistantPageContext.credentialsFollowTheUserAndPasswordsOr")], view: readView(search, ["environment", "tab", "scope"]), links: link(t("chat.interface.fusionBot"), base("chat")) });

  if (rest === "agents/managed/new") return page({ pageId: "autopilot.managed.create", title: t("autopilot.editor.newTitle"), feature: "cowork", description: t("autopilot.agents.description"), suggestions: [t("autopilot.editor.basicDesc"), t("autopilot.editor.mcpDesc")], help: coworkHelp(t), view: readView(search, ["tab"]), links: link(t("autopilot.nav.managedAgents"), base("agents/managed")) });
  match = /^agents\/managed\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "autopilot.managed.detail", title: t("autopilot.agents.title"), feature: "cowork", description: t("autopilot.agents.description"), suggestions: [t("autopilot.editor.mcpDesc"), t("autopilot.editor.channelsDesc")], help: coworkHelp(t), resources: resource("autopilot_agent", match[1]), view: readView(search, ["tab"]), links: mergeLinks(link(t("autopilot.nav.managedAgents"), base("agents/managed")), link(t("autopilot.nav.sessions"), base("agents/sessions"))) });
  if (rest === "agents/managed") return page({ pageId: "autopilot.managed", title: t("autopilot.agents.title"), feature: "cowork", description: t("autopilot.agents.description"), suggestions: [t("autopilot.agents.create"), t("autopilot.nav.sessions")], help: coworkHelp(t), view: readView(search, ["status", "page"]), links: mergeLinks(link(t("autopilot.agents.create"), base("agents/managed/new")), link(t("autopilot.nav.sessions"), base("agents/sessions"))) });
  match = /^agents\/sessions\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "autopilot.sessions.detail", title: t("autopilot.sessionDetail.title"), feature: "cowork", description: t("autopilot.sessions.description"), suggestions: [t("autopilot.sessionDetail.approvalDesc"), t("autopilot.sessionDetail.timelineTitle")], help: coworkHelp(t), resources: resource("autopilot_session", match[1]), links: link(t("autopilot.nav.sessions"), base("agents/sessions")) });
  if (rest === "agents/sessions") return page({ pageId: "autopilot.sessions", title: t("autopilot.sessions.title"), feature: "cowork", description: t("autopilot.sessions.description"), suggestions: [t("autopilot.sessions.start"), t("autopilot.nav.managedAgents")], help: coworkHelp(t), view: readView(search, ["agentId", "status", "page"]), links: link(t("autopilot.nav.managedAgents"), base("agents/managed")) });

  if (rest === "agents/environments") return page({ pageId: "cowork.environments", title: t("chat.assistantPageContext.fusionAgentsEnvironment"), feature: "cowork", description: t("chat.assistantPageContext.browseAvailableEnvironmentsForFusionAgents"), suggestions: [t("chat.assistantPageContext.howDoIChooseAnEnvironmentFor"), t("chat.assistantPageContext.howToViewEnvironmentDetails")], help: coworkHelp(t), view: readView(search, ["tab", "scope"]), links: link(t("chat.assistantPageContext.fusionAgentsProcess"), base("agents/flows")) });
  match = /^agents\/flows\/([^/]+)\/run$/.exec(rest);
  if (match) return page({ pageId: "cowork.flows.run", title: t("agents.action.run"), feature: "cowork", description: t("chat.assistantPageContext.viewTheStatusAndEventsOfA"), suggestions: [t("chat.assistantPageContext.whatAreTheInputsAndOutputsOf"), t("chat.assistantPageContext.howToLocateRunInputAndOutput")], help: coworkHelp(t), resources: [...resource("cowork_definition", match[1]), ...resource("cowork_run", new URLSearchParams(search).get("runId") ?? undefined)], view: readView(search, ["trial"]), links: link(t("automation.run.edit"), base(`agents/flows/${match[1]}`)) });
  if (rest === "agents/flows/new") return page({ pageId: "cowork.flows.create", title: t("agents.flows.create"), feature: "cowork", description: t("chat.assistantPageContext.editFusionAgentsProcessDefinitionsAndWorkNode"), suggestions: [t("chat.assistantPageContext.howToCreateANewFusionAgents")], help: coworkHelp(t), view: readView(search, ["method", "tab", "version"]), links: link(t("chat.assistantPageContext.processList"), base("agents/flows")) });
  match = /^agents\/flows\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "cowork.flows.detail", title: t("chat.assistantPageContext.fusionAgentsProcess"), feature: "cowork", description: t("chat.assistantPageContext.editFusionAgentsProcessDefinitionsAndWorkNode"), suggestions: [t("chat.assistantPageContext.whatAreTheInputsAndOutputsOf"), t("chat.assistantPageContext.howShouldIAdjustTheWorkNode")], help: coworkHelp(t), resources: resource("cowork_definition", match[1]), view: readView(search, ["tab", "version"]), links: mergeLinks(link(t("chat.assistantPageContext.processList"), base("agents/flows")), link(t("chat.assistantPageContext.operationRecord"), base("agents/runs"))) });
  if (rest === "agents/flows") return page({ pageId: "cowork.flows", title: t("chat.assistantPageContext.fusionAgentsProcess"), feature: "cowork", description: t("chat.assistantPageContext.browseAndManageFusionAgentsProcesses"), suggestions: [t("chat.assistantPageContext.howToCreateANewFusionAgents"), t("chat.assistantPageContext.howToViewTheRunningRecordsOf")], help: coworkHelp(t), view: readView(search, ["tab", "scope", "status", "page"]), links: link(t("chat.assistantPageContext.createNewProcess"), base("agents/flows")) });
  match = /^agents\/runs\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "cowork.runs.detail", title: t("chat.assistantPageContext.fusionAgentsOperationDetails"), feature: "cowork", description: t("chat.assistantPageContext.viewTheStatusAndEventsOfA"), suggestions: [t("chat.assistantPageContext.atWhichStepDidThisRunFail"), t("chat.assistantPageContext.howToLocateRunInputAndOutput")], help: coworkHelp(t), resources: resource("cowork_run", match[1]), view: readView(search, ["tab"]), links: link(t("chat.assistantPageContext.operationRecord"), base("agents/runs")) });
  if (rest === "agents/runs") return page({ pageId: "cowork.runs", title: t("chat.assistantPageContext.fusionAgentsRunningRecords"), feature: "cowork", description: t("chat.assistantPageContext.browseTheRunHistoryOfFusionAgents"), suggestions: [t("chat.assistantPageContext.howToFilterFailedRuns"), t("chat.assistantPageContext.howDoIOpenARunDetails")], help: coworkHelp(t), view: readView(search, ["flow", "status", "page", "scope"]), links: link(t("chat.assistantPageContext.fusionAgentsProcess"), base("agents/flows")) });
  if (rest === "cowork/dashboard") return page({ pageId: "cowork.dashboard", title: t("chat.assistantPageContext.fusionAgentsDashboard"), feature: "cowork", description: t("chat.assistantPageContext.overviewOfFusionAgentsProcessesAndOperations"), suggestions: [t("chat.assistantPageContext.whichFusionAgentsAreCurrentlyRunningThat"), t("chat.assistantPageContext.whereShouldICreateTheProcess")], help: coworkHelp(t), view: readView(search, ["range", "scope"]), links: link(t("chat.assistantPageContext.fusionAgentsProcess"), base("agents/flows")) });
  if (rest === "cowork/connectors") return page({ pageId: "cowork.connectors", title: t("chat.assistantPageContext.fusionAgentsConnector"), feature: "cowork", description: t("chat.assistantPageContext.thisIsTheCapabilityEntryPointFor"), suggestions: [t("chat.assistantPageContext.howToChooseMCPCapabilities"), t("chat.assistantPageContext.whatToCheckWhenMCPConnectionFails")], help: connectorHelp(t), links: link(t("chat.assistantPageContext.mcpMarket"), base("marketplace?type=mcp")) });

  match = /^observability\/session\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "observability.session", title: t("chat.assistantPageContext.observationSession"), feature: "workspace", description: t("chat.assistantPageContext.viewTheTimingAndEventsOfAn"), suggestions: [t("chat.assistantPageContext.whereDoesTheExceptionOccurForThis"), t("chat.assistantPageContext.howToRelateToSpecificOperation")], help: observabilityHelp(t), resources: resource("observability_session", match[1]), view: readView(search, ["tab", "range"]), links: link(t("chat.assistantPageContext.runObservations"), base("observability")) });
  match = /^observability\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "observability.run", title: t("chat.assistantPageContext.observationOperationDetails"), feature: "workspace", description: t("chat.assistantPageContext.viewObservationDetailsForARun"), suggestions: [t("chat.assistantPageContext.whereIsTheErrorInThisOperation"), t("chat.assistantPageContext.whichSessionShouldIView")], help: observabilityHelp(t), resources: resource("observability_run", match[1]), view: readView(search, ["tab", "range", "view", "workNodeId", "attempt", "spanId", "traceId"]), links: link(t("chat.assistantPageContext.runObservations"), base("observability")) });
  if (rest === "observability") return page({ pageId: "observability.runs", title: t("chat.assistantPageContext.runObservations"), feature: "workspace", description: t("chat.assistantPageContext.browseWorkspaceRunAndSessionObservationData"), suggestions: [t("chat.assistantPageContext.howToFilterFailedRuns"), t("chat.assistantPageContext.whichIndicatorsAreWorthLookingAtFirst")], help: observabilityHelp(t), view: readView(search, ["scope", "range", "workload", "model", "status", "page", "metric", "from", "to"]), links: link(t("chat.assistantPageContext.task"), base("tasks")) });
  if (/^runtimes\/[^/]+\/(terminal|agent)$/.test(rest)) return page({ pageId: rest.endsWith("/agent") ? "runtimes.legacy-agent" : "runtimes.terminal", title: rest.endsWith("/agent") ? t("chat.assistantPageContext.taskAgentOldEntrance") : t("chat.assistantPageContext.taskTerminal"), feature: "workspace", description: rest.endsWith("/agent") ? t("chat.assistantPageContext.thisIsTheReservedTaskAgentEntrance") : t("chat.assistantPageContext.viewTheTerminalInTheEnvironmentWhere"), suggestions: [t("chat.assistantPageContext.howToTroubleshootWhenTheTerminalCannot"), t("chat.assistantPageContext.howDoIGetBackToTask")], help: runtimeHelp(t), resources: resource("task", rest.split("/")[1]), links: link(t("chat.assistantPageContext.taskDetails"), base(`tasks/${encodeURIComponent(decoded(rest.split("/")[1]))}`)) });
  match = /^runtimes\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "runtimes.task", title: t("chat.assistantPageContext.taskExecutionEnvironment"), feature: "workspace", description: t("chat.assistantPageContext.viewTheRunningEnvironmentAssociatedWithThe"), suggestions: [t("chat.assistantPageContext.whyIsTheOperatingEnvironmentNotReady"), t("chat.assistantPageContext.howToOpenTaskDetails")], help: runtimeHelp(t), resources: resource("task", match[1]), view: readView(search, ["tab"]), links: link(t("chat.assistantPageContext.taskDetails"), base(`tasks/${encodeURIComponent(decoded(match[1]))}`)) });
  if (rest === "runtimes") return page({ pageId: "runtimes.list", title: t("chat.assistantPageContext.operatingEnvironment"), feature: "workspace", description: t("chat.assistantPageContext.browseTheWorkspaceTaskExecutionEnvironment"), suggestions: [t("chat.assistantPageContext.howToFindTheRunningEnvironmentOf"), t("chat.assistantPageContext.whatShouldYouCheckFirstWhenThe_f5beb4")], help: runtimeHelp(t), view: readView(search, ["tab", "status", "page"]), links: link(t("chat.assistantPageContext.task"), base("tasks")) });

  if (rest === "knowledge/search") {
    const view = readView(search, ["mode", "conversation", "knowledgeBaseId"]);
    return page({
      pageId: "knowledge.search",
      title: t("knowledge.retrieval.pageTitle"),
      feature: "knowledge",
      description: t("knowledge.retrieval.pageDescription"),
      suggestions: [t("knowledge.retrieval.suggestSandbox"), t("knowledge.retrieval.suggestAuthz"), t("knowledge.retrieval.suggestPublish")],
      help: knowledgeHelp(t),
      resources: resource("knowledge_base", view.knowledgeBaseId),
      view,
      links: link(t("chat.assistantPageContext.knowledgeBaseDirectory"), base("knowledge")),
    });
  }
  if (rest === "knowledge/quality") return page({ pageId: "knowledge.quality", title: t("chat.assistantPageContext.knowledgeQuality"), feature: "knowledge", description: t("chat.assistantPageContext.reviewTheQualityAndIndexingIssuesOf"), suggestions: [t("chat.assistantPageContext.howToHandleIndexFailure"), t("chat.assistantPageContext.whichKnowledgeBaseShouldICheckFirst")], help: knowledgeHelp(t), view: readView(search, ["tab", "scope", "status"]), links: link(t("chat.assistantPageContext.knowledgeBase"), base("knowledge")) });
  match = /^knowledge\/bases\/([^/]+)$/.exec(rest);
  if (match) {
    const view = readView(search, ["tab", "documentId", "revisionId", "depth", "maxNodes"]);
    const graph = view.tab === "graph";
    return page({ pageId: graph ? "knowledge.base.graph" : "knowledge.base.documents", title: graph ? t("chat.assistantPageContext.knowledgeGraph") : t("chat.assistantPageContext.knowledgeBaseDocumentation"), feature: "knowledge", description: graph ? t("chat.assistantPageContext.exploreTheEntitiesAndRelationshipsOfThe") : t("chat.assistantPageContext.manageDocumentsVersionsAndAccessRightsFor"), suggestions: graph ? [t("chat.assistantPageContext.howToUnderstandTheRelationshipsInThe"), t("chat.assistantPageContext.howToGoBackToTheDocument")] : [t("chat.assistantPageContext.howDoIPublishOrFixA"), t("chat.assistantPageContext.howToViewTheKnowledgeGraph")], help: knowledgeHelp(t), resources: resource("knowledge_base", match[1]), view, links: link(t("chat.assistantPageContext.knowledgeBaseDirectory"), base("knowledge")) });
  }
  match = /^knowledge\/projects\/([^/]+)\/decisions$/.exec(rest);
  if (match) return page({ pageId: "knowledge.project.decisions", title: t("chat.assistantPageContext.knowledgeProjectDecisionMaking"), feature: "knowledge", description: t("chat.assistantPageContext.viewDecisionRecordsForKnowledgeProjects"), suggestions: [t("chat.assistantPageContext.whatDocumentedDecisionsWereMadeOnThis"), t("chat.assistantPageContext.howDoIGetBackToThe")], help: knowledgeHelp(t), resources: resource("knowledge_project", match[1]), view: readView(search, ["tab", "version"]), links: link(t("chat.assistantPageContext.knowledgeProject"), base(`knowledge/projects/${encodeURIComponent(decoded(match[1]))}`)) });
  match = /^knowledge\/projects\/([^/]+)\/pages\/.+$/.exec(rest);
  if (match) return page({ pageId: "knowledge.project.document", title: t("chat.assistantPageContext.knowledgeProjectDocumentation"), feature: "knowledge", description: t("chat.assistantPageContext.viewTheDocumentationPageInTheKnowledge"), suggestions: [t("chat.assistantPageContext.howCanIBrowseTheDocumentationFor"), t("chat.assistantPageContext.whereCanIViewTheVersionOf")], help: knowledgeHelp(t), resources: resource("knowledge_project", match[1]), view: readView(search, ["tab", "version"]), links: link(t("chat.assistantPageContext.knowledgeProject"), base(`knowledge/projects/${encodeURIComponent(decoded(match[1]))}`)) });
  match = /^knowledge\/projects\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "knowledge.project", title: t("chat.assistantPageContext.knowledgeProject"), feature: "knowledge", description: t("chat.assistantPageContext.viewTheDocumentationAndStructureOfThe"), suggestions: [t("chat.assistantPageContext.howDoIViewProjectDocumentation"), t("chat.assistantPageContext.whereDoProjectDecisionsComeFrom")], help: knowledgeHelp(t), resources: resource("knowledge_project", match[1]), view: readView(search, ["tab", "version"]), links: mergeLinks(link(t("chat.assistantPageContext.projectDecisions"), base(`knowledge/projects/${encodeURIComponent(decoded(match[1]))}/decisions`)), link(t("chat.assistantPageContext.knowledgeBaseDirectory"), base("knowledge"))) });
  if (rest === "knowledge") return page({ pageId: "knowledge.home", title: t("chat.assistantPageContext.knowledgeBase"), feature: "knowledge", description: t("chat.assistantPageContext.browseCreateAndSearchKnowledgeBases"), suggestions: [t("chat.assistantPageContext.howToCreateAKnowledgeBase"), t("chat.assistantPageContext.howToFindExistingKnowledge")], help: knowledgeHelp(t), view: readView(search, ["view", "scope", "create"]), links: link(t("chat.assistantPageContext.knowledgeQuality"), base("knowledge/quality")) });

  match = /^flows\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "flows.detail", title: t("chat.assistantPageContext.workflowDetails"), feature: "workflow", description: t("chat.assistantPageContext.viewAndEditWorkflowDefinitions"), suggestions: [t("chat.assistantPageContext.whatStepsDoesThisWorkflowContain"), t("resourceLifecycle.savedImmediately")], help: workflowHelp(t), resources: resource("flow", match[1]), view: readView(search, ["tab", "version"]), links: link(t("chat.assistantPageContext.workflow"), base("flows")) });
  if (rest === "flows") return page({ pageId: "flows.list", title: t("chat.assistantPageContext.workflow"), feature: "workflow", description: t("chat.assistantPageContext.browseTheWorkflowInTheCurrentWorkspace"), suggestions: [t("chat.assistantPageContext.howToFindReusableWorkflows"), t("chat.assistantPageContext.howDoIViewWorkflowDetails")], help: workflowHelp(t), view: readView(search, ["tab", "scope", "page"]), links: link("WorkNode", base("worknodes")) });
  match = /^worknodes\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "worknodes.detail", title: t("chat.assistantPageContext.worknodeDetails"), feature: "workflow", description: t("chat.assistantPageContext.viewAndEditWorkNodeDefinitions"), suggestions: [t("chat.assistantPageContext.whatCapabilitiesDoesThisWorkNodeUse"), t("resourceLifecycle.savedImmediately")], help: workflowHelp(t), resources: resource("worknode", match[1]), view: readView(search, ["tab", "version"]), links: link("WorkNode", base("worknodes")) });
  if (rest === "worknodes") return page({ pageId: "worknodes.list", title: "WorkNode", feature: "workflow", description: t("chat.assistantPageContext.browseTheWorkNodesOfTheCurrentWorkspace"), suggestions: [t("chat.assistantPageContext.howToChooseTheRightWorkNode"), t("chat.assistantPageContext.howToOpenWorkNodeDetails")], help: workflowHelp(t), view: readView(search, ["tab", "scope", "page"]), links: link(t("chat.assistantPageContext.workflow"), base("flows")) });

  match = /^marketplace\/flows\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "marketplace.flow", title: t("chat.assistantPageContext.marketWorkflowDetails"), feature: "marketplace", description: t("chat.assistantPageContext.viewWorkflowAssetsInTheMarketplace"), suggestions: [t("chat.assistantPageContext.howToUseThisWorkflow"), t("resourceLifecycle.savedImmediately")], help: marketplaceHelp(t), resources: resource("flow", match[1]), view: readView(search, ["tab"]), links: link(t("chat.assistantPageContext.market"), base("marketplace")) });
  match = /^marketplace\/worknodes\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "marketplace.worknode", title: t("chat.assistantPageContext.marketWorkNodeDetails"), feature: "marketplace", description: t("chat.assistantPageContext.viewWorkNodeAssetsInTheMarketplace"), suggestions: [t("chat.assistantPageContext.howToUseThisWorkNode"), t("resourceLifecycle.savedImmediately")], help: marketplaceHelp(t), resources: resource("worknode", match[1]), view: readView(search, ["tab"]), links: link(t("chat.assistantPageContext.market"), base("marketplace")) });
  match = /^marketplace\/agents\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "marketplace.agent", title: t("chat.assistantPageContext.marketAgentDetails"), feature: "marketplace", description: t("chat.assistantPageContext.viewAgentAssetsInTheMarket"), suggestions: [t("chat.assistantPageContext.whatTasksIsThisAgentSuitableFor"), t("resourceLifecycle.savedImmediately")], help: marketplaceHelp(t), resources: resource("agent", match[1]), view: readView(search, ["tab"]), links: link(t("chat.assistantPageContext.market"), base("marketplace")) });
  match = /^marketplace\/skills\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "marketplace.skill", title: t("chat.assistantPageContext.marketSkillDetails"), feature: "marketplace", description: t("chat.assistantPageContext.viewSkillAssetsInTheMarket"), suggestions: [t("chat.assistantPageContext.whatAreTheInputAndOutputOf"), t("resourceLifecycle.savedImmediately")], help: marketplaceHelp(t), resources: resource("skill", match[1]), view: readView(search, ["tab"]), links: link(t("chat.assistantPageContext.market"), base("marketplace")) });
  match = /^marketplace\/mcps\/([^/]+)$/.exec(rest);
  if (match) return page({ pageId: "marketplace.mcp", title: t("chat.assistantPageContext.marketMCPDetails"), feature: "marketplace", description: t("chat.assistantPageContext.viewMCPAssetsInTheMarket"), suggestions: [t("chat.assistantPageContext.whatConfigurationIsRequiredForThisMCP"), t("resourceLifecycle.savedImmediately")], help: marketplaceHelp(t), resources: resource("mcp", match[1]), view: readView(search, ["tab"]), links: link(t("chat.assistantPageContext.market"), base("marketplace")) });
  if (rest === "marketplace") {
    const view = readView(search, ["type", "scope", "filter", "view", "page"]);
    const labels: Record<string, string> = { agent: "Agent", flow: t("chat.assistantPageContext.workflow"), worknode: "WorkNode", skill: "Skill", mcp: "MCP" };
    const assetType = labels[view.type ?? ""];
    return page({ pageId: assetType ? `marketplace.catalog.${view.type}` : "marketplace.catalog", title: assetType ? t("chat.assistantPageContext.market_07a1fd", { value1: assetType }) : t("chat.assistantPageContext.market"), feature: "marketplace", description: assetType ? t("chat.assistantPageContext.browseTheAssetsInTheMarket", { value1: assetType }) : t("chat.assistantPageContext.browseWorkflowWorkNodeAgentSkillMCPAnd"), suggestions: assetType ? [t("chat.assistantPageContext.howToSelectThis", { value1: assetType }), t("catalogLifecycle.inspectResource", { resource: assetType })] : [t("chat.assistantPageContext.whichMarketAssetShouldIChoose"), t("chat.assistantPageContext.howToFindReusableSkillsOrMCPs")], help: marketplaceHelp(t), view, links: link("WorkNode", base("worknodes")) });
  }
  if (rest === "connectors") return page({ pageId: "connectors", title: t("chat.assistantPageContext.connector"), feature: "settings", description: t("chat.assistantPageContext.browseTheConnectorsAvailableInTheCurrent"), suggestions: [t("chat.assistantPageContext.howDoesThisConnectorNeedToBe"), t("chat.assistantPageContext.whatToCheckWhenAConnectorIs")], help: connectorHelp(t), view: readView(search, ["tab", "scope"]), links: link(t("chat.assistantPageContext.settings"), base("settings")) });
  if (rest === "my-memory") return page({ pageId: "personal-memory", title: t("chat.assistantPageContext.personalMemory"), feature: "workspace", description: t("chat.assistantPageContext.viewAndManagePersonalMemoryAndLanguage"), suggestions: [t("chat.assistantPageContext.howToCheckPersonalMemoryRules"), t("chat.assistantPageContext.howToDealWithInaccurateMemories")], help: [t("chat.assistantPageContext.personalMemoriesBelongToTheCurrentUser"), t("chat.assistantPageContext.pleaseCheckTheRealTimeProcessingStatus")], view: readView(search, ["view", "tab", "scope"]), links: link(t("chat.interface.fusionBot"), base("chat")) });
  if (rest.startsWith("settings")) return settingsContext(workspaceId, rest, search, t);
  return unknown(pathname, t);
}

/** 员工定义和已雇用的员工实例使用不同资源种类；这里只附加页面语境，不授予操作权限。 */
function employeeContext(workspaceId: string, rest: string, search: string, t: Translator): AssistantPageContext {
  const view = readView(search, ["section", "employee", "train", "tab", "create", "operation", "operationEmployee", "scope", "filter", "page", "pageSize", "from"]);
  const marketPath = workspacePath(workspaceId, "my-ai?section=market");
  const links = mergeLinks(link(t("employee.catalog.market"), marketPath), link(t("employee.catalog.create"), workspacePath(workspaceId, "my-ai/agents/new")));
  const common = { feature: "agentbot" as const, view, links };
  if (rest === "my-ai/agents/new") return page({ ...common, pageId: "employees.create", title: t("employee.catalog.create"),
    description: t("employee.assistant.createDescription"), suggestions: [t("employee.assistant.createQuestion"), t("employee.assistant.capabilitiesQuestion")],
    help: [t("employee.assistant.createHelp"), t("resourceLifecycle.savedImmediately")] });
  if (rest !== "my-ai") return page({ ...common, pageId: "employees.definition", title: t("employee.assistant.definitionTitle"),
    description: t("employee.assistant.definitionDescription"), suggestions: [t("employee.assistant.definitionQuestion"), t("employee.assistant.capabilitiesQuestion")],
    help: [t("resourceLifecycle.savedImmediately"), t("employee.assistant.statusHelp")], resources: [...resource("agent", rest.split("/")[2]), ...resource("employee", view.employee)] });
  if (["market", "creations"].includes(view.section)) return page({ ...common, view: { ...view, ...(view.section === "creations" ? { filter: "mine" } : {}) }, pageId: "employees.market", title: t("employee.catalog.market"),
    description: t("employee.catalog.marketDescription"), suggestions: [t("employee.assistant.marketQuestion"), t("employee.assistant.filterQuestion")],
    help: [t("employee.assistant.marketHelp"), t("resourceLifecycle.savedImmediately")] });
  if (["skybot", "about-me", "memory"].includes(view.section) || !view.employee && !view.train && !view.create && !view.operation) return page({ ...common, pageId: "employees.skybot", title: t("employee.platform.skybot"),
    description: t("product.employees.description"), suggestions: [t("employee.assistant.skybotQuestion"), t("employee.assistant.employeeQuestion")],
    help: [t("employee.assistant.skybotHelp"), t("employee.assistant.statusHelp")] });
  if (view.train || view.create === "experience" || view.operation) return page({ ...common, pageId: "employees.formation", title: t("formationFlow.title"),
    description: t("formationFlow.description"), suggestions: [t("authoring.request", { field: t("formationFlow.goal") })],
    help: [t("formationFlow.goalHint"), t("formationFlow.credentials")], resources: resource("employee", view.train || view.operationEmployee) });
  return page({ ...common, pageId: "employees.detail", title: t("employee.assistant.employeeTitle"), description: t("employee.assistant.employeeDescription"),
    suggestions: [t("employee.assistant.employeeQuestion"), t("employee.assistant.definitionQuestion")],
    help: [t("employee.assistant.employeeHelp"), t("employee.assistant.statusHelp")], resources: resource("employee", view.employee) });
}

function routePage(pageId: string, title: MessageKey, description: MessageKey, help: MessageKey, feature: AssistantFeature, t: Translator, details: Partial<AssistantPageContext> = {}) {
  return page({ pageId, title: t(title), description: t(description), feature, help: [t(help), t("assistant.routes.status")], suggestions: [t("assistant.routes.howUse"), t("assistant.routes.checkState")], ...details });
}

function additionalPageContext(workspaceId: string, rest: string, search: string, t: Translator): AssistantPageContext | undefined {
  const sync = knowledgeSyncPageContext(workspaceId, rest, search, t);
  if (sync) return sync;
  const view = readView(search, ["tab", "scope", "status", "page", "version", "edit", "section", "project", "agent", "range", "source", "state", "sort"]);
  const base = (path: string) => workspacePath(workspaceId, path);
  const simple: Record<string, [string, MessageKey, MessageKey, MessageKey, AssistantFeature]> = {
    "personal-environment": ["personal-environment", "environment.bindings.personalTitle", "environment.bindings.personalDescription", "environment.bindings.referenceHelp", "settings"],
    overview: ["work.overview", "workOverview.title", "workOverview.description", "assistant.routes.overviewHelp", "workflow"],
    inbox: ["work.inbox", "workOverview.inbox", "coordination.description", "assistant.routes.inboxHelp", "workflow"],
    "group-chats": ["groupchat.list", "assistant.routes.groups", "assistant.routes.groupsDescription", "assistant.routes.groupHelp", "agentbot"],
    "agents/inbox": ["cowork.inbox", "assistant.routes.automationInbox", "assistant.routes.automationHelp", "assistant.routes.automationHelp", "cowork"],
    "marketplace/mcps/new": ["marketplace.mcp.create", "assistant.routes.mcpCreate", "assistant.routes.mcpHelp", "assistant.routes.mcpHelp", "marketplace"],
    "agents/connections": ["cowork.connections", "automation.notify.connections", "automation.notify.description", "assistant.routes.notificationHelp", "cowork"],
  };
  const spec = simple[rest];
  if (spec) return routePage(...spec, t, { view });
  if (rest === "workspace-settings") {
    const workspaceSections = {
      basic: ["workspace-settings.basic", "workspaceSettings.basic", "workspaceSettings.basicDescription"],
      members: ["workspace-settings.members", "workspaceSettings.members", "workspaceSettings.membersDescription"],
      models: ["workspace-settings.models", "workspaceSettings.models", "workspaceSettings.modelsDescription"],
      credentials: ["workspace-settings.credentials", "workspaceSettings.credentials", "assistant.routes.workspaceCredentialsDescription"],
      policy: ["workspace-settings.policy", "workspaceSettings.policy", "workspaceSettings.policyDescription"],
    } as const satisfies Record<string, readonly [string, MessageKey, MessageKey]>;
    const section = (Object.hasOwn(workspaceSections, view.section) ? view.section : "basic") as keyof typeof workspaceSections;
    const [pageId, titleKey, descriptionKey] = workspaceSections[section];
    return routePage(pageId, titleKey, descriptionKey, "assistant.routes.workspaceHelp", "settings", t, { view: { ...view, section } });
  }
  const keyMatch = /^openapi-keys(?:\/(new|([^/]+)(\/edit)?))?$/.exec(rest);
  if (keyMatch) {
    const mode = keyMatch[1] === "new" ? "new" : keyMatch[3] ? "edit" : keyMatch[2] ? "detail" : "list";
    const titleKey = mode === "new" ? "openApiKeys.createTitle" : mode === "edit" ? "openApiKeys.editTitle" : "openApiKeys.title";
    const descKey = mode === "new" ? "openApiKeys.assistant.newDesc" : mode === "edit" ? "openApiKeys.assistant.editDesc" : mode === "detail" ? "openApiKeys.assistant.detailDesc" : "openApiKeys.assistant.listDesc";
    const res = keyMatch[2] && keyMatch[1] !== "new" ? resource("openapi_key", keyMatch[2]) : [];
    return page({
      pageId: `openapi-keys.${mode}`,
      title: t(titleKey),
      description: t(descKey),
      feature: "settings",
      view,
      resources: res,
      suggestions: [t("openApiKeys.assistant.suggest1"), t("openApiKeys.assistant.suggest2")],
      help: [t("openApiKeys.assistant.help"), t("assistant.routes.status")],
      links: link(t("openApiKeys.title"), base("openapi-keys")),
    });
  }
  let match = /^observability\/([^/]+)\/(context|worknodes\/([^/]+))$/.exec(rest);
  if (match) return routePage(match[3] ? "observability.worknode" : "observability.context", match[3] ? "assistant.routes.observationNode" : "assistant.routes.observationContext", "assistant.routes.observationHelp", "assistant.routes.observationHelp", "workspace", t, { view: { ...view, ...(decoded(match[3]) ? { workNodeId: decoded(match[3]) } : {}) }, resources: resource("observability_run", match[1]), links: link(t("chat.assistantPageContext.observationOperationDetails"), base(`observability/${encodeURIComponent(decoded(match[1]))}`)) });
  match = /^knowledge\/bases\/([^/]+)\/documents\/([^/]+)$/.exec(rest);
  if (match) return routePage("knowledge.document", "assistant.routes.document", "assistant.routes.documentHelp", "assistant.routes.documentHelp", "knowledge", t, { view: { ...view, ...(decoded(match[2]) ? { documentId: decoded(match[2]) } : {}) }, resources: resource("knowledge_base", match[1]), links: link(t("chat.assistantPageContext.knowledgeBaseDocumentation"), base(`knowledge/bases/${encodeURIComponent(decoded(match[1]))}`)) });
  match = /^marketplace\/templates\/([^/]+)$/.exec(rest);
  if (match) return routePage("marketplace.template", "assistant.routes.template", "assistant.routes.templateHelp", "assistant.routes.templateHelp", "marketplace", t, { view: { ...view, ...(decoded(match[1]) ? { assetId: decoded(match[1]) } : {}) }, links: link(t("chat.assistantPageContext.market"), base("marketplace")) });
  match = /^connectors\/mcp\/([^/]+)$/.exec(rest);
  if (match) return routePage("connectors.mcp", "assistant.routes.mcpConnection", "assistant.routes.mcpConnectionHelp", "assistant.routes.mcpConnectionHelp", "settings", t, { view, resources: resource("mcp", match[1]), links: link(t("chat.assistantPageContext.connector"), base("connectors")) });
  return undefined;
}

function knowledgeSyncPageContext(workspaceId: string, rest: string, search: string, t: Translator): AssistantPageContext | undefined {
  const match = /^knowledge\/sync(?:\/(new|tasks\/([^/]+)(\/edit)?))?$/.exec(rest);
  if (!match) return undefined;
  const mode = match[1] === "new" ? "new" : match[3] ? "edit" : match[2] ? "detail" : "list";
  const title = mode === "new" ? "knowledgeSync.new" : mode === "edit" ? "knowledgeSync.edit" : mode === "detail" ? "assistant.routes.knowledgeSyncTask" : "knowledgeSync.title";
  const descriptions = {
    list: "assistant.routes.knowledgeSyncListDescription",
    new: "assistant.routes.knowledgeSyncNewDescription",
    detail: "assistant.routes.knowledgeSyncDetailDescription",
    edit: "assistant.routes.knowledgeSyncEditDescription",
  } as const;
  const view: Record<string, string> = {};
  if (mode === "list") {
    const filters = readView(search, ["source", "state", "knowledgeBaseId"]);
    if (["all", "feishu", "lark", "github_wiki", "api"].includes(filters.source)) view.source = filters.source;
    if (["all", "ready", "partial", "failed", "expired", "paused", "running", "waiting", "blocked"].includes(filters.state)) view.state = filters.state;
    if (filters.knowledgeBaseId) view.knowledgeBaseId = filters.knowledgeBaseId;
  }
  if (mode === "detail") {
    const tab = readView(search, ["tab"]).tab;
    if (["overview", "history", "api"].includes(tab)) view.tab = tab;
  }
  const taskId = decoded(match[2]);
  if (taskId && taskId !== "new") view.syncTaskId = taskId;
  return page({
    pageId: `knowledge.sync.${mode}`, title: t(title), feature: "knowledge", description: t(descriptions[mode]), view,
    suggestions: [t("assistant.routes.knowledgeSyncScopeQuestion"), t("assistant.routes.knowledgeSyncStatusQuestion")],
    help: [t("assistant.routes.knowledgeSyncReadOnly"), t("assistant.routes.knowledgeSyncAuthority"), t("assistant.routes.knowledgeSyncEvidence")],
    links: mergeLinks(link(t("knowledgeSync.back"), workspacePath(workspaceId, "knowledge/sync")), link(t("chat.assistantPageContext.knowledgeBaseDirectory"), workspacePath(workspaceId, "knowledge"))),
  });
}
