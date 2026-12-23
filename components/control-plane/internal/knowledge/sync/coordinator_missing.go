package documentsync

import "context"

func (s *syncSession) finalizeMissing(ctx context.Context, documents map[string]SourceDocument, memberships map[string]SourceMembership) {
	ids := make([]string, 0, len(s.memberships))
	for id := range s.memberships {
		ids = append(ids, id)
	}
	sortStrings(ids)
	for _, id := range ids {
		membership := s.memberships[id]
		if _, ok := s.seen[id]; ok || membership.State == MembershipArchived {
			continue
		}
		document, ok := s.documents[id]
		if !ok {
			continue
		}
		item := s.missingDocument(ctx, &document, &membership)
		s.run.Items = append(s.run.Items, item)
		documents[id], memberships[id] = document, membership
		s.documents[id], s.memberships[id] = document, membership
	}
}

func (s *syncSession) missingDocument(ctx context.Context, document *SourceDocument, membership *SourceMembership) SyncItem {
	membership.MissingFullScans++
	membership.UpdatedAt = s.coordinator.now().UTC()
	item := SyncItem{ExternalDocumentID: document.ExternalDocumentID, DocumentID: document.ID, Path: membership.Path, Reason: "document absent from a complete provider scan", Status: ItemQuarantined}
	membership.State = MembershipQuarantined
	if s.root.Task == nil && membership.MissingFullScans > 1 {
		membership.State, item.Status = MembershipArchived, ItemArchived
	}
	all, err := s.coordinator.repository.ListDocumentMemberships(ctx, document.ID)
	if err != nil {
		item.Status, item.Error, item.Err = ItemFailed, err.Error(), err
		return item
	}
	target := aggregateDocumentState(replaceMembership(all, *membership))
	if target == DocumentArchived && document.State != DocumentArchived && document.TargetDocumentID != "" {
		err = s.withCurrentWrite(ctx, func(scoped context.Context) error {
			return s.coordinator.importer.Archive(scoped, ArchiveRequest{IdempotencyKey: archiveKey(document.ID, document.TargetRevision), WorkspaceID: s.root.WorkspaceID, ProjectID: s.root.ProjectID, ConnectionID: s.root.ConnectionID, ExternalDocumentID: document.ExternalDocumentID, TargetDocumentID: document.TargetDocumentID})
		})
		if err != nil {
			item.Status, item.Error, item.Err = ItemFailed, err.Error(), err
			membership.State, target = MembershipQuarantined, DocumentQuarantined
		}
	}
	document.State, document.UpdatedAt = target, s.coordinator.now().UTC()
	return item
}
