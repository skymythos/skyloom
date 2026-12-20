package skillsync

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/binary"
	"fmt"
	"sync"
	"time"
)

type SourceSyncer interface {
	SyncSource(context.Context, string) (SyncRun, error)
}

type Backoff interface {
	Delay(base time.Duration, consecutiveFailures int) time.Duration
}

type Jitter interface {
	Apply(time.Duration) time.Duration
}

type Clock interface {
	Now() time.Time
	Wait(context.Context, time.Duration) error
}

type SchedulerOptions struct {
	Backoff         Backoff
	Jitter          Jitter
	Clock           Clock
	RefreshInterval time.Duration
}

// Scheduler owns periodic source synchronization. Run blocks until ctx is
// cancelled; cancellation is a normal stop and returns nil.
type Scheduler struct {
	repository Repository
	syncer     SourceSyncer
	backoff    Backoff
	jitter     Jitter
	clock      Clock
	refresh    time.Duration

	mu      sync.Mutex
	running bool
}

func NewScheduler(repository Repository, syncer SourceSyncer, options SchedulerOptions) (*Scheduler, error) {
	if repository == nil || syncer == nil {
		return nil, ErrInvalid
	}
	if options.Backoff == nil {
		options.Backoff = ExponentialBackoff{Maximum: MaximumPollInterval}
	}
	if options.Jitter == nil {
		options.Jitter = RandomJitter{Fraction: 0.1}
	}
	if options.Clock == nil {
		options.Clock = RealClock{}
	}
	if options.RefreshInterval == 0 {
		options.RefreshInterval = time.Minute
	}
	if options.RefreshInterval < 0 {
		return nil, fmt.Errorf("%w: negative scheduler refresh interval", ErrInvalid)
	}
	return &Scheduler{repository: repository, syncer: syncer, backoff: options.Backoff, jitter: options.Jitter, clock: options.Clock, refresh: options.RefreshInterval}, nil
}

func (s *Scheduler) Run(ctx context.Context) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return ErrSyncInProgress
	}
	s.running = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	next := map[string]time.Time{}
	failures := map[string]int{}
	for {
		if ctx.Err() != nil {
			return nil
		}
		now := s.clock.Now().UTC()
		sources, err := s.repository.ListSources(ctx)
		if err != nil {
			if waitErr := s.clock.Wait(ctx, s.refresh); waitErr != nil {
				if ctx.Err() != nil {
					return nil
				}
				return waitErr
			}
			continue
		}

		active := make(map[string]Source, len(sources))
		for _, source := range sources {
			if source.Paused {
				delete(next, source.ID)
				delete(failures, source.ID)
				continue
			}
			if err := source.Validate(); err != nil {
				continue
			}
			active[source.ID] = source
			if _, known := next[source.ID]; !known {
				next[source.ID] = now
			}
		}
		for sourceID := range next {
			if _, exists := active[sourceID]; !exists {
				delete(next, sourceID)
				delete(failures, sourceID)
			}
		}

		for sourceID, source := range active {
			if next[sourceID].After(now) {
				continue
			}
			run, syncErr := s.syncer.SyncSource(ctx, sourceID)
			failed := syncErr != nil || run.HasFailures()
			if failed {
				failures[sourceID]++
			} else {
				failures[sourceID] = 0
			}
			delay := s.backoff.Delay(source.PollInterval, failures[sourceID])
			delay = s.jitter.Apply(delay)
			if delay < 0 {
				delay = 0
			}
			next[sourceID] = s.clock.Now().UTC().Add(delay)
		}

		wait := s.refresh
		now = s.clock.Now().UTC()
		for _, due := range next {
			until := due.Sub(now)
			if until < 0 {
				until = 0
			}
			if until < wait {
				wait = until
			}
		}
		if err := s.clock.Wait(ctx, wait); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
}

type ExponentialBackoff struct {
	Maximum time.Duration
}

func (b ExponentialBackoff) Delay(base time.Duration, consecutiveFailures int) time.Duration {
	if consecutiveFailures <= 0 {
		return base
	}
	maximum := b.Maximum
	if maximum <= 0 {
		maximum = MaximumPollInterval
	}
	delay := base
	for count := 0; count < consecutiveFailures; count++ {
		if delay >= maximum/2 {
			return maximum
		}
		delay *= 2
	}
	if delay > maximum {
		return maximum
	}
	return delay
}

type RandomJitter struct {
	Fraction float64
}

func (j RandomJitter) Apply(value time.Duration) time.Duration {
	if value <= 0 || j.Fraction <= 0 {
		return value
	}
	fraction := j.Fraction
	if fraction > 1 {
		fraction = 1
	}
	var random [8]byte
	if _, err := cryptorand.Read(random[:]); err != nil {
		return value
	}
	unit := float64(binary.LittleEndian.Uint64(random[:])) / float64(^uint64(0))
	factor := 1 - fraction + 2*fraction*unit
	return time.Duration(float64(value) * factor)
}

type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }

func (RealClock) Wait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

var _ Backoff = ExponentialBackoff{}
var _ Jitter = RandomJitter{}
var _ Clock = RealClock{}
var _ SourceSyncer = (*Coordinator)(nil)
