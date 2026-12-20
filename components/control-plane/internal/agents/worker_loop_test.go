package agentsservice

import (
	"context"
	"errors"
	"testing"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// pendingStore 返回 memoryStore 中的 Run 作为唯一待核对的 Run。
type pendingStore struct {
	*memoryStore
	err     error
	updated chan automation.Run
}

func (s pendingStore) UpdateRun(ctx context.Context, run automation.Run, status string, generation uint64) error {
	err := s.memoryStore.UpdateRun(ctx, run, status, generation)
	if s.updated != nil {
		s.updated <- run
	}
	return err
}

func (s pendingStore) PendingRuns(context.Context) ([]automation.Run, error) {
	return []automation.Run{s.run}, s.err
}

// 核对循环每秒取出待处理的 Run 交给 Worker，ctx 结束后退出。
func TestWorkerLoopReconcilesPendingRunsUntilCanceled(t *testing.T) {
	store := &memoryStore{run: automation.Run{ID: "run", WorkspaceID: "w", Status: "canceling"}}
	worker := &fakeWorker{result: automation.Run{ID: "run", WorkspaceID: "w", Status: "canceled"}}
	updated := make(chan automation.Run, 8)
	service := &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: pendingStore{memoryStore: store, updated: updated}, Workers: worker}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); service.Worker(ctx) }()
	var run automation.Run
	select {
	case run = <-updated:
	case <-time.After(5 * time.Second):
	}
	cancel()
	<-done
	if run.Status != "canceled" {
		t.Fatalf("run status = %q", run.Status)
	}
}

// 没有 Worker 或读取失败时，一轮核对不调用 Worker。
func TestReconcilePendingSkipsWithoutWorkerOrRuns(t *testing.T) {
	store := &memoryStore{run: automation.Run{ID: "run", WorkspaceID: "w", Status: "canceling"}}
	(&Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: pendingStore{memoryStore: store}}).reconcilePending(t.Context())
	worker := &fakeWorker{result: automation.Run{ID: "run", WorkspaceID: "w", Status: "canceled"}}
	(&Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: pendingStore{memoryStore: store, err: errors.New("down")}, Workers: worker}).reconcilePending(t.Context())
	canceled, stop := context.WithCancel(t.Context())
	stop()
	(&Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: pendingStore{memoryStore: store}, Workers: worker}).reconcilePending(canceled)
	if store.run.Status != "canceling" {
		t.Fatalf("run status = %q", store.run.Status)
	}
}
