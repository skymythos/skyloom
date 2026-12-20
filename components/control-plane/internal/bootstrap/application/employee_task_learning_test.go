package application

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type taskLearningReaderFixture struct{ task taskcontract.Snapshot }

func (f taskLearningReaderFixture) List(context.Context, string) []taskcontract.Snapshot {
	return []taskcontract.Snapshot{f.task}
}
func (f taskLearningReaderFixture) HistoricalLearningSnapshots(context.Context, string) ([]taskcontract.Snapshot, error) {
	return []taskcontract.Snapshot{f.task}, nil
}
func (f taskLearningReaderFixture) Snapshot(_ context.Context, ws, id string) (taskcontract.Snapshot, error) {
	if ws != f.task.WorkspaceID || id != f.task.TaskID {
		return taskcontract.Snapshot{}, employee.ErrNotFound
	}
	return f.task, nil
}

type rootLearningFixture struct{ root employee.Instance }

func (f rootLearningFixture) EnsureRoot(context.Context, iam.Principal) (employee.Instance, error) {
	return f.root, nil
}

func TestTaskLearningKeepsAttemptsInOneIndependentWork(t *testing.T) {
	t.Parallel()
	p := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	task := taskcontract.Snapshot{TaskID: "task-one", CreatedByUserID: "owner", WorkspaceID: "ws", ProjectID: "project", Title: "修复检查", FlowID: "workflow", FlowVersion: "1", Status: taskcontract.TaskCompleted, ExecutionGeneration: 1,
		WorkNodes: []taskcontract.StageSnapshot{{ID: "verify", Title: "验证", Status: taskcontract.StageCompleted, Attempt: 2, Generation: 1, Result: "完成", Attempts: []taskcontract.StageAttemptSnapshot{{Attempt: 1, Generation: 1, Status: taskcontract.StageFailed, Failure: "测试失败"}}}}}
	a := employeeLearningSources{tasks: taskLearningReaderFixture{task}, employees: rootLearningFixture{employee.Instance{EmployeeID: "root", OwnerUserID: "owner", Kind: employee.Root}}}
	sources, err := a.taskHistoricalSources(t.Context(), p, "root", "ws", "project")
	if err != nil || len(sources) != 2 || sources[0].Source.TaskID != "task-one" || sources[0].Source.TurnID == sources[1].Source.TurnID {
		t.Fatalf("attempt sources missing or collided: sources=%+v err=%v", sources, err)
	}
	failed, err := a.resolveTaskSource(t.Context(), p, sources[0].Source)
	if err != nil || failed.Outcome != "failure" || failed.WorkID != "task-one" || failed.EmployeeID != "root" || failed.TestsExecuted {
		t.Fatalf("failure evidence misclassified: %+v err=%v", failed, err)
	}
	succeeded, err := a.resolveTaskSource(t.Context(), p, sources[1].Source)
	if err != nil || succeeded.Outcome != "success" || succeeded.WorkID != failed.WorkID || succeeded.EmployeeID != "root" || succeeded.TestsExecuted || succeeded.Title != "修复检查" || succeeded.SourceTitle != "" || succeeded.SourceMessageID != "" {
		t.Fatalf("success evidence or work identity wrong: %+v err=%v", succeeded, err)
	}
}

func TestTaskLearningRejectsForeignAndForgedSources(t *testing.T) {
	t.Parallel()
	p := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	task := taskcontract.Snapshot{TaskID: "task-one", CreatedByUserID: "other", WorkspaceID: "ws", Status: taskcontract.TaskFailed, ExecutionGeneration: 1,
		WorkNodes: []taskcontract.StageSnapshot{{ID: "verify", Status: taskcontract.StageFailed, Attempt: 1, Generation: 1, Failure: "failed"}}}
	a := employeeLearningSources{tasks: taskLearningReaderFixture{task}, employees: rootLearningFixture{employee.Instance{EmployeeID: "root", OwnerUserID: "owner", Kind: employee.Root}}}
	if sources, err := a.taskHistoricalSources(t.Context(), p, "root", "ws", ""); err != nil || len(sources) != 0 {
		t.Fatalf("foreign task was listed: %+v %v", sources, err)
	}
	s := assignedTaskAttempt("root", task, "verify", 1, 1).Source
	if _, err := a.resolveTaskSource(t.Context(), p, s); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("foreign Task was readable: %v", err)
	}
	task.CreatedByUserID = "owner"
	a.tasks = taskLearningReaderFixture{task}
	s.TurnID = "forged-attempt"
	if _, err := a.resolveTaskSource(t.Context(), p, s); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("forged attempt accepted: %v", err)
	}
}

type specialistLearningFixture struct{ rootLearningFixture }

func (f specialistLearningFixture) Get(_ context.Context, _ iam.Principal, id string, _ employee.ExecutionScope) (employee.View, error) {
	if id != "specialist" {
		return employee.View{}, employee.ErrNotFound
	}
	return employee.View{Instance: employee.Instance{EmployeeID: id, OwnerUserID: "owner"}}, nil
}

func TestTaskLearningUsesFrozenEmployeeIdentity(t *testing.T) {
	t.Parallel()
	p := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	task := taskcontract.Snapshot{TaskID: "task", CreatedByUserID: "owner", WorkspaceID: "ws", ExecutionGeneration: 1,
		WorkNodes: []taskcontract.StageSnapshot{{ID: "work", Status: taskcontract.StageCompleted, Attempt: 1, Generation: 1,
			Agent: taskcontract.StageAgentSnapshot{EmployeeID: "specialist"}, Result: "verified"}}}
	a := employeeLearningSources{tasks: taskLearningReaderFixture{task}, employees: specialistLearningFixture{rootLearningFixture{employee.Instance{EmployeeID: "root", OwnerUserID: "owner", Kind: employee.Root}}}}
	sources, err := a.taskHistoricalSources(t.Context(), p, "root", "ws", "")
	if err != nil || len(sources) != 1 || sources[0].EmployeeID != "specialist" {
		t.Fatalf("employee ownership lost: %+v %v", sources, err)
	}
	resolved, err := a.resolveTaskSource(t.Context(), p, sources[0].Source)
	if err != nil || resolved.EmployeeID != "specialist" || resolved.Outcome != "success" {
		t.Fatalf("resolved to wrong employee: %+v %v", resolved, err)
	}
	proof, err := a.ResolveAdoption(t.Context(), p, sources[0].Source, "method", 1)
	if err != nil || proof.WorkID != task.TaskID || proof.Applied || proof.TestsExecuted {
		t.Fatalf("独立 Task 不能以会话或终态成功代替方法调用回执: %+v %v", proof, err)
	}
	task.WorkNodes[0].Agent.EmployeeID = "foreign"
	a.tasks = taskLearningReaderFixture{task}
	if _, err := a.resolveTaskSource(t.Context(), p, sources[0].Source); !errors.Is(err, employee.ErrNotFound) {
		t.Fatalf("foreign employee accepted: %v", err)
	}
}
