package flowschedule

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
)

// fakeApplier records what the reconciler asked the cluster to do.
type fakeApplier struct {
	applied  [][]map[string]any
	removed  []string
	clusterD []string
	failWith error
}

func (a *fakeApplier) Apply(_ context.Context, objects []map[string]any) error {
	if a.failWith != nil {
		return a.failWith
	}
	a.applied = append(a.applied, objects)
	return nil
}

func (a *fakeApplier) ListTargetIDs(context.Context, string) ([]string, error) {
	return a.clusterD, nil
}

func (a *fakeApplier) DeleteTarget(_ context.Context, targetID, _ string) error {
	a.removed = append(a.removed, targetID)
	return nil
}

// 回收删除已退役的助手例行任务的对象和已不存在的定时编排的对象，保留仍存在的定时编排。
func TestCollectRemovesRetiredRoutinesAndRemovedSchedules(t *testing.T) {
	flows := &fakeFlowSchedules{list: []agentsservice.FlowSchedule{reportSchedule()}}
	live := FlowTargetID("w", "report")
	gone := FlowTargetID("w", "deleted")
	applier := &fakeApplier{clusterD: []string{live, "acr-8f14e45f-ea8b-4f2c-9a51-0b7c3d2e1a90", gone}}
	reconciler := newFlowReconciler(t, flows, applier)
	if err := reconciler.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(applier.removed) != 2 || applier.removed[0] != "acr-8f14e45f-ea8b-4f2c-9a51-0b7c3d2e1a90" || applier.removed[1] != gone {
		t.Fatalf("removed=%#v", applier.removed)
	}
	// The rate limit keeps the cluster listing off every tick.
	applier.removed = nil
	if err := reconciler.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(applier.removed) != 0 {
		t.Fatalf("collection is not rate limited: %#v", applier.removed)
	}
}

func TestNewReconcilerRefusesAnUnsafeConfiguration(t *testing.T) {
	base := ReconcilerConfig{FlowSchedules: &fakeFlowSchedules{}, Applier: &fakeApplier{}, Namespace: "fusion",
		IngressBaseURL: "https://control-plane.example.com", RootSecret: strings.Repeat("r", 32),
		ProducerImage: "img@sha256:" + strings.Repeat("b", 64), CollectEvery: time.Minute}
	if _, err := NewReconciler(base); err != nil {
		t.Fatalf("a safe configuration was refused: %v", err)
	}
	for name, mutate := range map[string]func(*ReconcilerConfig){
		"a short root secret":        func(c *ReconcilerConfig) { c.RootSecret = "short" },
		"an unpinned producer image": func(c *ReconcilerConfig) { c.ProducerImage = "img:latest" },
		"no namespace":               func(c *ReconcilerConfig) { c.Namespace = "" },
		"no ingress origin":          func(c *ReconcilerConfig) { c.IngressBaseURL = "" },
		"no applier":                 func(c *ReconcilerConfig) { c.Applier = nil },
		"no source":                  func(c *ReconcilerConfig) { c.FlowSchedules = nil },
	} {
		config := base
		mutate(&config)
		if _, err := NewReconciler(config); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}

// Run 按间隔调和，直到 ctx 结束；调和失败只记日志，循环继续。
func TestRunReconcilesUntilTheContextEnds(t *testing.T) {
	flows := &fakeFlowSchedules{list: []agentsservice.FlowSchedule{reportSchedule()}}
	applier := &fakeApplier{}
	reconciler := newFlowReconciler(t, flows, applier)
	// 第一次回收清空已应用记录；之后不再回收，所以循环最多应用两次。
	reconciler.collectEvery = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		reconciler.Run(ctx, time.Millisecond)
		close(done)
	}()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
waitApplied:
	for {
		reconciler.mu.Lock()
		_, applied := reconciler.flowApplied[FlowTargetID("w", "report")]
		reconciler.mu.Unlock()
		if applied {
			break waitApplied
		}
		select {
		case <-deadline.C:
			break waitApplied
		case <-ticker.C:
		}
	}
	cancel()
	<-done
	if len(applier.applied) == 0 || len(applier.applied) > 2 {
		t.Fatalf("applied = %d", len(applier.applied))
	}
	// 列表读取失败时 tick 不中断。
	flows.err = errors.New("database unavailable")
	reconciler.lastCollected = time.Time{}
	reconciler.tick(t.Context())
}
