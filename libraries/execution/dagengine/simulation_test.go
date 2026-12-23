package dagengine_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
)

func TestDAGSimulationPreservesTopologyConcurrencyAndDrain(t *testing.T) {
	t.Parallel()

	for seed := uint64(1); seed <= 120; seed++ {
		rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
		nodeCount := 4 + rng.IntN(10)
		nodes := make([]dagengine.Node, nodeCount)
		for i := range nodes {
			nodes[i].ID = fmt.Sprintf("n%d", i)
			for j := range i {
				if rng.IntN(3) == 0 {
					nodes[i].DependsOn = append(nodes[i].DependsOn, nodes[j].ID)
				}
			}
		}

		parallelism := 1 + rng.IntN(6)
		batchBarrier := rng.IntN(2) == 0
		cancelAtStep := -1
		if rng.IntN(5) == 0 {
			cancelAtStep = 1 + rng.IntN(nodeCount)
		}

		shouldFail := make(map[string]bool, nodeCount)
		for _, n := range nodes {
			if rng.IntN(6) == 0 {
				shouldFail[n.ID] = true
			}
		}

		type simRes struct {
			id   string
			fail bool
		}
		var (
			mu        sync.Mutex
			states    = make(map[string]dagengine.State, nodeCount)
			started   = make(map[string]int, nodeCount)
			inFlight  atomic.Int32
			maxActive atomic.Int32
			stepCount int
		)
		for _, n := range nodes {
			states[n.ID] = dagengine.Pending
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		hooks := dagengine.Hooks[simRes]{
			State: func(id string) dagengine.State {
				mu.Lock()
				defer mu.Unlock()
				return states[id]
			},
			Start: func(ids []string) error {
				mu.Lock()
				defer mu.Unlock()
				for _, id := range ids {
					started[id]++
					if started[id] != 1 {
						t.Fatalf("seed=%d node=%s started %d times", seed, id, started[id])
					}
					for _, dep := range findDeps(nodes, id) {
						if states[dep] != dagengine.Succeeded {
							t.Fatalf("seed=%d node=%s started before dep %s succeeded (state=%v)", seed, id, dep, states[dep])
						}
					}
					states[id] = dagengine.Running
					stepCount++
					if cancelAtStep > 0 && stepCount == cancelAtStep {
						cancel()
					}
				}
				return nil
			},
			Prepare: func(id string) (func(context.Context) simRes, error) {
				fail := shouldFail[id]
				return func(context.Context) simRes {
					cur := inFlight.Add(1)
					for {
						prev := maxActive.Load()
						if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
							break
						}
					}
					defer inFlight.Add(-1)
					return simRes{id: id, fail: fail}
				}, nil
			},
			Complete: func(results []simRes) error {
				mu.Lock()
				defer mu.Unlock()
				for _, r := range results {
					if r.fail {
						states[r.id] = dagengine.Failed
					} else {
						states[r.id] = dagengine.Succeeded
					}
				}
				return nil
			},
			Skip: func(id string, st dagengine.State) {
				mu.Lock()
				defer mu.Unlock()
				states[id] = st
			},
		}

		err := dagengine.Run(ctx, nodes, dagengine.Policy{
			Parallelism:  parallelism,
			BatchBarrier: batchBarrier,
		}, hooks)

		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("seed=%d unexpected error: %v", seed, err)
		}
		if got := inFlight.Load(); got != 0 {
			t.Fatalf("seed=%d leaked %d in-flight workers on return", seed, got)
		}
		if int(maxActive.Load()) > parallelism {
			t.Fatalf("seed=%d maxActive=%d exceeded parallelism=%d", seed, maxActive.Load(), parallelism)
		}
		mu.Lock()
		for _, n := range nodes {
			st := states[n.ID]
			if st == dagengine.Pending || st == dagengine.Running {
				t.Fatalf("seed=%d node=%s ended in non-terminal state %v", seed, n.ID, st)
			}
		}
		mu.Unlock()
	}
}

func findDeps(nodes []dagengine.Node, id string) []string {
	for _, n := range nodes {
		if n.ID == id {
			return n.DependsOn
		}
	}
	return nil
}
