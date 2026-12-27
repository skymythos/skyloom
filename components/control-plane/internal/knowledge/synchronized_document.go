package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// SynchronizedDocumentInput 指定一个外部来源的稳定身份和当前正文。
// SourceKey 必须由连接、来源根目录及外部文档身份稳定派生，不能使用单次请求的幂等键。
type SynchronizedDocumentInput struct {
	KnowledgeBaseID string
	SourceKey       string
	Path            string
	Title           string
	Content         string
	ContentType     string
	SourceKind      DocumentSourceKind
}

// UpsertSynchronizedDocument 由拥有知识库的工作区管理员保存只读来源文档。
// 同一知识库及 SourceKey 始终对应同一个文档；正文或元数据变化创建不可变版本，
// 相同输入恢复未完成的索引提交。与 SaveDocument 一致，成功保存后仍可能返回 pending、failed 或 unknown 索引状态。
func (s *Service) UpsertSynchronizedDocument(ctx context.Context, principal Principal, input SynchronizedDocumentInput) (DocumentDetail, error) {
	base, err := s.requireSynchronizedDocumentAdmin(ctx, principal, input.KnowledgeBaseID)
	if err != nil {
		return DocumentDetail{}, err
	}
	input, err = normalizeSynchronizedDocument(input)
	if err != nil {
		return DocumentDetail{}, err
	}
	document, create, err := s.prepareSynchronizedDocument(ctx, base, input)
	if err != nil {
		return DocumentDetail{}, err
	}
	if !create && synchronizedDocumentUnchanged(document, input) {
		return s.synchronizedDocumentReceipt(ctx, principal, base, document, input.Content)
	}
	if document.PendingPublishedRevisionID != "" {
		return DocumentDetail{}, ErrRevisionConflict
	}
	if err = s.prepareSynchronizedPath(ctx, principal, base.ID, document.ID, input.Path); err != nil {
		return DocumentDetail{}, err
	}
	return s.saveSynchronizedDocument(ctx, principal, base, document, input, create)
}

func (s *Service) requireSynchronizedDocumentAdmin(ctx context.Context, principal Principal, baseID string) (KnowledgeBase, error) {
	base, err := s.repository.GetKnowledgeBase(ctx, strings.TrimSpace(baseID))
	if err != nil {
		return KnowledgeBase{}, err
	}
	if strings.TrimSpace(principal.SubjectID) == "" || base.OwnerWorkspaceID == "" || base.Scope == KnowledgeScopeSelf {
		return KnowledgeBase{}, ErrForbidden
	}
	if !principal.SystemAdmin && (!principal.CanAdminWorkspace(base.OwnerWorkspaceID) || principal.IsWorkspaceViewer(base.OwnerWorkspaceID)) {
		return KnowledgeBase{}, ErrForbidden
	}
	if base.Status != KnowledgeBaseActive {
		return KnowledgeBase{}, ErrConflict
	}
	return base, nil
}

func normalizeSynchronizedDocument(input SynchronizedDocumentInput) (SynchronizedDocumentInput, error) {
	if input.SourceKey == "" || len(input.SourceKey) > 16<<10 || !synchronizedDocumentSource(input.SourceKind) {
		return input, ErrInvalid
	}
	value, err := normalizeSavedInput(SaveDocumentInput{Title: input.Title, Content: input.Content, ContentType: input.ContentType})
	if err != nil || !utf8.ValidString(input.Content) || strings.ContainsRune(input.Content, 0) {
		return input, ErrInvalid
	}
	input.Path, err = normalizeDocumentPath(input.Path)
	input.Title, input.ContentType = value.Title, value.ContentType
	return input, err
}

func synchronizedDocumentSource(kind DocumentSourceKind) bool {
	return kind == DocumentSourceFeishu || kind == DocumentSourceLark || kind == DocumentSourceSlack || kind == DocumentSourceDingTalk || kind == DocumentSourceWeCom || kind == DocumentSourceGitHubWiki || kind == DocumentSourceAPI
}

func synchronizedDocumentID(baseID, sourceKey string) string {
	identity := "fusion:synchronized-document:" + strconv.Itoa(len(baseID)) + ":" + baseID + sourceKey
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte(identity)).String()
}

func (s *Service) prepareSynchronizedDocument(ctx context.Context, base KnowledgeBase, input SynchronizedDocumentInput) (Document, bool, error) {
	id := synchronizedDocumentID(base.ID, input.SourceKey)
	document, err := s.repository.GetDocument(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return Document{ID: id, KnowledgeBaseID: base.ID, Kind: DocumentKindDocument, SourceKind: input.SourceKind}, true, nil
	}
	if err != nil {
		return Document{}, false, err
	}
	if document.KnowledgeBaseID != base.ID || document.Kind != DocumentKindDocument || document.SourceKind != input.SourceKind || document.ArchivedAt != nil {
		return Document{}, false, ErrConflict
	}
	if err = s.settleSynchronizedPending(ctx, base, &document); err != nil {
		return Document{}, false, err
	}
	return document, false, nil
}

// settleSynchronizedPending 查询同一版本，只有确认远端不存在时才重发，避免未知提交变成新版本。
func (s *Service) settleSynchronizedPending(ctx context.Context, base KnowledgeBase, document *Document) error {
	if document.PendingPublishedRevisionID == "" {
		return nil
	}
	revision, err := s.repository.GetDocumentRevision(ctx, document.PendingPublishedRevisionID)
	if err != nil {
		return err
	}
	if revision.BackendBuildID == "" {
		_, err = s.recoverSynchronizedRevision(ctx, base, *document, revision)
	} else {
		err = s.refreshPendingDocumentRevision(ctx, base, document)
	}
	if err != nil {
		return err
	}
	*document, err = s.repository.GetDocument(ctx, document.ID)
	return err
}

