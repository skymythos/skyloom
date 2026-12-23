package group

import (
	"context"
	"time"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// failureProvider injects failures at external checkpoints without changing the fake's resource state.
type failureProvider struct {
	*fakeProvider
	ensure         func(context.Context, sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error)
	volumeGet      func(context.Context, string) (sandbox.PersistentWorkspaceStatus, error)
	volumeDelete   func(context.Context, string, string) error
	get            func(context.Context, sandbox.Handle) (sandbox.Status, error)
	list           func(context.Context) ([]sandbox.Handle, error)
	create         func(context.Context, sandbox.SandboxSpec) (sandbox.Handle, error)
	retireErr      error
	retireCalls    int
	retireDeadline time.Duration
}

func (p *failureProvider) EnsurePersistentWorkspace(ctx context.Context, w sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	if p.ensure != nil {
		return p.ensure(ctx, w)
	}
	return p.fakeProvider.EnsurePersistentWorkspace(ctx, w)
}
func (p *failureProvider) GetPersistentWorkspace(ctx context.Context, ref string) (sandbox.PersistentWorkspaceStatus, error) {
	if p.volumeGet != nil {
		return p.volumeGet(ctx, ref)
	}
	return p.fakeProvider.GetPersistentWorkspace(ctx, ref)
}
func (p *failureProvider) DeletePersistentWorkspace(ctx context.Context, ref, identity string) error {
	if p.volumeDelete != nil {
		return p.volumeDelete(ctx, ref, identity)
	}
	return p.fakeProvider.DeletePersistentWorkspace(ctx, ref, identity)
}
func (p *failureProvider) Get(ctx context.Context, h sandbox.Handle) (sandbox.Status, error) {
	if p.get != nil {
		return p.get(ctx, h)
	}
	return p.fakeProvider.Get(ctx, h)
}
func (p *failureProvider) List(ctx context.Context) ([]sandbox.Handle, error) {
	if p.list != nil {
		return p.list(ctx)
	}
	return p.fakeProvider.List(ctx)
}
func (p *failureProvider) Create(ctx context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	if p.create != nil {
		return p.create(ctx, spec)
	}
	return p.fakeProvider.Create(ctx, spec)
}
func (p *failureProvider) RetireRuntime(ctx context.Context, _ sandbox.Handle) error {
	p.retireCalls++
	if deadline, ok := ctx.Deadline(); ok {
		p.retireDeadline = time.Until(deadline)
	}
	return p.retireErr
}
func (f *fixture) failures() *failureProvider {
	p := &failureProvider{fakeProvider: f.p}
	f.s.cfg.Provider, f.s.lifecycle, f.s.workspaces = p, p, p
	return p
}
