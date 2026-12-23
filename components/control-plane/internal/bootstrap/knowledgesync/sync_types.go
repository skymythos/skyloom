package knowledgesync

import (
	"context"
	"errors"
	"time"

	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync/githubwiki"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
)

var errKnowledgeSyncSourceUnavailable = errors.New("knowledge synchronization source is unavailable")

type knowledgeSyncIdentity interface {
	ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
	ListWorkspaces(context.Context, iam.Principal) ([]iam.Workspace, error)
}
type SyncTree interface {
	documentsync.Provider
	ValidateRoot(context.Context, documentsync.SourceRoot, string) error
	Browse(context.Context, string, string, string, string, string) (enterpriseconnector.DocumentSourcePage, error)
	ResolveLink(context.Context, string, string, string, string) (enterpriseconnector.DocumentSourceNode, error)
}
type knowledgeSyncGit interface {
	ListAdmin(context.Context) ([]gitconnector.Connector, error)
	ListAvailable(context.Context) ([]gitconnector.AvailableConnector, error)
	StatusCurrent(context.Context, string) ([]gitconnector.CredentialStatus, error)
	ListRemoteRepositories(context.Context, string) ([]gitconnector.RemoteRepository, error)
}
type knowledgeSyncWiki interface {
	Prepare(context.Context, githubwiki.Request) (githubwiki.Request, error)
	Read(context.Context, githubwiki.Request) (githubwiki.Snapshot, error)
	Authorize(context.Context, githubwiki.Request) error
}
type knowledgeSyncDefinitions interface {
	ListConnectorDefinitions(context.Context, iam.Principal, string) ([]connectordefinition.ConnectorDefinition, error)
}
type knowledgeSyncConnections interface {
	ListConnections(context.Context, enterpriseconnector.Principal, string) ([]enterpriseconnector.ContentConnection, error)
}

type SyncWorkspace interface {
	FindWorkspace(context.Context, string) (iam.Workspace, error)
}

type SyncService struct {
	workspaces       SyncWorkspace
	repository       documentsync.TaskRepository
	identities       knowledgeSyncIdentity
	tree             SyncTree
	git              knowledgeSyncGit
	wiki             knowledgeSyncWiki
	connections      knowledgeSyncConnections
	definitions      knowledgeSyncDefinitions
	providerStatuses func(context.Context, string) ([]enterpriseconnector.ProviderStatus, error)
	providerRevision func(context.Context, string, string) (uint64, error)
	knowledge        *knowledge.Service
	openApiKeys      *openapikey.Service
}

