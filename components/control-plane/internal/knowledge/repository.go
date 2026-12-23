package knowledge

import (
	"context"
	"time"
)

// Repository persists only Skymythos control-plane metadata. It must never
// persist document bodies, chunks, embeddings or a second search index.
type Repository interface {
	SaveOrganizationRuntime(context.Context, OrganizationRuntimeBinding, RuntimeCredential, uint64) (OrganizationRuntimeBinding, error)
	GetOrganizationRuntime(context.Context, string) (OrganizationRuntimeBinding, RuntimeCredential, error)
	ListOrganizationRuntimes(context.Context) ([]OrganizationRuntimeBinding, error)
	SavePlatformModel(context.Context, PlatformModel, uint64) (PlatformModel, error)
	GetPlatformModel(context.Context, string) (PlatformModel, error)
	ListPlatformModels(context.Context) ([]PlatformModel, error)

	CreateKnowledgeBase(context.Context, KnowledgeBase) error
	GetKnowledgeBase(context.Context, string) (KnowledgeBase, error)
	ListKnowledgeBases(context.Context) ([]KnowledgeBase, error)
	UpdateKnowledgeBase(context.Context, KnowledgeBase, uint64) error

	// CreateFolderHierarchy atomically inserts an ordered root-to-leaf path.
	// Existing ancestors are tolerated, while an existing final folder conflicts.
	CreateFolderHierarchy(context.Context, []Folder) error
	GetFolder(context.Context, string) (Folder, error)
	ListFolders(context.Context, string) ([]Folder, error)
	MoveFolderTree(context.Context, Folder, string, uint64) error
	ArchiveFolderTree(context.Context, Folder, uint64) error

	CreateDocument(context.Context, Document) error
	GetDocument(context.Context, string) (Document, error)
	ListWorkspaceDocuments(context.Context, string) ([]Document, error)
	// ListPublishedDocumentRevisions loads every revision currently referenced
	// by a published document in one metadata read. It never touches the data
	// plane and returns rows keyed by revision ID.
	ListPublishedDocumentRevisions(context.Context, string) (map[string]DocumentRevision, error)
	SaveDocumentDraft(context.Context, Document, uint64) error
	// SaveDocumentVersion 在同一原子边界提交最新正文元数据与不可变版本，CAS 冲突不写入任何记录。
	SaveDocumentVersion(context.Context, Document, *DocumentRevision, uint64, bool) error
	ArchiveDocument(context.Context, Document, uint64) error
	CreateDocumentRevision(context.Context, DocumentRevision, uint64, string) error
	GetDocumentRevision(context.Context, string) (DocumentRevision, error)
	ListDocumentRevisions(context.Context, string) ([]DocumentRevision, error)
	UpdateDocumentRevision(context.Context, DocumentRevision) error
	ResumeDocumentRevision(context.Context, DocumentRevision, string) error
	PromoteDocumentRevision(context.Context, DocumentRevision, string) error
	FailDocumentRevision(context.Context, DocumentRevision, string) error

	CreateRelease(context.Context, Release) error
	GetRelease(context.Context, string) (Release, error)
	ListReleases(context.Context, string) ([]Release, error)
	UpdateRelease(context.Context, Release) error
	PromoteRelease(context.Context, Release, KnowledgeBase, uint64) error

	SaveGrant(context.Context, Grant) error
	ListGrants(context.Context, string) ([]Grant, error)
	RevokeGrant(context.Context, string, string, time.Time) error

	SaveTombstone(context.Context, Tombstone) error
	SaveRecallEvidence(context.Context, RecallEvidence) error
	GetExternalDocument(context.Context, string, string, string, string) (ExternalDocumentBinding, error)
	HasExternalDocumentBinding(context.Context, string, string) (bool, error)
	SaveExternalDocument(context.Context, ExternalDocumentBinding, uint64) error
}

// Cipher is deliberately compatible with the platform key provider without
// importing its implementation package into this domain module.
type Cipher interface {
	Version() string
	Wrap(context.Context, []byte, []byte) (string, error)
	Unwrap(context.Context, string, string, []byte) ([]byte, error)
}
