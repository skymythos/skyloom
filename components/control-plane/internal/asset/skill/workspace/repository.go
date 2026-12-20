package skillworkspace

import "context"

type Repository interface {
	List(context.Context, string) ([]Draft, error)
	Load(context.Context, string) (Draft, error)
	Store(context.Context, Draft, uint64) (Draft, error)
	Delete(context.Context, string, uint64) error
}
