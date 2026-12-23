package knowledgetest

import (
	"context"
	"sort"
	"strings"
	"sync"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
)

type runtimeRecord struct {
	binding    knowledge.OrganizationRuntimeBinding
	credential knowledge.RuntimeCredential
}

type MemoryRepository struct {
	qualityEvents     map[string]q.Event
	qualityExported   map[string]bool
	qualityPolicies   map[string]knowledge.QualityPolicy
	mu                sync.RWMutex
	runtimes          map[string]runtimeRecord
	bases             map[string]knowledge.KnowledgeBase
	releases          map[string]knowledge.Release
	grants            map[string]knowledge.Grant
	tombstones        map[string]knowledge.Tombstone
	recallEvidence    map[string]knowledge.RecallEvidence
	external          map[string]knowledge.ExternalDocumentBinding
	platformModels    map[string]knowledge.PlatformModel
	folders           map[string]knowledge.Folder
	documents         map[string]knowledge.Document
	documentRevisions map[string]knowledge.DocumentRevision
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		runtimes:          map[string]runtimeRecord{},
		bases:             map[string]knowledge.KnowledgeBase{},
		releases:          map[string]knowledge.Release{},
		grants:            map[string]knowledge.Grant{},
		tombstones:        map[string]knowledge.Tombstone{},
		recallEvidence:    map[string]knowledge.RecallEvidence{},
		external:          map[string]knowledge.ExternalDocumentBinding{},
		platformModels:    map[string]knowledge.PlatformModel{},
		folders:           map[string]knowledge.Folder{},
		documents:         map[string]knowledge.Document{},
		documentRevisions: map[string]knowledge.DocumentRevision{},
	}
}

func (r *MemoryRepository) activeFolderPathsLocked() map[string]struct{} {
	existingPaths := make(map[string]struct{}, len(r.folders))
	for _, folder := range r.folders {
		if folder.ArchivedAt == nil {
			existingPaths[folder.KnowledgeBaseID+"\x00"+folder.Path] = struct{}{}
		}
	}
	return existingPaths
}

func (r *MemoryRepository) validateFolderHierarchyLocked(values []knowledge.Folder, existingPaths map[string]struct{}) error {
	seenPaths := make(map[string]struct{}, len(values))
	seenIDs := make(map[string]struct{}, len(values))
	for index, value := range values {
		key := value.KnowledgeBaseID + "\x00" + value.Path
		if _, dup := seenPaths[key]; dup {
			return knowledge.ErrConflict
		}
		seenPaths[key] = struct{}{}
		if _, dup := seenIDs[value.ID]; dup {
			return knowledge.ErrConflict
		}
		seenIDs[value.ID] = struct{}{}
		if _, pathExists := existingPaths[key]; pathExists && index == len(values)-1 {
			return knowledge.ErrConflict
		}
		if _, idExists := r.folders[value.ID]; idExists {
			return knowledge.ErrConflict
		}
	}
	return nil
}

func (r *MemoryRepository) CreateFolderHierarchy(_ context.Context, values []knowledge.Folder) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(values) == 0 {
		return knowledge.ErrInvalid
	}
	existingPaths := r.activeFolderPathsLocked()
	if err := r.validateFolderHierarchyLocked(values, existingPaths); err != nil {
		return err
	}
	for _, value := range values {
		key := value.KnowledgeBaseID + "\x00" + value.Path
		if _, exists := existingPaths[key]; exists {
			continue
		}
		r.folders[value.ID] = value
		existingPaths[key] = struct{}{}
	}
	return nil
}

func (r *MemoryRepository) GetFolder(_ context.Context, id string) (knowledge.Folder, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.folders[id]
	if !ok {
		return knowledge.Folder{}, knowledge.ErrNotFound
	}
	return value, nil
}

