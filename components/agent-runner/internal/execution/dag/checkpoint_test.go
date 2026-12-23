package dagrun_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
)

type checkpointExecutor struct{ calls *atomic.Int32 }

func (e checkpointExecutor) Execute(context.Context, dagrun.StageRequest) error {
	e.calls.Add(1)
	return errors.New("must not execute")
}

// 持久化失败发生在Attempt启动事务时，不能调用Executor，也不能把未调用节点暴露为running。
func TestAttemptCheckpointFailurePreventsInvocation(t *testing.T) {
	var calls atomic.Int32
	unavailable := errors.New("storage unavailable")
	result, err := dagrun.NewRunner(checkpointExecutor{&calls}).Run(t.Context(), dagrun.RunRequest{
		TaskID: "checkpoint", RootDir: t.TempDir(), Flow: dagrun.Flow{WorkNodes: []dagrun.Stage{{ID: "one"}}},
		OnSnapshot: func(s dagrun.Snapshot) error {
			if s.WorkNodes[0].Status == dagrun.StageRunning {
				return unavailable
			}
			return nil
		},
	})
	if !errors.Is(err, unavailable) || calls.Load() != 0 {
		t.Fatalf("calls=%d err=%v", calls.Load(), err)
	}
	if result.WorkNodes[0].Status != dagrun.StagePending {
		t.Fatalf("uncommitted attempt became %s", result.WorkNodes[0].Status)
	}
}
