package enterprisebridge

import (
	"context"
	"slices"
	"strings"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	projectknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
)

// LoginIssuer 将企业外部身份登录与绑定委托给 identity.Service。
type LoginIssuer struct {
	Identity      *identity.Service
	ConnectionID  string
	AutoProvision bool
}

func (a LoginIssuer) IssueExternalLogin(ctx context.Context, value enterpriseconnector.ExternalIdentity) (enterpriseconnector.LoginOutcome, error) {
	result, err := a.Identity.ExternalLogin(ctx, identity.ExternalIdentity{ConnectionID: a.ConnectionID, Provider: value.Provider, Issuer: value.Issuer, Subject: value.Subject, ExternalUnionID: value.UnionID, Email: value.Email, DisplayName: value.DisplayName}, identity.ExternalLoginConfig{AutoProvision: a.AutoProvision, ExternalGroups: value.Groups})
	if err != nil {
		return enterpriseconnector.LoginOutcome{}, err
	}
	return enterpriseconnector.LoginOutcome{SessionToken: result.Token, ExpiresAt: result.ExpiresAt}, nil
}

func (a LoginIssuer) IssueExternalLoginWithPolicy(ctx context.Context, value enterpriseconnector.ExternalIdentity, policy enterpriseconnector.LoginPolicy) (enterpriseconnector.LoginOutcome, error) {
	connectionID := strings.TrimSpace(policy.ConnectionID)
	if connectionID == "" {
		connectionID = a.ConnectionID
	}
	result, err := a.Identity.ExternalLogin(ctx, identity.ExternalIdentity{OrganizationID: policy.OrganizationID, ConnectionID: connectionID, Provider: value.Provider, ExternalTenantID: value.ExternalTenantID, Issuer: value.Issuer, Subject: value.Subject, ExternalUnionID: value.UnionID, Email: value.Email, DisplayName: value.DisplayName}, identity.ExternalLoginConfig{OrganizationID: policy.OrganizationID, ExternalTenantID: policy.ExternalTenantID, AutoProvision: policy.AutoProvision, ExternalGroups: value.Groups})
	if err != nil {
		return enterpriseconnector.LoginOutcome{}, err
	}
	return enterpriseconnector.LoginOutcome{SessionToken: result.Token, ExpiresAt: result.ExpiresAt}, nil
}

func (a LoginIssuer) LinkExternalIdentity(ctx context.Context, value enterpriseconnector.ExternalIdentity, policy enterpriseconnector.LinkIdentityPolicy) error {
	connectionID := strings.TrimSpace(policy.ConnectionID)
	if connectionID == "" {
		connectionID = a.ConnectionID
	}
	_, err := a.Identity.BindExternalIdentity(ctx, policy.UserID, identity.ExternalIdentity{
		OrganizationID:   policy.OrganizationID,
		ConnectionID:     connectionID,
		Provider:         value.Provider,
		ExternalTenantID: value.ExternalTenantID,
		Issuer:           value.Issuer,
		Subject:          value.Subject,
		ExternalUnionID:  value.UnionID,
		Email:            value.Email,
		DisplayName:      value.DisplayName,
	})
	return err
}

// PrincipalResolver 根据主体 ID 解析当前有效平台身份。
type PrincipalResolver interface {
	ResolveActivePrincipal(context.Context, string) (identity.Principal, error)
}

// KnowledgeImporter 将企业连接器外部文档导入/归档转发至知识域。
type KnowledgeImporter struct {
	Identities PrincipalResolver
	Projects   projectknowledge.Service
	Knowledge  *knowledge.Service
}

func (a KnowledgeImporter) ImportExternalDocument(ctx context.Context, request enterpriseconnector.ImportExternalDocumentRequest) (enterpriseconnector.ImportExternalDocumentResult, error) {
	if !request.IsWorkspaceAdmin {
		return enterpriseconnector.ImportExternalDocumentResult{}, projectknowledge.ErrForbidden
	}
	principal, err := a.currentPrincipal(ctx, request.ActorID, request.WorkspaceID)
	if err != nil {
		return enterpriseconnector.ImportExternalDocumentResult{}, err
	}
	project, err := a.Projects.Get(ctx, principal, request.ProjectID)
	if err != nil || project.WorkspaceID != request.WorkspaceID {
		return enterpriseconnector.ImportExternalDocumentResult{}, projectknowledge.ErrForbidden
	}
	result, err := a.Knowledge.ImportExternalDocument(ctx, knowledgePrincipal(principal), knowledge.ImportExternalDocumentInput{WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, Provider: request.Source.Provider, ExternalDocumentID: request.Source.ExternalDocumentID, Title: request.Title, Markdown: request.Markdown, SHA256: request.SHA256})
	if err != nil {
		return enterpriseconnector.ImportExternalDocumentResult{}, err
	}
	status := enterpriseconnector.SyncStatus(result.Status)
	return enterpriseconnector.ImportExternalDocumentResult{Status: status, PageID: result.PageID, Revision: result.Revision}, nil
}

func (a KnowledgeImporter) ArchiveExternalDocument(ctx context.Context, request enterpriseconnector.ArchiveExternalDocumentRequest) error {
	principal, err := a.currentPrincipal(ctx, request.ActorID, request.WorkspaceID)
	if err != nil {
		return err
	}
	project, err := a.Projects.Get(ctx, principal, request.ProjectID)
	if err != nil || project.WorkspaceID != request.WorkspaceID {
		return projectknowledge.ErrForbidden
	}
	return a.Knowledge.ArchiveExternalDocument(ctx, knowledgePrincipal(principal), knowledge.ArchiveExternalDocumentInput{WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, Provider: request.Provider, ExternalDocumentID: request.ExternalDocumentID})
}

func (a KnowledgeImporter) currentPrincipal(ctx context.Context, actorID, workspaceID string) (identity.Principal, error) {
	if a.Identities == nil || strings.TrimSpace(actorID) == "" {
		return identity.Principal{}, projectknowledge.ErrForbidden
	}
	principal, err := a.Identities.ResolveActivePrincipal(ctx, actorID)
	if err != nil || principal.SubjectID != actorID || !principal.CanManageWorkspace(workspaceID) {
		return identity.Principal{}, projectknowledge.ErrForbidden
	}
	return principal, nil
}

func knowledgePrincipal(value identity.Principal) knowledge.Principal {
	result := knowledge.Principal{
		SubjectID:              value.SubjectID,
		WorkspaceIDs:           append([]string(nil), value.WorkspaceIDs...),
		WorkspaceOrganizations: map[string]string{},
		SystemAdmin:            value.IsPlatformAdmin(),
	}
	for _, membership := range value.Memberships {
		if membership.OrganizationID != "" && !slices.Contains(result.OrganizationIDs, membership.OrganizationID) {
			result.OrganizationIDs = append(result.OrganizationIDs, membership.OrganizationID)
		}
		result.WorkspaceOrganizations[membership.WorkspaceID] = membership.OrganizationID
		if !slices.Contains(result.WorkspaceIDs, membership.WorkspaceID) {
			result.WorkspaceIDs = append(result.WorkspaceIDs, membership.WorkspaceID)
		}
		if membership.Role == identity.WorkspaceAdmin {
			result.WorkspaceAdminIDs = append(result.WorkspaceAdminIDs, membership.WorkspaceID)
		}
		if membership.Role == identity.WorkspaceViewer {
			result.WorkspaceViewerIDs = append(result.WorkspaceViewerIDs, membership.WorkspaceID)
		}
	}
	return result
}