func collectSortedLocked[T any](r *MemoryRepository, items map[string]T, keep func(T) bool, less func(a, b T) bool) []T {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []T{}
	for _, value := range items {
		if keep(value) {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool { return less(values[i], values[j]) })
	return values
}

func (r *MemoryRepository) ListFolders(_ context.Context, knowledgeBaseID string) ([]knowledge.Folder, error) {
	return collectSortedLocked(r, r.folders, func(v knowledge.Folder) bool {
		return v.KnowledgeBaseID == knowledgeBaseID && v.ArchivedAt == nil
	}, func(a, b knowledge.Folder) bool { return a.Path < b.Path }), nil
}

func (r *MemoryRepository) folderTreeTargetAvailableLocked(value knowledge.Folder) error {
	for id, folder := range r.folders {
		if folder.KnowledgeBaseID != value.KnowledgeBaseID || folder.ArchivedAt != nil || id == value.ID {
			continue
		}
		if folder.Path == value.Path || strings.HasPrefix(folder.Path, value.Path+"/") {
			return knowledge.ErrConflict
		}
	}
	return nil
}

func (r *MemoryRepository) MoveFolderTree(_ context.Context, value knowledge.Folder, oldPath string, expected uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.folders[value.ID]
	if !ok {
		return knowledge.ErrNotFound
	}
	if current.Revision != expected || current.ArchivedAt != nil {
		return knowledge.ErrRevisionConflict
	}
	if err := r.folderTreeTargetAvailableLocked(value); err != nil {
		return err
	}
	r.rewriteTreePathsLocked(value, oldPath)
	return nil
}

func (r *MemoryRepository) rewriteTreePathsLocked(value knowledge.Folder, oldPath string) {
	for id, folder := range r.folders {
		if folder.KnowledgeBaseID != value.KnowledgeBaseID || !inFolderSubtree(folder.Path, oldPath) {
			continue
		}
		folder.Path = value.Path + strings.TrimPrefix(folder.Path, oldPath)
		folder.UpdatedAt, folder.UpdatedBy, folder.Revision = value.UpdatedAt, value.UpdatedBy, folder.Revision+1
		r.folders[id] = folder
	}
	for id, document := range r.documents {
		if document.KnowledgeBaseID != value.KnowledgeBaseID || document.ArchivedAt != nil || !strings.HasPrefix(document.Path, oldPath+"/") {
			continue
		}
		document.Path = value.Path + strings.TrimPrefix(document.Path, oldPath)
		document.UpdatedAt, document.UpdatedBy, document.DraftRevision = value.UpdatedAt, value.UpdatedBy, document.DraftRevision+1
		r.documents[id] = document
	}
}

func inFolderSubtree(candidatePath, rootPath string) bool {
	return candidatePath == rootPath || strings.HasPrefix(candidatePath, rootPath+"/")
}

func (r *MemoryRepository) archiveSubtreeLocked(value knowledge.Folder, rootPath string) {
	for id, folder := range r.folders {
		if folder.KnowledgeBaseID == value.KnowledgeBaseID && inFolderSubtree(folder.Path, rootPath) {
			folder.ArchivedAt, folder.UpdatedAt, folder.UpdatedBy, folder.Revision = value.ArchivedAt, value.UpdatedAt, value.UpdatedBy, folder.Revision+1
			r.folders[id] = folder
		}
	}
	for id, document := range r.documents {
		if document.KnowledgeBaseID == value.KnowledgeBaseID && document.ArchivedAt == nil && strings.HasPrefix(document.Path, rootPath+"/") {
			document.ArchivedAt, document.UpdatedAt, document.UpdatedBy, document.DraftRevision = value.ArchivedAt, value.UpdatedAt, value.UpdatedBy, document.DraftRevision+1
			r.documents[id] = document
		}
	}
}

func (r *MemoryRepository) ArchiveFolderTree(_ context.Context, value knowledge.Folder, expected uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.folders[value.ID]
	if !ok {
		return knowledge.ErrNotFound
	}
	if current.Revision != expected || current.ArchivedAt != nil {
		return knowledge.ErrRevisionConflict
	}
	r.archiveSubtreeLocked(value, current.Path)
	return nil
}

func (r *MemoryRepository) CreateDocument(_ context.Context, value knowledge.Document) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, document := range r.documents {
		if document.KnowledgeBaseID == value.KnowledgeBaseID && document.Path == value.Path && document.ArchivedAt == nil {
			return knowledge.ErrConflict
		}
	}
	if _, exists := r.documents[value.ID]; exists {
		return knowledge.ErrConflict
	}
	r.documents[value.ID] = value
	return nil
}

