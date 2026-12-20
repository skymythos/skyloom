package developmentenvironment

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/locksession"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/jackc/pgx/v5"
)

// WithLifecycleOperation preserves the lock API while supplying its version
// and owning session to every provider operation, including compensation.
func (r *PostgresRepository) WithLifecycleOperation(ctx context.Context, userID string, action func(context.Context) error) error {
	return r.withLifecycleLock(ctx, userID, action, false)
}

func lifecycleSessionContext(ctx context.Context, conn *pgx.Conn, userID string) (context.Context, error) {
	var version uint64
	if err := conn.QueryRow(ctx, "SELECT nextval('personal_environment_lifecycle_version')").Scan(&version); err != nil {
		return ctx, err
	}
	var mu sync.Mutex
	check := func(ctx context.Context) error {
		mu.Lock()
		defer mu.Unlock()
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var owned bool
		err := conn.QueryRow(probe, "SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype='advisory' AND granted AND pid=pg_backend_pid() AND objsubid=1 AND ((classid::bigint << 32) | objid::bigint)=hashtextextended($1,0))", "personal-environment:"+userID).Scan(&owned)
		if err != nil {
			return err
		}
		if !owned {
			return sandbox.ErrLifecycleSuperseded
		}
		return nil
	}
	return sandbox.WithLifecycleOperation(locksession.WithQuerier(ctx, conn), version, check), nil
}

func (service *Service) lockLifecycle(ctx context.Context, userID string, action func(context.Context) error) error {
	return service.repository.WithLifecycleOperation(ctx, userID, func(operation context.Context) error {
		if err := service.fenceLifecycle(operation, userID); err != nil {
			return err
		}
		return action(operation)
	})
}

func (service *Service) fenceLifecycle(ctx context.Context, userID string) error {
	record, err := service.repository.GetPersonalEnvironment(ctx, userID)
	if errors.Is(err, ErrPersonalEnvironmentNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	fencer, ok := service.provider.(sandbox.LifecycleFencer)
	if !ok {
		return ErrLifecycle
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return err
	}
	return fencer.FenceLifecycleOperation(ctx, handle, record.WorkspaceReference, record.WorkspaceIdentity)
}
