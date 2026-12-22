package authz

import (
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/rbac"
)

type routePolicy struct {
	scope rbac.ScopeType
	anyOf []rbac.Permission
}

func platformRule(perms ...rbac.Permission) routePolicy {
	return routePolicy{scope: rbac.ScopePlatform, anyOf: perms}
}

func workspaceRule(perms ...rbac.Permission) routePolicy {
	return routePolicy{scope: rbac.ScopeWorkspace, anyOf: perms}
}

var exactRoutePolicies = map[string]routePolicy{
	// Platform governance
	"GET /api/v1/team/list":                                platformRule(rbac.PermPlatformUsersRead),
	"POST /api/v1/team/create-account":                     platformRule(rbac.PermPlatformUsersManage),
	"POST /api/v1/team/delete-user":                        platformRule(rbac.PermPlatformUsersManage),
	"POST /api/v1/team/set-platform-role":                  platformRule(rbac.PermPlatformUsersManage),
	"POST /api/v1/team/set-user-status":                    platformRule(rbac.PermPlatformUsersManage),
	"GET /api/v1/workspace/list":                           platformRule(rbac.PermPlatformWorkspacesRead, rbac.PermPlatformWorkspacesManage),
	"POST /api/v1/workspace/create":                        platformRule(rbac.PermPlatformWorkspacesManage),
	"POST /api/v1/workspace/archive":                       platformRule(rbac.PermPlatformWorkspacesManage),
	"POST /api/v1/workspace/restore":                       platformRule(rbac.PermPlatformWorkspacesManage),
	"POST /api/v1/organization/create":                     platformRule(rbac.PermPlatformWorkspacesManage),
	"POST /api/v1/organization/archive":                    platformRule(rbac.PermPlatformWorkspacesManage),
	"GET /api/v1/platform-telemetry/get":                   platformRule(rbac.PermPlatformUsersRead, rbac.PermPlatformSandboxInfraManage, rbac.PermPlatformAIGatewayManage),
	"GET /api/v1/platform-llm-credential/status":           platformRule(rbac.PermPlatformAIGatewayManage),
	"GET /api/v1/platform/maas-get":                        platformRule(rbac.PermPlatformAIGatewayManage),
	"POST /api/v1/platform/maas-select":                    platformRule(rbac.PermPlatformAIGatewayManage),
	"POST /api/v1/platform-knowledge-model/save":           platformRule(rbac.PermPlatformAIGatewayManage),
	"POST /api/v1/platform-knowledge/embedding-save":       platformRule(rbac.PermPlatformAIGatewayManage),
	"POST /api/v1/governance/model-default-select":         platformRule(rbac.PermPlatformAIGatewayManage),
	"POST /api/v1/governance/model-policy-save":            platformRule(rbac.PermPlatformAIGatewayManage),
	"POST /api/v1/llm-agent-model/select":                  platformRule(rbac.PermPlatformAIGatewayManage),
	"GET /api/v1/memory-distillation/get":                  platformRule(rbac.PermPlatformCapabilitiesManage),
	"POST /api/v1/memory-distillation/save":                platformRule(rbac.PermPlatformCapabilitiesManage),
	"POST /api/v1/assistant-runtime-settings/save":         platformRule(rbac.PermPlatformAIGatewayManage),
	"POST /api/v1/enterprise-connector/save":               platformRule(rbac.PermPlatformIMConnectorsManage),
	"POST /api/v1/enterprise-connector/activate":           platformRule(rbac.PermPlatformIMConnectorsManage),
	"POST /api/v1/enterprise-connector/verify-credentials": platformRule(rbac.PermPlatformIMConnectorsManage),
	"GET /api/v1/platform-custom-connector/list":           platformRule(rbac.PermPlatformIMConnectorsManage),
	"POST /api/v1/platform-custom-connector/save":          platformRule(rbac.PermPlatformIMConnectorsManage),
	"POST /api/v1/platform-custom-connector/delete":        platformRule(rbac.PermPlatformIMConnectorsManage),
	"POST /api/v1/governance/connector-save":               platformRule(rbac.PermPlatformIMConnectorsManage),
	"POST /api/v1/governance/connector-delete":             platformRule(rbac.PermPlatformIMConnectorsManage),
	"POST /api/v1/connector-events/admin-save":             platformRule(rbac.PermPlatformIMConnectorsManage),
	"POST /api/v1/git-connector/save":                      platformRule(rbac.PermPlatformGitProvidersManage),
	"POST /api/v1/git-connector/oauth-config-save":         platformRule(rbac.PermPlatformGitProvidersManage),
	"POST /api/v1/sandbox-runtime/save":                    platformRule(rbac.PermPlatformSandboxInfraManage),
	"POST /api/v1/sandbox-provider-instance/save":          platformRule(rbac.PermPlatformSandboxInfraManage),
	"POST /api/v1/toolchain-policy/save":                   platformRule(rbac.PermPlatformSandboxInfraManage),
	"POST /api/v1/toolchain-release/publish":               platformRule(rbac.PermPlatformSandboxInfraManage),
	"POST /api/v1/dependency-source-profile/save":          platformRule(rbac.PermPlatformSandboxInfraManage),
	"POST /api/v1/developer-agent-cliprofiles/configure":   platformRule(rbac.PermPlatformSandboxInfraManage),
	"POST /api/v1/skybot-personal-runner-settings/save":    platformRule(rbac.PermPlatformSandboxInfraManage),
	"POST /api/v1/skill/system-settings-save":              platformRule(rbac.PermPlatformCapabilitiesManage),
	"POST /api/v1/marketplace/builtin-mcp-policy-save":     platformRule(rbac.PermPlatformCapabilitiesManage),
	"POST /api/v1/marketplace/agent-role-tag-create":       platformRule(rbac.PermPlatformCapabilitiesManage),
	"POST /api/v1/marketplace/agent-role-tag-save":         platformRule(rbac.PermPlatformCapabilitiesManage),
	"POST /api/v1/marketplace/agent-role-tag-delete":       platformRule(rbac.PermPlatformCapabilitiesManage),
	"POST /api/v1/environment-config/platform-values/save": platformRule(rbac.PermPlatformCapabilitiesManage),
	// Workspace governance
	"GET /api/v1/workspace/get":                       workspaceRule(rbac.PermWorkspaceSettingsRead),
	"GET /api/v1/workspace-llmcredential/status":      workspaceRule(rbac.PermWorkspaceSettingsRead),
	"GET /api/v1/workspace-git-credential/status":     workspaceRule(rbac.PermWorkspaceSettingsRead),
	"POST /api/v1/workspace/update":                   workspaceRule(rbac.PermWorkspaceSettingsManage),
	"POST /api/v1/workspace-llmcredential/set":        workspaceRule(rbac.PermWorkspaceSettingsManage),
	"POST /api/v1/workspace-llmcredential/delete":     workspaceRule(rbac.PermWorkspaceSettingsManage),
	"POST /api/v1/workspace-git-credential/set":       workspaceRule(rbac.PermWorkspaceSettingsManage),
	"POST /api/v1/workspace-git-credential/delete":    workspaceRule(rbac.PermWorkspaceSettingsManage),
	"GET /api/v1/workspace-access/get":                workspaceRule(rbac.PermWorkspaceMembersRead),
	"GET /api/v1/workspace-access/candidates":         workspaceRule(rbac.PermWorkspaceMembersRead),
	"POST /api/v1/workspace-access/invite":            workspaceRule(rbac.PermWorkspaceMembersManage),
	"POST /api/v1/workspace-access/invitation-revoke": workspaceRule(rbac.PermWorkspaceMembersManage),
	"POST /api/v1/workspace-access/member-add":        workspaceRule(rbac.PermWorkspaceMembersManage),
	"POST /api/v1/workspace-access/member-create":     workspaceRule(rbac.PermWorkspaceMembersManage),
	"POST /api/v1/workspace-access/member-remove":     workspaceRule(rbac.PermWorkspaceMembersManage),
	"POST /api/v1/workspace-access/member-update":     workspaceRule(rbac.PermWorkspaceMembersManage),
	// Workflow & task overrides
	"POST /api/v1/flow/delete":                workspaceRule(rbac.PermWorkflowFlowDeleteOwn, rbac.PermWorkflowFlowDeleteAny),
	"POST /api/v1/worknode/delete":            workspaceRule(rbac.PermWorkflowFlowDeleteOwn, rbac.PermWorkflowFlowDeleteAny),
	"POST /api/v1/task/create":                workspaceRule(rbac.PermWorkflowTaskCreate),
	"POST /api/v1/task/creation-retry":        workspaceRule(rbac.PermWorkflowTaskCreate),
	"POST /api/v1/task/start-demo":            workspaceRule(rbac.PermWorkflowTaskCreate),
	"POST /api/v1/task/delete":                workspaceRule(rbac.PermWorkflowTaskDeleteOwn, rbac.PermWorkflowTaskDeleteAny),
	"POST /api/v1/interactions/action-submit": workspaceRule(rbac.PermWorkflowTaskExecute),
	// Employees & cultivation overrides
	"POST /api/v1/employees/retire":             workspaceRule(rbac.PermAgentEmployeeDeleteOwn, rbac.PermAgentEmployeeDeleteAny),
	"POST /api/v1/employees/correct-experience": workspaceRule(rbac.PermAgentEmployeeTrainingManage),
	"POST /api/v1/employees/exclude-experience": workspaceRule(rbac.PermAgentEmployeeTrainingManage),
	"POST /api/v1/employees/feedback":           workspaceRule(rbac.PermAgentEmployeeTrainingManage),
	// Knowledge overrides
	"POST /api/v1/knowledge-base/search":      workspaceRule(rbac.PermKnowledgeBaseRead),
	"POST /api/v1/knowledge-base/graph":       workspaceRule(rbac.PermKnowledgeBaseRead),
	"POST /api/v1/knowledge-base/archive":     workspaceRule(rbac.PermKnowledgeBaseDeleteOwn, rbac.PermKnowledgeBaseDeleteAny),
	"POST /api/v1/knowledge-base/purge":       workspaceRule(rbac.PermKnowledgeBaseDeleteOwn, rbac.PermKnowledgeBaseDeleteAny),
	"POST /api/v1/knowledge-document/archive": workspaceRule(rbac.PermKnowledgeBaseDeleteOwn, rbac.PermKnowledgeBaseDeleteAny),
	"POST /api/v1/knowledge-folder/archive":   workspaceRule(rbac.PermKnowledgeBaseDeleteOwn, rbac.PermKnowledgeBaseDeleteAny),
	"GET /api/v1/lark/document-root-list":     workspaceRule(rbac.PermKnowledgeSyncRead),
	// Capabilities & environments overrides
	"POST /api/v1/capability/delete":                      workspaceRule(rbac.PermConnectorCapabilityDelOwn, rbac.PermConnectorCapabilityDelAny),
	"POST /api/v1/capability/skill-draft-delete":          workspaceRule(rbac.PermConnectorCapabilityDelOwn, rbac.PermConnectorCapabilityDelAny),
	"POST /api/v1/capability/yank":                        workspaceRule(rbac.PermConnectorCapabilityDelOwn, rbac.PermConnectorCapabilityDelAny),
	"POST /api/v1/marketplace/asset-delete-draft":         workspaceRule(rbac.PermConnectorCapabilityDelOwn, rbac.PermConnectorCapabilityDelAny),
	"POST /api/v1/marketplace/asset-unpublish":            workspaceRule(rbac.PermConnectorCapabilityDelOwn, rbac.PermConnectorCapabilityDelAny),
	"GET /api/v1/marketplace/mcp-oauth-callback":          {},
	"POST /api/v1/environment-config/environments/delete": workspaceRule(rbac.PermEnvironmentProfileDeleteOwn, rbac.PermEnvironmentProfileDeleteAny),
	"POST /api/v1/environment-config/variables/delete":    workspaceRule(rbac.PermEnvironmentProfileDeleteOwn, rbac.PermEnvironmentProfileDeleteAny),
	"POST /api/v1/openapi-keys/rebind-owner":              workspaceRule(rbac.PermOpenAPIKeyManageAny),
	// Observability & billing
	"GET /api/v1/observability/workspace-model-cost": workspaceRule(rbac.PermWorkspaceBillingCostRead, rbac.PermObservabilityMetricsRead),
	"GET /api/v1/observability/workspace-overview":   workspaceRule(rbac.PermObservabilityMetricsRead),
	"GET /api/v1/observability/workspace-heatmap":    workspaceRule(rbac.PermObservabilityMetricsRead),
	"GET /api/v1/observability/status":               workspaceRule(rbac.PermObservabilityMetricsRead),
	"POST /api/v1/observability/task-metrics":        workspaceRule(rbac.PermObservabilityMetricsRead),
	"POST /api/v1/observability/task-overview":       workspaceRule(rbac.PermObservabilityMetricsRead),
	"POST /api/v1/observability/task-trace":          workspaceRule(rbac.PermObservabilityTraceRead),
	"POST /api/v1/observability/task-context":        workspaceRule(rbac.PermObservabilityTraceRead),
	"POST /api/v1/observability/task-content":        workspaceRule(rbac.PermObservabilityContentReadOwn, rbac.PermObservabilityContentReadAny),
	// Group chat participation
	"POST /api/v1/group-chats/send":                       workspaceRule(rbac.PermGroupchatSessionParticipate),
	"POST /api/v1/group-chats/execute":                    workspaceRule(rbac.PermGroupchatSessionParticipate),
	"POST /api/v1/group-chats/revise":                     workspaceRule(rbac.PermGroupchatSessionParticipate),
	"POST /api/v1/cowork/definition-delete":               workspaceRule(rbac.PermAutomationScheduleDeleteOwn, rbac.PermAutomationScheduleDeleteAny),
	"POST /api/v1/cowork/wait-resolve":                    workspaceRule(rbac.PermAutomationScheduleExecute),
	"POST /api/v1/cowork-events/request-run":              workspaceRule(rbac.PermAutomationScheduleExecute),
	"POST /api/v1/cowork-events/delivery-retry":           workspaceRule(rbac.PermAutomationScheduleExecute),
	"POST /api/v1/agent-flows/run-create":                 workspaceRule(rbac.PermAutomationScheduleExecute),
	"GET /api/v1/skybot/capabilities/list":                workspaceRule(rbac.PermConnectorCapabilityRead),
	"GET /api/v1/marketplace/mcp-asset-policy-get":        workspaceRule(rbac.PermConnectorCapabilityRead),
	"GET /api/v1/environment-config/personal-environment": {},
}

