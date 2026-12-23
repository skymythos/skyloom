package knowledge

import (
	"context"
	"time"
)

// IndexProgress 只提供索引数量，不暴露未发布文档的元数据。
// CheckedAt 取上游观察的最早时间；任一版本缺少可核验证据时省略，
// 不使用当前响应生成时间代替上游核验时间。
type IndexProgress struct {
	Total       int        `json:"total"`
	Ready       int        `json:"ready"`
	Pending     int        `json:"pending"`
	Processing  int        `json:"processing"`
	Failed      int        `json:"failed"`
	Unknown     int        `json:"unknown"`
	Unpublished int        `json:"unpublished"`
	CheckedAt   *time.Time `json:"checkedAt,omitempty"`
}

type documentIndexObservation struct {
	documentID string
	revisionID string
	status     BackendPublishedRevision
	err        error
}

func (s *Service) observeDocumentIndex(ctx context.Context, base KnowledgeBase, documentID, revisionID string, prior *documentIndexObservation) (BackendPublishedRevision, error) {
	if prior != nil && prior.documentID == documentID && prior.revisionID == revisionID {
		return prior.status, prior.err
	}
	target, backend, err := s.documentBackend(ctx, base)
	if err != nil {
		return BackendPublishedRevision{}, err
	}
	status, err := backend.GetDocumentRevisionStatus(ctx, target, documentID, revisionID)
	if err == nil && (status.DocumentID != documentID || status.VersionID != revisionID) {
		err = ErrBackendUnavailable
	}
	return status, err
}

func (s *Service) indexProgress(ctx context.Context, principal Principal, base KnowledgeBase, documents []Document) (*IndexProgress, error) {
	progress := &IndexProgress{Total: len(documents)}
	summaries := make([]DocumentSummary, len(documents))
	err := forEachBounded(ctx, len(documents), func(ctx context.Context, index int) error {
		summary, err := s.documentProgressSummary(ctx, principal, base, &documents[index])
		if err != nil {
			return err
		}
		summaries[index] = summary
		return nil
	})
	if err != nil {
		return nil, err
	}
	completeEvidence := true
	for index := range summaries {
		progress.count(summaries[index].IndexStatus)
		completeEvidence = progress.observeSummary(summaries[index]) && completeEvidence
	}
	if !completeEvidence {
		progress.CheckedAt = nil
	}
	return progress, nil
}

func (s *Service) documentProgressSummary(ctx context.Context, principal Principal, base KnowledgeBase, document *Document) (DocumentSummary, error) {
	observation, refreshErr := s.refreshPendingDocumentRevisionObserved(ctx, base, document)
	summary, err := s.documentSummaryObserved(ctx, principal, base, *document, true, observation)
	if err != nil {
		return DocumentSummary{}, err
	}
	if refreshErr != nil || summary.IndexStatus == "ready" && summary.Indexing != nil && !summary.Indexing.CurrentRevision {
		summary.IndexStatus, summary.Indexing = "unknown", nil
	}
	return summary, nil
}

func (p *IndexProgress) observeSummary(summary DocumentSummary) bool {
	if summary.IndexStatus == "unknown" {
		return false
	}
	if summary.Indexing == nil {
		return true
	}
	checked := summary.Indexing.CheckedAt
	if checked == nil {
		return false
	}
	if p.CheckedAt == nil || checked.Before(*p.CheckedAt) {
		p.CheckedAt = checked
	}
	return true
}

func (p *IndexProgress) count(status string) {
	switch status {
	case "ready":
		p.Ready++
	case "pending":
		p.Pending++
	case "processing":
		p.Processing++
	case "failed":
		p.Failed++
	case "unpublished":
		p.Unpublished++
	default:
		p.Unknown++
	}
}
