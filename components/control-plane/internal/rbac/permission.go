package rbac

import (
	"errors"
	"fmt"
	"slices"
)

const (
	EditionCE = "ce"
	EditionEE = "ee"
)

type Permission string

const (
	PermPlatformUsersRead          Permission = "platform.users:read"
	PermPlatformUsersManage        Permission = "platform.users:manage"
	PermPlatformRolesRead          Permission = "platform.roles:read"
	PermPlatformRolesManage        Permission = "platform.roles:manage"
	PermPlatformWorkspacesRead     Permission = "platform.workspaces:read"
	PermPlatformWorkspacesManage   Permission = "platform.workspaces:manage"
	PermPlatformAIGatewayManage    Permission = "platform.ai_gateway:manage"
	PermPlatformIMConnectorsManage Permission = "platform.im_connectors:manage"
	PermPlatformGitProvidersManage Permission = "platform.git_providers:manage"
	PermPlatformSandboxInfraManage Permission = "platform.sandbox_infra:manage"
	PermPlatformCapabilitiesManage Permission = "platform.capabilities:manage"
	PermPlatformSecurityVaultMgmt  Permission = "platform.security_vault:manage"

	PermWorkspaceSettingsRead    Permission = "workspace.settings:read"
	PermWorkspaceSettingsManage  Permission = "workspace.settings:manage"
	PermWorkspaceMembersRead     Permission = "workspace.members:read"
	PermWorkspaceMembersManage   Permission = "workspace.members:manage"
	PermWorkspaceRolesRead       Permission = "workspace.roles:read"
	PermWorkspaceRolesManage     Permission = "workspace.roles:manage"
	PermWorkspaceBillingCostRead Permission = "workspace.billing_cost:read"

	PermChatSessionUse              Permission = "chat.session:use"
	PermGroupchatSessionRead        Permission = "groupchat.session:read"
	PermGroupchatSessionParticipate Permission = "groupchat.session:participate"
	PermGroupchatSessionManage      Permission = "groupchat.session:manage"
	PermWorkflowTaskRead            Permission = "workflow.task:read"
	PermWorkflowTaskCreate          Permission = "workflow.task:create"
	PermWorkflowTaskExecute         Permission = "workflow.task:execute"
	PermWorkflowTaskDeleteOwn       Permission = "workflow.task:delete_own"
	PermWorkflowTaskDeleteAny       Permission = "workflow.task:delete_any"
	PermWorkflowFlowRead            Permission = "workflow.flow:read"
	PermWorkflowFlowWrite           Permission = "workflow.flow:write"
	PermWorkflowFlowDeleteOwn       Permission = "workflow.flow:delete_own"
	PermWorkflowFlowDeleteAny       Permission = "workflow.flow:delete_any"

	PermAgentEmployeeRead            Permission = "agent.employee:read"
	PermAgentEmployeeWrite           Permission = "agent.employee:write"
	PermAgentEmployeeDeleteOwn       Permission = "agent.employee:delete_own"
	PermAgentEmployeeDeleteAny       Permission = "agent.employee:delete_any"
	PermAgentEmployeeTrainingManage  Permission = "agent.employee_training:manage"
	PermAgentManagedRead             Permission = "agent.managed:read"
	PermAgentManagedWrite            Permission = "agent.managed:write"
	PermAgentManagedDeleteOwn        Permission = "agent.managed:delete_own"
	PermAgentManagedDeleteAny        Permission = "agent.managed:delete_any"
	PermAgentManagedGroupBindingMgmt Permission = "agent.managed_group_binding:manage"
	PermAutomationScheduleRead       Permission = "automation.schedule:read"
	PermAutomationScheduleWrite      Permission = "automation.schedule:write"
	PermAutomationScheduleExecute    Permission = "automation.schedule:execute"
	PermAutomationScheduleDeleteOwn  Permission = "automation.schedule:delete_own"
	PermAutomationScheduleDeleteAny  Permission = "automation.schedule:delete_any"

	PermKnowledgeBaseRead           Permission = "knowledge.base:read"
	PermKnowledgeBaseWrite          Permission = "knowledge.base:write"
	PermKnowledgeBaseDeleteOwn      Permission = "knowledge.base:delete_own"
	PermKnowledgeBaseDeleteAny      Permission = "knowledge.base:delete_any"
	PermKnowledgeSyncRead           Permission = "knowledge.sync:read"
	PermKnowledgeSyncManage         Permission = "knowledge.sync:manage"
	PermKnowledgeQualityRead        Permission = "knowledge.quality:read"
	PermKnowledgeQualityManage      Permission = "knowledge.quality:manage"
	PermConnectorCapabilityRead     Permission = "connector.capability:read"
	PermConnectorCapabilityWrite    Permission = "connector.capability:write"
	PermConnectorCapabilityDelOwn   Permission = "connector.capability:delete_own"
	PermConnectorCapabilityDelAny   Permission = "connector.capability:delete_any"
	PermEnvironmentProfileRead      Permission = "environment.profile:read"
	PermEnvironmentProfileWrite     Permission = "environment.profile:write"
	PermEnvironmentProfileDeleteOwn Permission = "environment.profile:delete_own"
	PermEnvironmentProfileDeleteAny Permission = "environment.profile:delete_any"
	PermEnvironmentCloudPCUse       Permission = "environment.cloud_pc:use"
	PermEnvironmentCloudPCManageAny Permission = "environment.cloud_pc:manage_any"
	// #nosec G101 -- RBAC permission key constant, not a credential.
	PermOpenAPIKeyManageOwn Permission = "openapi.key:manage_own"
	// #nosec G101 -- RBAC permission key constant, not a credential.
	PermOpenAPIKeyManageAny Permission = "openapi.key:manage_any"

	PermObservabilityMetricsRead    Permission = "observability.metrics:read"
	PermObservabilityTraceRead      Permission = "observability.trace:read"
	PermObservabilityContentReadOwn Permission = "observability.content:read_own"
	PermObservabilityContentReadAny Permission = "observability.content:read_any"
)

