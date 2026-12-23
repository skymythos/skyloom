package sandboxmodel

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// Provider validates the frozen catalog selection before delegating lifecycle
// operations to the selected provider implementation.
type Provider interface {
	Create(context.Context, Spec) (sandbox.Handle, error)
	Get(context.Context, sandbox.Handle) (sandbox.Status, error)
	List(context.Context) ([]sandbox.Handle, error)
	Bind(context.Context, sandbox.Handle, string, string) error
	Delete(context.Context, sandbox.Handle) error
}

// Bridge lowers only the lossless OCI subset to the lifecycle provider.
type Bridge struct{ provider sandbox.Provider }

func NewBridge(provider sandbox.Provider) (*Bridge, error) {
	if provider == nil {
		return nil, errors.New("sandbox lifecycle provider is required")
	}
	return &Bridge{provider: provider}, nil
}

func (b *Bridge) Create(ctx context.Context, spec Spec) (sandbox.Handle, error) {
	if err := spec.Validate(); err != nil {
		return sandbox.Handle{}, err
	}
	return b.provider.Create(ctx, spec.Lifecycle)
}
func (b *Bridge) Get(ctx context.Context, handle sandbox.Handle) (sandbox.Status, error) {
	return b.provider.Get(ctx, handle)
}
func (b *Bridge) List(ctx context.Context) ([]sandbox.Handle, error) { return b.provider.List(ctx) }
func (b *Bridge) Bind(ctx context.Context, handle sandbox.Handle, taskID, workspaceID string) error {
	return b.provider.Bind(ctx, handle, taskID, workspaceID)
}
func (b *Bridge) Delete(ctx context.Context, handle sandbox.Handle) error {
	return b.provider.Delete(ctx, handle)
}

var _ Provider = (*Bridge)(nil)
