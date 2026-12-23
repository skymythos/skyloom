package operation

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestLookupAndMiddlewareExposeOpenAPIOperationID(t *testing.T) {
	for _, path := range []string{"/api/v1/role-memory/migration/preview", "/api/v1/role-memory/migration/apply", "/api/v1/personal-memory/learning/retry"} {
		if got := Lookup(http.MethodPost, path); got != "" {
			t.Fatalf("removed memory route still mapped: %s", got)
		}
	}

	if got := Lookup(http.MethodPost, "/api/v1/ssh-access/connection-create"); got != "" {
		t.Fatalf("retired SSH route is still mapped: %s", got)
	}
	if got := Lookup(http.MethodGet, "/api/v1/connector-events/platform-bot"); got != "" {
		t.Fatalf("retired platform bot route is still mapped: %s", got)
	}
	for route := range operationIDs {
		if strings.Contains(route, " /api/v1/voice") {
			t.Fatalf("retired voice route is still mapped: %s", route)
		}
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/embedding-model/list-available"},
		{http.MethodGet, "/api/v1/workspace-embedding-credential/status"},
		{http.MethodPost, "/api/v1/workspace-embedding-credential/set"},
		{http.MethodPost, "/api/v1/workspace-embedding-credential/delete"},
	} {
		if id := Lookup(route.method, route.path); id != "" {
			t.Fatalf("retired Workspace Embedding route remains discoverable: %s", id)
		}
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/sandbox-template/list"},
		{http.MethodPost, "/api/v1/sandbox-template/publish"},
		{http.MethodGet, "/api/v1/sandbox-policy/get"},
		{http.MethodPost, "/api/v1/sandbox-policy/save"},
		{http.MethodPost, "/api/v1/sandbox-provider/match"},
		{http.MethodPost, "/api/v1/sandbox-provider-definition/save"},
	} {
		if id := Lookup(route.method, route.path); id != "" {
			t.Fatalf("retired Sandbox Catalog route remains discoverable: %s", id)
		}
	}
	checkEditionOperationIDs(t)
	for _, retired := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/role-im-binding/get"},
		{http.MethodPost, "/api/v1/role-im-binding/commit"},
		{http.MethodGet, "/api/v1/im-bot-connection/list"},
		{http.MethodPost, "/api/v1/im-bot-connection/save"},
	} {
		if id := Lookup(retired.method, retired.path); id != "" {
			t.Fatalf("retired Employee IM Bot route remains discoverable: %s", id)
		}
	}
	for _, test := range []struct{ method, path, id string }{
		{http.MethodPatch, "/api/v1/group-chats/group-1", "groupChatSettingsUpdate"},
		{http.MethodGet, "/api/v1/group-chats/group-1/agents", "groupChatAgentsList"},
		{http.MethodPost, "/api/v1/group-chats/group-1/schedules", "groupChatSchedulesCreate"},
		{http.MethodPost, "/api/v1/group-chats/group-1/schedules/sched-1/trigger", "groupChatSchedulesTrigger"},
		{http.MethodGet, "/api/v1/group-chats/group-1/delegations", "groupChatDelegationsList"},
		{http.MethodGet, "/api/v1/skybot/local-connector/status", "skybotLocalConnectorStatus"},
		{http.MethodPost, "/api/v1/skybot/local-connector/directories/pick", "skybotLocalConnectorPickDirectory"},
		{http.MethodPost, "/api/v1/skybot/local-connector/device/import-staging", "skybotLocalConnectorStageDeviceImport"},
		{http.MethodGet, "/api/v1/skybot/local-connector/import-staging", "skybotLocalConnectorGetImportStaging"},
		{http.MethodPost, "/api/v1/skybot/local-connector/import-staging/clear", "skybotLocalConnectorClearImportStaging"},
		{http.MethodGet, "/api/v1/skybot/local-connector/workspace/files", "skybotLocalConnectorListFiles"},
		{http.MethodGet, "/api/v1/skybot/local-connector/workspace/file", "skybotLocalConnectorReadFile"},
		{http.MethodPost, "/api/v1/skybot/local-connector/workspace/file", "skybotLocalConnectorMutateFile"},
		{http.MethodGet, "/api/v1/skybot/local-connector/workspace/git-changes", "skybotLocalConnectorGitChanges"},
		{http.MethodGet, "/api/v1/skybot/local-connector/workspace/git-diff", "skybotLocalConnectorGitDiff"},
		{http.MethodGet, "/api/v1/skybot/local-connector/workspace/jobs", "skybotLocalConnectorListJobs"},
		{http.MethodPost, "/api/v1/skybot/local-connector/ide/open", "skybotLocalConnectorOpenIDE"},
		{http.MethodPost, "/api/v1/skybot/local-connector/browser/open", "skybotLocalConnectorOpenBrowserURL"},
		{http.MethodPost, "/api/v1/skybot/local-connector/browser/config", "skybotLocalConnectorConfigureBrowser"},
		{http.MethodGet, "/api/v1/workspaces/workspace-a/skybot/subscriptions/qwen", "skybotSubscriptionStatus"},
		{http.MethodPost, "/api/v1/workspaces/workspace-a/skybot/subscriptions/qwen/login", "skybotSubscriptionLogin"},
		{http.MethodPost, "/api/v1/workspaces/workspace-a/skybot/subscriptions/openai/callback", "skybotSubscriptionCallback"},
		{http.MethodPost, "/api/v1/workspaces/workspace-a/skybot/subscriptions/openai/cancel", "skybotSubscriptionCancel"},
		{http.MethodDelete, "/api/v1/workspaces/workspace-a/skybot/subscriptions/qwen", "skybotSubscriptionLogout"},
		{http.MethodGet, "/api/v1/workspaces/workspace-a/skybot/subscriptions/agy", "skybotSubscriptionStatus"},
		{http.MethodPost, "/api/v1/workspaces/workspace-a/skybot/subscriptions/agy/callback", "skybotSubscriptionCallback"},
		{http.MethodGet, "/api/v1/workspaces/workspace-a/skybot/schedules", "skybotScheduleList"},
		{http.MethodPost, "/api/v1/workspaces/workspace-a/skybot/schedules", "skybotScheduleCreate"},
		{http.MethodGet, "/api/v1/workspaces/workspace-a/skybot/schedules/triage", "skybotScheduleTriageList"},
		{http.MethodPost, "/api/v1/workspaces/workspace-a/skybot/schedules/triage/batch", "skybotScheduleTriageBatch"},
		{http.MethodPut, "/api/v1/workspaces/workspace-a/skybot/schedules/sched-1", "skybotScheduleUpdate"},
		{http.MethodDelete, "/api/v1/workspaces/workspace-a/skybot/schedules/sched-1", "skybotScheduleDelete"},
		{http.MethodPost, "/api/v1/workspaces/workspace-a/skybot/schedules/sched-1/run", "skybotScheduleRunNow"},
		{http.MethodPost, "/api/v1/workspaces/workspace-a/skybot/schedules/sched-1/cancel-run", "skybotScheduleCancelRun"},
		{http.MethodGet, "/api/v1/workspaces/workspace-a/skybot/schedules/sched-1/runs", "skybotScheduleRuns"},
		{http.MethodPost, "/api/v1/workspaces/workspace-a/skybot/schedules/runs/run-1/read", "skybotScheduleRunMarkRead"},
		{http.MethodPost, "/api/v1/workspaces/workspace-a/skybot/schedules/runs/run-1/archive", "skybotScheduleRunArchive"},
		{http.MethodPost, "/api/v1/workspaces/workspace-a/skybot/schedules/conversations/conv-1/read", "skybotScheduleConversationMarkRead"},
		{http.MethodGet, "/api/v1/cowork/flow-memory-list", "coworkFlowMemoryList"},
		{http.MethodPost, "/api/v1/cowork/flow-memory-settings", "coworkFlowMemorySettings"},
		{http.MethodPost, "/api/v1/cowork/flow-memory-review", "coworkFlowMemoryReview"},
		{http.MethodPost, "/api/v1/skybot/personal-runner/refresh", "skybotPersonalRunnerRefresh"},
		{http.MethodGet, "/api/v1/skybot/personal-model-keys/status", "skybotPersonalModelKeyStatus"},
		{http.MethodPost, "/api/v1/skybot/personal-model-keys/set", "skybotPersonalModelKeySet"},
		{http.MethodPost, "/api/v1/skybot/personal-model-keys/delete", "skybotPersonalModelKeyDelete"},
		{http.MethodGet, "/api/v1/assistant-runtime-settings/get", "assistantRuntimeSettingsGet"},
		{http.MethodPost, "/api/v1/assistant-runtime-settings/save", "assistantRuntimeSettingsSave"},
		{http.MethodGet, "/api/v1/skybot-personal-runner-settings/get", "skybotPersonalRunnerSettingsGet"},
		{http.MethodPost, "/api/v1/skybot-personal-runner-settings/save", "skybotPersonalRunnerSettingsSave"},
		{http.MethodGet, "/api/v1/chat/conversation-page", "chatConversationPage"},
		{http.MethodGet, "/api/v1/chat/event-history", "chatConversationEventHistory"},
		{http.MethodPost, "/api/v1/chat/composer-predict", "chatComposerPredict"},
		{http.MethodGet, "/api/v1/platform/maas-get", "platformMaaSGet"},
		{http.MethodPost, "/api/v1/platform/maas-select", "platformMaaSSelect"},
		{http.MethodGet, "/api/v1/account/maas-get", "accountMaaSGet"},
		{http.MethodPost, "/api/v1/account/maas-retry", "accountMaaSRetry"},
		{http.MethodGet, "/api/v1/account/onboarding-requirements", "accountOnboardingRequirements"},
		{http.MethodGet, "/api/v1/environment-config/personal-environment", "environmentConfigPersonalEnvironmentGet"},
		{http.MethodGet, "/api/v1/environment-config/variables", "environmentConfigVariableList"},
		{http.MethodPost, "/api/v1/environment-config/variables/save", "environmentConfigVariableSave"},
		{http.MethodPost, "/api/v1/environment-config/variables/delete", "environmentConfigVariableDelete"},
		{http.MethodGet, "/api/v1/connector-events/connectors", "connectorEventsConnectors"},
		{http.MethodGet, "/api/v1/connector-events/admin-get", "connectorEventsAdminGet"},
		{http.MethodPost, "/api/v1/connector-events/admin-save", "connectorEventsAdminSave"},
		{http.MethodGet, "/api/v1/connector-events/service", "connectorEventsService"},
		{http.MethodPost, "/api/v1/connector-events/service", "connectorEventsServiceSave"},
		{http.MethodPost, "/api/v1/capability/skill-draft-save", "capabilitySkillDraftSave"},
		{http.MethodPost, "/api/v1/flow/delete", "flowDelete"},
		{http.MethodPost, "/api/v1/llm-gateway/delete", "llmGatewayDelete"},
		{http.MethodGet, "/api/v1/llm-gateway/key-management", "llmGatewayKeyManagementGet"},
		{http.MethodPost, "/api/v1/llm-gateway/key-management/save", "llmGatewayKeyManagementSave"},
		{http.MethodPost, "/api/v1/llm-gateway/key-management/verify", "llmGatewayKeyManagementVerify"},
		{http.MethodPut, "/api/v1/role-memory/entries", "roleMemoryPut"},
		{http.MethodDelete, "/api/v1/role-memory/entries", "roleMemoryDelete"},
		{http.MethodPut, "/api/v1/role-memory/settings", "roleMemorySettingsSave"},
		{http.MethodPost, "/api/v1/chat/main-input-send", "chatMainInputSend"},
		{http.MethodPost, "/api/v1/chat/main-input-stop", "chatMainInputStop"},
		{http.MethodPost, "/api/v1/cowork/node-assign", "coworkNodeAssign"},
		{http.MethodGet, "/api/v1/cowork/concurrency-get", "coworkConcurrencyGet"},
		{http.MethodPost, "/api/v1/cowork/concurrency-save", "coworkConcurrencySave"},
		{http.MethodGet, "/api/v1/cowork/run-tools", "coworkRunTools"},
		{http.MethodPost, "/api/v1/cowork/run-tool-content", "coworkRunToolContent"},
		{http.MethodGet, "/api/v1/notification-connections/list", "notificationConnectionList"},
		{http.MethodGet, "/api/v1/notification-connections/usable", "notificationConnectionUsable"},
		{http.MethodGet, "/api/v1/notification-connections/oauth-options", "notificationConnectionOAuthOptions"},
		{http.MethodPost, "/api/v1/notification-connections/save", "notificationConnectionSave"},
		{http.MethodGet, "/api/v1/development-environment/resource-upgrade-plan", "developmentEnvironmentResourceUpgradePlan"},
		{http.MethodPost, "/api/v1/development-environment/resource-upgrade", "developmentEnvironmentResourceUpgrade"},
		{http.MethodGet, "/api/v1/console/state-events", "consoleStateEvents"},
		{http.MethodGet, "/api/v1/chat/conversation-preparation", "chatConversationPreparationGet"},
		{http.MethodGet, "/api/v1/development-environment/browser-feature", "developmentEnvironmentBrowserFeature"},
		{http.MethodPost, "/api/v1/development-environment/browser-feature-control", "developmentEnvironmentBrowserFeatureControl"},
		{http.MethodGet, "/api/v1/development-environment/metrics", "developmentEnvironmentMetrics"},
		{http.MethodGet, "/api/v1/chat/inbox-list", "chatInboxList"},
		{http.MethodGet, "/api/v1/task/queue-list", "taskQueueList"},
		{http.MethodPost, "/api/v1/task/followup-list", "taskFollowupList"},
		{http.MethodGet, "/api/v1/work/merge-requests", "workMergeRequests"},
		{http.MethodGet, "/api/v1/employees/work-summary", "employeeWorkSummary"},
		{http.MethodGet, "/api/v1/work/overview", "workOverview"},
		{http.MethodGet, "/api/v1/workspace/get", "workspaceSettingsGet"},
		{http.MethodGet, "/api/v1/governance/model-default-get", "workspaceModelDefaultGet"},
		{http.MethodPost, "/api/v1/workspace-git-credential/set", "workspaceGitCredentialSet"},
		{http.MethodGet, "/api/v1/git-connector/resolve-repository", "gitConnectorResolveRepository"},
		{http.MethodGet, "/api/v1/embedding-gateway/options", "embeddingGatewayOptions"},
		{http.MethodPost, "/api/v1/embedding-gateway/save-connection", "embeddingGatewaySaveConnection"},
		{http.MethodGet, "/api/v1/employees/list", "employeesList"},
		{http.MethodGet, "/api/v1/employee/worknode-definition", "employeeWorkNodeDefinition"},
		{http.MethodPost, "/api/v1/chat/configuration", "chatConfiguration"},
		{http.MethodPost, "/api/v1/chat/execution-preferences-update", "chatExecutionPreferencesUpdate"},
		{http.MethodPost, "/api/v1/chat/queue/control", "chatQueueControl"},
		{http.MethodGet, "/api/v1/session/composer", "sessionComposer"},
		{http.MethodPost, "/api/v1/session/composer/send", "sessionComposerSend"},
		{http.MethodPost, "/api/v1/session/queue/control", "sessionQueueControl"},
		{http.MethodPost, "/api/v1/marketplace/asset-upload-package", "marketplaceAssetUploadPackage"},
		{http.MethodPost, "/api/v1/marketplace/mcp-connection-status", "marketplaceMcpConnectionStatus"},
		{http.MethodPost, "/api/v1/marketplace/mcp-oauth-begin", "marketplaceMcpOauthBegin"},
		{http.MethodGet, "/api/v1/marketplace/mcp-oauth-callback", "marketplaceMcpOauthCallback"},
		{http.MethodPost, "/api/v1/marketplace/mcp-oauth-revoke", "marketplaceMcpOauthRevoke"},
		{http.MethodPost, "/api/v1/marketplace/mcp-preview", "marketplaceMcpPreview"},
		{http.MethodPost, "/api/v1/marketplace/mcp-tool-catalog", "marketplaceMcpToolCatalog"},
		{http.MethodPost, "/api/v1/marketplace/mcp-tool-policy-save", "marketplaceMcpToolPolicySave"},
		{http.MethodGet, "/api/v1/marketplace/builtin-mcp-policy-list", "marketplaceBuiltinMcpPolicyList"},
		{http.MethodPost, "/api/v1/marketplace/builtin-mcp-policy-save", "marketplaceBuiltinMcpPolicySave"},
		{http.MethodGet, "/api/v1/marketplace/agent-role-tag-list", "marketplaceAgentRoleTagList"},
		{http.MethodPost, "/api/v1/marketplace/agent-role-tag-create", "marketplaceAgentRoleTagCreate"},
		{http.MethodPost, "/api/v1/marketplace/agent-role-tag-save", "marketplaceAgentRoleTagSave"},
		{http.MethodPost, "/api/v1/marketplace/agent-role-tag-delete", "marketplaceAgentRoleTagDelete"},
		{http.MethodPost, "/api/v1/learning/form", "employeeForm"},
		{http.MethodGet, "/api/v1/learning/list", "employeeFormationList"},
		{http.MethodGet, "/api/v1/learning/recalls", "employeeRecallList"},
		{http.MethodGet, "/api/v1/learning/sources", "employeeFormationSources"},
		{http.MethodPost, "/api/v1/learning/confirm", "employeeFormationConfirm"},
		{http.MethodPost, "/api/v1/group-chats/execute", "groupChatExecute"},
		{http.MethodGet, "/api/v1/group-chats/sandbox", "groupChatSandbox"},
		{http.MethodGet, "/api/v1/role-im/runs", "roleRunsList"},
		{http.MethodPost, "/api/v1/role-im/runs/control", "roleRunsControl"},
		{http.MethodPost, "/api/v1/role-im/participations", "roleChannelParticipationBind"},
		{http.MethodPost, "/api/v1/role-im/profiles", "roleProfileSave"},
		{http.MethodGet, "/api/v1/role-im/profiles", "roleProfileGet"},
		{http.MethodGet, "/api/v1/role-im/identity/status", "roleIMIdentityStatus"},
		{http.MethodGet, "/api/v1/role-memory/entries", "roleMemoryEntries"},
		{http.MethodGet, "/api/v1/role-memory/settings", "roleMemorySettingsGet"},
		{http.MethodGet, "/api/v1/role-memory/contribution", "roleMemoryContributionGet"},
		{http.MethodGet, "/api/v1/interactions/item-list", "interactionItemList"},
		{http.MethodGet, "/api/v1/interactions/item-get", "interactionItemGet"},
		{http.MethodPost, "/api/v1/interactions/action-submit", "interactionActionSubmit"},
		{http.MethodGet, "/api/v1/interactions/operation-get", "interactionOperationGet"},
		{http.MethodGet, "/api/v1/interactions/operation-lookup", "interactionOperationLookup"},
		{http.MethodGet, "/api/v1/account/ai-instructions-get", "personalInstructionsGet"},
		{http.MethodGet, "/api/v1/account/ai-instructions-history", "personalInstructionsHistory"},
		{http.MethodPost, "/api/v1/account/ai-instructions-save", "personalInstructionsSave"},
		{http.MethodGet, "/api/v1/chat/instructions-preview", "chatInstructionsPreview"},
		{http.MethodGet, "/api/v1/skill/system-settings-get", "systemSkillSettingsGet"},
		{http.MethodPost, "/api/v1/skill/system-settings-save", "systemSkillSettingsSave"},
		{http.MethodPost, "/api/v1/team/delete-user", "adminTeamDeleteUser"},
		{http.MethodPost, "/api/v1/team/create-account", "adminTeamCreateAccount"},
		{http.MethodGet, "/api/v1/workspace-access/candidates", "workspaceAccessCandidates"},
		{http.MethodPost, "/api/v1/workspace-access/member-add", "workspaceAccessMemberAdd"},
		{http.MethodPost, "/api/v1/workspace-access/member-create", "workspaceAccessMemberCreate"},
		{http.MethodPost, "/api/v1/chat/conversation-prepare", "chatConversationPrepare"},
		{http.MethodPost, "/api/v1/chat/project-repository-association", "chatProjectRepositoryAssociation"},
		{http.MethodGet, "/api/v1/chat/project-threads", "chatProjectThreadList"},
		{http.MethodGet, "/api/v1/chat/project-workbench-snapshot", "chatProjectWorkbenchSnapshot"},
		{http.MethodGet, "/api/v1/chat/project-workbench-events", "chatProjectWorkbenchEvents"},
		{http.MethodGet, "/api/v1/chat/project-workbench-analytics", "chatProjectWorkbenchAnalytics"},
		{http.MethodGet, "/api/v1/chat/project-thread", "chatProjectThreadGet"},
		{http.MethodPost, "/api/v1/chat/project-thread-create", "chatProjectThreadCreate"},
		{http.MethodPost, "/api/v1/chat/project-thread-review", "chatProjectThreadReview"},
		{http.MethodPost, "/api/v1/chat/project-thread-cleanup", "chatProjectThreadCleanup"},
		{http.MethodPost, "/api/v1/chat/project-thread-dispatch", "chatProjectThreadDispatch"},
		{http.MethodGet, "/api/v1/chat/project-thread-dispatch-get", "chatProjectThreadDispatchGet"},
		{http.MethodGet, "/api/v1/chat/project-thread-dispatches", "chatProjectThreadDispatchList"},
		{http.MethodPost, "/api/v1/chat/project-thread-dispatch-decision", "chatProjectThreadDispatchDecision"},
		{http.MethodPost, "/api/v1/chat/project-thread-dispatch-cancel", "chatProjectThreadDispatchCancel"},
		{http.MethodGet, "/api/v1/chat/project-thread-delivery", "chatProjectThreadDeliveryGet"},
		{http.MethodPost, "/api/v1/chat/project-thread-delivery-capture", "chatProjectThreadDeliveryCapture"},
		{http.MethodPost, "/api/v1/chat/project-thread-archive", "chatProjectThreadArchive"},
		{http.MethodPost, "/api/v1/chat/project-main-bind", "chatProjectMainBind"},
		{http.MethodGet, "/api/v1/chat/projects", "chatProjectList"},
		{http.MethodGet, "/api/v1/personal-memory/history", "personalMemoryHistory"},
		{http.MethodPost, "/api/v1/personal-memory/restore", "personalMemoryRestore"},
		{http.MethodGet, "/api/v1/personal-memory/list", "personalMemoryList"},
		{http.MethodGet, "/api/v1/task/conversation-archive", "taskConversationArchive"},
		{http.MethodPost, "/api/v1/task/learning-retry", "taskLearningRetry"},
		{http.MethodPost, "/api/v1/cowork/run-recover", "coworkRunRecover"},
		{http.MethodGet, "/api/v1/cowork/recovery-get", "coworkRecoveryGet"},
		{http.MethodGet, "/api/v1/task/recovery-get", "taskRecoveryGet"},
		{http.MethodPost, "/api/v1/task/workspace", "taskWorkspace"},
		{http.MethodPost, "/api/v1/chat/projects/create", "chatProjectCreate"},
		{http.MethodPost, "/api/v1/chat/projects/update", "chatProjectUpdate"},
		{http.MethodGet, "/api/v1/chat/projects/memories", "chatProjectMemoryList"},
		{http.MethodPost, "/api/v1/chat/projects/memory/upsert", "chatProjectMemoryUpsert"},
		{http.MethodPost, "/api/v1/chat/projects/memory/delete", "chatProjectMemoryDelete"},
		{http.MethodGet, "/api/v1/chat/projects/memory/history", "chatProjectMemoryHistory"},
		{http.MethodPost, "/api/v1/chat/projects/memory/restore", "chatProjectMemoryRestore"},
		{http.MethodGet, "/api/v1/chat/question-list", "chatQuestionList"},
		{http.MethodPost, "/api/v1/chat/question-respond", "chatQuestionRespond"},
		{http.MethodPost, "/api/v1/chat/question-deliver", "chatQuestionDeliver"},
		{http.MethodPost, "/api/v1/chat/role-agent-dispatch", "chatRoleAgentDispatch"},
		{http.MethodPost, "/api/v1/capability/skill-draft-restore", "capabilitySkillDraftRestore"},
		{http.MethodPost, "/api/v1/capability/skill-draft-unpublish", "capabilitySkillDraftUnpublish"},
		{http.MethodPost, "/api/v1/marketplace/asset-delete-draft", "marketplaceAssetDeleteDraft"},
		{http.MethodPost, "/api/v1/marketplace/asset-discard-draft", "marketplaceAssetDiscardDraft"},
		{http.MethodPost, "/api/v1/marketplace/asset-unpublish", "marketplaceAssetUnpublish"},
		{http.MethodGet, "/api/v1/observability/workspace-overview", "observabilityWorkspaceOverview"},
		{http.MethodGet, "/api/v1/observability/sessions-get", "observabilitySessionsGet"},
		{http.MethodGet, "/api/v1/knowledge-quality", "knowledgeQualityGet"},
		{http.MethodPost, "/api/v1/knowledge-document/save", "knowledgeDocumentSave"},
		{http.MethodGet, "/api/v1/knowledge-quality/policy", "knowledgeQualityPolicyGet"},
		{http.MethodPost, "/api/v1/knowledge-quality/policy", "knowledgeQualityPolicySave"},
		{http.MethodPost, "/api/v1/knowledge-quality/evaluate", "knowledgeQualityEvaluate"},
		{http.MethodGet, "/api/v1/skybot/capabilities/list", "skybotCapabilitiesList"},
		{http.MethodPost, "/api/v1/skybot/capabilities/install", "skybotCapabilityInstall"},
		{http.MethodPost, "/api/v1/skybot/capabilities/toggle", "skybotCapabilityToggle"},
		{http.MethodPost, "/api/v1/skybot/capabilities/uninstall", "skybotCapabilityUninstall"},
		{http.MethodPost, "/api/v1/skybot/capabilities/sync", "skybotCapabilitiesSync"},
	} {
		if got := Lookup(test.method, test.path); got != test.id {
			t.Fatalf("quality operation %s %s = %q", test.method, test.path, got)
		}
	}
	if got := Lookup(http.MethodPost, "/api/v1/knowledge-base/graph"); got != "knowledgeBaseGraph" {
		t.Fatalf("knowledge graph operation = %q", got)
	}
	if got := Lookup(http.MethodPost, "/api/v1/chat/sidecar/send"); got != "chatSidecarSend" {
		t.Fatalf("sidecar operation = %q", got)
	}

	if got := Lookup(http.MethodPost, "/api/v1/marketplace/asset-publish"); got != "marketplaceAssetPublish" {
		t.Fatalf("MCP publish operation = %q", got)
	}
	if got := Lookup(http.MethodPost, "/api/v1/cowork/run-create"); got != "coworkRunCreate" {
		t.Fatalf("Cowork run operation = %q", got)
	}
	if got := Lookup(http.MethodPost, "/api/v1/agent-cowork/create"); got != "" {
		t.Fatalf("retired assistant route is still mapped: %s", got)
	}
	if got := Lookup(http.MethodGet, "/api/v1/task/list"); got != "taskList" {
		t.Fatalf("task list operation = %q", got)
	}
	if got := Lookup(http.MethodPost, "/api/v1/lark/chat-binding-save"); got != "larkChatBindingSave" {
		t.Fatalf("Lark chat binding operation = %q", got)
	}
	if got := Lookup(http.MethodGet, "/api/v1/lark/document-root-list"); got != "larkDocumentRootList" {
		t.Fatalf("Lark document root list operation = %q", got)
	}
	if got := Lookup(http.MethodGet, "/api/v1/lark/delivery-target-list"); got != "larkDeliveryTargetList" {
		t.Fatalf("Lark delivery target list operation = %q", got)
	}
	if got := Lookup(http.MethodPost, "/api/v1/development-environment/service-health-recheck"); got != "developmentEnvironmentServiceHealthRecheck" {
		t.Fatalf("development service health recheck operation = %q", got)
	}
	if got := Lookup(http.MethodPost, "/api/v1/chat/session-repository-clone"); got != "chatSessionRepositoryClone" {
		t.Fatalf("Chat repository clone operation = %q", got)
	}
	if got := Lookup(http.MethodGet, "/api/v1/chat/session-repository-diff"); got != "chatSessionRepositoryDiff" {
		t.Fatalf("Chat repository diff operation = %q", got)
	}

	if got := Lookup(http.MethodPost, "/api/v1/chat/session-file-edit"); got != "chatSessionFileEdit" {
		t.Fatalf("Chat file edit operation = %q", got)
	}

	if got := Lookup(http.MethodGet, "/api/v1/chat/model-list-available"); got != "chatModelListAvailable" {
		t.Fatalf("Chat model list operation = %q", got)
	}
	if got := Lookup(http.MethodPost, "/api/v1/chat/session/permission"); got != "chatSessionPermission" {
		t.Fatalf("Chat session permission operation = %q", got)
	}

	if got := Lookup(http.MethodPost, "/api/v1/enterprise-connector/verify-credentials"); got != "enterpriseConnectorVerifyCredentials" {
		t.Fatalf("enterprise verify operation = %q", got)
	}
	if got := Lookup(http.MethodGet, "/api/v1/enterprise-connector/message-status"); got != "enterpriseConnectorMessageStatus" {
		t.Fatalf("enterprise message status operation = %q", got)
	}

	if got := Lookup(http.MethodGet, "/api/v1/memory-distillation/get"); got != "memoryDistillationGet" {
		t.Fatalf("Memory distillation get operation = %q", got)
	}
	if got := Lookup(http.MethodPost, "/api/v1/memory-distillation/save"); got != "memoryDistillationSave" {
		t.Fatalf("Memory distillation save operation = %q", got)
	}

	if got := Lookup(http.MethodGet, "/api/v1/development-environment/upgrade-plan"); got != "developmentEnvironmentUpgradePlan" {
		t.Fatalf("development upgrade plan operation = %q", got)
	}
	if got := Lookup(http.MethodPost, "/api/v1/development-environment/upgrade"); got != "developmentEnvironmentUpgrade" {
		t.Fatalf("development upgrade operation = %q", got)
	}

	handler := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/task/list", nil))
	if got := response.Header().Get("X-Operation-ID"); got != "taskList" {
		t.Fatalf("X-Operation-ID = %q", got)
	}
}

