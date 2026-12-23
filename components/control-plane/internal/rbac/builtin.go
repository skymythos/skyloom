package rbac

import (
	"slices"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const (
	RoleIDPlatformAdmin      = "sys:platform:admin"
	RoleIDPlatformOperations = "sys:platform:operations"
	RoleIDPlatformMember     = "sys:platform:member"
	RoleIDWorkspaceAdmin     = "sys:workspace:workspace_admin"
	RoleIDWorkspaceMember    = "sys:workspace:workspace_member"
	RoleIDWorkspaceViewer    = "sys:workspace:workspace_viewer"
	RoleIDTplSecurityAuditor = "tpl:workspace:security_auditor"
	RoleIDTplKnowledgeGov    = "tpl:workspace:knowledge_governor"
	RoleIDTplFinOpsAnalyst   = "tpl:workspace:finops_analyst"
)

type RoleSeed struct {
	ID                string
	ScopeType         ScopeType
	Slug              string
	DisplayName       string
	Description       string
	IsSystem          bool
	IsTemplate        bool
	LockedPermissions []Permission
	Permissions       []Permission
}

func BuiltinRoleSeeds(edition string) []RoleSeed {
	seeds := append(platformBuiltinRoleSeeds(edition), workspaceSystemRoleSeeds(edition)...)
	if edition != EditionCE {
		seeds = append(seeds, eeTemplateRoleSeeds()...)
	}
	return seeds
}

func platformBuiltinRoleSeeds(edition string) []RoleSeed {
	platformAdminPerms := allKeysForScope(ScopePlatform, edition)
	platformOpsPerms := filterOut(platformAdminPerms,
		PermPlatformUsersManage,
		PermPlatformRolesManage,
		PermPlatformRolesRead,
		PermPlatformCapabilitiesManage,
		PermPlatformSecurityVaultMgmt,
	)
	return []RoleSeed{
		{
			ID:                RoleIDPlatformAdmin,
			ScopeType:         ScopePlatform,
			Slug:              string(iam.PlatformRoleAdmin),
			DisplayName:       "平台超级管理员",
			Description:       "全平台最高治理角色，跨工作区具备全量常规资源权限。",
			IsSystem:          true,
			LockedPermissions: filterEdition(edition, PermPlatformRolesManage, PermPlatformUsersManage),
			Permissions:       platformAdminPerms,
		},
		{
			ID:          RoleIDPlatformOperations,
			ScopeType:   ScopePlatform,
			Slug:        string(iam.PlatformRoleOperations),
			DisplayName: "平台运维",
			Description: "负责工作区、模型网关、连接器与沙箱基础设施运维。",
			IsSystem:    true,
			Permissions: platformOpsPerms,
		},
		{
			ID:          RoleIDPlatformMember,
			ScopeType:   ScopePlatform,
			Slug:        string(iam.PlatformRoleMember),
			DisplayName: "普通平台成员",
			Description: "无平台级治理权限，仅受所属工作区角色控制。",
			IsSystem:    true,
			Permissions: []Permission{},
		},
	}
}

func workspaceSystemRoleSeeds(edition string) []RoleSeed {
	wsAdminPerms := filterOut(allKeysForScope(ScopeWorkspace, edition), PermObservabilityContentReadAny)
	wsMemberPerms := filterEdition(edition,
		PermChatSessionUse, PermGroupchatSessionRead, PermGroupchatSessionParticipate,
		PermWorkflowTaskRead, PermWorkflowTaskCreate, PermWorkflowTaskExecute, PermWorkflowTaskDeleteOwn,
		PermWorkflowFlowRead, PermWorkflowFlowWrite, PermWorkflowFlowDeleteOwn,
		PermAgentEmployeeRead, PermAgentEmployeeWrite, PermAgentEmployeeDeleteOwn,
		PermAgentManagedRead, PermAgentManagedWrite, PermAgentManagedDeleteOwn,
		PermAutomationScheduleRead, PermAutomationScheduleWrite, PermAutomationScheduleExecute, PermAutomationScheduleDeleteOwn,
		PermKnowledgeBaseRead, PermKnowledgeBaseWrite, PermKnowledgeBaseDeleteOwn,
		PermKnowledgeSyncRead, PermKnowledgeQualityRead,
		PermConnectorCapabilityRead, PermConnectorCapabilityWrite, PermConnectorCapabilityDelOwn,
		PermEnvironmentProfileRead, PermEnvironmentProfileWrite, PermEnvironmentProfileDeleteOwn,
		PermEnvironmentCloudPCUse, PermOpenAPIKeyManageOwn, PermObservabilityMetricsRead, PermObservabilityTraceRead, PermObservabilityContentReadOwn,
	)
	wsViewerPerms := filterEdition(edition,
		PermGroupchatSessionRead, PermWorkflowTaskRead, PermWorkflowFlowRead,
		PermAgentEmployeeRead, PermAgentManagedRead, PermAutomationScheduleRead,
		PermKnowledgeBaseRead, PermConnectorCapabilityRead, PermEnvironmentProfileRead, PermObservabilityMetricsRead,
	)
	return []RoleSeed{
		{
			ID:                RoleIDWorkspaceAdmin,
			ScopeType:         ScopeWorkspace,
			Slug:              string(iam.WorkspaceAdmin),
			DisplayName:       "工作区管理员",
			Description:       "管理工作区设置、成员与角色，并拥有工作区内全部业务资源权限。",
			IsSystem:          true,
			LockedPermissions: []Permission{PermWorkspaceMembersManage},
			Permissions:       wsAdminPerms,
		},
		{
			ID:          RoleIDWorkspaceMember,
			ScopeType:   ScopeWorkspace,
			Slug:        string(iam.WorkspaceMember),
			DisplayName: "工作区成员",
			Description: "常规协作读写、仅删除本人创建资源、可查看本人运行原文。",
			IsSystem:    true,
			Permissions: wsMemberPerms,
		},
		{
			ID:          RoleIDWorkspaceViewer,
			ScopeType:   ScopeWorkspace,
			Slug:        string(iam.WorkspaceViewer),
			DisplayName: "只读观察者",
			Description: "仅可浏览可见业务与基础运行指标，无写操作与敏感审计权。",
			IsSystem:    true,
			Permissions: wsViewerPerms,
		},
	}
}

func eeTemplateRoleSeeds() []RoleSeed {
	return []RoleSeed{
		{
			ID:          RoleIDTplSecurityAuditor,
			ScopeType:   ScopeWorkspace,
			Slug:        "security_auditor",
			DisplayName: "安全合规审计员",
			Description: "拥有全量指标、Trace 与非个人开发机运行原文审计权，零写权限。",
			IsTemplate:  true,
			Permissions: []Permission{
				PermObservabilityMetricsRead, PermObservabilityTraceRead,
				PermObservabilityContentReadOwn, PermObservabilityContentReadAny,
			},
		},
		{
			ID:          RoleIDTplKnowledgeGov,
			ScopeType:   ScopeWorkspace,
			Slug:        "knowledge_governor",
			DisplayName: "知识治理专家",
			Description: "管理知识库、外部自动同步与知识质量评分治理。",
			IsTemplate:  true,
			Permissions: []Permission{
				PermKnowledgeBaseRead, PermKnowledgeBaseWrite, PermKnowledgeBaseDeleteOwn, PermKnowledgeBaseDeleteAny,
				PermKnowledgeSyncRead, PermKnowledgeSyncManage, PermKnowledgeQualityRead, PermKnowledgeQualityManage,
			},
		},
		{
			ID:          RoleIDTplFinOpsAnalyst,
			ScopeType:   ScopeWorkspace,
			Slug:        "finops_analyst",
			DisplayName: "FinOps 成本分析师",
			Description: "查看团队用量与成本分账面板，隔离业务写入与原文审计。",
			IsTemplate:  true,
			Permissions: []Permission{PermWorkspaceBillingCostRead, PermObservabilityMetricsRead},
		},
	}
}

func PlatformRoleIDForLegacy(role iam.PlatformRole) string {
	switch role {
	case iam.PlatformRoleAdmin:
		return RoleIDPlatformAdmin
	case iam.PlatformRoleOperations:
		return RoleIDPlatformOperations
	default:
		return RoleIDPlatformMember
	}
}

func WorkspaceRoleIDForLegacy(role iam.WorkspaceRole) string {
	switch role {
	case iam.WorkspaceAdmin:
		return RoleIDWorkspaceAdmin
	case iam.WorkspaceViewer:
		return RoleIDWorkspaceViewer
	default:
		return RoleIDWorkspaceMember
	}
}

func LegacyPlatformRoleFromIDs(roleIDs []string, slugByID func(string) string) iam.PlatformRole {
	hasOps := false
	for _, id := range roleIDs {
		slug := id
		if slugByID != nil {
			if s := slugByID(id); s != "" {
				slug = s
			}
		}
		if id == RoleIDPlatformAdmin || slug == string(iam.PlatformRoleAdmin) {
			return iam.PlatformRoleAdmin
		}
		if id == RoleIDPlatformOperations || slug == string(iam.PlatformRoleOperations) {
			hasOps = true
		}
	}
	if hasOps {
		return iam.PlatformRoleOperations
	}
	return iam.PlatformRoleMember
}

func LegacyWorkspaceRoleFromIDs(roleIDs []string, permsByID func(string) []Permission) iam.WorkspaceRole {
	hasWrite := false
	for _, id := range roleIDs {
		if id == RoleIDWorkspaceAdmin {
			return iam.WorkspaceAdmin
		}
		if id == RoleIDWorkspaceMember {
			hasWrite = true
		}
		if permsByID == nil {
			continue
		}
		isAdmin, isWrite := classifyWorkspaceRolePerms(permsByID(id))
		if isAdmin {
			return iam.WorkspaceAdmin
		}
		hasWrite = hasWrite || isWrite
	}
	if hasWrite {
		return iam.WorkspaceMember
	}
	return iam.WorkspaceViewer
}

func classifyWorkspaceRolePerms(perms []Permission) (isAdmin, isWrite bool) {
	for _, perm := range perms {
		if isWorkspaceAdminPermission(perm) {
			return true, true
		}
		if isWorkspaceWritePermission(perm) {
			isWrite = true
		}
	}
	return false, isWrite
}

func isWorkspaceAdminPermission(p Permission) bool {
	return p == PermWorkspaceMembersManage || p == PermWorkspaceSettingsManage || p == PermWorkspaceRolesManage
}

func isWorkspaceWritePermission(p Permission) bool {
	switch p {
	case PermChatSessionUse,
		PermGroupchatSessionParticipate,
		PermGroupchatSessionManage,
		PermWorkflowTaskCreate,
		PermWorkflowTaskExecute,
		PermWorkflowTaskDeleteOwn,
		PermWorkflowTaskDeleteAny,
		PermWorkflowFlowWrite,
		PermWorkflowFlowDeleteOwn,
		PermWorkflowFlowDeleteAny,
		PermAgentEmployeeWrite,
		PermAgentEmployeeDeleteOwn,
		PermAgentEmployeeDeleteAny,
		PermAgentEmployeeTrainingManage,
		PermAgentManagedWrite,
		PermAgentManagedDeleteOwn,
		PermAgentManagedDeleteAny,
		PermAgentManagedGroupBindingMgmt,
		PermAutomationScheduleWrite,
		PermAutomationScheduleExecute,
		PermAutomationScheduleDeleteOwn,
		PermAutomationScheduleDeleteAny,
		PermKnowledgeBaseWrite,
		PermKnowledgeBaseDeleteOwn,
		PermKnowledgeBaseDeleteAny,
		PermKnowledgeSyncManage,
		PermKnowledgeQualityManage,
		PermConnectorCapabilityWrite,
		PermConnectorCapabilityDelOwn,
		PermConnectorCapabilityDelAny,
		PermEnvironmentProfileWrite,
		PermEnvironmentProfileDeleteOwn,
		PermEnvironmentProfileDeleteAny,
		PermEnvironmentCloudPCUse,
		PermEnvironmentCloudPCManageAny,
		PermOpenAPIKeyManageOwn,
		PermOpenAPIKeyManageAny:
		return true
	default:
		return false
	}
}

func filterOut(items []Permission, exclude ...Permission) []Permission {
	out := make([]Permission, 0, len(items))
	for _, item := range items {
		if !slices.Contains(exclude, item) {
			out = append(out, item)
		}
	}
	return out
}

func filterEdition(edition string, items ...Permission) []Permission {
	out := make([]Permission, 0, len(items))
	for _, item := range items {
		desc, ok := LookupDescriptor(item)
		if !ok {
			continue
		}
		if edition == EditionCE && desc.Edition == PermEditionEE {
			continue
		}
		out = append(out, item)
	}
	return out
}