func synchronizedDocumentUnchanged(document Document, input SynchronizedDocumentInput) bool {
	digest := sha256.Sum256([]byte(input.Content))
	return document.Path == input.Path && document.Title == input.Title && document.ContentType == input.ContentType && document.DraftSource.SHA256 == hex.EncodeToString(digest[:])
}

func (s *Service) synchronizedDocumentReceipt(ctx context.Context, principal Principal, base KnowledgeBase, document Document, content string) (DocumentDetail, error) {
	values, err := s.repository.ListDocumentRevisions(ctx, document.ID)
	if err != nil {
		return DocumentDetail{}, err
	}
	if len(values) == 0 {
		return DocumentDetail{}, ErrConflict
	}
	revision := values[0]
	if !synchronizedRevisionMatches(document, revision) {
		return DocumentDetail{}, ErrRevisionConflict
	}
	if synchronizedRevisionNeedsRecovery(document, revision) {
		revision, err = s.recoverSynchronizedRevision(ctx, base, document, revision)
	}
	return DocumentDetail{DocumentSummary: savedDocumentSummary(document, revision, err), Content: content, CanManage: true, CanDelete: principal.CanDeleteKnowledgeBase(base)}, nil
}

func synchronizedRevisionMatches(document Document, revision DocumentRevision) bool {
	return revision.Path == document.Path && revision.Title == document.Title && revision.ContentType == document.ContentType && revision.Source == document.DraftSource
}

func synchronizedRevisionNeedsRecovery(document Document, revision DocumentRevision) bool {
	return revision.Status == "failed" || revision.BackendBuildID == "" || revision.Status == "ready" && document.PublishedRevisionID != revision.ID
}

func (s *Service) prepareSynchronizedPath(ctx context.Context, principal Principal, baseID, documentID, documentPath string) error {
	documents, err := s.repository.ListWorkspaceDocuments(ctx, baseID)
	if err != nil {
		return err
	}
	for _, value := range documents {
		if value.ID != documentID && (value.Path == documentPath || strings.HasPrefix(documentPath, value.Path+"/")) {
			return ErrConflict
		}
	}
	folders, err := s.repository.ListFolders(ctx, baseID)
	if err != nil {
		return err
	}
	for _, value := range folders {
		if value.Path == documentPath {
			return ErrConflict
		}
	}
	return s.ensureSynchronizedParent(ctx, principal, baseID, documentPath)
}

func (s *Service) ensureSynchronizedParent(ctx context.Context, principal Principal, baseID, documentPath string) error {
	parent := path.Dir(documentPath)
	if parent == "." {
		return nil
	}
	if _, err := s.CreateFolder(ctx, principal, CreateFolderInput{KnowledgeBaseID: baseID, Path: parent}); err != nil && !errors.Is(err, ErrConflict) {
		return err
	}
	return s.requireDocumentParent(ctx, baseID, documentPath)
}

func (s *Service) saveSynchronizedDocument(ctx context.Context, principal Principal, base KnowledgeBase, document Document, input SynchronizedDocumentInput, create bool) (DocumentDetail, error) {
	target, backend, err := s.documentBackend(ctx, base)
	if err != nil {
		return DocumentDetail{}, err
	}
	source, err := backend.StoreDocumentSource(ctx, target, document.ID, uuid.NewString(), path.Base(input.Path), []byte(input.Content), input.ContentType)
	if err != nil {
		return DocumentDetail{}, err
	}
	now := s.now().UTC()
	if create {
		document.CreatedAt, document.CreatedBy = now, principal.SubjectID
	}
	document.Path, document.Title, document.ContentType = input.Path, input.Title, input.ContentType
	document.DraftSource, document.UpdatedAt, document.UpdatedBy = source, now, principal.SubjectID
	return s.commitSavedDocument(ctx, principal, base, document, document.DraftRevision, create, input.Content)
}

func (s *Service) recoverSynchronizedRevision(ctx context.Context, base KnowledgeBase, document Document, revision DocumentRevision) (DocumentRevision, error) {
	if document.PendingPublishedRevisionID == "" {
		if err := s.repository.ResumeDocumentRevision(ctx, revision, document.PublishedRevisionID); err != nil {
			return revision, err
		}
	}
	target, backend, err := s.documentBackend(ctx, base)
	if err != nil {
		return revision, err
	}
	status, err := s.retrySavedDocumentIndex(ctx, target, backend, base, document, revision)
	if err != nil {
		return revision, err
	}
	if status.DocumentID != document.ID || status.VersionID != revision.ID || status.BuildID == "" || !validBuildState(status.Status) {
		return revision, ErrBackendUnavailable
	}
	revision.BackendBuildID, revision.Status, revision.Failure = status.BuildID, status.Status, status.Failure
	return revision, s.persistSynchronizedRevision(ctx, &revision)
}

func (s *Service) persistSynchronizedRevision(ctx context.Context, revision *DocumentRevision) error {
	switch revision.Status {
	case "ready":
		now := s.now().UTC()
		revision.ReadyAt = &now
		return s.repository.PromoteDocumentRevision(ctx, *revision, revision.ID)
	case "failed", "cancelled", "deleted":
		revision.ReadyAt = nil
		return s.repository.FailDocumentRevision(ctx, *revision, revision.ID)
	default:
		revision.ReadyAt = nil
		return s.repository.UpdateDocumentRevision(ctx, *revision)
	}
}
