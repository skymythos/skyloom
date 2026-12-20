package knowledgesync

import (
	"context"

	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	httpplatform "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/platformconfig"
)

// 仅供应商目录和内容来自夹具；授权、目标、暂停、许可、CAS均经过真实服务及HTTP边界。
type knowledgeSyncBrowserGit struct {
	httpplatform.GitConnector
	source *knowledgeSyncApplicationConnectors
}

func (g knowledgeSyncBrowserGit) ListAdmin(ctx context.Context) ([]gitconnector.Connector, error) {
	values, err := g.source.ListAdmin(ctx)
	for index := range values {
		values[index].BaseURL, values[index].APIBaseURL = "https://github.com", "https://api.github.com"
		if values[index].Provider == gitconnector.ProviderGitLab {
			values[index].BaseURL, values[index].APIBaseURL = "https://gitlab.com", "https://gitlab.com/api/v4"
		}
	}
	return values, err
}
func (g knowledgeSyncBrowserGit) ListAvailable(ctx context.Context) ([]gitconnector.AvailableConnector, error) {
	values, err := g.source.ListAvailable(ctx)
	for index := range values {
		values[index].BaseURL, values[index].APIBaseURL = "https://github.com", "https://api.github.com"
	}
	return values, err
}
func (g knowledgeSyncBrowserGit) StatusCurrent(ctx context.Context, id string) ([]gitconnector.CredentialStatus, error) {
	return g.source.StatusCurrent(ctx, id)
}
func (g knowledgeSyncBrowserGit) ListRemoteRepositories(ctx context.Context, id string) ([]gitconnector.RemoteRepository, error) {
	values, err := g.source.ListRemoteRepositories(ctx, id)
	for index := range values {
		values[index].Provider = gitconnector.ProviderGitHub
		values[index].WebURL = "https://github.com/" + values[index].FullName
	}
	return values, err
}

type knowledgeSyncBrowserDefinitions struct {
	source *knowledgeSyncApplicationConnectors
}

func (d knowledgeSyncBrowserDefinitions) ListConnectorDefinitions(ctx context.Context, p iam.Principal, ws string) ([]connectordefinition.ConnectorDefinition, error) {
	values, err := d.source.ListConnectorDefinitions(ctx, p, ws)
	for index := range values {
		values[index].Name = map[string]string{"enterprise-feishu": "飞书", "enterprise-lark": "Lark", "git-github": "GitHub"}[values[index].ID]
		values[index].Category = "enterprise"
		if values[index].ID == "git-github" {
			values[index].Category = "git"
		}
	}
	return values, err
}
func (knowledgeSyncBrowserDefinitions) SaveConnectorDefinition(context.Context, iam.Principal, connectordefinition.SaveConnectorDefinitionRequest) (connectordefinition.ConnectorDefinition, error) {
	return connectordefinition.ConnectorDefinition{}, connectordefinition.ErrInvalid
}
func (knowledgeSyncBrowserDefinitions) DeleteConnectorDefinition(context.Context, iam.Principal, string, string, uint64) error {
	return connectordefinition.ErrInvalid
}
func (d knowledgeSyncBrowserDefinitions) HiddenConnectorIDs(ctx context.Context, p iam.Principal, ws string) ([]string, error) {
	if !p.CanAccessWorkspace(ws) {
		return nil, connectordefinition.ErrForbidden
	}
	values, err := d.ListConnectorDefinitions(ctx, p, ws)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, value := range values {
		if !value.Exposed {
			ids = append(ids, value.ID)
		}
	}
	return ids, nil
}

type knowledgeSyncBrowserEnterprise struct {
	enterpriseconnector.Service
	source *knowledgeSyncApplicationConnectors
}

func (e knowledgeSyncBrowserEnterprise) ListProviderStatuses(ctx context.Context, org string) []enterpriseconnector.ProviderStatus {
	values, _ := e.source.providerStatuses(ctx, org)
	for index := range values {
		values[index].OrganizationID, values[index].Active = org, true
		values[index].Enabled = values[index].ContentGrantEnabled
		values[index].Capabilities = enterpriseconnector.ProviderCapabilities{Documents: true}
		values[index].Name = map[string]string{"feishu": "飞书", "lark": "Lark"}[values[index].ID]
	}
	return values
}

type knowledgeSyncBrowserTree struct{ *knowledgeSyncApplicationTree }

func (p knowledgeSyncBrowserTree) Browse(_ context.Context, connection, workspace, user, parent, cursor string) (enterpriseconnector.DocumentSourcePage, error) {
	if workspace != knowledgeSyncApplicationWorkspace || user != "owner" || cursor != "" {
		return enterpriseconnector.DocumentSourcePage{}, documentsync.ErrAuthorization
	}
	allowed := false
	for _, value := range p.connectors.connections {
		if value.ID == connection && value.OwnerUserID == user {
			allowed = true
		}
	}
	if !allowed {
		return enterpriseconnector.DocumentSourcePage{}, documentsync.ErrAuthorization
	}
	var nodes []enterpriseconnector.DocumentSourceNode
	switch parent {
	case "":
		nodes = []enterpriseconnector.DocumentSourceNode{{ID: "wiki:root", Name: "研发知识空间", Path: "研发知识空间", Kind: "space", HasChildren: true, Selectable: true}}
	case "wiki:root":
		nodes = []enterpriseconnector.DocumentSourceNode{{ID: "docx:guide", ParentID: parent, Name: "入职手册", Path: "研发知识空间/入职手册", Kind: "document", Selectable: true}, {ID: "wiki:private", ParentID: parent, Name: "内部目录", Path: "研发知识空间/内部目录", Kind: "folder", HasChildren: true, Selectable: true}}
	case "wiki:private":
		nodes = []enterpriseconnector.DocumentSourceNode{{ID: "docx:secret", ParentID: parent, Name: "内部策略", Path: "研发知识空间/内部目录/内部策略", Kind: "document", Selectable: true}, {ID: "docx:public", ParentID: parent, Name: "公开说明", Path: "研发知识空间/内部目录/公开说明", Kind: "document", Selectable: true}}
	default:
		nodes = []enterpriseconnector.DocumentSourceNode{}
	}
	return enterpriseconnector.DocumentSourcePage{Nodes: nodes}, nil
}

func (e knowledgeSyncBrowserEnterprise) ListConnections(ctx context.Context, p enterpriseconnector.Principal, ws string) ([]enterpriseconnector.ContentConnection, error) {
	return e.source.ListConnections(ctx, p, ws)
}

func (e knowledgeSyncBrowserEnterprise) ListProviderConfigs(ctx context.Context, _ enterpriseconnector.Principal, org string) ([]enterpriseconnector.ProviderConfig, error) {
	values := []enterpriseconnector.ProviderConfig{}
	for _, status := range e.ListProviderStatuses(ctx, org) {
		values = append(values, enterpriseconnector.ProviderConfig{ID: status.ID, OrganizationID: org, Name: status.Name, ContentEnabled: status.ContentGrantEnabled, Capabilities: status.Capabilities, SecretConfigured: true, Active: true, Revision: e.source.configRevisions[status.ID]})
	}
	return values, nil
}
