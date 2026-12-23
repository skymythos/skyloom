package skillsync_test

import (
	"context"
	"sync"
	"testing"
	"time"

	skillsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/sync"
)

func TestSchedulerUsesInjectedBackoffAndJitterAndStopsWithContext(t *testing.T) {
	t.Parallel()
	repository, source := testRepository(t)
	ctx, cancel := context.WithCancel(context.Background())
	syncer := &schedulerSyncer{cancel: cancel, run: skillsync.SyncRun{Items: []skillsync.SyncItem{{Status: skillsync.ItemFailed}}}}
	backoff := &recordingBackoff{returned: 37 * time.Minute}
	jitter := &recordingJitter{returned: 41 * time.Minute}
	clock := &schedulerClock{now: time.Date(2026, 8, 11, 0, 0, 0, 0, time.UTC)}
	scheduler, err := skillsync.NewScheduler(repository, syncer, skillsync.SchedulerOptions{Backoff: backoff, Jitter: jitter, Clock: clock, RefreshInterval: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if err := scheduler.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if syncer.calls != 1 || syncer.sourceID != source.ID {
		t.Fatalf("sync calls = %d, source = %q", syncer.calls, syncer.sourceID)
	}
	if backoff.base != source.PollInterval || backoff.failures != 1 {
		t.Fatalf("backoff inputs = %s, %d", backoff.base, backoff.failures)
	}
	if jitter.input != backoff.returned {
		t.Fatalf("jitter input = %s, want %s", jitter.input, backoff.returned)
	}
	if len(clock.waits) != 1 {
		t.Fatalf("clock waits = %#v", clock.waits)
	}
}

func TestExponentialBackoffCapsAndResets(t *testing.T) {
	t.Parallel()
	backoff := skillsync.ExponentialBackoff{Maximum: time.Hour}
	if got := backoff.Delay(10*time.Minute, 0); got != 10*time.Minute {
		t.Fatalf("reset delay = %s", got)
	}
	if got := backoff.Delay(10*time.Minute, 1); got != 20*time.Minute {
		t.Fatalf("first failure delay = %s", got)
	}
	if got := backoff.Delay(10*time.Minute, 10); got != time.Hour {
		t.Fatalf("capped delay = %s", got)
	}
}

type schedulerSyncer struct {
	cancel   context.CancelFunc
	run      skillsync.SyncRun
	calls    int
	sourceID string
}

func (s *schedulerSyncer) SyncSource(_ context.Context, sourceID string) (skillsync.SyncRun, error) {
	s.calls++
	s.sourceID = sourceID
	s.cancel()
	return s.run, nil
}

type recordingBackoff struct {
	base     time.Duration
	failures int
	returned time.Duration
}

func (b *recordingBackoff) Delay(base time.Duration, failures int) time.Duration {
	b.base, b.failures = base, failures
	return b.returned
}

type recordingJitter struct {
	input    time.Duration
	returned time.Duration
}

func (j *recordingJitter) Apply(input time.Duration) time.Duration {
	j.input = input
	return j.returned
}

type schedulerClock struct {
	mu    sync.Mutex
	now   time.Time
	waits []time.Duration
}

func (c *schedulerClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *schedulerClock) Wait(ctx context.Context, delay time.Duration) error {
	c.mu.Lock()
	c.waits = append(c.waits, delay)
	c.now = c.now.Add(delay)
	c.mu.Unlock()
	return ctx.Err()
}
