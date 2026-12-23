package documentsync

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"
)

type SourceSyncer interface {
	SyncRoot(context.Context, string) (SyncRun, error)
}
type Backoff interface {
	Delay(time.Duration, int) time.Duration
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

type Scheduler struct {
	repository Repository
	syncer     SourceSyncer
	backoff    Backoff
	jitter     Jitter
	clock      Clock
	refresh    time.Duration
	mu         sync.Mutex
	running    bool
}

func NewScheduler(repository Repository, syncer SourceSyncer, options SchedulerOptions) (*Scheduler, error) {
	if repository == nil || syncer == nil {
		return nil, ErrInvalid
	}
	if options.Backoff == nil {
		options.Backoff = ExponentialBackoff{Maximum: 24 * time.Hour}
	}
	if options.Jitter == nil {
		options.Jitter = RandomJitter{Fraction: .1}
	}
	if options.Clock == nil {
		options.Clock = RealClock{}
	}
	if options.RefreshInterval == 0 {
		options.RefreshInterval = time.Minute
	}
	if options.RefreshInterval < 0 {
		return nil, fmt.Errorf("%w: negative refresh interval", ErrInvalid)
	}
	return &Scheduler{repository: repository, syncer: syncer, backoff: options.Backoff, jitter: options.Jitter, clock: options.Clock, refresh: options.RefreshInterval}, nil
}

func (s *Scheduler) Run(ctx context.Context) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return ErrLeaseHeld
	}
	s.running = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.running = false; s.mu.Unlock() }()
	next, failures := map[string]time.Time{}, map[string]int{}
	for {
		if ctx.Err() != nil {
			return nil
		}
		now := s.clock.Now().UTC()
		roots, err := s.repository.ListRoots(ctx)
		if err != nil {
			if waitErr := s.clock.Wait(ctx, s.refresh); waitErr != nil && ctx.Err() == nil {
				return waitErr
			}
			continue
		}
		active := map[string]SourceRoot{}
		for _, root := range roots {
			if root.Paused || inactiveTask(root.Task) || unscheduledTask(root.Task) || root.Validate() != nil {
				delete(next, root.ID)
				delete(failures, root.ID)
				continue
			}
			active[root.ID] = root
			if _, ok := next[root.ID]; !ok {
				next[root.ID] = now
			}
		}
		for id := range next {
			if _, ok := active[id]; !ok {
				delete(next, id)
				delete(failures, id)
			}
		}
		ids := make([]string, 0, len(active))
		for id := range active {
			ids = append(ids, id)
		}
		sortStrings(ids)
		for _, id := range ids {
			root := active[id]
			if next[id].After(now) {
				continue
			}
			run, syncErr := s.syncer.SyncRoot(ctx, id)
			if syncErr != nil && !errors.Is(syncErr, ErrLeaseHeld) && !errors.Is(syncErr, ErrStopped) || run.HasFailures() {
				failures[id]++
			} else {
				failures[id] = 0
			}
			delay := s.jitter.Apply(s.backoff.Delay(root.PollInterval, failures[id]))
			if delay < 0 {
				delay = 0
			}
			next[id] = s.clock.Now().UTC().Add(delay)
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

type FixedBackoff struct{}

func (FixedBackoff) Delay(base time.Duration, _ int) time.Duration { return base }

type ExponentialBackoff struct{ Maximum time.Duration }

func (b ExponentialBackoff) Delay(base time.Duration, failures int) time.Duration {
	if failures <= 0 {
		return base
	}
	maximum := b.Maximum
	if maximum <= 0 {
		maximum = 24 * time.Hour
	}
	result := base
	for n := 0; n < failures; n++ {
		if result >= maximum/2 {
			return maximum
		}
		result *= 2
	}
	if result > maximum {
		return maximum
	}
	return result
}

type NoJitter struct{}

func (NoJitter) Apply(value time.Duration) time.Duration { return value }

type RandomJitter struct{ Fraction float64 }

func (j RandomJitter) Apply(value time.Duration) time.Duration {
	if value <= 0 || j.Fraction <= 0 {
		return value
	}
	fraction := j.Fraction
	if fraction > 1 {
		fraction = 1
	}
	var bytes [8]byte
	if _, err := cryptorand.Read(bytes[:]); err != nil {
		return value
	}
	unit := float64(binary.LittleEndian.Uint64(bytes[:])) / float64(^uint64(0))
	return time.Duration(float64(value) * (1 - fraction + 2*fraction*unit))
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
func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

func unscheduledTask(task *TaskConfig) bool {
	return task != nil && (task.SourceType == "api" || task.Frequency == "manual")
}
