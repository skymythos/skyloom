package workspaceagent

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type leaseRenewStubRepo struct {
	Repository
	renewedUntil time.Time
	renewCalls   atomic.Int32
}

func (s *leaseRenewStubRepo) Renew(_ context.Context, lease Lease, _ time.Duration) (Lease, error) {
	s.renewCalls.Add(1)
	until := s.renewedUntil
	lease.Job.LeaseUntil = &until
	return lease, nil
}

func (s *leaseRenewStubRepo) LeaseActive(_ context.Context, _ Lease) (bool, error) {
	return true, nil
}

func TestCancelRuntimeWhenLeaseEndsPropagatesRenewedLease(t *testing.T) {
	initialUntil := time.Now().UTC().Add(time.Second)
	renewedUntil := initialUntil.Add(5 * time.Minute)
	repo := &leaseRenewStubRepo{renewedUntil: renewedUntil}
	worker := &Worker{config: WorkerConfig{Repository: repo, LeaseTTL: 750 * time.Millisecond}}

	state := &runtimeLeaseState{
		lease: Lease{
			Turn: Turn{ID: "turn-1", Revision: 2},
			Job:  Job{RunID: "run-1", LeaseToken: "tok-1", LeaseUntil: &initialUntil},
		},
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		worker.cancelRuntimeWhenLeaseEnds(ctx, cancel, state, done)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for repo.renewCalls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	close(done)
	<-watcherDone

	if repo.renewCalls.Load() == 0 {
		t.Fatal("expected Renew to be called at least once")
	}
	got := state.snapshot()
	if got.Job.LeaseUntil == nil || !got.Job.LeaseUntil.Equal(renewedUntil) {
		t.Fatalf("LeaseUntil = %v, want %v", got.Job.LeaseUntil, renewedUntil)
	}
}
