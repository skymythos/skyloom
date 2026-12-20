package enterpriseconnector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

const maxLarkTreeEntries = 10000

type larkTreeRoot struct {
	kind, spaceID, token, host string
}

type larkTreeProvider interface {
	ListTree(context.Context, grantedCredential, string) ([]documentsync.ProviderDocument, string, error)
	FetchTreeDocument(context.Context, grantedCredential, documentsync.ProviderDocument) (documentsync.ProviderContent, error)
}

// DocumentTreeProvider adapts the encrypted enterprise content grant to the
// provider-neutral document synchronization module. Tokens never cross this
// seam or enter a SourceRoot record.
type DocumentTreeProvider struct{ service *service }

func NewDocumentTreeProvider(value Service) (*DocumentTreeProvider, error) {
	implementation, ok := value.(*service)
	if !ok || implementation == nil {
		return nil, ErrInvalid
	}
	return &DocumentTreeProvider{service: implementation}, nil
}

func (provider *DocumentTreeProvider) ValidateRoot(ctx context.Context, root documentsync.SourceRoot, actorID string) error {
	connection, _, err := provider.service.repository.GetConnection(ctx, root.ConnectionID)
	if err != nil || connection.Status != ConnectionActive || connection.OwnerUserID != strings.TrimSpace(actorID) || connection.WorkspaceID != root.WorkspaceID || connection.Provider != root.Provider {
		return documentsync.ErrAuthorization
	}
	_, _, _, err = provider.service.documentSyncGrant(ctx, root)
	return mapDocumentSyncError(err)
}

func (provider *DocumentTreeProvider) ListDocuments(ctx context.Context, request documentsync.ListRequest) (documentsync.ProviderPage, error) {
	connection, grant, runtime, err := provider.service.documentSyncGrant(ctx, request.Root)
	if err != nil {
		return documentsync.ProviderPage{}, mapDocumentSyncError(err)
	}
	tree, ok := runtime.provider.(larkTreeProvider)
	if !ok {
		return documentsync.ProviderPage{}, documentsync.ErrAuthorization
	}
	documents, checkpoint, err := tree.ListTree(ctx, grant, request.Root.ExternalRootID)
	if err != nil {
		return documentsync.ProviderPage{}, mapDocumentSyncError(err)
	}
	if err := provider.service.verifyGrantUse(ctx, connection, grant, runtime); err != nil {
		return documentsync.ProviderPage{}, mapDocumentSyncError(err)
	}
	for index := range documents {
		documents[index].CanonicalURL = canonicalLarkTreeURL(connection.Provider, documents[index].CanonicalURL)
	}
	return documentsync.ProviderPage{Documents: documents, Checkpoint: checkpoint, Complete: true}, nil
}

func (provider *DocumentTreeProvider) FetchDocument(ctx context.Context, request documentsync.FetchRequest) (documentsync.ProviderContent, error) {
	connection, grant, runtime, err := provider.service.documentSyncGrant(ctx, request.Root)
	if err != nil {
		return documentsync.ProviderContent{}, mapDocumentSyncError(err)
	}
	tree, ok := runtime.provider.(larkTreeProvider)
	if !ok {
		return documentsync.ProviderContent{}, documentsync.ErrAuthorization
	}
	content, err := tree.FetchTreeDocument(ctx, grant, request.Document)
	if err != nil {
		return documentsync.ProviderContent{}, mapDocumentSyncError(err)
	}
	if err := provider.service.verifyGrantUse(ctx, connection, grant, runtime); err != nil {
		return documentsync.ProviderContent{}, mapDocumentSyncError(err)
	}
	return content, nil
}

