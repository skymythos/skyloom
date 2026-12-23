package knowledge

import "context"

func (s *Service) publishedDocumentEvidence(ctx context.Context, document Document, canManage bool) (*DocumentRevision, bool, error) {
	if document.PublishedRevisionID == "" {
		return nil, true, nil
	}
	revision, err := s.repository.GetDocumentRevision(ctx, document.PublishedRevisionID)
	if err != nil {
		return nil, false, err
	}

	return &revision, documentDraftChanged(document, revision), nil
}

func documentDraftChanged(document Document, revision DocumentRevision) bool {
	return revision.Source.ObjectKey != document.DraftSource.ObjectKey || revision.Source.SHA256 != document.DraftSource.SHA256 || revision.Path != document.Path || revision.Title != document.Title || revision.ContentType != document.ContentType
}

func (s *Service) pendingDocumentEvidence(ctx context.Context, document Document, published *DocumentRevision) *DocumentRevision {
	if document.PendingPublishedRevisionID != "" {
		revision, err := s.repository.GetDocumentRevision(ctx, document.PendingPublishedRevisionID)
		if err != nil {
			return published
		}
		return &revision
	}
	history, err := s.repository.ListDocumentRevisions(ctx, document.ID)
	if err != nil || len(history) == 0 {
		return published
	}
	latest := history[0]
	// 失败会清除 pending 指针，但维护者仍需看到最近一次失败尝试。
	if latest.Status == "failed" && latest.ID != document.PublishedRevisionID {
		return &latest
	}
	return published
}

func (s *Service) documentIndexing(ctx context.Context, base KnowledgeBase, document Document, revision *DocumentRevision, observation *documentIndexObservation) *DocumentIndexing {
	if document.Kind != DocumentKindDocument || revision == nil {
		return nil
	}
	indexing := &DocumentIndexing{RevisionID: revision.ID, Status: "unknown", CurrentRevision: revision.ID == document.PublishedRevisionID}
	if revision.Status == "failed" && revision.BackendBuildID == "" {
		indexing.Status, indexing.FailureReason = "failed", documentIndexFailureReason(revision.Failure)
		return indexing
	}
	observed, err := s.observeDocumentIndex(ctx, base, document.ID, revision.ID, observation)
	if err != nil || observed.CheckedAt == nil {
		return indexing
	}
	indexing.Status, indexing.CheckedAt = publicIndexStatus(observed.Status), observed.CheckedAt
	if indexing.Status == "failed" {
		indexing.FailureReason = documentIndexFailureReason(observed.Failure)
	}
	return indexing
}

func (s *Service) searchPublishedRevisions(ctx context.Context, base KnowledgeBase, session bool, frozen map[string]bool) (map[string]DocumentRevision, error) {
	documents, err := s.repository.ListWorkspaceDocuments(ctx, base.ID)
	if err != nil {
		return nil, err
	}
	if !session {
		for i := range documents {
			_ = s.refreshPendingDocumentRevision(ctx, base, &documents[i])
		}
	}
	revisions, err := s.repository.ListPublishedDocumentRevisions(ctx, base.ID)
	if err != nil {
		if session {
			return nil, err
		}
		revisions = s.readPublishedIndividually(ctx, base.ID, documents)
	}
	return selectSearchRevisions(base.ID, documents, revisions, session, frozen)
}

func (s *Service) readPublishedIndividually(ctx context.Context, baseID string, documents []Document) map[string]DocumentRevision {
	revisions := make(map[string]DocumentRevision)
	for _, document := range documents {
		if document.KnowledgeBaseID != baseID || document.PublishedRevisionID == "" {
			continue
		}
		if revision, err := s.repository.GetDocumentRevision(ctx, document.PublishedRevisionID); err == nil {
			revisions[document.PublishedRevisionID] = revision
		}
	}
	return revisions
}

func selectSearchRevisions(baseID string, documents []Document, revisions map[string]DocumentRevision, session bool, frozen map[string]bool) (map[string]DocumentRevision, error) {
	published := map[string]DocumentRevision{}
	for _, document := range documents {
		if document.KnowledgeBaseID != baseID || document.PublishedRevisionID == "" {
			continue
		}
		revision, ok := revisions[document.PublishedRevisionID]
		if session && !ok {
			return nil, ErrNotFound
		}
		if searchableRevision(document, revision) && (!session || frozen[revision.ID]) {
			published[document.ID] = revision
		}
	}
	return published, nil
}

func searchableRevision(document Document, revision DocumentRevision) bool {
	return revision.ID == document.PublishedRevisionID && revision.DocumentID == document.ID && revision.Status == "ready"
}
