package assetlibrary

import "context"

type ListFilter struct {
	Scope       Scope
	Kind        Kind
	WorkspaceID string
}

// Repository is the persistence seam for the aggregate. Save must commit the
// Asset row, Draft, any new immutable Releases, Maintainers, and audit event in
// one atomic compare-and-swap operation.
type Repository interface {
	Create(context.Context, Asset) (Asset, error)
	Get(context.Context, string) (Asset, error)
	List(context.Context, ListFilter) ([]Asset, error)
	Save(context.Context, Asset, uint64, string) (Asset, error)
}
