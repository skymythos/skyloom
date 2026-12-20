package group

import (
	"context"
	"errors"
	"testing"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type fencedTestProvider struct {
	*fakeProvider
	fenceErr error
	version  uint64
}

func (p *fencedTestProvider) FenceLifecycleOperation(ctx context.Context, _ sandbox.Handle, _, _ string) error {
	p.version = sandbox.LifecycleOperationVersion(ctx)
	if err := sandbox.CheckLifecycleOperation(ctx); err != nil {
		return err
	}
	return p.fenceErr
}

func TestLifecycleFenceFailurePreventsRuntimeMutationAndRecovers(t *testing.T) {
	f := newFixture(t)
	access := f.acquire(t, "alice")
	if err := f.s.Release(t.Context(), "group-a", access.LeaseID); err != nil {
		t.Fatal(err)
	}
	provider := &fencedTestProvider{fakeProvider: f.p, fenceErr: sandbox.ErrLifecycleSuperseded}
	config := f.s.cfg
	config.Provider = provider
	var err error
	f.s, err = New(config)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.Stop(t.Context(), "group-a", "alice"); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
		t.Fatal(err)
	}
	if f.p.stops != 0 || provider.version == 0 {
		t.Fatal("lost fence allowed mutation or operation version was not wired")
	}
	provider.fenceErr = nil
	if err = f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.record(t).State != Sleeping || f.p.stops != 1 {
		t.Fatal("fenced operation did not recover")
	}
}
