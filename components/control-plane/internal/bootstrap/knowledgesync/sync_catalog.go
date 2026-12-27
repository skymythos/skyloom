package knowledgesync

import (
	"context"
	"fmt"
	"strings"

	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

func (s *SyncService) actor(ctx context.Context, p iam.Principal, ws string, manage bool) (iam.Principal, error) {
	if p.SubjectID == "" || ws == "" || s.identities == nil {
		return iam.Principal{}, documentsync.ErrAuthorization
	}
	live, err := s.identities.ResolveActivePrincipal(ctx, p.SubjectID)
	if err != nil || !live.CanAccessWorkspace(ws) || manage && !live.CanManageWorkspace(ws) {
		return iam.Principal{}, documentsync.ErrAuthorization
	}
	return live, nil
}
func (s *SyncService) organization(ctx context.Context, p iam.Principal, ws string) (string, error) {
	if s.workspaces != nil {
		return s.persistedWorkspaceOrganization(ctx, p, ws)
	}
	for _, membership := range p.Memberships {
		if membership.WorkspaceID == ws && membership.OrganizationID != "" {
			return membership.OrganizationID, nil
		}
	}
	return s.legacyWorkspaceOrganization(ctx, p, ws)
}

func (s *SyncService) persistedWorkspaceOrganization(ctx context.Context, p iam.Principal, ws string) (string, error) {
	workspace, err := s.workspaces.FindWorkspace(ctx, ws)
	if err != nil {
		return "", err
	}
	if workspace.Status != "active" || !p.CanAccessWorkspace(ws) {
		return "", documentsync.ErrAuthorization
	}
	return workspace.OrganizationID, nil
}

func (s *SyncService) legacyWorkspaceOrganization(ctx context.Context, p iam.Principal, ws string) (string, error) {
	workspaces, err := s.identities.ListWorkspaces(ctx, p)
	if err != nil {
		return "", err
	}
	for _, workspace := range workspaces {
		if workspace.ID == ws && workspace.Status == "active" {
			return workspace.OrganizationID, nil
		}
	}
	return "", documentsync.ErrAuthorization
}

func (s *SyncService) Catalog(ctx context.Context, p iam.Principal, ws string) (knowledgeSyncCatalog, error) {
	p, err := s.actor(ctx, p, ws, false)
	if err != nil {
		return knowledgeSyncCatalog{}, err
	}
	sources, err := s.sourceCatalog(ctx, p, ws)
	if err != nil {
		return knowledgeSyncCatalog{}, err
	}
	if s.knowledge == nil {
		return knowledgeSyncCatalog{}, knowledge.ErrBackendUnavailable
	}
	bases, err := s.knowledge.ListWorkspace(ctx, TaskPrincipal(p), ws)
	if err != nil {
		return knowledgeSyncCatalog{}, err
	}
	result := knowledgeSyncCatalog{CanManage: p.CanManageWorkspace(ws), CanManageCapabilities: p.IsPlatformAdmin(), Sources: sources, KnowledgeBases: []knowledgeSyncBase{}}
	for _, base := range bases {
		if base.Status == knowledge.KnowledgeBaseActive {
			result.KnowledgeBases = append(result.KnowledgeBases, knowledgeSyncBase{ID: base.ID, Name: base.Name, Description: base.Description, Scope: string(base.Scope), OwnerWorkspaceID: base.OwnerWorkspaceID})
		}
	}
	return result, nil
}
func (s *SyncService) sourceCatalog(ctx context.Context, p iam.Principal, ws string) ([]knowledgeSyncSource, error) {
	org, err := s.organization(ctx, p, ws)
	if err != nil {
		return nil, err
	}
	ctx = iam.WithPrincipal(ctx, p)
	capabilities, err := s.repository.ListCapabilities(ctx)
	if err != nil {
		return nil, err
	}
	permissions := map[string]documentsync.Capability{}
	for _, value := range capabilities {
		permissions[value.ConnectorID] = value
	}
	exposed, err := s.sourceVisibility(ctx, p, ws)
	if err != nil {
		return nil, err
	}
	result, err := s.enterpriseSources(ctx, p, ws, org)
	if err != nil {
		return nil, err
	}
	gitSources, err := s.gitSources(ctx, p)
	if err != nil {
		return nil, err
	}
	result = append(result, gitSources...)
	for index := range result {
		value := &result[index]
		permission := permissions[knowledgeSyncPermissionKey(org, value.ConnectorID)]
		value.DocumentSyncEnabled, value.Revision = permission.DocumentSyncEnabled, permission.Revision
		value.Exposed = value.Enabled
		if policy, exists := exposed[value.ConnectorID]; exists {
			value.Exposed = policy.Exposed
			value.ExposureRevision = policy.Revision
		}
		value.BlockedReason = knowledgeSyncBlockedReason(*value)
		value.Available = value.BlockedReason == ""
	}
	return append(result, knowledgeSyncSource{SourceType: "api", ConnectorID: "api", Name: "业务 API 导入", Enabled: true, Exposed: true, DocumentSyncEnabled: true, Available: true}), nil
}
func (s *SyncService) sourceVisibility(ctx context.Context, p iam.Principal, ws string) (map[string]connectordefinition.ConnectorDefinition, error) {
	result := map[string]connectordefinition.ConnectorDefinition{}
	if s.definitions == nil {
		return result, nil
	}
	values, err := s.definitions.ListConnectorDefinitions(ctx, p, ws)
	if err != nil {
		return nil, err
	}
	for _, value := range values {
		result[value.ID] = value
	}
	return result, nil
}
func (s *SyncService) enterpriseSources(ctx context.Context, p iam.Principal, ws, org string) ([]knowledgeSyncSource, error) {
	statuses, connections, err := s.enterpriseSourceInputs(ctx, p, ws, org)
	if err != nil {
		return nil, err
	}
	result := []knowledgeSyncSource{}
	for _, kind := range []string{"feishu", "lark", "slack", "dingtalk", "wecom"} {
		value := knowledgeSyncEnterpriseSource(p.SubjectID, kind, statuses, connections)
		if s.providerRevision != nil {
			revision, revisionErr := s.providerRevision(ctx, org, kind)
			if revisionErr != nil {
				return nil, revisionErr
			}
			value.ConnectorRevision = revision
		}
		result = append(result, value)
	}
	return result, nil
}

func (s *SyncService) enterpriseSourceInputs(ctx context.Context, p iam.Principal, ws, org string) ([]enterpriseconnector.ProviderStatus, []enterpriseconnector.ContentConnection, error) {
	statuses := []enterpriseconnector.ProviderStatus{}
	if s.providerStatuses != nil {
		values, err := s.providerStatuses(ctx, org)
		if err != nil {
			return nil, nil, err
		}
		statuses = values
	}
	connections := []enterpriseconnector.ContentConnection{}
	if s.connections != nil {
		values, err := s.connections.ListConnections(ctx, knowledgeSyncEnterprisePrincipal(p), ws)
		if err != nil {
			return nil, nil, err
		}
		connections = values
	}
	return statuses, connections, nil
}

func knowledgeSyncEnterpriseSource(user, kind string, statuses []enterpriseconnector.ProviderStatus, connections []enterpriseconnector.ContentConnection) knowledgeSyncSource {
	name := knowledgeSyncEnterpriseName(kind)
	source := knowledgeSyncSource{SourceType: kind, ConnectorID: "enterprise-" + kind, Name: name, Authorization: knowledgeSyncEnterpriseAuthorization(user, kind, name, connections)}
	for _, status := range statuses {
		if status.ID == kind {
			source.Enabled = status.ContentGrantEnabled
		}
	}
	return source
}

func knowledgeSyncEnterpriseName(kind string) string {
	switch kind {
	case "lark":
		return "Lark"
	case "slack":
		return "Slack"
	case "dingtalk":
		return "钉钉"
	case "wecom":
		return "企业微信"
	default:
		return "飞书"
	}
}

func knowledgeSyncEnterpriseAuthorization(user, kind, name string, connections []enterpriseconnector.ContentConnection) *knowledgeSyncAuthorization {
	authorization := &knowledgeSyncAuthorization{Status: "missing", Name: name + " · 个人账号"}
	for _, connection := range connections {
		if connection.Provider != kind || connection.OwnerUserID != user || authorization.Status == "ready" {
			continue
		}
		status := "expired"
		if connection.Status == enterpriseconnector.ConnectionActive {
			status = "ready"
		}
		authorization = &knowledgeSyncAuthorization{ID: connection.ID, Name: name + " · " + connection.ExternalTenantID, Status: status, Generation: connection.Revision}
	}
	return authorization
}

func (s *SyncService) gitSources(ctx context.Context, p iam.Principal) ([]knowledgeSyncSource, error) {
	if s.git == nil {
		return []knowledgeSyncSource{}, nil
	}
	values, err := s.availableGitSources(ctx, p)
	if err != nil {
		return nil, err
	}
	result := []knowledgeSyncSource{}
	for _, value := range values {
		if value.Provider != gitconnector.ProviderGitHub {
			continue
		}
		source, sourceErr := s.gitSource(ctx, value)
		if sourceErr != nil {
			return nil, sourceErr
		}
		result = append(result, source)
	}
	return result, nil
}

func (s *SyncService) gitSource(ctx context.Context, value gitconnector.AvailableConnector) (knowledgeSyncSource, error) {
	source := knowledgeSyncSource{SourceType: "github_wiki", ConnectorID: "git-" + value.ID, Name: value.Name, Enabled: value.Enabled, ConnectorRevision: value.Revision, Authorization: &knowledgeSyncAuthorization{ID: "git-" + value.ID, Name: value.Name + " · 个人凭据", Status: "missing"}}
	if !value.Enabled {
		return source, nil
	}
	statuses, err := s.git.StatusCurrent(ctx, value.ID)
	if err != nil {
		return source, err
	}
	knowledgeSyncGitAuthorization(source.Authorization, value.ID, statuses)
	return source, nil
}

func knowledgeSyncGitAuthorization(authorization *knowledgeSyncAuthorization, connector string, statuses []gitconnector.CredentialStatus) {
	for _, status := range statuses {
		if status.ConnectorID != connector {
			continue
		}
		if status.Configured {
			authorization.Status = "ready"
		}
		if status.NeedsReauthorization {
			authorization.Status = "expired"
		}
	}
}

func (s *SyncService) availableGitSources(ctx context.Context, p iam.Principal) ([]gitconnector.AvailableConnector, error) {
	if !p.IsPlatformAdmin() {
		return s.git.ListAvailable(ctx)
	}
	values, err := s.git.ListAdmin(ctx)
	if err != nil {
		return nil, err
	}
	result := []gitconnector.AvailableConnector{}
	for _, value := range values {
		result = append(result, gitconnector.AvailableConnector{ID: value.ID, Name: value.Name, Provider: value.Provider, Enabled: value.Enabled, Revision: value.Revision})
	}
	return result, nil
}
func knowledgeSyncEnterprisePrincipal(p iam.Principal) enterpriseconnector.Principal {
	value := TaskPrincipal(p)
	return enterpriseconnector.Principal{SubjectID: p.SubjectID, WorkspaceIDs: value.WorkspaceIDs, WorkspaceAdminIDs: value.WorkspaceAdminIDs, OrganizationIDs: value.OrganizationIDs, WorkspaceOrganizations: value.WorkspaceOrganizations, SystemAdmin: p.IsPlatformAdmin()}
}
func knowledgeSyncPermissionKey(org, connector string) string {
	if provider, found := strings.CutPrefix(connector, "enterprise-"); found {
		return "enterprise:" + org + ":" + provider
	}
	return connector
}
func knowledgeSyncBlockedReason(value knowledgeSyncSource) string {
	if !value.Enabled {
		return value.Name + " Connector 的文档访问能力未启用"
	}
	if !value.Exposed {
		return value.Name + " Connector 未向当前工作区开放"
	}
	if !value.DocumentSyncEnabled {
		return value.Name + " Connector 未开启「允许文档同步」"
	}
	return ""
}
func findKnowledgeSyncSource(sources []knowledgeSyncSource, id string) (knowledgeSyncSource, error) {
	for _, source := range sources {
		if source.ConnectorID == id {
			return source, nil
		}
	}
	return knowledgeSyncSource{}, fmt.Errorf("%w: Connector 不存在或已停用", errKnowledgeSyncSourceUnavailable)
}
func requireKnowledgeSyncSource(source knowledgeSyncSource) error {
	if !source.Available {
		return fmt.Errorf("%w: %s", errKnowledgeSyncSourceUnavailable, source.BlockedReason)
	}
	if source.SourceType != "api" && (source.Authorization == nil || source.Authorization.Status != "ready") {
		return documentsync.ErrAuthorization
	}
	return nil
}
