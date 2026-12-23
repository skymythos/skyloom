package managed

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

func lookupShardRun(hub *LiveHub, ws, runID string) (*runChannel, bool) {
	k := runMapKey(ws, runID)
	shard := hub.shardFor(k)
	shard.mu.Lock()
	defer shard.mu.Unlock()
	rc, ok := shard.runs[k]
	return rc, ok
}

func sameShardRunID(hub *LiveHub, ws, targetRunID string) string {
	targetShard := hub.shardFor(runMapKey(ws, targetRunID))
	for i := range 1024 {
		cand := fmt.Sprintf("r-peer-%d", i)
		if cand != targetRunID && hub.shardFor(runMapKey(ws, cand)) == targetShard {
			return cand
		}
	}
	return ""
}

func TestLiveHubInternalRingCompactionAndTerminalTTLSweep(t *testing.T) {
	t.Parallel()

	now := time.Unix(1_700_000_000, 0)
	hub := NewLiveHub(3)
	hub.now = func() time.Time { return now }
	for i := range hub.shards {
		hub.shards[i].lastSweep = now
	}
	hub.terminalTTL = 15 * time.Millisecond
	hub.sweepInterval = 10 * time.Millisecond

	for i := uint64(1); i <= 7; i++ {
		hub.Publish(LiveEvent{
			WorkspaceID: "ws",
			RunID:       "r-compact",
			Seq:         i,
			Kind:        "acp.frame",
		})
	}
	rc, ok := lookupShardRun(hub, "ws", "r-compact")
	if !ok || rc == nil || len(rc.ring) != 3 || cap(rc.ring) > 4 || rc.ring[0].Seq != 5 || rc.ring[2].Seq != 7 {
		t.Fatalf("unexpected compacted ring: %+v", rc)
	}

	hub.Publish(LiveEvent{WorkspaceID: "ws", RunID: "r-compact", Kind: "run.terminal"})
	now = now.Add(25 * time.Millisecond)

	// Publishing to another run in the same shard sweeps expired idle terminal channels.
	peer := sameShardRunID(hub, "ws", "r-compact")
	if peer == "" {
		t.Fatal("failed to locate a same-shard run ID")
	}
	hub.Publish(LiveEvent{WorkspaceID: "ws", RunID: peer, Seq: 1, Kind: "acp.frame"})
	if _, exists := lookupShardRun(hub, "ws", "r-compact"); exists {
		t.Fatal("expected expired idle terminal run channel to be swept")
	}
}

func TestLiveHubSweepIntervalAndOrphanChannelReclamation(t *testing.T) {
	t.Parallel()

	now := time.Unix(1_700_000_000, 0)
	hub := NewLiveHub(4)
	hub.now = func() time.Time { return now }
	for i := range hub.shards {
		hub.shards[i].lastSweep = now
	}
	hub.orphanTTL = 20 * time.Millisecond
	hub.sweepInterval = 60 * time.Millisecond

	hub.Publish(LiveEvent{WorkspaceID: "ws", RunID: "r-orphan", Seq: 1, Kind: "acp.frame"})
	hub.Publish(LiveEvent{WorkspaceID: "ws", RunID: "r-sub", Seq: 1, Kind: "acp.frame"})

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, detach := hub.Subscribe(ctx, "ws", "r-sub", 0)
	defer detach()

	peerOrphan := sameShardRunID(hub, "ws", "r-orphan")
	peerSub := sameShardRunID(hub, "ws", "r-sub")

	// Before sweepInterval elapses, expired orphan channel stays until sweepInterval passes.
	now = now.Add(30 * time.Millisecond)
	hub.Publish(LiveEvent{WorkspaceID: "ws", RunID: peerOrphan, Seq: 1, Kind: "acp.frame"})
	if _, exists := lookupShardRun(hub, "ws", "r-orphan"); !exists {
		t.Fatal("expected sweep to wait until sweepInterval")
	}

	// After sweepInterval elapses, idle orphan channel is swept while subscribed channel stays.
	now = now.Add(40 * time.Millisecond)
	hub.Publish(LiveEvent{WorkspaceID: "ws", RunID: peerOrphan, Seq: 2, Kind: "acp.frame"})
	hub.Publish(LiveEvent{WorkspaceID: "ws", RunID: peerSub, Seq: 2, Kind: "acp.frame"})
	if _, exists := lookupShardRun(hub, "ws", "r-orphan"); exists {
		t.Fatal("expected expired orphan run channel to be swept")
	}
	if _, exists := lookupShardRun(hub, "ws", "r-sub"); !exists {
		t.Fatal("expected active subscribed run channel not to be swept as orphan")
	}
}

func TestLiveHubShardDistributionAndConcurrentRace(t *testing.T) {
	t.Parallel()

	hub := NewLiveHub(16)
	hub.terminalTTL = 5 * time.Millisecond
	hub.orphanTTL = 10 * time.Millisecond
	hub.sweepInterval = 5 * time.Millisecond

	usedShards := make(map[*hubShard]struct{})
	for i := range 200 {
		usedShards[hub.shardFor(runMapKey("ws", fmt.Sprintf("run-%d", i)))] = struct{}{}
	}
	if len(usedShards) < 16 {
		t.Fatalf("expected FNV-1a routing to spread across shards, got %d/32", len(usedShards))
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 100 {
				runID := fmt.Sprintf("run-%d", (worker*13+i)%32)
				ctx, cancel := context.WithCancel(t.Context())
				ch, detach := hub.Subscribe(ctx, "ws", runID, 0)
				hub.Publish(LiveEvent{WorkspaceID: "ws", RunID: runID, Seq: uint64(i + 1), Kind: "acp.frame"})
				select {
				case <-ch:
				default:
				}
				if i%10 == 0 {
					hub.Publish(LiveEvent{WorkspaceID: "ws", RunID: runID, Seq: uint64(i + 2), Kind: "run.terminal"})
				}
				if i%17 == 0 {
					hub.DropRun("ws", runID)
				}
				detach()
				cancel()
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkLiveHubPublish(b *testing.B) {
	hub := NewLiveHub(defaultRingCapacity)
	const preloadedRuns = 2000
	runIDs := make([]string, preloadedRuns)
	for i := range preloadedRuns {
		runIDs[i] = fmt.Sprintf("run-%04d", i)
		hub.Publish(LiveEvent{
			WorkspaceID: "ws-bench",
			RunID:       runIDs[i],
			Seq:         1,
			Kind:        "acp.frame",
		})
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			runID := runIDs[i%preloadedRuns]
			i++
			hub.Publish(LiveEvent{
				WorkspaceID: "ws-bench",
				RunID:       runID,
				Seq:         uint64(i),
				Kind:        "acp.frame",
			})
		}
	})
}
