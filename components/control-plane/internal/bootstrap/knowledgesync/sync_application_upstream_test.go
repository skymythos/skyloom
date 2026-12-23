package knowledgesync

import (
	"context"
	"fmt"

	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync/githubwiki"
)

type knowledgeSyncApplicationConnectors struct {
	enabled              map[string]bool
	configRevisions      map[string]uint64
	definitions          map[string]connectordefinition.ConnectorDefinition
	connections          map[string]enterpriseconnector.ContentConnection
	credentialRevision   uint64
	credentialConfigured bool
}

func newKnowledgeSyncApplicationConnectors() *knowledgeSyncApplicationConnectors {
	c := &knowledgeSyncApplicationConnectors{enabled: map[string]bool{"feishu": true, "lark": true, "github": true}, configRevisions: map[string]uint64{"feishu": 1, "lark": 1, "github": 1}, definitions: map[string]connectordefinition.ConnectorDefinition{}, connections: map[string]enterpriseconnector.ContentConnection{}, credentialRevision: 1, credentialConfigured: true}
	for _, source := range []string{"feishu", "lark"} {
		id := "enterprise-" + source
		c.definitions[id] = connectordefinition.ConnectorDefinition{ID: id, WorkspaceID: knowledgeSyncApplicationWorkspace, Exposed: true, Revision: 1}
		c.connections[source] = enterpriseconnector.ContentConnection{ID: "auth-" + source, OrganizationID: iam.DefaultOrganizationID, WorkspaceID: knowledgeSyncApplicationWorkspace, OwnerUserID: "owner", Provider: source, ExternalTenantID: "test-tenant", Status: enterpriseconnector.ConnectionActive, Revision: 1}
	}
	c.definitions["git-github"] = connectordefinition.ConnectorDefinition{ID: "git-github", WorkspaceID: knowledgeSyncApplicationWorkspace, Exposed: true, Revision: 1}
	return c
}
func (c *knowledgeSyncApplicationConnectors) providerStatuses(context.Context, string) ([]enterpriseconnector.ProviderStatus, error) {
	return []enterpriseconnector.ProviderStatus{{ID: "feishu", ContentGrantEnabled: c.enabled["feishu"]}, {ID: "lark", ContentGrantEnabled: c.enabled["lark"]}}, nil
}
func (c *knowledgeSyncApplicationConnectors) providerRevision(_ context.Context, _, source string) (uint64, error) {
	return c.configRevisions[source], nil
}
func (c *knowledgeSyncApplicationConnectors) ListConnections(_ context.Context, principal enterpriseconnector.Principal, workspace string) ([]enterpriseconnector.ContentConnection, error) {
	result := []enterpriseconnector.ContentConnection{}
	for _, connection := range c.connections {
		if connection.OwnerUserID == principal.SubjectID && connection.WorkspaceID == workspace {
			result = append(result, connection)
		}
	}
	return result, nil
}
func (c *knowledgeSyncApplicationConnectors) ListConnectorDefinitions(context.Context, iam.Principal, string) ([]connectordefinition.ConnectorDefinition, error) {
	result := []connectordefinition.ConnectorDefinition{}
	for _, definition := range c.definitions {
		result = append(result, definition)
	}
	return result, nil
}
func (c *knowledgeSyncApplicationConnectors) ListAdmin(context.Context) ([]gitconnector.Connector, error) {
	return []gitconnector.Connector{{ID: "github", Name: "GitHub", Provider: gitconnector.ProviderGitHub, Enabled: c.enabled["github"], Revision: c.configRevisions["github"]}, {ID: "gitlab", Name: "GitLab", Provider: gitconnector.ProviderGitLab, Enabled: true, Revision: 1}}, nil
}
func (c *knowledgeSyncApplicationConnectors) ListAvailable(ctx context.Context) ([]gitconnector.AvailableConnector, error) {
	values, err := c.ListAdmin(ctx)
	result := []gitconnector.AvailableConnector{}
	for _, value := range values {
		result = append(result, gitconnector.AvailableConnector{ID: value.ID, Name: value.Name, Provider: value.Provider, Enabled: value.Enabled, Revision: value.Revision})
	}
	return result, err
}
func (c *knowledgeSyncApplicationConnectors) StatusCurrent(ctx context.Context, connector string) ([]gitconnector.CredentialStatus, error) {
	principal, exists := iam.PrincipalFromContext(ctx)
	configured := exists && principal.SubjectID == "owner" && c.credentialConfigured
	return []gitconnector.CredentialStatus{{ConnectorID: connector, Configured: configured, Revision: c.credentialRevision}}, nil
}
func (*knowledgeSyncApplicationConnectors) ListRemoteRepositories(context.Context, string) ([]gitconnector.RemoteRepository, error) {
	return []gitconnector.RemoteRepository{{ConnectorID: "github", Provider: gitconnector.ProviderGitHub, FullName: "acme/project", WebURL: "https://github.com/acme/project"}}, nil
}
func (c *knowledgeSyncApplicationConnectors) ResolveReadOnlySync(_ context.Context, input gitconnector.ReadOnlySyncRequest) (gitconnector.ResolvedSyncCredential, error) {
	if !c.enabled["github"] || !c.credentialConfigured || input.Source != gitconnector.CredentialUser || input.UserID != "owner" || input.WorkspaceID != knowledgeSyncApplicationWorkspace || input.ConnectorID != "github" {
		return gitconnector.ResolvedSyncCredential{}, documentsync.ErrAuthorization
	}
	return gitconnector.ResolvedSyncCredential{Connector: gitconnector.Connector{ID: "github", Provider: gitconnector.ProviderGitHub, Enabled: true, Revision: c.configRevisions["github"]}, CredentialRevision: c.credentialRevision}, nil
}

