package managed

import (
	"context"
	"sync"
	"time"
)

const (
	defaultRingCapacity   = 256
	defaultTerminalRunTTL = 2 * time.Minute
	defaultOrphanRunTTL   = 15 * time.Minute
	defaultSweepInterval  = 30 * time.Second
	liveHubShardCount     = 32
)

type subscriber struct {
	ch     chan LiveEvent
	closed bool
}

type runChannel struct {
	ring        []LiveEvent
	subscribers map[*subscriber]struct{}
	terminalAt  time.Time
	lastEventAt time.Time
}

type hubShard struct {
	mu        sync.Mutex
	runs      map[string]*runChannel
	lastSweep time.Time
}

// LiveHub provides low-latency in-memory event fanout and bounded recent-event replay per run.
type LiveHub struct {
	capacity      int
	terminalTTL   time.Duration
	orphanTTL     time.Duration
	sweepInterval time.Duration
	now           func() time.Time
	shards        [liveHubShardCount]hubShard
}

// NewLiveHub creates a LiveHub retaining up to ringCapacity recent events per run.
func NewLiveHub(ringCapacity int) *LiveHub {
	now := time.Now()
	hub := &LiveHub{
		capacity:      ringCapacity,
		terminalTTL:   defaultTerminalRunTTL,
		orphanTTL:     defaultOrphanRunTTL,
		sweepInterval: defaultSweepInterval,
		now:           time.Now,
	}
	for i := range hub.shards {
		hub.shards[i].runs = make(map[string]*runChannel)
		hub.shards[i].lastSweep = now
	}
	return hub
}

func (h *LiveHub) shardFor(key string) *hubShard {
	const (
		fnvOffset32 = 2166136261
		fnvPrime32  = 16777619
	)
	var hash uint32 = fnvOffset32
	for i := 0; i < len(key); i++ {
		hash ^= uint32(key[i])
		hash *= fnvPrime32
	}
	return &h.shards[hash&(liveHubShardCount-1)]
}

func (h *LiveHub) currentTime() time.Time {
	if h != nil && h.now != nil {
		return h.now()
	}
	return time.Now()
}

// Publish appends ev to the run ring and notifies active subscribers without blocking writers.
func (h *LiveHub) Publish(ev LiveEvent) {
	if h == nil {
		return
	}
	now := h.currentTime()
	k := runMapKey(ev.WorkspaceID, ev.RunID)
	shard := h.shardFor(k)
	shard.mu.Lock()
	defer shard.mu.Unlock()

	h.maybeSweepShardLocked(shard, now)
	rc := shard.runs[k]
	if rc == nil {
		rc = &runChannel{subscribers: make(map[*subscriber]struct{})}
		shard.runs[k] = rc
	}
	rc.lastEventAt = now
	h.appendToRingLocked(rc, ev)
	if ev.Kind == "run.terminal" {
		rc.terminalAt = now
	}
	notifySubscribersLocked(rc, ev)
}

func notifySubscribersLocked(rc *runChannel, ev LiveEvent) {
	for sub := range rc.subscribers {
		if sub.closed {
			continue
		}
		select {
		case sub.ch <- ev:
		default:
		}
	}
}

func (h *LiveHub) appendToRingLocked(rc *runChannel, ev LiveEvent) {
	if len(rc.ring) >= h.capacity {
		drop := len(rc.ring) - h.capacity + 1
		copy(rc.ring, rc.ring[drop:])
		clear(rc.ring[len(rc.ring)-drop:])
		rc.ring = rc.ring[:len(rc.ring)-drop]
	}
	rc.ring = append(rc.ring, ev)
}

func (h *LiveHub) maybeSweepShardLocked(shard *hubShard, now time.Time) {
	if h.sweepInterval > 0 && !shard.lastSweep.IsZero() && now.Sub(shard.lastSweep) < h.sweepInterval {
		return
	}
	shard.lastSweep = now
	for k, rc := range shard.runs {
		if h.isChannelExpiredLocked(rc, now) {
			delete(shard.runs, k)
		}
	}
}

func (h *LiveHub) isChannelExpiredLocked(rc *runChannel, now time.Time) bool {
	if len(rc.subscribers) > 0 {
		return false
	}
	if !rc.terminalAt.IsZero() {
		return h.terminalTTL > 0 && now.Sub(rc.terminalAt) >= h.terminalTTL
	}
	return h.orphanTTL > 0 && !rc.lastEventAt.IsZero() && now.Sub(rc.lastEventAt) >= h.orphanTTL
}

// Subscribe replays recent buffered events after afterSeq and streams subsequent live events.
func (h *LiveHub) Subscribe(ctx context.Context, workspaceID, runID string, afterSeq uint64) (<-chan LiveEvent, func()) {
	k := runMapKey(workspaceID, runID)
	sub := &subscriber{ch: make(chan LiveEvent, h.capacity)}
	shard := h.shardFor(k)

	shard.mu.Lock()
	rc := shard.runs[k]
	if rc == nil {
		rc = &runChannel{
			subscribers: make(map[*subscriber]struct{}),
			lastEventAt: h.currentTime(),
		}
		shard.runs[k] = rc
	}
	for _, ev := range rc.ring {
		if ev.Seq > afterSeq || ev.Kind == "run.terminal" {
			sub.ch <- ev
		}
	}
	rc.subscribers[sub] = struct{}{}
	shard.mu.Unlock()

	var closeOnce sync.Once
	detach := func() {
		closeOnce.Do(func() {
			h.removeSubscriber(k, sub)
		})
	}
	stopWatch := context.AfterFunc(ctx, detach)
	cancel := func() {
		stopWatch()
		detach()
	}
	return sub.ch, cancel
}

func (h *LiveHub) removeSubscriber(k string, sub *subscriber) {
	shard := h.shardFor(k)
	now := h.currentTime()
	shard.mu.Lock()
	defer shard.mu.Unlock()
	if cur := shard.runs[k]; cur != nil {
		delete(cur.subscribers, sub)
		if h.isChannelExpiredLocked(cur, now) {
			delete(shard.runs, k)
		}
	}
	if !sub.closed {
		sub.closed = true
		close(sub.ch)
	}
}

// DropRun discards buffered live state after a run finishes and persists to S3.
func (h *LiveHub) DropRun(workspaceID, runID string) {
	if h == nil {
		return
	}
	k := runMapKey(workspaceID, runID)
	shard := h.shardFor(k)
	shard.mu.Lock()
	defer shard.mu.Unlock()
	rc := shard.runs[k]
	if rc == nil {
		return
	}
	for sub := range rc.subscribers {
		if !sub.closed {
			sub.closed = true
			close(sub.ch)
		}
	}
	delete(shard.runs, k)
}
