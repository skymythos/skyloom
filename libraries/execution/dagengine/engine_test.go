package dagengine_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
)

func TestCompletionAdmissionHonorsBatchBarrier(t *testing.T) {
	t.Parallel()
	for _, barrier := range []bool{false, true} {
		name := "continuous"
		if barrier {
			name = "batch"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				slow := make(chan struct{})
				child := make(chan struct{}, 1)
				done := make(chan error, 1)
				states := map[string]dagengine.State{}
				nodes := []dagengine.Node{{ID: "fast"}, {ID: "slow"}, {ID: "child", DependsOn: []string{"fast"}}}
				go func() {
					done <- dagengine.Run(context.Background(), nodes, dagengine.Policy{Parallelism: 2, BatchBarrier: barrier}, dagengine.Hooks[string]{
						State: func(id string) dagengine.State { return states[id] },
						Prepare: func(id string) (func(context.Context) string, error) {
							states[id] = dagengine.Running
							return func(context.Context) string {
								if id == "slow" {
									<-slow
								}
								if id == "child" {
									child <- struct{}{}
								}
								return id
							}, nil
						},
						Complete: func(ids []string) error {
							for _, id := range ids {
								states[id] = dagengine.Succeeded
							}
							return nil
						},
					})
				}()
				synctest.Wait()
				if got := len(child); (got == 0) != barrier {
					t.Errorf("child starts=%d, barrier=%v", got, barrier)
				}
				close(slow)
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if len(child) != 1 {
					t.Fatal("dependent did not run")
				}
			})
		})
	}
}

func TestCapacityAndCancellationDrainWorkers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		started := make(chan string, 4)
		exited := make(chan string, 4)
		done := make(chan error, 1)
		states := map[string]dagengine.State{}
		go func() {
			done <- dagengine.Run(ctx, []dagengine.Node{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}}, dagengine.Policy{Parallelism: 2}, dagengine.Hooks[string]{
				State: func(id string) dagengine.State { return states[id] },
				Prepare: func(id string) (func(context.Context) string, error) {
					states[id] = dagengine.Running
					return func(ctx context.Context) string { started <- id; <-ctx.Done(); exited <- id; return id }, nil
				},
				Complete: func(ids []string) error {
					for _, id := range ids {
						states[id] = dagengine.Canceled
					}
					return nil
				},
				Skip: func(id string, state dagengine.State) { states[id] = state },
			})
		}()
		synctest.Wait()
		if len(started) != 2 {
			t.Errorf("started %d nodes at capacity 2", len(started))
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel result: %v", err)
		}
		if len(exited) != 2 || len(started) != 2 {
			t.Fatal("workers not drained or pending work started after cancellation")
		}
		for id, state := range states {
			if state != dagengine.Canceled {
				t.Fatalf("%s state=%v", id, state)
			}
		}
	})
}

func TestFailureBlocksDependentsAndRejectsInvalidPolicy(t *testing.T) {
	t.Parallel()
	if err := dagengine.Run(t.Context(), nil, dagengine.Policy{Parallelism: 0}, dagengine.Hooks[string]{}); err == nil {
		t.Fatal("expected error for non-positive parallelism")
	}

	states := map[string]dagengine.State{}
	nodes := []dagengine.Node{{ID: "a"}, {ID: "b", DependsOn: []string{"a"}}, {ID: "c", DependsOn: []string{"b"}}, {ID: "independent"}}
	err := dagengine.Run(t.Context(), nodes, dagengine.Policy{Parallelism: 2}, dagengine.Hooks[string]{
		State: func(id string) dagengine.State { return states[id] },
		Prepare: func(id string) (func(context.Context) string, error) {
			states[id] = dagengine.Running
			if id == "b" || id == "c" {
				t.Errorf("blocked node %s executed", id)
			}
			return func(context.Context) string { return id }, nil
		},
		Complete: func(ids []string) error {
			for _, id := range ids {
				states[id] = dagengine.Succeeded
				if id == "a" {
					states[id] = dagengine.Failed
				}
			}
			return nil
		},
		Skip: func(id string, state dagengine.State) { states[id] = state },
	})
	if err != nil || states["b"] != dagengine.Blocked || states["c"] != dagengine.Blocked || states["independent"] != dagengine.Succeeded {
		t.Fatalf("states=%v err=%v", states, err)
	}

	if err := dagengine.Run(t.Context(), []dagengine.Node{{ID: "a"}, {ID: "b", DependsOn: []string{"a"}}}, dagengine.Policy{Parallelism: 1}, dagengine.Hooks[string]{
		State: func(id string) dagengine.State {
			if id == "a" {
				return dagengine.Failed
			}
			return dagengine.Pending
		},
	}); err == nil {
		t.Fatal("expected error when Skip is nil and parent failed")
	}
}

func TestStartFailureSynchronousFailureAndUnprogressedFlow(t *testing.T) {
	t.Parallel()
	startErr := errors.New("start failed")
	if err := dagengine.Run(t.Context(), []dagengine.Node{{ID: "a"}}, dagengine.Policy{Parallelism: 1}, dagengine.Hooks[string]{
		State: func(string) dagengine.State { return dagengine.Pending },
		Start: func([]string) error { return startErr },
	}); !errors.Is(err, startErr) {
		t.Fatalf("expected startErr, got %v", err)
	}

	if err := dagengine.Run(t.Context(), []dagengine.Node{{ID: "cycle-a", DependsOn: []string{"cycle-b"}}, {ID: "cycle-b", DependsOn: []string{"cycle-a"}}}, dagengine.Policy{Parallelism: 1}, dagengine.Hooks[string]{
		State: func(string) dagengine.State { return dagengine.Pending },
	}); err == nil {
		t.Fatal("expected progress error on cyclic graph")
	}
}

func BenchmarkDAGRunFanout(b *testing.B) {
	nodes := []dagengine.Node{
		{ID: "root"},
		{ID: "a", DependsOn: []string{"root"}},
		{ID: "b", DependsOn: []string{"root"}},
		{ID: "c", DependsOn: []string{"root"}},
		{ID: "join", DependsOn: []string{"a", "b", "c"}},
	}
	b.ReportAllocs()
	for b.Loop() {
		states := map[string]dagengine.State{
			"root": dagengine.Pending,
			"a":    dagengine.Pending,
			"b":    dagengine.Pending,
			"c":    dagengine.Pending,
			"join": dagengine.Pending,
		}
		err := dagengine.Run(b.Context(), nodes, dagengine.Policy{Parallelism: 3}, dagengine.Hooks[string]{
			State:   func(id string) dagengine.State { return states[id] },
			Prepare: func(string) (func(context.Context) string, error) { return nil, nil },
			Start: func(ids []string) error {
				for _, id := range ids {
					states[id] = dagengine.Succeeded
				}
				return nil
			},
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}
