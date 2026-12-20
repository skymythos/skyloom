package documentsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

func (s *syncSession) processDocument(ctx context.Context, candidate ProviderDocument) (SyncItem, SourceDocument, SourceMembership, error) {
	root := s.root
	document, created, err := s.sourceDocument(ctx, candidate)
	if err != nil {
		return failedItem(candidate, "", err), SourceDocument{}, SourceMembership{}, err
	}
	previous, exists := s.memberships[document.ID]
	metadataChanged := sourceMetadataChanged(document, candidate, previous, exists)
	needsFetch := needsProviderContent(root, document, candidate, created, metadataChanged)
	status := ItemUnchanged
	if needsFetch {
		status, err = s.importDocument(ctx, candidate, &document, created, metadataChanged)
		if err != nil {
			return failedItem(candidate, document.ID, err), document, seenMembership(root.ID, document.ID, candidate, s.run.ID, s.coordinator.now().UTC()), err
		}
	} else if exists && previous.Path != candidate.Path {
		status = ItemMoved
	}
	document.Name, document.CanonicalURL, document.ExternalRevision = candidate.Name, candidate.CanonicalURL, candidate.Revision
	document.State, document.UpdatedAt = DocumentActive, s.coordinator.now().UTC()
	membership := seenMembership(root.ID, document.ID, candidate, s.run.ID, document.UpdatedAt)
	return SyncItem{ExternalDocumentID: candidate.ExternalID, DocumentID: document.ID, Path: candidate.Path, PreviousPath: previous.Path, Status: status}, document, membership, nil
}

func (s *syncSession) importDocument(ctx context.Context, candidate ProviderDocument, document *SourceDocument, created, metadataChanged bool) (ItemStatus, error) {
	content, err := s.coordinator.provider.FetchDocument(ctx, FetchRequest{Root: cloneRoot(s.root), Document: candidate})
	if err != nil {
		return ItemFailed, err
	}
	if len(content.Body) == 0 || blank(content.MediaType) {
		return ItemFailed, fmt.Errorf("%w: empty provider document content", ErrInvalid)
	}
	sum := sha256.Sum256(content.Body)
	digest := hex.EncodeToString(sum[:])
	if contentUnchanged(*document, digest, content.MediaType, metadataChanged) {
		return ItemUnchanged, nil
	}
	request := s.importRequest(candidate, content)
	var result ImportResult
	err = s.withCurrentWrite(ctx, func(scoped context.Context) error {
		var importErr error
		result, importErr = s.coordinator.importer.Import(scoped, request)
		return importErr
	})
	if err != nil {
		return ItemFailed, err
	}
	if blank(result.TargetDocumentID) {
		return ItemFailed, fmt.Errorf("%w: importer returned no target document", ErrInvalid)
	}
	document.TargetDocumentID, document.TargetRevision, document.ContentSHA256, document.ContentType = result.TargetDocumentID, result.TargetRevision, digest, content.MediaType
	if created {
		return ItemImported, nil
	}
	return ItemUpdated, nil
}

func (s *syncSession) importRequest(candidate ProviderDocument, content ProviderContent) ImportRequest {
	root := s.root
	key := importKey(root.ConnectionID, root.TargetScope(), candidate.ExternalID, candidate.Revision+"\x00"+content.MediaType, content.Body)
	if root.Task != nil {
		key = importKey(root.ConnectionID, root.TargetScope(), candidate.ExternalID, candidate.Revision+"\x00"+candidate.Name+"\x00"+candidate.Path+"\x00"+candidate.CanonicalURL+"\x00"+content.MediaType, content.Body)
	}
	request := ImportRequest{RootID: root.ID, IdempotencyKey: key, WorkspaceID: root.WorkspaceID, ProjectID: root.ProjectID, Provider: root.Provider, ConnectionID: root.ConnectionID, ExternalDocumentID: candidate.ExternalID, Name: candidate.Name, CanonicalURL: candidate.CanonicalURL, ExternalRevision: candidate.Revision, MediaType: content.MediaType, Content: append([]byte(nil), content.Body...), Path: candidate.Path}
	if root.Task != nil {
		request.KnowledgeBaseID, request.FolderPath = root.Task.KnowledgeBaseID, root.Task.FolderPath
	}
	return request
}

func (s *syncSession) withCurrentWrite(ctx context.Context, fn func(context.Context) error) error {
	if err := s.guard.renew(ctx); err != nil {
		return err
	}
	write := func(scoped context.Context) error {
		if err := s.current(scoped); err != nil {
			return err
		}
		return fn(scoped)
	}
	if repository, ok := s.coordinator.repository.(TaskRepository); ok {
		return repository.WithRootWrite(ctx, s.root.ID, write)
	}
	return write(ctx)
}

func (s *syncSession) sourceDocument(ctx context.Context, candidate ProviderDocument) (SourceDocument, bool, error) {
	root := s.root
	document, err := s.coordinator.repository.FindDocument(ctx, root.ConnectionID, root.TargetScope(), candidate.ExternalID)
	if !errors.Is(err, ErrNotFound) {
		return document, false, err
	}
	document = SourceDocument{ID: documentID(root.ConnectionID, root.TargetScope(), candidate.ExternalID), ConnectionID: root.ConnectionID, ProjectID: root.ProjectID, TargetScope: root.TargetScope(), Provider: root.Provider, ExternalDocumentID: candidate.ExternalID, Name: candidate.Name, CanonicalURL: candidate.CanonicalURL, State: DocumentActive, UpdatedAt: s.coordinator.now().UTC()}
	return document, true, nil
}
func sourceMetadataChanged(document SourceDocument, candidate ProviderDocument, previous SourceMembership, exists bool) bool {
	return document.Name != candidate.Name || document.CanonicalURL != candidate.CanonicalURL || exists && previous.Path != candidate.Path
}
func needsProviderContent(root SourceRoot, document SourceDocument, candidate ProviderDocument, created, metadataChanged bool) bool {
	return created || document.TargetDocumentID == "" || document.ContentType == "" || document.ExternalRevision != candidate.Revision || candidate.Revision == "" || document.State == DocumentArchived || root.Task != nil && metadataChanged
}
func contentUnchanged(document SourceDocument, digest, mediaType string, metadataChanged bool) bool {
	return document.TargetDocumentID != "" && document.State != DocumentArchived && document.ContentSHA256 == digest && document.ContentType == mediaType && !metadataChanged
}
