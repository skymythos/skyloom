package skillsync

import "context"

// Repository owns durable source configuration, source-to-capability bindings,
// and sync history. CommitSync persists one completed source run and its new
// binding snapshot atomically.
type Repository interface {
	GetSource(context.Context, string) (Source, error)
	ListSources(context.Context) ([]Source, error)
	SaveSource(context.Context, Source, uint64) (Source, error)
	ListBindings(context.Context, string) ([]Binding, error)
	CommitSync(context.Context, Source, []Binding, SyncRun, uint64) error
	ListRuns(context.Context, string) ([]SyncRun, error)
}

// GitReader reads a resolved repository tree. GitSnapshot.Skills must contain
// every discovered Skill in that commit, including paths outside the source's
// current filters; Coordinator needs the complete set to distinguish a missing
// path from a detached one. GitReader deliberately has no knowledge of exposed
// credentials: a production adapter obtains the explicitly owned credential for the
// requested Git service without returning it through this interface.
type GitReader interface {
	Prepare(context.Context, GitReadRequest) (GitReadRequest, error)
	Authorize(context.Context, GitReadRequest) error
	Read(context.Context, GitReadRequest) (GitSnapshot, error)
}

// Publisher is the release seam. Implementations compile and validate Files,
// then atomically publish an immutable release or return their native conflict.
// Publish must be idempotent for SourceID + ResolvedCommit + Path: publication
// can succeed immediately before Repository.CommitSync loses a metadata CAS.
type Publisher interface {
	Publish(context.Context, PublishRequest) (PublishResult, error)
}