type prefixRule struct {
	method string
	prefix string
	policy routePolicy
}

var prefixRoutePolicies = []prefixRule{
	{http.MethodPost, "/api/v1/llm-gateway/", platformRule(rbac.PermPlatformAIGatewayManage)},
	{http.MethodPost, "/api/v1/platform-llm-credential/", platformRule(rbac.PermPlatformAIGatewayManage)},
	{http.MethodPost, "/api/v1/embedding-gateway/", platformRule(rbac.PermPlatformAIGatewayManage)},
	{http.MethodPost, "/api/v1/embedding-credential/", platformRule(rbac.PermPlatformAIGatewayManage)},
	{http.MethodGet, "/api/v1/platform/tracker-connectors", platformRule(rbac.PermPlatformIMConnectorsManage)},
	{http.MethodPost, "/api/v1/platform/tracker-connectors", platformRule(rbac.PermPlatformIMConnectorsManage)},
	{http.MethodGet, "/api/v1/flow/", workspaceRule(rbac.PermWorkflowFlowRead)},
	{http.MethodGet, "/api/v1/worknode/", workspaceRule(rbac.PermWorkflowFlowRead)},
	{http.MethodPost, "/api/v1/flow/", workspaceRule(rbac.PermWorkflowFlowWrite)},
	{http.MethodPost, "/api/v1/worknode/", workspaceRule(rbac.PermWorkflowFlowWrite)},
	{http.MethodGet, "/api/v1/task/", workspaceRule(rbac.PermWorkflowTaskRead)},
	{http.MethodGet, "/api/v1/work/", workspaceRule(rbac.PermWorkflowTaskRead)},
	{http.MethodPost, "/api/v1/task/", workspaceRule(rbac.PermWorkflowTaskExecute)},
	{http.MethodPost, "/api/v1/work/", workspaceRule(rbac.PermWorkflowTaskExecute)},
	{http.MethodGet, "/api/v1/employees/", workspaceRule(rbac.PermAgentEmployeeRead)},
	{http.MethodGet, "/api/v1/employee/", workspaceRule(rbac.PermAgentEmployeeRead)},
	{http.MethodGet, "/api/v1/cultivation/", workspaceRule(rbac.PermAgentEmployeeRead)},
	{http.MethodGet, "/api/v1/learning/", workspaceRule(rbac.PermAgentEmployeeRead)},
	{http.MethodPost, "/api/v1/cultivation/", workspaceRule(rbac.PermAgentEmployeeTrainingManage)},
	{http.MethodPost, "/api/v1/learning/", workspaceRule(rbac.PermAgentEmployeeTrainingManage)},
	{http.MethodPost, "/api/v1/employees/", workspaceRule(rbac.PermAgentEmployeeWrite)},
	{http.MethodPost, "/api/v1/lark/chat-binding-", workspaceRule(rbac.PermAgentManagedGroupBindingMgmt)},
	{http.MethodGet, "/api/v1/autopilot/", workspaceRule(rbac.PermAgentManagedRead)},
	{http.MethodPost, "/api/v1/autopilot/", workspaceRule(rbac.PermAgentManagedWrite)},
	{http.MethodGet, "/api/v1/cowork/", workspaceRule(rbac.PermAutomationScheduleRead)},
	{http.MethodGet, "/api/v1/cowork-events/", workspaceRule(rbac.PermAutomationScheduleRead)},
	{http.MethodGet, "/api/v1/agent-flows/", workspaceRule(rbac.PermAutomationScheduleRead)},
	{http.MethodPost, "/api/v1/cowork/run-", workspaceRule(rbac.PermAutomationScheduleExecute)},
	{http.MethodPost, "/api/v1/cowork/", workspaceRule(rbac.PermAutomationScheduleWrite)},
	{http.MethodPost, "/api/v1/cowork-events/", workspaceRule(rbac.PermAutomationScheduleWrite)},
	{http.MethodGet, "/api/v1/knowledge-base/", workspaceRule(rbac.PermKnowledgeBaseRead)},
	{http.MethodGet, "/api/v1/knowledge-document/", workspaceRule(rbac.PermKnowledgeBaseRead)},
	{http.MethodGet, "/api/v1/knowledge-folder/", workspaceRule(rbac.PermKnowledgeBaseRead)},
	{http.MethodPost, "/api/v1/knowledge-base/", workspaceRule(rbac.PermKnowledgeBaseWrite)},
	{http.MethodPost, "/api/v1/knowledge-document/", workspaceRule(rbac.PermKnowledgeBaseWrite)},
	{http.MethodPost, "/api/v1/knowledge-folder/", workspaceRule(rbac.PermKnowledgeBaseWrite)},
	{http.MethodPost, "/api/v1/knowledge-grant/", workspaceRule(rbac.PermKnowledgeBaseWrite)},
	{http.MethodGet, "/api/v1/knowledge-sync/", workspaceRule(rbac.PermKnowledgeSyncRead)},
	{http.MethodPost, "/api/v1/knowledge-sync/", workspaceRule(rbac.PermKnowledgeSyncManage)},
	{http.MethodPost, "/api/v1/lark/document-root-", workspaceRule(rbac.PermKnowledgeSyncManage)},
	{http.MethodGet, "/api/v1/knowledge-quality", workspaceRule(rbac.PermKnowledgeQualityRead)},
	{http.MethodPost, "/api/v1/knowledge-quality", workspaceRule(rbac.PermKnowledgeQualityManage)},
	{http.MethodGet, "/api/v1/capability/", workspaceRule(rbac.PermConnectorCapabilityRead)},
	{http.MethodGet, "/api/v1/marketplace/asset-", workspaceRule(rbac.PermConnectorCapabilityRead)},
	{http.MethodPost, "/api/v1/capability/", workspaceRule(rbac.PermConnectorCapabilityWrite)},
	{http.MethodPost, "/api/v1/marketplace/asset-", workspaceRule(rbac.PermConnectorCapabilityWrite)},
	{http.MethodPost, "/api/v1/marketplace/mcp-", workspaceRule(rbac.PermConnectorCapabilityWrite)},
	{http.MethodPost, "/api/v1/skybot/capabilities/", workspaceRule(rbac.PermConnectorCapabilityWrite)},
	{http.MethodGet, "/api/v1/environment-config/", workspaceRule(rbac.PermEnvironmentProfileRead)},
	{http.MethodPost, "/api/v1/environment-config/", workspaceRule(rbac.PermEnvironmentProfileWrite)},
	{http.MethodPost, "/api/v1/development-environment/", workspaceRule(rbac.PermEnvironmentCloudPCUse, rbac.PermEnvironmentCloudPCManageAny)},
	{http.MethodGet, "/api/v1/openapi-keys/", workspaceRule(rbac.PermOpenAPIKeyManageOwn, rbac.PermOpenAPIKeyManageAny)},
	{http.MethodPost, "/api/v1/openapi-keys/", workspaceRule(rbac.PermOpenAPIKeyManageOwn, rbac.PermOpenAPIKeyManageAny)},
	{http.MethodGet, "/api/v1/observability/runs-", workspaceRule(rbac.PermObservabilityMetricsRead, rbac.PermObservabilityTraceRead)},
	{http.MethodGet, "/api/v1/observability/sessions-", workspaceRule(rbac.PermObservabilityMetricsRead, rbac.PermObservabilityTraceRead)},
	{http.MethodPost, "/api/v1/chat/", workspaceRule(rbac.PermChatSessionUse)},
	{http.MethodGet, "/api/v1/group-chats/", workspaceRule(rbac.PermGroupchatSessionRead)},
	{http.MethodPost, "/api/v1/group-chats/", workspaceRule(rbac.PermGroupchatSessionManage)},
	{http.MethodPatch, "/api/v1/group-chats/", workspaceRule(rbac.PermGroupchatSessionManage)},
	{http.MethodPut, "/api/v1/group-chats/", workspaceRule(rbac.PermGroupchatSessionManage)},
	{http.MethodDelete, "/api/v1/group-chats/", workspaceRule(rbac.PermGroupchatSessionManage)},
}