type knowledgeSyncAuthorization struct {
	Generation uint64 `json:"-"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
}
type knowledgeSyncSource struct {
	ConnectorRevision      uint64                      `json:"-"`
	ExposureRevision       uint64                      `json:"-"`
	ReconfirmationRequired bool                        `json:"-"`
	SourceType             string                      `json:"sourceType"`
	ConnectorID            string                      `json:"connectorId"`
	Name                   string                      `json:"name"`
	Enabled                bool                        `json:"enabled"`
	Exposed                bool                        `json:"exposed"`
	DocumentSyncEnabled    bool                        `json:"documentSyncEnabled"`
	Available              bool                        `json:"available"`
	BlockedReason          string                      `json:"blockedReason,omitempty"`
	Revision               uint64                      `json:"revision"`
	Authorization          *knowledgeSyncAuthorization `json:"authorization,omitempty"`
}
type knowledgeSyncBase struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Description      string `json:"description,omitempty"`
	Scope            string `json:"scope"`
	OwnerWorkspaceID string `json:"ownerWorkspaceId"`
}
type knowledgeSyncCatalog struct {
	CanManage             bool                  `json:"canManage"`
	CanManageCapabilities bool                  `json:"canManageCapabilities"`
	Sources               []knowledgeSyncSource `json:"sources"`
	KnowledgeBases        []knowledgeSyncBase   `json:"knowledgeBases"`
}
type knowledgeSyncTask struct {
	ID              string                 `json:"id"`
	WorkspaceID     string                 `json:"workspaceId"`
	Name            string                 `json:"name"`
	SourceType      string                 `json:"sourceType"`
	ConnectorID     string                 `json:"connectorId"`
	AuthorizationID string                 `json:"authorizationId,omitempty"`
	OwnerUserID     string                 `json:"ownerUserId"`
	KnowledgeBaseID string                 `json:"knowledgeBaseId"`
	FolderPath      string                 `json:"folderPath"`
	Repository      string                 `json:"repository,omitempty"`
	APISourceName   string                 `json:"apiSourceName,omitempty"`
	Selection       documentsync.Selection `json:"selection"`
	Frequency       string                 `json:"frequency"`
	Phase           string                 `json:"phase"`
	Paused          bool                   `json:"paused"`
	Documents       int                    `json:"documents"`
	Failed          int                    `json:"failed"`
	LastSyncAt      *time.Time             `json:"lastSyncAt,omitempty"`
	LastSuccessAt   *time.Time             `json:"lastSuccessAt,omitempty"`
	LastError       string                 `json:"lastError,omitempty"`
	BlockedReason   string                 `json:"blockedReason,omitempty"`
	Source          string                 `json:"source"`
	Revision        uint64                 `json:"revision"`
	CanManage       bool                   `json:"canManage"`
}
type knowledgeSyncSaveRequest struct {
	WorkspaceID      string                 `json:"workspaceId"`
	TaskID           string                 `json:"taskId,omitempty"`
	ExpectedRevision uint64                 `json:"expectedRevision"`
	Name             string                 `json:"name"`
	SourceType       string                 `json:"sourceType"`
	ConnectorID      string                 `json:"connectorId,omitempty"`
	AuthorizationID  string                 `json:"authorizationId,omitempty"`
	KnowledgeBaseID  string                 `json:"knowledgeBaseId"`
	FolderPath       string                 `json:"folderPath"`
	Repository       string                 `json:"repository,omitempty"`
	APISourceName    string                 `json:"apiSourceName,omitempty"`
	Selection        documentsync.Selection `json:"selection"`
	Frequency        string                 `json:"frequency"`
}
type knowledgeSyncTargetRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	TaskID           string `json:"taskId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}
type knowledgeSyncControlRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	TaskID           string `json:"taskId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	Action           string `json:"action"`
}
type knowledgeSyncSourcesRequest struct {
	WorkspaceID     string `json:"workspaceId"`
	ConnectorID     string `json:"connectorId"`
	AuthorizationID string `json:"authorizationId,omitempty"`
	Repository      string `json:"repository,omitempty"`
	ParentID        string `json:"parentId,omitempty"`
	Cursor          string `json:"cursor,omitempty"`
}
type knowledgeSyncResolveRequest struct {
	WorkspaceID     string `json:"workspaceId"`
	ConnectorID     string `json:"connectorId"`
	AuthorizationID string `json:"authorizationId,omitempty"`
	URL             string `json:"url"`
}
type knowledgeSyncImportRequest struct {
	WorkspaceID        string `json:"workspaceId"`
	TaskID             string `json:"taskId"`
	ExternalDocumentID string `json:"externalDocumentId"`
	Title              string `json:"title"`
	Content            string `json:"content"`
	ContentType        string `json:"contentType,omitempty"`
	Path               string `json:"path,omitempty"`
	SourceRevision     string `json:"sourceRevision,omitempty"`
}
type knowledgeSyncCapabilityRequest struct {
	WorkspaceID         string `json:"workspaceId"`
	ConnectorID         string `json:"connectorId"`
	DocumentSyncEnabled bool   `json:"documentSyncEnabled"`
	ExpectedRevision    uint64 `json:"expectedRevision"`
}
