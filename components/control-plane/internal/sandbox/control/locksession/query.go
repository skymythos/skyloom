// Package locksession keeps lifecycle persistence on the session that owns
// the advisory lock. A lost session cannot write through a healthy pool.
package locksession

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type Querier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type sessionKey struct{}

// WithQuerier applies only to lifecycle records and reservations in the same
// control-plane database, for the duration of the owning callback.
func WithQuerier(ctx context.Context, query Querier) context.Context {
	return context.WithValue(ctx, sessionKey{}, query)
}

func Query(ctx context.Context, fallback Querier) Querier {
	if query, ok := ctx.Value(sessionKey{}).(Querier); ok {
		return query
	}
	return fallback
}
