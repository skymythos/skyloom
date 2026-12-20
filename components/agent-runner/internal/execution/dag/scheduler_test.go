package dagrun_test

import (
	"context"
	"testing"
	"testing/synctest"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
)

type scheduledExecutor struct {
	slow   <-chan struct{}
	child  chan<- struct{}
	writer *barrierExecutor
}

func (e scheduledExecutor) Execute(ctx context.Context, request dagrun.StageRequest) error {
	if request.Stage.ID == "slow" {
		select {
		case <-e.slow:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if request.Stage.ID == "child" {
		e.child <- struct{}{}
	}
	return e.writer.Execute(ctx, request)
}

// Workflow 的写节点后继必须等当前整批完成；共享循环不能隐式启用并行代码交付。
func TestWorkflowPreservesBatchBarrierAcrossIndependentBranches(t *testing.T) {
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		slow := make(chan struct{})
		child := make(chan struct{}, 1)
		done := make(chan error, 1)
		runner := dagrun.NewRunner(scheduledExecutor{slow: slow, child: child, writer: newBarrierExecutor()})
		flow := dagrun.Flow{WorkNodes: []dagrun.Stage{
			{ID: "fast", Outputs: []string{"fast.md"}},
			{ID: "slow", Outputs: []string{"slow.md"}},
			{ID: "child", DependsOn: []string{"fast"}, Inputs: []string{"fast.md"}, Outputs: []string{"child.md"}},
		}}
		go func() {
			_, err := runner.Run(context.Background(), dagrun.RunRequest{TaskID: "batch-test", RootDir: root, Flow: flow})
			done <- err
		}()
		synctest.Wait()
		if len(child) != 0 {
			t.Error("dependent started before batch finished")
		}
		close(slow)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if len(child) != 1 {
			t.Fatal("dependent did not start after batch")
		}
	})
}

// 最后一批已经提交有效产物时，完成事件之后的取消不能把成功事实改写为失败。
func TestLateCancellationPreservesCompletedWorkflow(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runner := dagrun.NewRunner(newBarrierExecutor())
	snapshot, err := runner.Run(ctx, dagrun.RunRequest{
		TaskID: "late-cancel", RootDir: t.TempDir(),
		Flow: dagrun.Flow{WorkNodes: []dagrun.Stage{{ID: "only", Outputs: []string{"result.txt"}}}},
		OnEvent: func(event dagrun.Event) {
			if event.Type == "stage.attempt.completed" {
				cancel()
			}
		},
	})
	if err != nil || snapshot.Status != dagrun.TaskCompleted {
		t.Fatalf("snapshot=%+v err=%v", snapshot, err)
	}
}