func (r *MemoryRepository) GetDocument(_ context.Context, id string) (knowledge.Document, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.documents[id]
	if !ok {
		return knowledge.Document{}, knowledge.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) ListWorkspaceDocuments(_ context.Context, knowledgeBaseID string) ([]knowledge.Document, error) {
	return collectSortedLocked(r, r.documents, func(v knowledge.Document) bool {
		return v.KnowledgeBaseID == knowledgeBaseID && v.ArchivedAt == nil
	}, func(a, b knowledge.Document) bool { return a.Path < b.Path }), nil
}

func (r *MemoryRepository) ListPublishedDocumentRevisions(_ context.Context, knowledgeBaseID string) (map[string]knowledge.DocumentRevision, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := map[string]knowledge.DocumentRevision{}
	for _, document := range r.documents {
		if document.KnowledgeBaseID != knowledgeBaseID || document.ArchivedAt != nil || document.PublishedRevisionID == "" {
			continue
		}
		if revision, ok := r.documentRevisions[document.PublishedRevisionID]; ok {
			values[revision.ID] = revision
		}
	}
	return values, nil
}

func (r *MemoryRepository) SaveDocumentDraft(_ context.Context, value knowledge.Document, expected uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.documents[value.ID]
	if !ok {
		return knowledge.ErrNotFound
	}
	if current.DraftRevision != expected || current.ArchivedAt != nil {
		return knowledge.ErrRevisionConflict
	}
	for id, document := range r.documents {
		if id != value.ID && document.KnowledgeBaseID == value.KnowledgeBaseID && document.Path == value.Path && document.ArchivedAt == nil {
			return knowledge.ErrConflict
		}
	}
	value.DraftRevision = expected + 1
	r.documents[value.ID] = value
	return nil
}

// SaveDocumentVersion 在锁内检查路径与版本并同时写入文档和历史版本。
func (r *MemoryRepository) SaveDocumentVersion(_ context.Context, value knowledge.Document, revision *knowledge.DocumentRevision, expected uint64, create bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.documents[value.ID]
	if !validSavedDocumentCAS(current, exists, expected, create) {
		return knowledge.ErrRevisionConflict
	}
	if err := r.checkSavedDocumentLocked(value, revision); err != nil {
		return err
	}
	r.assignRevisionNumberLocked(value.ID, revision)
	if !create {
		value.PublishedRevisionID = current.PublishedRevisionID
	}
	value.DraftRevision = expected + 1
	value.PendingPublishedRevisionID = revision.ID
	r.documents[value.ID], r.documentRevisions[revision.ID] = value, *revision
	return nil
}

func validSavedDocumentCAS(current knowledge.Document, exists bool, expected uint64, create bool) bool {
	if create {
		return !exists && expected == 0
	}
	return exists && current.ArchivedAt == nil && current.DraftRevision == expected && current.PendingPublishedRevisionID == ""
}

// checkSavedDocumentLocked 仅在持有 r.mu 时检查路径和版本唯一性。
func (r *MemoryRepository) checkSavedDocumentLocked(value knowledge.Document, revision *knowledge.DocumentRevision) error {
	for id, document := range r.documents {
		if id != value.ID && document.KnowledgeBaseID == value.KnowledgeBaseID && document.Path == value.Path && document.ArchivedAt == nil {
			return knowledge.ErrConflict
		}
	}
	if _, exists := r.documentRevisions[revision.ID]; exists {
		return knowledge.ErrConflict
	}
	return nil
}

// assignRevisionNumberLocked 仅在持有 r.mu 时读取历史，避免并发保存使用相同序号。
func (r *MemoryRepository) assignRevisionNumberLocked(documentID string, revision *knowledge.DocumentRevision) {
	for _, old := range r.documentRevisions {
		if old.DocumentID == documentID && old.RevisionNumber >= revision.RevisionNumber {
			revision.RevisionNumber = old.RevisionNumber + 1
		}
	}
}

func (r *MemoryRepository) ArchiveDocument(ctx context.Context, value knowledge.Document, expected uint64) error {
	return r.SaveDocumentDraft(ctx, value, expected)
}

func (r *MemoryRepository) CreateDocumentRevision(_ context.Context, value knowledge.DocumentRevision, expectedDraft uint64, expectedPublished string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	document, ok := r.documents[value.DocumentID]
	if !ok {
		return knowledge.ErrNotFound
	}
	if document.DraftRevision != expectedDraft || document.PublishedRevisionID != expectedPublished || document.PendingPublishedRevisionID != "" {
		return knowledge.ErrRevisionConflict
	}
	if _, exists := r.documentRevisions[value.ID]; exists {
		return knowledge.ErrConflict
	}
	document.PendingPublishedRevisionID = value.ID
	r.documents[document.ID], r.documentRevisions[value.ID] = document, value
	return nil
}

func (r *MemoryRepository) GetDocumentRevision(_ context.Context, id string) (knowledge.DocumentRevision, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.documentRevisions[id]
	if !ok {
		return knowledge.DocumentRevision{}, knowledge.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) ListDocumentRevisions(_ context.Context, documentID string) ([]knowledge.DocumentRevision, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []knowledge.DocumentRevision{}
	for _, value := range r.documentRevisions {
		if value.DocumentID == documentID {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].RevisionNumber > values[j].RevisionNumber })
	return values, nil
}

func (r *MemoryRepository) UpdateDocumentRevision(_ context.Context, value knowledge.DocumentRevision) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.documentRevisions[value.ID]; !ok {
		return knowledge.ErrNotFound
	}
	document, ok := r.documents[value.DocumentID]
	if !ok || document.PendingPublishedRevisionID != value.ID {
		return knowledge.ErrRevisionConflict
	}
	r.documentRevisions[value.ID] = value
	return nil
}

