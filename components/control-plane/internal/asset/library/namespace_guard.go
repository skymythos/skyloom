package assetlibrary

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type mcpNamespaceRepository interface {
	WithMCPNamespace(context.Context, func(Repository) (Asset, error)) (Asset, error)
}

func (s *Service) withMCPNamespace(ctx context.Context, kind Kind, apply func(*Service) (Asset, error)) (Asset, error) {
	if kind != KindMCP {
		return apply(s)
	}
	base := s.repository
	builtin, _ := base.(*builtinRepository)
	if builtin != nil {
		base = builtin.Repository
	}
	if guard, ok := base.(mcpNamespaceRepository); ok {
		return guard.WithMCPNamespace(ctx, func(repository Repository) (Asset, error) {
			local := *s
			local.namespaceGuarded = true
			local.repository = repository
			if builtin != nil {
				catalog := *builtin
				catalog.Repository = repository
				local.repository = &catalog
			}
			return apply(&local)
		})
	}
	if s.namespaceGate == nil {
		return Asset{}, ErrInvalid
	}
	s.namespaceGate.Lock()
	defer s.namespaceGate.Unlock()
	local := *s
	local.namespaceGuarded = true
	return apply(&local)
}
func (r *PostgresRepository) reader() queryer {
	if r.transaction != nil {
		return r.transaction
	}
	return r.pool
}
func (r *PostgresRepository) beginTransaction(ctx context.Context) (pgx.Tx, error) {
	if r.transaction != nil {
		return r.transaction.Begin(ctx)
	}
	return r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
}
func (r *PostgresRepository) WithMCPNamespace(ctx context.Context, apply func(Repository) (Asset, error)) (Asset, error) {
	tx, err := r.beginTransaction(ctx)
	if err != nil {
		return Asset{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:marketplace:mcp-namespace',0))`); err != nil {
		return Asset{}, err
	}
	repository := &PostgresRepository{pool: r.pool, transaction: tx}
	value, err := apply(repository)
	if err != nil {
		return Asset{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Asset{}, err
	}
	return value, nil
}

func (s *Service) shouldGuardNamespace(kind Kind) bool { return kind == KindMCP && !s.namespaceGuarded }