type PermissionEdition string

const (
	PermEditionCore PermissionEdition = "core"
	PermEditionEE   PermissionEdition = "ee"
)

type Descriptor struct {
	Key       Permission        `json:"key"`
	ScopeType ScopeType         `json:"scopeType"`
	Domain    string            `json:"domain"`
	LabelZh   string            `json:"labelZh"`
	LabelEn   string            `json:"labelEn"`
	Edition   PermissionEdition `json:"edition"`
}

var (
	ErrUnknownPermission = errors.New("unknown rbac permission")
	ErrScopeMismatch     = errors.New("permission does not match role scope")
)

var permissionCatalog = []Descriptor{
	{Key: PermPlatformUsersRead, ScopeType: ScopePlatform, Domain: "platform", LabelZh: "查看平台账号", LabelEn: "View platform users", Edition: PermEditionCore},
	{Key: PermPlatformUsersManage, ScopeType: ScopePlatform, Domain: "platform", LabelZh: "管理平台账号与启停", LabelEn: "Manage platform users", Edition: PermEditionCore},
	{Key: PermPlatformRolesRead, ScopeType: ScopePlatform, Domain: "platform", LabelZh: "查看平台与模板角色", LabelEn: "View platform and template roles", Edition: PermEditionEE},
	{Key: PermPlatformRolesManage, ScopeType: ScopePlatform, Domain: "platform", LabelZh: "管理平台角色与分配", LabelEn: "Manage platform roles and assignments", Edition: PermEditionEE},
	{Key: PermPlatformWorkspacesRead, ScopeType: ScopePlatform, Domain: "platform", LabelZh: "查看全部工作区", LabelEn: "View all workspaces", Edition: PermEditionCore},
	{Key: PermPlatformWorkspacesManage, ScopeType: ScopePlatform, Domain: "platform", LabelZh: "管理工作区生命周期", LabelEn: "Manage workspace lifecycle", Edition: PermEditionCore},
	{Key: PermPlatformAIGatewayManage, ScopeType: ScopePlatform, Domain: "platform", LabelZh: "管理模型网关", LabelEn: "Manage AI gateways", Edition: PermEditionCore},
	{Key: PermPlatformIMConnectorsManage, ScopeType: ScopePlatform, Domain: "platform", LabelZh: "管理企业 IM 连接器", LabelEn: "Manage enterprise IM connectors", Edition: PermEditionCore},
	{Key: PermPlatformGitProvidersManage, ScopeType: ScopePlatform, Domain: "platform", LabelZh: "管理平台 Git 服务", LabelEn: "Manage platform Git providers", Edition: PermEditionCore},
	{Key: PermPlatformSandboxInfraManage, ScopeType: ScopePlatform, Domain: "platform", LabelZh: "管理沙箱基础设施", LabelEn: "Manage sandbox infrastructure", Edition: PermEditionCore},
	{Key: PermPlatformCapabilitiesManage, ScopeType: ScopePlatform, Domain: "platform", LabelZh: "管理平台公共能力策略", LabelEn: "Manage platform capability policies", Edition: PermEditionCore},
	{Key: PermPlatformSecurityVaultMgmt, ScopeType: ScopePlatform, Domain: "platform", LabelZh: "管理零明文安全网关与密钥", LabelEn: "Manage security vault and KMS", Edition: PermEditionEE},

	{Key: PermWorkspaceSettingsRead, ScopeType: ScopeWorkspace, Domain: "workspace", LabelZh: "查看工作区设置", LabelEn: "View workspace settings", Edition: PermEditionCore},
	{Key: PermWorkspaceSettingsManage, ScopeType: ScopeWorkspace, Domain: "workspace", LabelZh: "修改工作区设置", LabelEn: "Manage workspace settings", Edition: PermEditionCore},
	{Key: PermWorkspaceMembersRead, ScopeType: ScopeWorkspace, Domain: "workspace", LabelZh: "查看成员与邀请", LabelEn: "View workspace members", Edition: PermEditionCore},
	{Key: PermWorkspaceMembersManage, ScopeType: ScopeWorkspace, Domain: "workspace", LabelZh: "管理成员、邀请与角色分配", LabelEn: "Manage members, invitations and roles", Edition: PermEditionCore},
	{Key: PermWorkspaceRolesRead, ScopeType: ScopeWorkspace, Domain: "workspace", LabelZh: "查看工作区角色", LabelEn: "View workspace roles", Edition: PermEditionEE},
	{Key: PermWorkspaceRolesManage, ScopeType: ScopeWorkspace, Domain: "workspace", LabelZh: "管理工作区专属角色", LabelEn: "Manage workspace custom roles", Edition: PermEditionEE},
	{Key: PermWorkspaceBillingCostRead, ScopeType: ScopeWorkspace, Domain: "workspace", LabelZh: "查看团队成本分账", LabelEn: "View team cost analytics", Edition: PermEditionEE},

	{Key: PermChatSessionUse, ScopeType: ScopeWorkspace, Domain: "collaboration", LabelZh: "发起与参与 Agent 对话", LabelEn: "Use agent chat sessions", Edition: PermEditionCore},
	{Key: PermGroupchatSessionRead, ScopeType: ScopeWorkspace, Domain: "collaboration", LabelZh: "查看群聊与群沙箱", LabelEn: "View group chats and sandboxes", Edition: PermEditionEE},
	{Key: PermGroupchatSessionParticipate, ScopeType: ScopeWorkspace, Domain: "collaboration", LabelZh: "参与多 Agent 群聊", LabelEn: "Participate in group chats", Edition: PermEditionEE},
	{Key: PermGroupchatSessionManage, ScopeType: ScopeWorkspace, Domain: "collaboration", LabelZh: "管理群聊与群调度", LabelEn: "Manage group chats and schedules", Edition: PermEditionEE},
	{Key: PermWorkflowTaskRead, ScopeType: ScopeWorkspace, Domain: "workflow", LabelZh: "查看工程任务", LabelEn: "View workflow tasks", Edition: PermEditionCore},
	{Key: PermWorkflowTaskCreate, ScopeType: ScopeWorkspace, Domain: "workflow", LabelZh: "创建工程任务", LabelEn: "Create workflow tasks", Edition: PermEditionCore},
	{Key: PermWorkflowTaskExecute, ScopeType: ScopeWorkspace, Domain: "workflow", LabelZh: "执行与控制任务", LabelEn: "Execute workflow tasks", Edition: PermEditionCore},
	{Key: PermWorkflowTaskDeleteOwn, ScopeType: ScopeWorkspace, Domain: "workflow", LabelZh: "删除本人创建的任务", LabelEn: "Delete own workflow tasks", Edition: PermEditionCore},
	{Key: PermWorkflowTaskDeleteAny, ScopeType: ScopeWorkspace, Domain: "workflow", LabelZh: "删除任意工程任务", LabelEn: "Delete any workflow task", Edition: PermEditionCore},
	{Key: PermWorkflowFlowRead, ScopeType: ScopeWorkspace, Domain: "workflow", LabelZh: "查看 Flow 与节点模板", LabelEn: "View flows and worknodes", Edition: PermEditionCore},
	{Key: PermWorkflowFlowWrite, ScopeType: ScopeWorkspace, Domain: "workflow", LabelZh: "创建与编辑 Flow 模板", LabelEn: "Create and edit flows", Edition: PermEditionCore},
	{Key: PermWorkflowFlowDeleteOwn, ScopeType: ScopeWorkspace, Domain: "workflow", LabelZh: "删除本人创建的 Flow", LabelEn: "Delete own flows", Edition: PermEditionCore},
	{Key: PermWorkflowFlowDeleteAny, ScopeType: ScopeWorkspace, Domain: "workflow", LabelZh: "删除任意 Flow 模板", LabelEn: "Delete any flow", Edition: PermEditionCore},

	{Key: PermAgentEmployeeRead, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "查看数字员工", LabelEn: "View digital employees", Edition: PermEditionCore},
	{Key: PermAgentEmployeeWrite, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "创建与编辑数字员工", LabelEn: "Create and edit digital employees", Edition: PermEditionCore},
	{Key: PermAgentEmployeeDeleteOwn, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "删除本人创建的数字员工", LabelEn: "Delete own digital employees", Edition: PermEditionCore},
	{Key: PermAgentEmployeeDeleteAny, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "删除任意数字员工", LabelEn: "Delete any digital employee", Edition: PermEditionCore},
	{Key: PermAgentEmployeeTrainingManage, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "管理员工自主经验训练", LabelEn: "Manage employee training", Edition: PermEditionEE},
	{Key: PermAgentManagedRead, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "查看 Managed Agent", LabelEn: "View managed agents", Edition: PermEditionCore},
	{Key: PermAgentManagedWrite, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "创建与编辑 Managed Agent", LabelEn: "Create and edit managed agents", Edition: PermEditionCore},
	{Key: PermAgentManagedDeleteOwn, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "删除本人创建的 Managed Agent", LabelEn: "Delete own managed agents", Edition: PermEditionCore},
	{Key: PermAgentManagedDeleteAny, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "删除任意 Managed Agent", LabelEn: "Delete any managed agent", Edition: PermEditionCore},
	{Key: PermAgentManagedGroupBindingMgmt, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "管理 Agent 群绑定与配额", LabelEn: "Manage agent group bindings and quotas", Edition: PermEditionEE},
	{Key: PermAutomationScheduleRead, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "查看自动化编排", LabelEn: "View automations", Edition: PermEditionCore},
	{Key: PermAutomationScheduleWrite, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "创建与编辑自动化编排", LabelEn: "Create and edit automations", Edition: PermEditionCore},
	{Key: PermAutomationScheduleExecute, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "执行与启停自动化编排", LabelEn: "Execute automations", Edition: PermEditionCore},
	{Key: PermAutomationScheduleDeleteOwn, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "删除本人创建的自动化编排", LabelEn: "Delete own automations", Edition: PermEditionCore},
	{Key: PermAutomationScheduleDeleteAny, ScopeType: ScopeWorkspace, Domain: "agent", LabelZh: "删除任意自动化编排", LabelEn: "Delete any automation", Edition: PermEditionCore},

	{Key: PermKnowledgeBaseRead, ScopeType: ScopeWorkspace, Domain: "knowledge", LabelZh: "查看与检索知识库", LabelEn: "View and search knowledge bases", Edition: PermEditionCore},
	{Key: PermKnowledgeBaseWrite, ScopeType: ScopeWorkspace, Domain: "knowledge", LabelZh: "创建与编辑知识库文档", LabelEn: "Create and edit knowledge bases", Edition: PermEditionCore},
	{Key: PermKnowledgeBaseDeleteOwn, ScopeType: ScopeWorkspace, Domain: "knowledge", LabelZh: "删除本人创建的知识库", LabelEn: "Delete own knowledge bases", Edition: PermEditionCore},
	{Key: PermKnowledgeBaseDeleteAny, ScopeType: ScopeWorkspace, Domain: "knowledge", LabelZh: "删除任意知识库", LabelEn: "Delete any knowledge base", Edition: PermEditionCore},
	{Key: PermKnowledgeSyncRead, ScopeType: ScopeWorkspace, Domain: "knowledge", LabelZh: "查看知识自动同步", LabelEn: "View knowledge sync tasks", Edition: PermEditionEE},
	{Key: PermKnowledgeSyncManage, ScopeType: ScopeWorkspace, Domain: "knowledge", LabelZh: "管理知识自动同步", LabelEn: "Manage knowledge sync tasks", Edition: PermEditionEE},
	{Key: PermKnowledgeQualityRead, ScopeType: ScopeWorkspace, Domain: "knowledge", LabelZh: "查看知识质量评分", LabelEn: "View knowledge quality reports", Edition: PermEditionEE},
	{Key: PermKnowledgeQualityManage, ScopeType: ScopeWorkspace, Domain: "knowledge", LabelZh: "管理知识质量治理", LabelEn: "Manage knowledge quality policies", Edition: PermEditionEE},

	{Key: PermConnectorCapabilityRead, ScopeType: ScopeWorkspace, Domain: "connector", LabelZh: "查看连接器与能力", LabelEn: "View connectors and capabilities", Edition: PermEditionCore},
	{Key: PermConnectorCapabilityWrite, ScopeType: ScopeWorkspace, Domain: "connector", LabelZh: "创建与编辑连接器", LabelEn: "Create and edit connectors", Edition: PermEditionCore},
	{Key: PermConnectorCapabilityDelOwn, ScopeType: ScopeWorkspace, Domain: "connector", LabelZh: "删除本人创建的连接器", LabelEn: "Delete own connectors", Edition: PermEditionCore},
	{Key: PermConnectorCapabilityDelAny, ScopeType: ScopeWorkspace, Domain: "connector", LabelZh: "删除任意连接器", LabelEn: "Delete any connector", Edition: PermEditionCore},
	{Key: PermEnvironmentProfileRead, ScopeType: ScopeWorkspace, Domain: "environment", LabelZh: "查看运行环境配置", LabelEn: "View environment profiles", Edition: PermEditionCore},
	{Key: PermEnvironmentProfileWrite, ScopeType: ScopeWorkspace, Domain: "environment", LabelZh: "创建与编辑运行环境配置", LabelEn: "Create and edit environment profiles", Edition: PermEditionCore},
	{Key: PermEnvironmentProfileDeleteOwn, ScopeType: ScopeWorkspace, Domain: "environment", LabelZh: "删除本人创建的环境配置", LabelEn: "Delete own environment profiles", Edition: PermEditionCore},
	{Key: PermEnvironmentProfileDeleteAny, ScopeType: ScopeWorkspace, Domain: "environment", LabelZh: "删除任意环境配置", LabelEn: "Delete any environment profile", Edition: PermEditionCore},
	{Key: PermEnvironmentCloudPCUse, ScopeType: ScopeWorkspace, Domain: "environment", LabelZh: "使用本人开发机", LabelEn: "Use personal cloud PC", Edition: PermEditionCore},
	{Key: PermEnvironmentCloudPCManageAny, ScopeType: ScopeWorkspace, Domain: "environment", LabelZh: "管理工作区他人运行时实例", LabelEn: "Manage any runtime instance", Edition: PermEditionCore},
	{Key: PermOpenAPIKeyManageOwn, ScopeType: ScopeWorkspace, Domain: "openapi", LabelZh: "管理本人 OpenAPI Key", LabelEn: "Manage own OpenAPI keys", Edition: PermEditionCore},
	{Key: PermOpenAPIKeyManageAny, ScopeType: ScopeWorkspace, Domain: "openapi", LabelZh: "管理工作区全部 OpenAPI Key", LabelEn: "Manage any OpenAPI key", Edition: PermEditionCore},

	{Key: PermObservabilityMetricsRead, ScopeType: ScopeWorkspace, Domain: "observability", LabelZh: "查看运行概览与指标", LabelEn: "View observability metrics", Edition: PermEditionCore},
	{Key: PermObservabilityTraceRead, ScopeType: ScopeWorkspace, Domain: "observability", LabelZh: "查看深度 Trace 瀑布流", LabelEn: "View deep trace waterfalls", Edition: PermEditionEE},
	{Key: PermObservabilityContentReadOwn, ScopeType: ScopeWorkspace, Domain: "observability", LabelZh: "查看本人运行原文", LabelEn: "Reveal own execution content", Edition: PermEditionCore},
	{Key: PermObservabilityContentReadAny, ScopeType: ScopeWorkspace, Domain: "observability", LabelZh: "审计他人运行原文（非开发机）", LabelEn: "Audit others' execution content", Edition: PermEditionEE},
}