func (r *MemoryRepository) ResumeDocumentRevision(_ context.Context, value knowledge.DocumentRevision, expectedPublished string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	document, ok := r.documents[value.DocumentID]
	if !ok || document.PublishedRevisionID != expectedPublished || document.PendingPublishedRevisionID != "" {
		return knowledge.ErrRevisionConflict
	}
	if _, ok := r.documentRevisions[value.ID]; !ok {
		return knowledge.ErrNotFound
	}
	document.PendingPublishedRevisionID = value.ID
	r.documents[document.ID] = document
	return nil
}

func (r *MemoryRepository) PromoteDocumentRevision(_ context.Context, value knowledge.DocumentRevision, expectedPending string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	document, ok := r.documents[value.DocumentID]
	if !ok || document.PendingPublishedRevisionID != expectedPending || expectedPending != value.ID {
		return knowledge.ErrRevisionConflict
	}
	document.PublishedRevisionID, document.PendingPublishedRevisionID = value.ID, ""
	r.documents[document.ID], r.documentRevisions[value.ID] = document, value
	return nil
}

func (r *MemoryRepository) FailDocumentRevision(_ context.Context, value knowledge.DocumentRevision, expectedPending string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	document, ok := r.documents[value.DocumentID]
	if !ok || document.PendingPublishedRevisionID != expectedPending || expectedPending != value.ID {
		return knowledge.ErrRevisionConflict
	}
	document.PendingPublishedRevisionID = ""
	r.documents[document.ID], r.documentRevisions[value.ID] = document, value
	return nil
}

func (r *MemoryRepository) GetDocumentRaw(id string) (knowledge.Document, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.documents[id]
	return d, ok
}

func (r *MemoryRepository) SetDocumentRaw(doc knowledge.Document) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.documents[doc.ID] = doc
}

func (r *MemoryRepository) DeleteDocumentRaw(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.documents, id)
}

func (r *MemoryRepository) SetDocumentRevisionRaw(rev knowledge.DocumentRevision) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.documentRevisions[rev.ID] = rev
}

func (r *MemoryRepository) MutateDocumentRevisionsRaw(fn func(knowledge.DocumentRevision) knowledge.DocumentRevision) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, rev := range r.documentRevisions {
		r.documentRevisions[id] = fn(rev)
	}
}

func (r *MemoryRepository) SetBaseRaw(base knowledge.KnowledgeBase) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bases[base.ID] = cloneKnowledgeBase(base)
}

func (r *MemoryRepository) RecallEvidenceByID(id string) (knowledge.RecallEvidence, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.recallEvidence[id]
	return e, ok
}

func (r *MemoryRepository) ClearQualityState() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recallEvidence = map[string]knowledge.RecallEvidence{}
	r.qualityEvents = map[string]q.Event{}
}
