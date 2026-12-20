package documentsync

import (
	"context"
	"time"
)

// Repository is the sole persistence port. Commit atomically advances the
// root cursor/checkpoint, upserts document state, and replaces the current run
// snapshot under both a root revision CAS and a live lease.
type Repository interface {
	GetRoot(context.Context, string) (SourceRoot, error)
	ListRoots(context.Context) ([]SourceRoot, error)
	SaveRoot(context.Context, SourceRoot, uint64) (SourceRoot, error)
	FindDocument(context.Context, string, string, string) (SourceDocument, error)
	ListDocuments(context.Context, string) ([]SourceDocument, error)
	ListRootMemberships(context.Context, string) ([]SourceMembership, error)
	ListDocumentMemberships(context.Context, string) ([]SourceMembership, error)
	Commit(context.Context, CommitRequest) (SourceRoot, error)
	ListRuns(context.Context, string) ([]SyncRun, error)
	AcquireLease(context.Context, string, string, time.Time, time.Duration) (Lease, error)
	RenewLease(context.Context, Lease, time.Time, time.Duration) (Lease, error)
	ReleaseLease(context.Context, Lease) error
}

// Provider enumerates a complete external root through resumable pages and
// resolves content only when Coordinator determines an import is required.
type Provider interface {
	ListDocuments(context.Context, ListRequest) (ProviderPage, error)
	FetchDocument(context.Context, FetchRequest) (ProviderContent, error)
}

// Importer is the target seam. Both operations must honor IdempotencyKey.
type Importer interface {
	Import(context.Context, ImportRequest) (ImportResult, error)
	Archive(context.Context, ArchiveRequest) error
}
