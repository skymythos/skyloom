package knowledge

import (
	"context"
	"time"
)

// Backend is a deep port: callers express knowledge lifecycle operations, not
// data-plane endpoints, headers or asynchronous indexing mechanics.
type Backend interface {
	CreateDraft(context.Context, BackendTarget, CreateDraftRequest) (BackendKnowledgeBase, error)
	CreateManualDocument(context.Context, BackendTarget, string, CreateManualDocumentRequest) (BackendDocument, error)
	UpdateManualDocument(context.Context, BackendTarget, string, CreateManualDocumentRequest) (BackendDocument, error)
	ReadDocumentContent(context.Context, BackendTarget, string) (string, error)
	ListDocuments(context.Context, BackendTarget, string) ([]BackendDocument, error)
	UploadDocument(context.Context, BackendTarget, string, UploadDocumentRequest) (BackendDocument, error)
	StartRelease(context.Context, BackendTarget, string) (BackendReleaseOperation, error)
	GetReleaseOperation(context.Context, BackendTarget, string) (BackendReleaseOperation, error)
	DeleteKnowledgeBase(context.Context, BackendTarget, string) error
	Search(context.Context, BackendTarget, string, string, int) ([]BackendSearchHit, error)
}

// DocumentWorkspaceBackend is the document-lifecycle seam used by the
// Knowledge workspace. Sources remain private objects; publishing a saved
// revision starts indexing without exposing the source object key to clients.
type DocumentWorkspaceBackend interface {
	StoreDocumentSource(context.Context, BackendTarget, string, string, string, []byte, string) (BackendSource, error)
	ReadDocumentSource(context.Context, BackendTarget, BackendSource) ([]byte, error)
	PublishDocumentRevision(context.Context, BackendTarget, string, string, string, string, string, BackendSource) (BackendPublishedRevision, error)
	GetDocumentRevisionStatus(context.Context, BackendTarget, string, string) (BackendPublishedRevision, error)
	DeleteDocumentRevision(context.Context, BackendTarget, string, string) error
}

// DocumentRetryBackend is opt-in so retry fails closed when an older data
// plane does not support reprocessing an immutable document version.
type DocumentRetryBackend interface {
	RetryDocumentRevision(context.Context, BackendTarget, string, string) (BackendPublishedRevision, error)
}

// CurrentDocumentDeleter is optional because external sync deletion is a
// deeper capability than the base Knowledge backend contract.
type CurrentDocumentDeleter interface {
	DeleteCurrentDocument(context.Context, BackendTarget, string) error
}

// DocumentSourceStatBackend 读取不可变原文的大小和摘要证据，不下载正文。
type DocumentSourceStatBackend interface {
	StatDocumentSource(context.Context, BackendTarget, BackendSource) (int64, error)
}

type BackendSource struct {
	ObjectKey   string `json:"-"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"contentType"`
}

type BackendPublishedRevision struct {
	DocumentID string     `json:"documentId"`
	VersionID  string     `json:"versionId"`
	BuildID    string     `json:"-"`
	Status     string     `json:"status"`
	Failure    string     `json:"failure,omitempty"`
	CheckedAt  *time.Time `json:"checkedAt,omitempty"`
}

type BackendTarget struct {
	BaseURL         string
	APIKey          string
	OrganizationID  string
	Namespace       string
	KnowledgeBaseID string
	Scope           KnowledgeScope
	OwnerID         string
	WorkspaceID     string
}

type CreateDraftRequest struct {
	Embedding   *NamespaceEmbedding
	Namespace   string
	Scope       KnowledgeScope
	OwnerID     string
	WorkspaceID string
	Name        string
	Description string
}

type BackendKnowledgeBase struct {
	ID string
}

type CreateManualDocumentRequest struct {
	Title   string
	Content string
}

type BackendDocument struct {
	ID              string `json:"id"`
	KnowledgeBaseID string `json:"knowledgeBaseId,omitempty"`
	Type            string `json:"type,omitempty"`
	Title           string `json:"title"`
	ParseStatus     string `json:"parseStatus"`
	Source          string `json:"source,omitempty"`
	FileType        string `json:"fileType,omitempty"`
}

type UploadDocumentRequest struct {
	FileName    string
	ContentType string
	Content     []byte
}

type BackendOperationStatus string

const (
	BackendOperationPending   BackendOperationStatus = "pending"
	BackendOperationRunning   BackendOperationStatus = "running"
	BackendOperationCompleted BackendOperationStatus = "completed"
	BackendOperationFailed    BackendOperationStatus = "failed"
)

type BackendReleaseOperation struct {
	TaskID     string
	TargetKBID string
	Status     BackendOperationStatus
	Failure    string
}

type BackendSearchHit struct {
	DocumentID string
	ChunkID    string
	Title      string
	Content    string
	Score      float64
	Metadata   map[string]any
}