type knowledgeSyncApplicationTree struct {
	connectors  *knowledgeSyncApplicationConnectors
	documents   map[string][]documentsync.ProviderDocument
	content     map[string]string
	listed      []string
	fetched     []string
	afterList   func()
	beforeFetch func()
}

func newKnowledgeSyncApplicationTree(connectors *knowledgeSyncApplicationConnectors) *knowledgeSyncApplicationTree {
	guide := documentsync.ProviderDocument{ExternalID: "guide", Name: "Guide", Path: "guides/guide.md", Revision: "1"}
	secret := documentsync.ProviderDocument{ExternalID: "secret", Name: "Secret", Path: "private/secret.md", Revision: "1"}
	public := documentsync.ProviderDocument{ExternalID: "public", Name: "Public", Path: "private/public.md", Revision: "1"}
	return &knowledgeSyncApplicationTree{connectors: connectors, documents: map[string][]documentsync.ProviderDocument{"wiki:root": {guide, secret, public}, "wiki:private": {secret, public}, "docx:public": {public}}, content: map[string]string{"guide": "# Guide", "secret": "# Secret", "public": "# Public"}}
}
func (p *knowledgeSyncApplicationTree) ValidateRoot(_ context.Context, root documentsync.SourceRoot, owner string) error {
	connection, exists := p.connectors.connections[root.Provider]
	if !exists || owner != connection.OwnerUserID || root.ConnectionID != connection.ID || connection.Status != enterpriseconnector.ConnectionActive || !p.connectors.enabled[root.Provider] {
		return documentsync.ErrAuthorization
	}
	return nil
}
func (p *knowledgeSyncApplicationTree) ListDocuments(_ context.Context, input documentsync.ListRequest) (documentsync.ProviderPage, error) {
	p.listed = append(p.listed, input.Root.ExternalRootID)
	values, exists := p.documents[input.Root.ExternalRootID]
	if !exists {
		return documentsync.ProviderPage{}, documentsync.ErrNotFound
	}
	if p.afterList != nil {
		p.afterList()
	}
	return documentsync.ProviderPage{Documents: append([]documentsync.ProviderDocument(nil), values...), Complete: true}, nil
}
func (p *knowledgeSyncApplicationTree) FetchDocument(_ context.Context, input documentsync.FetchRequest) (documentsync.ProviderContent, error) {
	p.fetched = append(p.fetched, input.Document.ExternalID)
	if p.beforeFetch != nil {
		p.beforeFetch()
	}
	value, exists := p.content[input.Document.ExternalID]
	if !exists {
		return documentsync.ProviderContent{}, documentsync.ErrNotFound
	}
	return documentsync.ProviderContent{Body: []byte(value), MediaType: "text/markdown"}, nil
}
func (p *knowledgeSyncApplicationTree) Browse(_ context.Context, connection, workspace, user, parent, cursor string) (enterpriseconnector.DocumentSourcePage, error) {
	if connection == "" || workspace != knowledgeSyncApplicationWorkspace || user != "owner" || cursor != "" {
		return enterpriseconnector.DocumentSourcePage{}, documentsync.ErrAuthorization
	}
	return enterpriseconnector.DocumentSourcePage{Nodes: []enterpriseconnector.DocumentSourceNode{{ID: "wiki:root", ParentID: parent, Name: "Knowledge root", Kind: "folder", HasChildren: true, Selectable: true}}}, nil
}
func (*knowledgeSyncApplicationTree) ResolveLink(_ context.Context, connection, workspace, user, link string) (enterpriseconnector.DocumentSourceNode, error) {
	if connection == "" || workspace != knowledgeSyncApplicationWorkspace || user != "owner" || link != "https://example.feishu.cn/wiki/root" {
		return enterpriseconnector.DocumentSourceNode{}, documentsync.ErrNotFound
	}
	return enterpriseconnector.DocumentSourceNode{ID: "wiki:root", Name: "Knowledge root", URL: link, Kind: "folder", HasChildren: true, Selectable: true}, nil
}