func TestParameterizedOperationTelemetry(t *testing.T) {
	for _, tc := range []struct{ method, path, operationID string }{
		{http.MethodGet, "/api/v1/browser-preview/env_123/status", "browserPreviewStatus"},
		{http.MethodPost, "/api/v1/browser-preview/env-other/control", "browserPreviewControl"},
	} {
		t.Run(tc.operationID, func(t *testing.T) {
			if got := Lookup(tc.method, tc.path); got != tc.operationID {
				t.Fatalf("Lookup = %q, want %q", got, tc.operationID)
			}
			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
			defer func() {
				if err := provider.Shutdown(t.Context()); err != nil {
					t.Error(err)
				}
			}()
			r := httptest.NewRequest(tc.method, tc.path, nil)
			ctx, span := provider.Tracer("operation-test").Start(t.Context(), SpanName("", r))
			response := httptest.NewRecorder()
			Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})).ServeHTTP(response, r.WithContext(ctx))
			span.End()
			if response.Code != http.StatusNoContent || response.Header().Get("X-Operation-ID") != tc.operationID {
				t.Fatalf("middleware response: %d %v", response.Code, response.Header())
			}
			spans := recorder.Ended()
			if len(spans) != 1 || spans[0].Name() != tc.operationID {
				t.Fatalf("span name is not stable: %v", spans)
			}
			if got := spans[0].Attributes(); len(got) != 1 || got[0] != attribute.String("fusion.operation_id", tc.operationID) {
				t.Fatalf("operation span attribute = %v", got)
			}
		})
	}
}

