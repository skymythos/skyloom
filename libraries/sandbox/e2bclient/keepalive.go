package e2bclient

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// KeepAliveRenewer periodically extends a sandbox timeout via POST /sandboxes/{id}/timeout.
// Standard E2B timeouts do not extend automatically on sandbox process activity, so lease-holding
// workers must run a KeepAliveRenewer while executing and Stop it before Pause or release.
type KeepAliveRenewer struct {
	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
}

// StartKeepAlive launches a bounded background goroutine calling SetTimeout every interval with ttl.
func (c *Client) StartKeepAlive(
	ctx context.Context,
	sandboxID string,
	interval, ttl time.Duration,
	onError func(error),
) (*KeepAliveRenewer, error) {
	id := strings.TrimSpace(sandboxID)
	if id == "" {
		return nil, fmt.Errorf("%w: sandboxID is required", ErrInvalidArgument)
	}
	if interval <= 0 || ttl <= interval {
		return nil, fmt.Errorf("%w: interval must be positive and smaller than ttl", ErrInvalidArgument)
	}
	renewer := &KeepAliveRenewer{
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	go renewer.loop(ctx, c, id, interval, ttl, onError)
	return renewer, nil
}

// Stop halts background renewals and waits until no renewal call remains in flight.
func (r *KeepAliveRenewer) Stop() {
	if r == nil {
		return
	}
	r.stopOnce.Do(func() {
		close(r.stopCh)
	})
	<-r.doneCh
}

func (r *KeepAliveRenewer) loop(
	ctx context.Context,
	client *Client,
	sandboxID string,
	interval, ttl time.Duration,
	onError func(error),
) {
	defer close(r.doneCh)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.stopCh:
			return
		case <-ticker.C:
			if err := client.SetTimeout(ctx, sandboxID, ttl); err != nil && onError != nil && ctx.Err() == nil {
				onError(err)
			}
		}
	}
}