func lookupRoutePolicy(method, path string) (routePolicy, bool) {
	if policy, ok := exactRoutePolicies[method+" "+path]; ok {
		if len(policy.anyOf) == 0 {
			return routePolicy{}, false
		}
		return policy, true
	}
	if policy, ok := matchDynamicRoute(method, path); ok {
		return policy, true
	}
	for _, rule := range prefixRoutePolicies {
		if rule.method == method && strings.HasPrefix(path, rule.prefix) {
			return rule.policy, true
		}
	}
	return routePolicy{}, false
}

func matchDynamicRoute(method, path string) (routePolicy, bool) {
	if strings.HasPrefix(path, "/api/v1/autopilot/agents/") {
		return matchAutopilotAgentRoute(method, path)
	}
	if strings.HasPrefix(path, "/api/v1/workspaces/") && strings.Contains(path, "/skybot/schedules") {
		return matchSkybotScheduleRoute(method, path)
	}
	return routePolicy{}, false
}

func matchAutopilotAgentRoute(method, path string) (routePolicy, bool) {
	if strings.HasSuffix(path, "/im-quota") && (method == http.MethodPost || method == http.MethodPut || method == http.MethodDelete) {
		return workspaceRule(rbac.PermAgentManagedGroupBindingMgmt), true
	}
	if strings.Contains(path, "/im-bindings") && (method == http.MethodPost || method == http.MethodPut || method == http.MethodDelete) {
		return workspaceRule(rbac.PermAgentManagedWrite, rbac.PermAgentManagedGroupBindingMgmt), true
	}
	if method == http.MethodDelete {
		return workspaceRule(rbac.PermAgentManagedDeleteOwn, rbac.PermAgentManagedDeleteAny), true
	}
	return routePolicy{}, false
}

func matchSkybotScheduleRoute(method, path string) (routePolicy, bool) {
	if method == http.MethodGet {
		return workspaceRule(rbac.PermAutomationScheduleRead), true
	}
	if method == http.MethodDelete {
		return workspaceRule(rbac.PermAutomationScheduleDeleteOwn, rbac.PermAutomationScheduleDeleteAny), true
	}
	if strings.HasSuffix(path, "/run") || strings.HasSuffix(path, "/cancel-run") {
		return workspaceRule(rbac.PermAutomationScheduleExecute), true
	}
	return workspaceRule(rbac.PermAutomationScheduleWrite), true
}