func TestParameterizedOperationRejectsUnmatchedRoutes(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/browser-preview//status"},
		{http.MethodGet, "/api/v1/browser-preview/env/extra/status"},
		{http.MethodGet, "/api/v1/browser-preview/env/status/"},
		{http.MethodGet, "/api/v1/browser-preview/env/status/extra"},
		{http.MethodGet, "/api/v1/browser-preview/env/unknown"},
		{http.MethodGet, "/api/v1/browser-preview/env/control"},
		{http.MethodPost, "/api/v1/browser-preview/env/status"},
		{http.MethodDelete, "/api/v1/browser-preview/env/status"},
		{http.MethodGet, "/api/v1/browser-preview/env/view/7/session/vnc.html"},
		{http.MethodGet, "/api/v1/unknown/env/status"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			if got := Lookup(tc.method, tc.path); got != "" {
				t.Fatalf("unknown route matched %q", got)
			}
			r := httptest.NewRequest(tc.method, tc.path, nil)
			if got := SpanName("", r); got != tc.method+" "+tc.path {
				t.Fatalf("unexpected fallback span name %q", got)
			}
			response := httptest.NewRecorder()
			Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})).ServeHTTP(response, r)
			if response.Code != http.StatusNoContent || response.Header().Get("X-Operation-ID") != "" {
				t.Fatalf("unknown route has an operation header: %d %v", response.Code, response.Header())
			}
		})
	}
}