type knowledgeSyncApplicationWiki struct {
	connectors *knowledgeSyncApplicationConnectors
	snapshot   githubwiki.Snapshot
	reads      int
	afterRead  func()
}

func (w *knowledgeSyncApplicationWiki) Prepare(ctx context.Context, input githubwiki.Request) (githubwiki.Request, error) {
	credential, err := w.connectors.ResolveReadOnlySync(ctx, input.Credential)
	if err != nil {
		return githubwiki.Request{}, err
	}
	input.Credential.ConnectorRevision, input.Credential.CredentialRevision = credential.Connector.Revision, credential.CredentialRevision
	return input, nil
}
func (w *knowledgeSyncApplicationWiki) Read(ctx context.Context, input githubwiki.Request) (githubwiki.Snapshot, error) {
	if err := w.Authorize(ctx, input); err != nil {
		return githubwiki.Snapshot{}, err
	}
	w.reads++
	if w.afterRead != nil {
		w.afterRead()
	}
	return w.snapshot, nil
}
func (w *knowledgeSyncApplicationWiki) Authorize(ctx context.Context, input githubwiki.Request) error {
	credential, err := w.connectors.ResolveReadOnlySync(ctx, input.Credential)
	if err != nil {
		return err
	}
	if credential.Connector.Revision != input.Credential.ConnectorRevision || credential.CredentialRevision != input.Credential.CredentialRevision {
		return fmt.Errorf("%w: source generation changed", documentsync.ErrAuthorization)
	}
	return nil
}
func knowledgeSyncApplicationWikiSnapshot() githubwiki.Snapshot {
	return githubwiki.Snapshot{Commit: "commit-1", Documents: []githubwiki.Document{{Path: "Guide.md", Title: "Guide", CanonicalURL: "https://github.com/acme/project/wiki/Guide", Revision: "blob-1", MediaType: "text/markdown", Content: []byte("# Guide")}, {Path: "private/Secret.md", Title: "Secret", CanonicalURL: "https://github.com/acme/project/wiki/private/Secret", Revision: "blob-2", MediaType: "text/markdown", Content: []byte("# Secret")}, {Path: "private/Public.md", Title: "Public", CanonicalURL: "https://github.com/acme/project/wiki/private/Public", Revision: "blob-3", MediaType: "text/markdown", Content: []byte("# Public")}}}
}
