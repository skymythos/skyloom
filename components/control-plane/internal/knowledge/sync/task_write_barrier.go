package documentsync

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"
	"weak"

	"github.com/jackc/pgx/v5/pgxpool"
)

const writeCleanupTimeout = 5 * time.Second

type rootWriteKey struct{}
type rootWriteScope struct {
	owner any
	id    string
}

// 弱键不延长外部pool的生命周期；同一pool的多个Repository必须共享预算。
var rootWriteBudgets sync.Map

func budgetForPool(pool *pgxpool.Pool) chan struct{} {
	key := weak.Make(pool)
	budget := make(chan struct{}, pool.Config().MaxConns-1)
	stored, loaded := rootWriteBudgets.LoadOrStore(key, budget)
	if !loaded {
		runtime.AddCleanup(pool, func(key weak.Pointer[pgxpool.Pool]) { rootWriteBudgets.Delete(key) }, key)
	}
	return stored.(chan struct{})
}

func rootWriteNested(ctx context.Context, owner any, id string) (bool, error) {
	scope, _ := ctx.Value(rootWriteKey{}).(rootWriteScope)
	if scope.owner == nil {
		return false, nil
	}
	if scope.owner != owner || scope.id != id {
		return false, fmt.Errorf("%w: nested synchronization write must use the same root", ErrInvalid)
	}
	return true, nil
}

func takeWriteSlot(ctx context.Context, slot chan struct{}) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case slot <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-slot
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *PostgresRepository) WithRootWrite(ctx context.Context, id string, fn func(context.Context) error) (err error) {
	if blank(id) || fn == nil {
		return ErrInvalid
	}
	if nested, nestedErr := rootWriteNested(ctx, r.pool, id); nested || nestedErr != nil {
		if nestedErr != nil {
			return nestedErr
		}
		return fn(ctx)
	}
	if err = takeWriteSlot(ctx, r.writeBudget); err != nil {
		return err
	}
	defer func() { <-r.writeBudget }()
	connection, err := r.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, releaseRootLock(ctx, connection, id)) }()
	if _, err = connection.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1,0))`, "knowledge-sync:"+id); err != nil {
		return err
	}
	scoped, cancel := context.WithCancelCause(context.WithValue(ctx, rootWriteKey{}, rootWriteScope{owner: r.pool, id: id}))
	defer cancel(nil)
	stop := keepRootLockAlive(scoped, connection, cancel)
	err = fn(scoped)
	stop()
	return errors.Join(err, context.Cause(scoped))
}

func keepRootLockAlive(ctx context.Context, connection *pgxpool.Conn, cancel context.CancelCauseFunc) func() {
	live, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-live.Done():
				return
			case <-ticker.C:
				check, cancelCheck := context.WithTimeout(live, writeCleanupTimeout)
				_, err := connection.Exec(check, `SELECT 1`)
				cancelCheck()
				if err == nil {
					continue
				}
				if live.Err() == nil {
					cancel(fmt.Errorf("%w: synchronization write barrier disconnected", ErrLeaseLost))
				}
				return
			}
		}
	}()
	return func() { stop(); <-done }
}

func releaseRootLock(ctx context.Context, connection *pgxpool.Conn, id string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeCleanupTimeout)
	defer cancel()
	var released bool
	err := connection.QueryRow(cleanup, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, "knowledge-sync:"+id).Scan(&released)
	if err != nil {
		owned := connection.Hijack()
		_ = owned.Close(cleanup)
		return fmt.Errorf("release synchronization write barrier: %w", err)
	}
	connection.Release()
	return nil
}

func (r *PostgresRepository) MutateRoot(ctx context.Context, id string, change func(SourceRoot) (SourceRoot, error)) (SourceRoot, error) {
	return mutateRoot(ctx, r, id, change)
}

func mutateRoot(ctx context.Context, repository TaskRepository, id string, change func(SourceRoot) (SourceRoot, error)) (result SourceRoot, err error) {
	if change == nil {
		return SourceRoot{}, ErrInvalid
	}
	err = repository.WithRootWrite(ctx, id, func(scoped context.Context) error {
		current, getErr := repository.GetRoot(scoped, id)
		if getErr != nil {
			return getErr
		}
		next, changeErr := change(cloneRoot(current))
		if changeErr != nil {
			return changeErr
		}
		if next.ID != id {
			return ErrInvalid
		}
		result, changeErr = repository.SaveRoot(scoped, next, current.Revision)
		return changeErr
	})
	return result, err
}
