package knowledge

import (
	"context"
	"errors"
	"path"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

const (
	maxKnowledgeTextBytes  = 8 << 20
	maxKnowledgeAssetBytes = 50 << 20
)

type CreateFolderInput struct {
	KnowledgeBaseID string `json:"knowledgeBaseId"`
	Path            string `json:"path"`
}

type MoveFolderInput struct {
	KnowledgeBaseID  string `json:"knowledgeBaseId"`
	FolderID         string `json:"folderId"`
	Path             string `json:"path"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type ArchiveFolderInput struct {
	KnowledgeBaseID  string `json:"knowledgeBaseId"`
	FolderID         string `json:"folderId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type SaveDocumentDraftInput struct {
	KnowledgeBaseID       string `json:"knowledgeBaseId"`
	DocumentID            string `json:"documentId,omitempty"`
	ParentPath            string `json:"parentPath,omitempty"`
	Path                  string `json:"path,omitempty"`
	Title                 string `json:"title"`
	Content               string `json:"content"`
	ContentType           string `json:"contentType,omitempty"`
	ExpectedDraftRevision uint64 `json:"expectedDraftRevision"`
}

// SaveDocumentInput 描述一次 CAS 保存；expectedRevision 为 0 表示创建。
type SaveDocumentInput struct {
	KnowledgeBaseID  string `json:"knowledgeBaseId"`
	DocumentID       string `json:"documentId,omitempty"`
	ParentPath       string `json:"parentPath,omitempty"`
	Path             string `json:"path,omitempty"`
	Title            string `json:"title"`
	Content          string `json:"content"`
	ContentType      string `json:"contentType,omitempty"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type MoveDocumentInput struct {
	KnowledgeBaseID       string `json:"knowledgeBaseId"`
	DocumentID            string `json:"documentId"`
	Path                  string `json:"path"`
	Title                 string `json:"title,omitempty"`
	ExpectedDraftRevision uint64 `json:"expectedDraftRevision"`
}

type ArchiveDocumentInput struct {
	ExpectedRevision      *uint64 `json:"expectedRevision,omitempty"`
	KnowledgeBaseID       string  `json:"knowledgeBaseId"`
	DocumentID            string  `json:"documentId"`
	ExpectedDraftRevision uint64  `json:"expectedDraftRevision"`
}

type PublishDocumentInput struct {
	KnowledgeBaseID             string `json:"knowledgeBaseId"`
	DocumentID                  string `json:"documentId"`
	ExpectedDraftRevision       uint64 `json:"expectedDraftRevision"`
	ExpectedPublishedRevisionID string `json:"expectedPublishedRevisionId,omitempty"`
}

// RetryDocumentIndexInput deliberately names the currently published
// immutable revision. It is not a publish request: drafts and source objects
// remain untouched.
type RetryDocumentIndexInput struct {
	KnowledgeBaseID    string `json:"knowledgeBaseId"`
	DocumentID         string `json:"documentId"`
	ExpectedRevisionID string `json:"expectedRevisionId"`
}

type RestoreDocumentInput struct {
	ExpectedRevision      *uint64 `json:"expectedRevision,omitempty"`
	KnowledgeBaseID       string  `json:"knowledgeBaseId"`
	DocumentID            string  `json:"documentId"`
	RevisionID            string  `json:"revisionId"`
	ExpectedDraftRevision uint64  `json:"expectedDraftRevision"`
}

func (s *Service) ListFolders(ctx context.Context, principal Principal, knowledgeBaseID string) ([]Folder, error) {
	base, _, err := s.requireKnowledgeRead(ctx, principal, knowledgeBaseID)
	if err != nil {
		return nil, err
	}
	return s.repository.ListFolders(ctx, base.ID)
}

func (s *Service) CreateFolder(ctx context.Context, principal Principal, input CreateFolderInput) (Folder, error) {
	base, err := s.requireKnowledgeEditor(ctx, principal, strings.TrimSpace(input.KnowledgeBaseID))
	if err != nil {
		return Folder{}, err
	}
	folderPath, err := normalizeFolderPath(input.Path)
	if err != nil {
		return Folder{}, err
	}
	existingFolders, err := s.repository.ListFolders(ctx, base.ID)
	if err != nil {
		return Folder{}, err
	}
	existingPaths := make(map[string]struct{}, len(existingFolders))
	for _, folder := range existingFolders {
		existingPaths[folder.Path] = struct{}{}
	}
	if _, exists := existingPaths[folderPath]; exists {
		return Folder{}, ErrConflict
	}
	now := s.now().UTC()
	segments := strings.Split(folderPath, "/")
	values := make([]Folder, 0, len(segments))
	for index := range segments {
		candidatePath := strings.Join(segments[:index+1], "/")
		if _, exists := existingPaths[candidatePath]; exists {
			continue
		}
		values = append(values, Folder{ID: uuid.NewString(), KnowledgeBaseID: base.ID, Path: candidatePath, Revision: 1, CreatedBy: principal.SubjectID, CreatedAt: now, UpdatedBy: principal.SubjectID, UpdatedAt: now})
	}
	value := values[len(values)-1]
	if err = s.repository.CreateFolderHierarchy(ctx, values); err != nil {
		return Folder{}, err
	}
	return value, nil
}

func (s *Service) MoveFolder(ctx context.Context, principal Principal, input MoveFolderInput) (Folder, error) {
	base, err := s.requireKnowledgeEditor(ctx, principal, strings.TrimSpace(input.KnowledgeBaseID))
	if err != nil {
		return Folder{}, err
	}
	value, err := s.repository.GetFolder(ctx, strings.TrimSpace(input.FolderID))
	if err != nil || value.KnowledgeBaseID != base.ID || value.ArchivedAt != nil {
		if err == nil {
			err = ErrNotFound
		}
		return Folder{}, err
	}
	newPath, err := normalizeFolderPath(input.Path)
	if err != nil || newPath == value.Path || strings.HasPrefix(newPath, value.Path+"/") {
		return Folder{}, ErrInvalid
	}
	if err = s.requireParentFolderExcept(ctx, base.ID, newPath, value.Path); err != nil {
		return Folder{}, err
	}
	if err = s.requireNoExternalDocumentsInFolder(ctx, base.ID, value.Path); err != nil {
		return Folder{}, err
	}
	oldPath := value.Path
	value.Path, value.UpdatedBy, value.UpdatedAt = newPath, principal.SubjectID, s.now().UTC()
	if err = s.repository.MoveFolderTree(ctx, value, oldPath, input.ExpectedRevision); err != nil {
		return Folder{}, err
	}
	value.Revision = input.ExpectedRevision + 1
	return value, nil
}

func (s *Service) ArchiveFolder(ctx context.Context, principal Principal, input ArchiveFolderInput) error {
	base, err := s.requireKnowledgeDeleter(ctx, principal, strings.TrimSpace(input.KnowledgeBaseID))
	if err != nil {
		return err
	}
	value, err := s.repository.GetFolder(ctx, strings.TrimSpace(input.FolderID))
	if err != nil || value.KnowledgeBaseID != base.ID || value.ArchivedAt != nil {
		if err == nil {
			err = ErrNotFound
		}
		return err
	}
	documents, err := s.repository.ListWorkspaceDocuments(ctx, base.ID)
	if err != nil {
		return err
	}
	for _, document := range documents {
		if strings.HasPrefix(document.Path, value.Path+"/") {
			if document.PendingPublishedRevisionID != "" {
				return ErrRevisionConflict
			}
			if externalDocumentSource(document.SourceKind) {
				return ErrForbidden
			}
			if err = s.removeDocumentIndex(ctx, base, document); err != nil {
				return err
			}
		}
	}
	now := s.now().UTC()
	value.ArchivedAt, value.UpdatedAt, value.UpdatedBy = &now, now, principal.SubjectID
	return s.repository.ArchiveFolderTree(ctx, value, input.ExpectedRevision)
}

func (s *Service) ListWorkspaceDocuments(ctx context.Context, principal Principal, knowledgeBaseID string) ([]DocumentSummary, error) {
	base, canManage, err := s.requireKnowledgeRead(ctx, principal, knowledgeBaseID)
	if err != nil {
		return nil, err
	}
	documents, err := s.repository.ListWorkspaceDocuments(ctx, base.ID)
	if err != nil {
		return nil, err
	}
	values := make([]DocumentSummary, 0, len(documents))
	for _, document := range documents {
		observation, _ := s.refreshPendingDocumentRevisionObserved(ctx, base, &document)
		summary, summaryErr := s.documentSummaryObserved(ctx, principal, base, document, canManage, observation)
		if !canManage && errors.Is(summaryErr, ErrNotFound) {
			continue
		}
		if summaryErr != nil {
			return nil, summaryErr
		}
		values = append(values, summary)
	}
	return values, nil
}

func (s *Service) GetWorkspaceDocument(ctx context.Context, principal Principal, knowledgeBaseID, documentID string) (DocumentDetail, error) {
	base, canManage, err := s.requireKnowledgeRead(ctx, principal, knowledgeBaseID)
	if err != nil {
		return DocumentDetail{}, err
	}
	document, err := s.requireDocumentInBase(ctx, base.ID, documentID)
	if err != nil {
		return DocumentDetail{}, err
	}
	_ = s.refreshPendingDocumentRevision(ctx, base, &document)
	source := document.DraftSource
	content, err := s.readDocumentSource(ctx, base, document.ID, source)
	if err != nil {
		return DocumentDetail{}, err
	}
	summary, err := s.documentSummary(ctx, principal, base, document, canManage)
	if err != nil {
		return DocumentDetail{}, err
	}
	text := ""
	if strings.HasPrefix(source.ContentType, "text/") {
		text = string(content)
	}
	return DocumentDetail{DocumentSummary: summary, Content: text, CanManage: canManage, CanDelete: principal.CanDeleteKnowledgeBase(base)}, nil
}

// SaveDocument 保存正文和不可变版本后启动索引；索引提交失败仍返回可定位的保存结果。
// revision=1 的保存返回 revision=2；索引在途或 CAS 失配不会写入元数据。
func (s *Service) SaveDocument(ctx context.Context, principal Principal, input SaveDocumentInput) (DocumentDetail, error) {
	base, err := s.requireKnowledgeEditor(ctx, principal, strings.TrimSpace(input.KnowledgeBaseID))
	if err != nil {
		return DocumentDetail{}, err
	}
	input, err = normalizeSavedInput(input)
	if err != nil {
		return DocumentDetail{}, err
	}
	document, isCreate, err := s.prepareSavedDocument(ctx, base, input)
	if err != nil {
		return DocumentDetail{}, err
	}
	documentID, documentPath := document.ID, document.Path
	if err = s.requireDocumentParent(ctx, base.ID, documentPath); err != nil {
		return DocumentDetail{}, err
	}
	target, backend, err := s.documentBackend(ctx, base)
	if err != nil {
		return DocumentDetail{}, err
	}
	now, sourceID := s.now().UTC(), uuid.NewString()
	source, err := backend.StoreDocumentSource(ctx, target, documentID, sourceID, path.Base(documentPath), []byte(input.Content), input.ContentType)
	if err != nil {
		return DocumentDetail{}, err
	}
	if isCreate {
		document.CreatedBy, document.CreatedAt = principal.SubjectID, now
	}
	sourceBytes := int64(len([]byte(input.Content)))
	document.SourceBytes = &sourceBytes
	document.Title, document.ContentType, document.DraftSource = input.Title, input.ContentType, source
	document.UpdatedBy, document.UpdatedAt = principal.SubjectID, now
	return s.commitSavedDocument(ctx, principal, base, document, input.ExpectedRevision, isCreate, input.Content)

}

// SaveDocumentDraft 保留旧接口，使用与 SaveDocument 相同的保存即发布语义。
func (s *Service) SaveDocumentDraft(ctx context.Context, principal Principal, input SaveDocumentDraftInput) (DocumentDetail, error) {
	return s.SaveDocument(ctx, principal, SaveDocumentInput{KnowledgeBaseID: input.KnowledgeBaseID, DocumentID: input.DocumentID, ParentPath: input.ParentPath, Path: input.Path, Title: input.Title, Content: input.Content, ContentType: input.ContentType, ExpectedRevision: input.ExpectedDraftRevision})
}

func normalizeSavedInput(input SaveDocumentInput) (SaveDocumentInput, error) {
	input.Title, input.ContentType = strings.TrimSpace(input.Title), strings.TrimSpace(input.ContentType)
	if input.Title == "" || len(input.Content) == 0 || len(input.Content) > maxKnowledgeTextBytes {
		return input, ErrInvalid
	}
	if input.ContentType == "" {
		input.ContentType = "text/markdown"
	}
	if input.ContentType != "text/markdown" && input.ContentType != "text/plain" {
		return input, ErrInvalid
	}
	return input, nil
}

func (s *Service) prepareSavedDocument(ctx context.Context, base KnowledgeBase, input SaveDocumentInput) (Document, bool, error) {
	if strings.TrimSpace(input.DocumentID) == "" {
		document, err := s.prepareNewSavedDocument(ctx, base, input)
		return document, true, err
	}
	document, err := s.prepareExistingSavedDocument(ctx, base, input)
	return document, false, err
}

func (s *Service) prepareNewSavedDocument(ctx context.Context, base KnowledgeBase, input SaveDocumentInput) (Document, error) {
	id := uuid.NewString()
	documentPath, err := newSavedDocumentPath(id, input.Path, input.ParentPath)
	if err != nil {
		return Document{}, err
	}
	if input.ExpectedRevision != 0 {
		return Document{}, ErrRevisionConflict
	}
	// 已知路径冲突在写源对象前拒绝；仓储的唯一约束仍负责并发竞争。
	documents, err := s.repository.ListWorkspaceDocuments(ctx, base.ID)
	if err != nil {
		return Document{}, err
	}
	for _, existing := range documents {
		if existing.Path == documentPath {
			return Document{}, ErrConflict
		}
	}
	return Document{ID: id, KnowledgeBaseID: base.ID, Path: documentPath, Kind: DocumentKindDocument, SourceKind: DocumentSourceManual}, nil
}

func newSavedDocumentPath(id, requestedPath, parentPath string) (string, error) {
	requestedPath, parentPath = strings.TrimSpace(requestedPath), strings.TrimSpace(parentPath)
	if requestedPath != "" && parentPath != "" {
		return "", ErrInvalid
	}
	if requestedPath != "" {
		return normalizeDocumentPath(requestedPath)
	}
	if parentPath != "" {
		var err error
		parentPath, err = normalizeFolderPath(parentPath)
		if err != nil {
			return "", err
		}
	}
	return path.Join(parentPath, id+".md"), nil
}

func (s *Service) prepareExistingSavedDocument(ctx context.Context, base KnowledgeBase, input SaveDocumentInput) (Document, error) {
	if strings.TrimSpace(input.ParentPath) != "" {
		return Document{}, ErrInvalid
	}
	document, err := s.requireDocumentInBase(ctx, base.ID, strings.TrimSpace(input.DocumentID))
	if err != nil {
		return Document{}, err
	}
	if document.Kind != DocumentKindDocument {
		return Document{}, ErrInvalid
	}
	if strings.TrimSpace(input.Path) != "" {
		requestedPath, pathErr := normalizeDocumentPath(input.Path)
		if pathErr != nil || requestedPath != document.Path {
			return Document{}, ErrInvalid
		}
	}
	if document.DraftRevision != input.ExpectedRevision || document.PendingPublishedRevisionID != "" {
		return Document{}, ErrRevisionConflict
	}
	if externalDocumentSource(document.SourceKind) {
		return Document{}, ErrForbidden
	}
	return document, nil
}

// commitSavedDocument 先原子提交版本，再发送索引请求；不确定的提交保留 pending，避免后续请求越过它。
func (s *Service) commitSavedDocument(ctx context.Context, principal Principal, base KnowledgeBase, document Document, expected uint64, create bool, content string) (DocumentDetail, error) {
	revision := DocumentRevision{ID: uuid.NewString(), DocumentID: document.ID, RevisionNumber: 1, Path: document.Path, Title: document.Title, Kind: document.Kind, ContentType: document.ContentType, Source: document.DraftSource, Status: "queued", PublishedBy: principal.SubjectID, CreatedAt: document.UpdatedAt}
	if err := s.repository.SaveDocumentVersion(ctx, document, &revision, expected, create); err != nil {
		return DocumentDetail{}, err
	}
	document.DraftRevision, document.PendingPublishedRevisionID = expected+1, revision.ID
	var statusErr error
	if document.Kind == DocumentKindAttachment {
		revision.Status, revision.ReadyAt = "ready", &revision.CreatedAt
		statusErr = s.repository.PromoteDocumentRevision(ctx, revision, revision.ID)
	} else {
		statusErr = s.startSavedDocumentIndex(ctx, base, document, &revision)
	}
	summary := savedDocumentSummary(document, revision, statusErr)
	return DocumentDetail{DocumentSummary: summary, Content: content, CanManage: true, CanDelete: principal.CanDeleteKnowledgeBase(base)}, nil
}

// savedDocumentSummary 只组合本次保存的快照，避免后续保存穿插时版本号与正文不一致。
func savedDocumentSummary(document Document, revision DocumentRevision, statusErr error) DocumentSummary {
	status := publicIndexStatus(revision.Status)
	published := document.PublishedRevisionID
	if statusErr != nil {
		status = "unknown"
	} else if revision.Status == "ready" {
		published = revision.ID
	}
	summary := DocumentSummary{ID: document.ID, KnowledgeBaseID: document.KnowledgeBaseID, Path: document.Path, Title: document.Title, Kind: document.Kind, SourceKind: document.SourceKind, ContentType: document.ContentType, Revision: document.DraftRevision, CurrentRevisionID: revision.ID, DraftRevision: document.DraftRevision, PublishedRevisionID: published, DraftDirty: published != revision.ID, CanDownloadRawFile: true, IndexStatus: status, CreatedBy: document.CreatedBy, CreatedAt: document.CreatedAt, UpdatedBy: document.UpdatedBy, UpdatedAt: document.UpdatedAt}
	if document.Kind == DocumentKindDocument || statusErr != nil {
		summary.Indexing = &DocumentIndexing{RevisionID: revision.ID, Status: status, CurrentRevision: published == revision.ID}
		if statusErr != nil {
			summary.Indexing.FailureReason = "索引状态暂时无法保存"
		} else if status == "failed" {
			summary.Indexing.FailureReason = documentIndexFailureReason(revision.Failure)
		}
	}
	return summary
}

// startSavedDocumentIndex 返回状态持久化错误；请求不确定时保留 pending，按同一版本重试。
func (s *Service) startSavedDocumentIndex(ctx context.Context, base KnowledgeBase, document Document, revision *DocumentRevision) error {
	target, backend, err := s.documentBackend(ctx, base)
	if err == nil {
		var published BackendPublishedRevision
		published, err = backend.PublishDocumentRevision(ctx, target, base.DraftBackendKBID, document.ID, revision.ID, document.PublishedRevisionID, document.Title, document.DraftSource)
		if err == nil {
			revision.BackendBuildID, revision.Status, revision.Failure = published.BuildID, published.Status, published.Failure
			switch revision.Status {
			case "ready":
				now := s.now().UTC()
				revision.ReadyAt = &now
				return s.repository.PromoteDocumentRevision(ctx, *revision, revision.ID)
			case "failed", "cancelled", "deleted":
				return s.repository.FailDocumentRevision(ctx, *revision, revision.ID)
			default:
				return s.repository.UpdateDocumentRevision(ctx, *revision)
			}
		}
	}
	revision.Status, revision.Failure = "failed", "publish_failed"
	return s.repository.UpdateDocumentRevision(ctx, *revision)
}

func (s *Service) MoveWorkspaceDocument(ctx context.Context, principal Principal, input MoveDocumentInput) (DocumentDetail, error) {
	base, err := s.requireKnowledgeEditor(ctx, principal, strings.TrimSpace(input.KnowledgeBaseID))
	if err != nil {
		return DocumentDetail{}, err
	}
	document, err := s.requireDocumentInBase(ctx, base.ID, input.DocumentID)
	if err != nil {
		return DocumentDetail{}, err
	}
	if externalDocumentSource(document.SourceKind) {
		return DocumentDetail{}, ErrForbidden
	}
	documentPath, err := normalizeDocumentPath(input.Path)
	if err != nil {
		return DocumentDetail{}, err
	}
	if err = s.requireDocumentParent(ctx, base.ID, documentPath); err != nil {
		return DocumentDetail{}, err
	}
	if title := strings.TrimSpace(input.Title); title != "" {
		document.Title = title
	}
	document.Path, document.UpdatedBy, document.UpdatedAt = documentPath, principal.SubjectID, s.now().UTC()
	content, err := s.readDocumentSource(ctx, base, document.ID, document.DraftSource)
	if err != nil {
		return DocumentDetail{}, err
	}
	return s.commitSavedDocument(ctx, principal, base, document, input.ExpectedDraftRevision, false, string(content))

}

func (s *Service) ArchiveWorkspaceDocument(ctx context.Context, principal Principal, input ArchiveDocumentInput) error {
	base, err := s.requireKnowledgeDeleter(ctx, principal, strings.TrimSpace(input.KnowledgeBaseID))
	if err != nil {
		return err
	}
	document, err := s.requireDocumentInBase(ctx, base.ID, input.DocumentID)
	if err != nil {
		return err
	}
	if externalDocumentSource(document.SourceKind) {
		return ErrForbidden
	}
	if document.DraftRevision != input.ExpectedDraftRevision || document.PendingPublishedRevisionID != "" {
		return ErrRevisionConflict
	}
	if err = s.removeDocumentIndex(ctx, base, document); err != nil {
		return err
	}
	now := s.now().UTC()
	document.ArchivedAt, document.UpdatedAt, document.UpdatedBy = &now, now, principal.SubjectID
	return s.repository.ArchiveDocument(ctx, document, input.ExpectedDraftRevision)
}

func (s *Service) PublishWorkspaceDocument(ctx context.Context, principal Principal, input PublishDocumentInput) (DocumentRevision, error) {
	base, err := s.requireKnowledgeEditor(ctx, principal, strings.TrimSpace(input.KnowledgeBaseID))
	if err != nil {
		return DocumentRevision{}, err
	}
	document, err := s.requireDocumentInBase(ctx, base.ID, input.DocumentID)
	if err != nil {
		return DocumentRevision{}, err
	}
	if externalDocumentSource(document.SourceKind) {
		return DocumentRevision{}, ErrForbidden
	}
	if document.DraftRevision != input.ExpectedDraftRevision {
		return DocumentRevision{}, ErrRevisionConflict
	}
	history, err := s.repository.ListDocumentRevisions(ctx, document.ID)
	if err != nil {
		return DocumentRevision{}, err
	}
	if len(history) == 0 {
		return DocumentRevision{}, ErrNotFound
	}
	return history[0], nil

}

func (s *Service) RetryWorkspaceDocumentIndex(ctx context.Context, principal Principal, input RetryDocumentIndexInput) (DocumentRevision, error) {
	base, err := s.requireKnowledgeEditor(ctx, principal, strings.TrimSpace(input.KnowledgeBaseID))
	if err != nil {
		return DocumentRevision{}, err
	}
	document, err := s.requireDocumentInBase(ctx, base.ID, input.DocumentID)
	if err != nil {
		return DocumentRevision{}, err
	}
	if externalDocumentSource(document.SourceKind) {
		return DocumentRevision{}, ErrForbidden
	}
	expected := strings.TrimSpace(input.ExpectedRevisionID)
	if expected == "" {
		return DocumentRevision{}, ErrRevisionConflict
	}
	activeID := document.PublishedRevisionID
	if document.PendingPublishedRevisionID != "" {
		activeID = document.PendingPublishedRevisionID
	} else {
		history, historyErr := s.repository.ListDocumentRevisions(ctx, document.ID)
		if historyErr != nil {
			return DocumentRevision{}, historyErr
		}
		if len(history) > 0 && history[0].Status == "failed" && history[0].ID != document.PublishedRevisionID {
			activeID = history[0].ID
		}
	}
	if activeID != expected {
		return DocumentRevision{}, ErrRevisionConflict
	}
	revision, err := s.repository.GetDocumentRevision(ctx, activeID)
	if err != nil || revision.DocumentID != document.ID {
		if err == nil {
			err = ErrNotFound
		}
		return DocumentRevision{}, err
	}
	if revision.Status == "deleted" || revision.Status == "cancelled" {
		return DocumentRevision{}, ErrConflict
	}
	if document.PendingPublishedRevisionID == "" {
		if err = s.repository.ResumeDocumentRevision(ctx, revision, document.PublishedRevisionID); err != nil {
			return DocumentRevision{}, err
		}
	}
	if document.Kind == DocumentKindAttachment {
		now := s.now().UTC()
		revision.Status, revision.ReadyAt = "ready", &now
		if err = s.repository.PromoteDocumentRevision(ctx, revision, revision.ID); err != nil {
			return DocumentRevision{}, err
		}
		return revision, nil
	}
	target, backend, err := s.documentBackend(ctx, base)
	if err != nil {
		revision.Status, revision.Failure = "failed", "index_retry_failed"
		_ = s.repository.UpdateDocumentRevision(ctx, revision)
		return DocumentRevision{}, err
	}
	published, err := s.retrySavedDocumentIndex(ctx, target, backend, base, document, revision)

	if err != nil {
		revision.Status, revision.Failure = "failed", "index_retry_failed"
		_ = s.repository.UpdateDocumentRevision(ctx, revision)
		return DocumentRevision{}, err
	}
	if published.DocumentID != document.ID || published.VersionID != revision.ID || published.BuildID == "" || !validBuildState(published.Status) {
		revision.Status, revision.Failure = "failed", "index_retry_failed"
		_ = s.repository.UpdateDocumentRevision(ctx, revision)
		return DocumentRevision{}, ErrBackendUnavailable
	}
	revision.BackendBuildID, revision.Status, revision.Failure = published.BuildID, published.Status, published.Failure
	if revision.Status == "ready" {
		now := s.now().UTC()
		revision.ReadyAt = &now
	} else {
		revision.ReadyAt = nil
	}
	if revision.Status == "ready" {
		err = s.repository.PromoteDocumentRevision(ctx, revision, revision.ID)
	} else if revision.Status == "failed" || revision.Status == "cancelled" || revision.Status == "deleted" {
		err = s.repository.FailDocumentRevision(ctx, revision, revision.ID)
	} else {
		err = s.repository.UpdateDocumentRevision(ctx, revision)
	}
	if err != nil {
		return DocumentRevision{}, err
	}
	return revision, nil
}

// retrySavedDocumentIndex 先查询无回执的版本；只有确认 404 才重发，避免前版已被 supersede 后重发冲突。
func (s *Service) retrySavedDocumentIndex(ctx context.Context, target BackendTarget, backend DocumentWorkspaceBackend, base KnowledgeBase, document Document, revision DocumentRevision) (BackendPublishedRevision, error) {
	if revision.BackendBuildID == "" {
		status, err := backend.GetDocumentRevisionStatus(ctx, target, document.ID, revision.ID)
		if errors.Is(err, ErrNotFound) {
			return backend.PublishDocumentRevision(ctx, target, base.DraftBackendKBID, document.ID, revision.ID, document.PublishedRevisionID, revision.Title, revision.Source)
		}
		if err != nil {
			return BackendPublishedRevision{}, err
		}
		if status.Status == "ready" && status.CheckedAt == nil {
			return BackendPublishedRevision{}, ErrBackendUnavailable
		}
		return status, nil
	}
	retry, ok := backend.(DocumentRetryBackend)
	if !ok {
		return BackendPublishedRevision{}, ErrBackendUnavailable
	}
	return retry.RetryDocumentRevision(ctx, target, document.ID, revision.ID)
}

func (s *Service) ListDocumentHistory(ctx context.Context, principal Principal, knowledgeBaseID, documentID string) ([]DocumentRevision, error) {
	base, _, err := s.requireKnowledgeRead(ctx, principal, knowledgeBaseID)
	if err != nil {
		return nil, err
	}
	document, err := s.requireDocumentInBase(ctx, base.ID, documentID)
	if err != nil {
		return nil, err
	}
	_ = s.refreshPendingDocumentRevision(ctx, base, &document)
	values, err := s.repository.ListDocumentRevisions(ctx, document.ID)
	if err != nil {
		return nil, err
	}
	return values, nil
}

func (s *Service) GetDocumentRevision(ctx context.Context, principal Principal, knowledgeBaseID, documentID, revisionID string) (DocumentRevisionDetail, error) {
	base, _, err := s.requireKnowledgeRead(ctx, principal, knowledgeBaseID)
	if err != nil {
		return DocumentRevisionDetail{}, err
	}
	document, err := s.requireDocumentInBase(ctx, base.ID, documentID)
	if err != nil {
		return DocumentRevisionDetail{}, err
	}
	revision, err := s.repository.GetDocumentRevision(ctx, strings.TrimSpace(revisionID))
	if err != nil || revision.DocumentID != document.ID {
		if err == nil {
			err = ErrNotFound
		}
		return DocumentRevisionDetail{}, err
	}
	content, err := s.readDocumentSource(ctx, base, document.ID, revision.Source)
	if err != nil {
		return DocumentRevisionDetail{}, err
	}
	text := ""
	if strings.HasPrefix(revision.ContentType, "text/") {
		text = string(content)
	}
	return DocumentRevisionDetail{DocumentRevision: revision, Content: text}, nil
}

func (s *Service) RestoreDocumentRevision(ctx context.Context, principal Principal, input RestoreDocumentInput) (DocumentDetail, error) {
	base, err := s.requireKnowledgeEditor(ctx, principal, strings.TrimSpace(input.KnowledgeBaseID))
	if err != nil {
		return DocumentDetail{}, err
	}
	document, err := s.requireDocumentInBase(ctx, base.ID, input.DocumentID)
	if err != nil {
		return DocumentDetail{}, err
	}
	if externalDocumentSource(document.SourceKind) {
		return DocumentDetail{}, ErrForbidden
	}
	revision, err := s.repository.GetDocumentRevision(ctx, strings.TrimSpace(input.RevisionID))
	if err != nil || revision.DocumentID != document.ID {
		if err == nil {
			err = ErrNotFound
		}
		return DocumentDetail{}, err
	}
	content, err := s.readDocumentSource(ctx, base, document.ID, revision.Source)
	if err != nil {
		return DocumentDetail{}, err
	}
	target, backend, err := s.documentBackend(ctx, base)
	if err != nil {
		return DocumentDetail{}, err
	}
	source, err := backend.StoreDocumentSource(ctx, target, document.ID, uuid.NewString(), path.Base(revision.Path), content, revision.ContentType)
	if err != nil {
		return DocumentDetail{}, err
	}
	sourceBytes := int64(len(content))
	document.SourceBytes = &sourceBytes
	document.Path, document.Title, document.Kind, document.ContentType, document.DraftSource = revision.Path, revision.Title, revision.Kind, revision.ContentType, source
	document.UpdatedBy, document.UpdatedAt = principal.SubjectID, s.now().UTC()
	return s.commitSavedDocument(ctx, principal, base, document, input.ExpectedDraftRevision, false, string(content))

}

func (s *Service) GetAssetContent(ctx context.Context, principal Principal, knowledgeBaseID, documentID, revisionID string) (AssetContent, error) {
	base, canManage, err := s.requireKnowledgeRead(ctx, principal, knowledgeBaseID)
	if err != nil {
		return AssetContent{}, err
	}
	allowed, err := s.canDownloadRawFile(ctx, principal, base, canManage)
	if err != nil {
		return AssetContent{}, err
	}
	if !allowed {
		return AssetContent{}, ErrForbidden
	}
	document, err := s.requireDocumentInBase(ctx, base.ID, documentID)
	if err != nil {
		return AssetContent{}, ErrNotFound
	}
	source, fileName, contentType := document.DraftSource, path.Base(document.Path), document.ContentType
	if strings.TrimSpace(revisionID) != "" {
		revision, getErr := s.repository.GetDocumentRevision(ctx, revisionID)
		if getErr != nil || revision.DocumentID != document.ID {
			return AssetContent{}, ErrNotFound
		}
		source, fileName, contentType = revision.Source, path.Base(revision.Path), revision.ContentType
	}
	if strings.HasPrefix(contentType, "text/") {
		return AssetContent{}, ErrNotFound
	}
	content, err := s.readDocumentSource(ctx, base, document.ID, source)
	if err != nil {
		return AssetContent{}, err
	}
	return AssetContent{FileName: fileName, ContentType: contentType, Content: content}, nil
}

func (s *Service) createUploadedDraft(ctx context.Context, principal Principal, base KnowledgeBase, documentPath, contentType string, content []byte) (DocumentDetail, error) {
	if err := s.requireDocumentParent(ctx, base.ID, documentPath); err != nil {
		return DocumentDetail{}, err
	}
	target, backend, err := s.documentBackend(ctx, base)
	if err != nil {
		return DocumentDetail{}, err
	}
	documentID, now := uuid.NewString(), s.now().UTC()
	source, err := backend.StoreDocumentSource(ctx, target, documentID, uuid.NewString(), path.Base(documentPath), content, contentType)
	if err != nil {
		return DocumentDetail{}, err
	}
	kind := DocumentKindDocument
	if !knowledgeIndexTypeAllowed(contentType) {
		kind = DocumentKindAttachment
	}
	sourceBytes := int64(len(content))
	value := Document{SourceBytes: &sourceBytes, ID: documentID, KnowledgeBaseID: base.ID, Path: documentPath, Title: path.Base(documentPath), Kind: kind, SourceKind: DocumentSourceUpload, ContentType: contentType, DraftSource: source, DraftRevision: 1, CreatedBy: principal.SubjectID, CreatedAt: now, UpdatedBy: principal.SubjectID, UpdatedAt: now}
	return s.commitSavedDocument(ctx, principal, base, value, 0, true, "")
}

func (s *Service) requireKnowledgeRead(ctx context.Context, principal Principal, knowledgeBaseID string) (KnowledgeBase, bool, error) {
	base, err := s.repository.GetKnowledgeBase(ctx, strings.TrimSpace(knowledgeBaseID))
	if err != nil {
		return KnowledgeBase{}, false, err
	}
	if base.Status != KnowledgeBaseActive {
		return KnowledgeBase{}, false, ErrConflict
	}
	canManage := principal.CanManageKnowledgeBase(base)
	if canManage {
		return base, true, nil
	}
	allowed, err := s.canRead(ctx, principal, base)
	if err != nil || !allowed {
		if err == nil {
			err = ErrForbidden
		}
		return KnowledgeBase{}, false, err
	}
	return base, false, nil
}

func (s *Service) requireDocumentInBase(ctx context.Context, knowledgeBaseID, documentID string) (Document, error) {
	document, err := s.repository.GetDocument(ctx, strings.TrimSpace(documentID))
	if err != nil {
		return Document{}, err
	}
	if document.KnowledgeBaseID != knowledgeBaseID || document.ArchivedAt != nil {
		return Document{}, ErrNotFound
	}
	return document, nil
}

func (s *Service) documentBackend(ctx context.Context, base KnowledgeBase) (BackendTarget, DocumentWorkspaceBackend, error) {
	backend, ok := s.backend.(DocumentWorkspaceBackend)
	if !ok {
		return BackendTarget{}, nil, ErrBackendUnavailable
	}
	target, err := s.backendTargetForBase(ctx, base, CredentialIngest)
	if err != nil {
		return BackendTarget{}, nil, err
	}
	target.Namespace = base.DraftBackendKBID
	return target, backend, nil
}

func (s *Service) readDocumentSource(ctx context.Context, base KnowledgeBase, documentID string, source BackendSource) ([]byte, error) {
	target, backend, err := s.documentBackend(ctx, base)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(source.ObjectKey, "/knowledge/"+documentID+"/") {
		return nil, ErrForbidden
	}
	return backend.ReadDocumentSource(ctx, target, source)
}

func (s *Service) documentSummary(ctx context.Context, principal Principal, base KnowledgeBase, document Document, canManage bool) (DocumentSummary, error) {
	return s.documentSummaryObserved(ctx, principal, base, document, canManage, nil)
}

func (s *Service) documentSummaryObserved(ctx context.Context, principal Principal, base KnowledgeBase, document Document, canManage bool, observation *documentIndexObservation) (DocumentSummary, error) {
	evidence, dirty, err := s.publishedDocumentEvidence(ctx, document, canManage)
	if err != nil {
		return DocumentSummary{}, err
	}
	evidence = s.pendingDocumentEvidence(ctx, document, evidence)
	status := "unpublished"
	if evidence != nil {
		status = evidence.Status
	}
	indexing := s.documentIndexing(ctx, base, document, evidence, observation)
	if indexing != nil {
		status = indexing.Status
	}
	sourceKind := document.SourceKind
	if sourceKind == "" {
		sourceKind = DocumentSourceUnknown
	}
	canDownload, err := s.canDownloadRawFile(ctx, principal, base, canManage)
	if err != nil {
		return DocumentSummary{}, err
	}
	summary := DocumentSummary{Revision: document.DraftRevision, ID: document.ID, KnowledgeBaseID: document.KnowledgeBaseID, Path: document.Path, Title: document.Title, Kind: document.Kind, SourceKind: sourceKind, ContentType: document.ContentType, DraftRevision: document.DraftRevision, PublishedRevisionID: document.PublishedRevisionID, DraftDirty: dirty, CanDownloadRawFile: canDownload, IndexStatus: status, Indexing: indexing, CreatedBy: document.CreatedBy, CreatedAt: document.CreatedAt, UpdatedBy: document.UpdatedBy, UpdatedAt: document.UpdatedAt}
	if evidence != nil {
		summary.CurrentRevisionID = evidence.ID
	}

	return summary, nil
}

// Raw source bytes require explicit download authority even when metadata and
// published text are readable. A workspace grant does not inherit this right.
func (s *Service) canDownloadRawFile(ctx context.Context, principal Principal, base KnowledgeBase, canManage bool) (bool, error) {
	if canManage {
		return true, nil
	}
	grants, err := s.repository.ListGrants(ctx, base.ID)
	if err != nil {
		return false, err
	}
	for _, grant := range grants {
		if grant.Active() && grant.GranteeType == GranteeWorkspace && grant.RawFileDownload && principal.CanAccessWorkspace(grant.WorkspaceID) {
			return true, nil
		}
	}
	return false, nil
}

func externalDocumentSource(kind DocumentSourceKind) bool {
	return kind == DocumentSourceLark || kind == DocumentSourceSlack || synchronizedDocumentSource(kind)
}

func (s *Service) requireNoExternalDocumentsInFolder(ctx context.Context, knowledgeBaseID, folderPath string) error {
	documents, err := s.repository.ListWorkspaceDocuments(ctx, knowledgeBaseID)
	if err != nil {
		return err
	}
	for _, document := range documents {
		if !strings.HasPrefix(document.Path, folderPath+"/") {
			continue
		}
		if externalDocumentSource(document.SourceKind) {
			return ErrForbidden
		}
		if document.PendingPublishedRevisionID != "" {
			return ErrRevisionConflict
		}
	}
	return nil
}

func publicIndexStatus(status string) string {
	switch strings.TrimSpace(status) {
	case "queued":
		return "pending"
	case "parsing", "embedding", "indexing":
		return "processing"
	case "ready":
		return "ready"
	case "failed", "cancelled", "deleted":
		return "failed"
	default:
		return "unknown"
	}
}

func documentIndexFailureReason(code string) string {
	switch strings.TrimSpace(code) {
	case "model_authentication_failed":
		return "模型服务认证失败"
	case "model_rate_limited":
		return "模型服务限流"
	case "model_timeout":
		return "模型服务响应超时"
	case "embedding_dimension_mismatch":
		return "向量维度与当前索引不一致"
	case "index_evidence_missing":
		return "索引处理缺少可核验结果"
	case "index_status_unavailable":
		return "暂时无法核验索引处理状态"
	default:
		return "LightRAG 无法完成此版本的处理"
	}
}

func (s *Service) refreshPendingDocumentRevision(ctx context.Context, base KnowledgeBase, document *Document) error {
	_, err := s.refreshPendingDocumentRevisionObserved(ctx, base, document)
	return err
}

func (s *Service) refreshPendingDocumentRevisionObserved(ctx context.Context, base KnowledgeBase, document *Document) (*documentIndexObservation, error) {
	if document.PendingPublishedRevisionID == "" {
		return nil, nil
	}
	revision, err := s.repository.GetDocumentRevision(ctx, document.PendingPublishedRevisionID)
	if err != nil || revision.BackendBuildID == "" {
		return nil, err
	}
	status, err := s.observeDocumentIndex(ctx, base, document.ID, revision.ID, nil)
	observation := &documentIndexObservation{documentID: document.ID, revisionID: revision.ID, status: status, err: err}
	if err != nil || status.CheckedAt == nil {
		return observation, err
	}
	revision.BackendBuildID, revision.Status, revision.Failure = status.BuildID, status.Status, status.Failure
	switch revision.Status {
	case "ready":
		now := s.now().UTC()
		revision.ReadyAt = &now
		if err = s.repository.PromoteDocumentRevision(ctx, revision, revision.ID); err == nil {
			document.PublishedRevisionID, document.PendingPublishedRevisionID = revision.ID, ""
		}
	case "failed", "cancelled", "deleted":
		if err = s.repository.FailDocumentRevision(ctx, revision, revision.ID); err == nil {
			document.PendingPublishedRevisionID = ""
		}
	default:
		err = s.repository.UpdateDocumentRevision(ctx, revision)
	}
	return observation, err
}

func (s *Service) removeDocumentIndex(ctx context.Context, base KnowledgeBase, document Document) error {
	_, backend, err := s.documentBackend(ctx, base)
	if err != nil {
		return err
	}
	target, err := s.backendTargetForBase(ctx, base, CredentialManage)
	if err != nil {
		return err
	}
	for _, revisionID := range []string{document.PendingPublishedRevisionID, document.PublishedRevisionID} {
		if revisionID == "" {
			continue
		}
		if err = backend.DeleteDocumentRevision(ctx, target, document.ID, revisionID); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return nil
}

func (s *Service) requireParentFolderExcept(ctx context.Context, knowledgeBaseID, value, excludedPrefix string) error {
	parent := path.Dir(value)
	if parent == "." {
		return nil
	}
	folders, err := s.repository.ListFolders(ctx, knowledgeBaseID)
	if err != nil {
		return err
	}
	for _, folder := range folders {
		if folder.Path == parent && (excludedPrefix == "" || folder.Path != excludedPrefix && !strings.HasPrefix(folder.Path, excludedPrefix+"/")) {
			return nil
		}
	}
	return ErrNotFound
}

func (s *Service) requireDocumentParent(ctx context.Context, knowledgeBaseID, documentPath string) error {
	parent := path.Dir(documentPath)
	if parent == "." {
		return nil
	}
	folders, err := s.repository.ListFolders(ctx, knowledgeBaseID)
	if err != nil {
		return err
	}
	for _, folder := range folders {
		if folder.Path == parent {
			return nil
		}
	}
	return ErrNotFound
}

func normalizeFolderPath(value string) (string, error) {
	return normalizeWorkspacePath(value, false)
}

func normalizeDocumentPath(value string) (string, error) {
	return normalizeWorkspacePath(value, true)
}

func normalizeWorkspacePath(value string, requireFile bool) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 512 || strings.HasPrefix(value, "/") || strings.Contains(value, "\\") || path.Clean(value) != value || value == "." {
		return "", ErrInvalid
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == "" || segment == "." || segment == ".." || strings.TrimSpace(segment) != segment {
			return "", ErrInvalid
		}
		for _, char := range segment {
			if unicode.IsControl(char) {
				return "", ErrInvalid
			}
		}
	}
	if requireFile && strings.HasSuffix(value, "/") {
		return "", ErrInvalid
	}
	return value, nil
}

func knowledgeIndexTypeAllowed(contentType string) bool {
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "text/markdown", "text/plain", "application/pdf", "image/png", "image/jpeg", "image/webp":
		return true
	default:
		return false
	}
}
