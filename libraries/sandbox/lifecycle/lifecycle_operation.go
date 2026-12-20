package sandbox

import (
	"context"
	"errors"
)

var ErrLifecycleSuperseded = errors.New("sandbox lifecycle operation superseded or lock lost")

type lifecycleOperationKey struct{}

type lifecycleOperation struct {
	version uint64
	check   func(context.Context) error
}

// WithLifecycleOperation carries a durable fencing version and the owning
// database session's liveness check. Cleanup contexts must retain these values.
func WithLifecycleOperation(ctx context.Context, version uint64, check func(context.Context) error) context.Context {
	return context.WithValue(ctx, lifecycleOperationKey{}, lifecycleOperation{version: version, check: check})
}

func LifecycleOperationVersion(ctx context.Context) uint64 {
	operation, _ := ctx.Value(lifecycleOperationKey{}).(lifecycleOperation)
	return operation.version
}

func CheckLifecycleOperation(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	operation, ok := ctx.Value(lifecycleOperationKey{}).(lifecycleOperation)
	if !ok {
		return nil
	}
	if operation.version == 0 || operation.check == nil {
		return ErrLifecycleSuperseded
	}
	if err := operation.check(ctx); err != nil {
		return errors.Join(ErrLifecycleSuperseded, err)
	}
	return nil
}

// LifecycleFencer publishes the new version before the owner reads or changes
// lifecycle intent. Mutations must compare it atomically at the provider.
type LifecycleFencer interface {
	FenceLifecycleOperation(context.Context, Handle, string, string) error
}
