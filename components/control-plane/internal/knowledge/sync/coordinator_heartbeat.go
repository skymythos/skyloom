package documentsync

import (
	"context"
	"sync"
	"time"
)

type leaseHeartbeat struct {
	coordinator *Coordinator
	root        SourceRoot
	ctx         context.Context
	cancel      context.CancelCauseFunc
	stopLoop    context.CancelFunc
	done        chan struct{}
	once        sync.Once
	mu          sync.Mutex
	lease       Lease
}

func (c *Coordinator) startHeartbeat(running context.Context, cancel context.CancelCauseFunc, root SourceRoot, lease Lease) *leaseHeartbeat {
	live, stop := context.WithCancel(running)
	guard := &leaseHeartbeat{coordinator: c, root: cloneRoot(root), ctx: running, cancel: cancel, stopLoop: stop, done: make(chan struct{}), lease: lease}
	go guard.run(live)
	return guard
}

func (g *leaseHeartbeat) run(ctx context.Context) {
	defer close(g.done)
	ticker := time.NewTicker(g.coordinator.heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check, cancel := context.WithTimeout(ctx, writeCleanupTimeout)
			_, err := g.coordinator.currentRoot(check, g.root)
			if err == nil {
				err = g.renew(check)
			}
			cancel()
			if err == nil {
				continue
			}
			if ctx.Err() == nil {
				g.cancel(err)
			}
			return
		}
	}
}

func (g *leaseHeartbeat) snapshot() Lease {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lease
}

func (g *leaseHeartbeat) renew(ctx context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	next, err := g.coordinator.repository.RenewLease(ctx, g.lease, g.coordinator.now().UTC(), g.coordinator.leaseDuration)
	if err == nil {
		g.lease = next
	}
	return err
}

func (g *leaseHeartbeat) stop() {
	g.once.Do(func() { g.stopLoop(); <-g.done })
}