func (provider *DocumentTreeProvider) Import(ctx context.Context, request documentsync.ImportRequest) (documentsync.ImportResult, error) {
	connection, credential, err := provider.service.repository.GetConnection(ctx, request.ConnectionID)
	if err != nil || connection.Status != ConnectionActive || connection.Provider != request.Provider || connection.WorkspaceID != request.WorkspaceID || connection.OwnerUserID == "" {
		return documentsync.ImportResult{}, documentsync.ErrAuthorization
	}
	runtime, ok := provider.service.provider(ctx, connection.OrganizationID, connection.Provider, PurposeContentGrant)
	if !ok || provider.service.verifyRefreshConfig(ctx, connection, runtime) != nil {
		return documentsync.ImportResult{}, documentsync.ErrAuthorization
	}
	grant, err := provider.service.decodeConnectionGrant(ctx, connection, credential)
	if err != nil || provider.service.verifyGrantUse(ctx, connection, grant, runtime) != nil {
		return documentsync.ImportResult{}, documentsync.ErrAuthorization
	}
	digest := sha256.Sum256(request.Content)
	result, err := provider.service.importer.ImportExternalDocument(ctx, ImportExternalDocumentRequest{ProjectID: request.ProjectID, WorkspaceID: request.WorkspaceID, ActorID: connection.OwnerUserID, IsWorkspaceAdmin: true, Tenant: connection.ExternalTenantID, Path: request.ExternalDocumentID, Source: ExternalDocumentRef{Provider: request.Provider, ExternalDocumentID: request.ExternalDocumentID, CanonicalURL: request.CanonicalURL, ExternalRevision: request.ExternalRevision}, Title: request.Name, Markdown: string(request.Content), SHA256: hex.EncodeToString(digest[:])})
	if err != nil {
		return documentsync.ImportResult{}, err
	}
	return documentsync.ImportResult{TargetDocumentID: result.PageID, TargetRevision: result.Revision}, nil
}

func (provider *DocumentTreeProvider) Archive(ctx context.Context, request documentsync.ArchiveRequest) error {
	archiver, ok := provider.service.importer.(KnowledgeArchiver)
	if !ok {
		return documentsync.ErrInvalid
	}
	connection, _, err := provider.service.repository.GetConnection(ctx, request.ConnectionID)
	if err != nil || connection.Status != ConnectionActive || connection.WorkspaceID != request.WorkspaceID {
		return documentsync.ErrAuthorization
	}
	return archiver.ArchiveExternalDocument(ctx, ArchiveExternalDocumentRequest{WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, ActorID: connection.OwnerUserID, Provider: connection.Provider, ExternalDocumentID: request.ExternalDocumentID})
}

func (s *service) documentSyncGrant(ctx context.Context, root documentsync.SourceRoot) (ContentConnection, grantedCredential, providerRuntime, error) {
	connection, credential, err := s.repository.GetConnection(ctx, root.ConnectionID)
	if err != nil {
		return ContentConnection{}, grantedCredential{}, providerRuntime{}, err
	}
	if connection.Status != ConnectionActive || connection.Provider != root.Provider || connection.WorkspaceID != root.WorkspaceID {
		return ContentConnection{}, grantedCredential{}, providerRuntime{}, ErrConnectionRevoked
	}
	runtime, ok := s.provider(ctx, connection.OrganizationID, connection.Provider, PurposeContentGrant)
	if !ok || runtime.provider == nil {
		return ContentConnection{}, grantedCredential{}, providerRuntime{}, ErrProviderUnavailable
	}
	grant, err := s.unwrapGrantedCredential(ctx, connection, credential, runtime.provider)
	if err == nil {
		err = s.verifyGrantUse(ctx, connection, grant, runtime)
	}
	return connection, grant, runtime, err
}

func mapDocumentSyncError(err error) error {
	if err == nil {
		return nil
	}
	for _, denied := range []error{ErrAuthorization, ErrConnectionRevoked, ErrForbidden, ErrSecretUnavailable, ErrScopeMissing} {
		if errors.Is(err, denied) {
			return fmt.Errorf("%w: %w", documentsync.ErrAuthorization, err)
		}
	}
	return err
}

var _ documentsync.Provider = (*DocumentTreeProvider)(nil)
var _ larkTreeProvider = (*LarkAdapter)(nil)