var descriptorIndex = buildDescriptorIndex()

func buildDescriptorIndex() map[Permission]Descriptor {
	idx := make(map[Permission]Descriptor, len(permissionCatalog))
	for _, desc := range permissionCatalog {
		idx[desc.Key] = desc
	}
	return idx
}

func LookupDescriptor(perm Permission) (Descriptor, bool) {
	desc, ok := descriptorIndex[perm]
	return desc, ok
}

func PermissionsForEdition(edition string) []Descriptor {
	if edition != EditionCE {
		return slices.Clone(permissionCatalog)
	}
	out := make([]Descriptor, 0, len(permissionCatalog))
	for _, desc := range permissionCatalog {
		if desc.Edition == PermEditionCore {
			out = append(out, desc)
		}
	}
	return out
}

func ValidateForScope(scope ScopeType, perm Permission, edition string) error {
	desc, ok := descriptorIndex[perm]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownPermission, perm)
	}
	if edition == EditionCE && desc.Edition == PermEditionEE {
		return fmt.Errorf("%w: %s", ErrUnknownPermission, perm)
	}
	if desc.ScopeType != scope {
		return fmt.Errorf("%w: %s requires %s", ErrScopeMismatch, perm, desc.ScopeType)
	}
	return nil
}

func allKeysForScope(scope ScopeType, edition string) []Permission {
	var out []Permission
	for _, desc := range permissionCatalog {
		if desc.ScopeType != scope {
			continue
		}
		if edition == EditionCE && desc.Edition == PermEditionEE {
			continue
		}
		out = append(out, desc.Key)
	}
	return out
}
