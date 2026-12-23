package agentsservice

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type countingCatalog struct {
	calls *atomic.Int32
}

func (c countingCatalog) ListWorkspaceModels(context.Context, string) ([]WorkerModel, error) {
	c.calls.Add(1)
	return []WorkerModel{{Key: "k"}}, nil
}

// WorkerModels 在缓存期内只读取一次模型目录，Service 被浅拷贝后仍共用缓存。
func TestServiceWorkerModelsUsesCache(t *testing.T) {
	calls := &atomic.Int32{}
	service := &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, ModelCatalog: countingCatalog{calls: calls}}
	member := principal(iam.WorkspaceMember)
	if _, err := service.WorkerModels(t.Context(), member, "w"); err != nil {
		t.Fatal(err)
	}
	copied := *service
	if models, err := copied.WorkerModels(t.Context(), member, "w"); err != nil || len(models) != 1 {
		t.Fatal(models, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d", calls.Load())
	}
}

type countingLister struct {
	calls  atomic.Int32
	models []WorkerModel
	err    error
	gate   chan struct{}
}

func (l *countingLister) load(context.Context) ([]WorkerModel, error) {
	l.calls.Add(1)
	if l.gate != nil {
		<-l.gate
	}
	return l.models, l.err
}

func TestModelCacheHitsUntilExpiry(t *testing.T) {
	clock := time.Unix(1000, 0)
	cache := &modelCache{now: func() time.Time { return clock }}
	lister := &countingLister{models: []WorkerModel{{Key: "k"}}}
	for range 3 {
		models, err := cache.get(t.Context(), "w", lister.load)
		if err != nil || len(models) != 1 {
			t.Fatal(models, err)
		}
	}
	if lister.calls.Load() != 1 {
		t.Fatalf("calls = %d", lister.calls.Load())
	}
	if _, err := cache.get(t.Context(), "other", lister.load); err != nil || lister.calls.Load() != 2 {
		t.Fatal("workspaces must not share entries", err)
	}
	clock = clock.Add(workerModelsTTL - time.Second)
	_, _ = cache.get(t.Context(), "w", lister.load)
	if lister.calls.Load() != 2 {
		t.Fatalf("entry expired early: %d", lister.calls.Load())
	}
	clock = clock.Add(2 * time.Second)
	_, _ = cache.get(t.Context(), "w", lister.load)
	if lister.calls.Load() != 3 {
		t.Fatalf("entry did not expire: %d", lister.calls.Load())
	}
}

func TestModelCacheDoesNotCacheErrors(t *testing.T) {
	cache := &modelCache{}
	lister := &countingLister{err: ErrUnavailable}
	for range 2 {
		if _, err := cache.get(t.Context(), "w", lister.load); !errors.Is(err, ErrUnavailable) {
			t.Fatal(err)
		}
	}
	if lister.calls.Load() != 2 {
		t.Fatalf("calls = %d", lister.calls.Load())
	}
	lister.err = nil
	lister.models = []WorkerModel{{Key: "k"}}
	if models, err := cache.get(t.Context(), "w", lister.load); err != nil || len(models) != 1 {
		t.Fatal(models, err)
	}
}

func TestModelCacheMergesConcurrentReads(t *testing.T) {
	cache := &modelCache{}
	lister := &countingLister{models: []WorkerModel{{Key: "k"}}, gate: make(chan struct{})}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if models, err := cache.get(t.Context(), "w", lister.load); err != nil || len(models) != 1 {
				t.Error(models, err)
			}
		})
	}
	deadline := time.Now().Add(5 * time.Second)
	for lister.calls.Load() == 0 && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	close(lister.gate)
	wg.Wait()
	if lister.calls.Load() != 1 {
		t.Fatalf("calls = %d", lister.calls.Load())
	}
}

func TestModelCacheWaiterLeavesOnCancel(t *testing.T) {
	cache := &modelCache{}
	lister := &countingLister{models: []WorkerModel{{Key: "k"}}, gate: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := cache.get(ctx, "w", lister.load); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(lister.gate)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if models, err := cache.get(t.Context(), "w", lister.load); err == nil && len(models) == 1 {
			return
		}
		runtime.Gosched()
	}
	t.Fatal("cache never filled after cancelled caller")
}

func TestModelCacheReturnsCopies(t *testing.T) {
	cache := &modelCache{}
	lister := &countingLister{models: []WorkerModel{{Key: "k"}}}
	first, _ := cache.get(t.Context(), "w", lister.load)
	first[0].Key = "changed"
	second, _ := cache.get(t.Context(), "w", lister.load)
	if second[0].Key != "k" {
		t.Fatal("cache entry was mutated")
	}
}

// 卡住的 Worker 调用在期限后结束，下一次读取重新调用 Worker。
func TestModelCacheBoundsStuckLoad(t *testing.T) {
	cache := &modelCache{timeout: 20 * time.Millisecond}
	var calls atomic.Int32
	load := func(ctx context.Context) ([]WorkerModel, error) {
		if calls.Add(1) == 1 {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return []WorkerModel{{Key: "k"}}, nil
	}
	if _, err := cache.get(t.Context(), "w", load); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stuck load err = %v", err)
	}
	models, err := cache.get(t.Context(), "w", load)
	if err != nil || len(models) != 1 || calls.Load() != 2 {
		t.Fatalf("retry = %v, %v, calls %d", models, err, calls.Load())
	}
}
