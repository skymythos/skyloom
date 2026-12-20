package documentsync_test

import (
	"context"
	"sync"
	"testing"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
)

func TestSchedulerSynchronizesEveryDueRoot(t *testing.T) {
	t.Parallel()
	repository := knowledgesynctest.NewMemoryRepository()
	saveTestRoot(t, repository, "root-a", "a")
	saveTestRoot(t, repository, "root-b", "b")
	ctx, cancel := context.WithCancel(t.Context())
	syncer := &schedulerSyncer{cancelAfter: 2, cancel: cancel}
	clock := &schedulerClock{now: time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)}
	scheduler, err := documentsync.NewScheduler(repository, syncer, documentsync.SchedulerOptions{Clock: clock, Backoff: documentsync.FixedBackoff{}, Jitter: documentsync.NoJitter{}, RefreshInterval: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if err := scheduler.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if got := syncer.Roots(); len(got) != 2 || got[0] != "root-a" || got[1] != "root-b" {
		t.Fatalf("synchronized roots = %#v", got)
	}
}

type schedulerSyncer struct {
	mu          sync.Mutex
	roots       []string
	cancelAfter int
	cancel      context.CancelFunc
}

func (s *schedulerSyncer) SyncRoot(_ context.Context, rootID string) (documentsync.SyncRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.roots = append(s.roots, rootID)
	if len(s.roots) == s.cancelAfter {
		s.cancel()
	}
	return documentsync.SyncRun{Status: documentsync.RunSucceeded}, nil
}

func (s *schedulerSyncer) Roots() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.roots...)
}

type schedulerClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *schedulerClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *schedulerClock) Wait(ctx context.Context, delay time.Duration) error {
	c.mu.Lock()
	c.now = c.now.Add(delay)
	c.mu.Unlock()
	return ctx.Err()
}
