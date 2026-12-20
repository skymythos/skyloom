package engine_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/engine"
)

// 快分支完成时慢分支仍被 gate 阻塞，验证同一循环由显式策略决定是否补位。
func TestCompletionAdmissionHonorsBatchBarrier(t *testing.T) {
	for _, barrier := range []bool{false, true} {
		name := "continuous"
		if barrier {
			name = "batch"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				slow := make(chan struct{})
				child := make(chan struct{}, 1)
				done := make(chan error, 1)
				states := map[string]engine.State{}
				nodes := []engine.Node{{ID: "fast"}, {ID: "slow"}, {ID: "child", DependsOn: []string{"fast"}}}
				go func() {
					done <- engine.Run(context.Background(), nodes, engine.Policy{Parallelism: 2, BatchBarrier: barrier}, engine.Hooks[string]{
						State: func(id string) engine.State { return states[id] },
						Prepare: func(id string) (func(context.Context) string, error) {
							states[id] = engine.Running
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
								states[id] = engine.Succeeded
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
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		started := make(chan string, 4)
		exited := make(chan string, 4)
		done := make(chan error, 1)
		states := map[string]engine.State{}
		go func() {
			done <- engine.Run(ctx, []engine.Node{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}}, engine.Policy{Parallelism: 2}, engine.Hooks[string]{
				State: func(id string) engine.State { return states[id] },
				Prepare: func(id string) (func(context.Context) string, error) {
					states[id] = engine.Running
					return func(ctx context.Context) string { started <- id; <-ctx.Done(); exited <- id; return id }, nil
				},
				Complete: func(ids []string) error {
					for _, id := range ids {
						states[id] = engine.Canceled
					}
					return nil
				},
				Skip: func(id string, state engine.State) { states[id] = state },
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
			if state != engine.Canceled {
				t.Fatalf("%s state=%v", id, state)
			}
		}
	})
}

func TestFailureBlocksTransitiveDependentsAndKeepsIndependentWork(t *testing.T) {
	states := map[string]engine.State{}
	nodes := []engine.Node{{ID: "a"}, {ID: "b", DependsOn: []string{"a"}}, {ID: "c", DependsOn: []string{"b"}}, {ID: "independent"}}
	err := engine.Run(t.Context(), nodes, engine.Policy{Parallelism: 2}, engine.Hooks[string]{
		State: func(id string) engine.State { return states[id] },
		Prepare: func(id string) (func(context.Context) string, error) {
			states[id] = engine.Running
			if id == "b" || id == "c" {
				t.Errorf("blocked node %s executed", id)
			}
			return func(context.Context) string { return id }, nil
		},
		Complete: func(ids []string) error {
			for _, id := range ids {
				states[id] = engine.Succeeded
				if id == "a" {
					states[id] = engine.Failed
				}
			}
			return nil
		},
		Skip: func(id string, state engine.State) { states[id] = state },
	})
	if err != nil || states["b"] != engine.Blocked || states["c"] != engine.Blocked || states["independent"] != engine.Succeeded {
		t.Fatalf("states=%v err=%v", states, err)
	}
}

// 准入持久化失败后必须取消已开始的 worker，并等待退出后才能返回错误。
func TestPrepareFailureCancelsAndDrainsPriorWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failure := errors.New("checkpoint unavailable")
		exited := make(chan struct{})
		states := map[string]engine.State{}
		err := engine.Run(context.Background(), []engine.Node{{ID: "a"}, {ID: "b"}}, engine.Policy{Parallelism: 2}, engine.Hooks[string]{
			State: func(id string) engine.State { return states[id] },
			Prepare: func(id string) (func(context.Context) string, error) {
				states[id] = engine.Running
				if id == "b" {
					return nil, failure
				}
				return func(ctx context.Context) string { <-ctx.Done(); close(exited); return id }, nil
			},
			Complete: func([]string) error { t.Error("failure must not publish later results"); return nil },
		})
		if !errors.Is(err, failure) {
			t.Fatal(err)
		}
		select {
		case <-exited:
		default:
			t.Fatal("worker still running at return")
		}
	})
}

// 输入解析可同步失败，这个空出的并发槽不能等无关慢节点完成才重新使用。
func TestSynchronousFailureRefillsAvailableCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slow := make(chan struct{})
		fast := make(chan struct{}, 1)
		done := make(chan error, 1)
		states := map[string]engine.State{}
		go func() {
			done <- engine.Run(context.Background(), []engine.Node{{ID: "invalid"}, {ID: "slow"}, {ID: "fast"}}, engine.Policy{Parallelism: 2}, engine.Hooks[string]{
				State: func(id string) engine.State { return states[id] },
				Prepare: func(id string) (func(context.Context) string, error) {
					if id == "invalid" {
						states[id] = engine.Failed
						return nil, nil
					}
					states[id] = engine.Running
					return func(context.Context) string {
						if id == "slow" {
							<-slow
						}
						if id == "fast" {
							fast <- struct{}{}
						}
						return id
					}, nil
				},
				Complete: func(ids []string) error {
					for _, id := range ids {
						states[id] = engine.Succeeded
					}
					return nil
				},
			})
		}()
		synctest.Wait()
		if len(fast) != 1 {
			t.Error("synchronous failure left available capacity idle")
		}
		close(slow)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestCompletionFailureCancelsAndDrainsOtherWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failure := errors.New("result checkpoint failed")
		exited := make(chan struct{})
		states := map[string]engine.State{}
		err := engine.Run(context.Background(), []engine.Node{{ID: "fast"}, {ID: "slow"}}, engine.Policy{Parallelism: 2}, engine.Hooks[string]{
			State: func(id string) engine.State { return states[id] },
			Prepare: func(id string) (func(context.Context) string, error) {
				states[id] = engine.Running
				return func(ctx context.Context) string {
					if id == "slow" {
						<-ctx.Done()
						close(exited)
					}
					return id
				}, nil
			},
			Complete: func([]string) error { return failure },
		})
		if !errors.Is(err, failure) {
			t.Fatal(err)
		}
		select {
		case <-exited:
		default:
			t.Fatal("completion failure returned before worker exit")
		}
	})
}
