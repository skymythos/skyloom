package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
)

type taskLearningRefsFixture struct {
	claims    int
	ref       remotetask.TaskEmployeeLearningRef
	completed bool
	retried   bool
	blocked   bool
	resumed   bool
}

func (f *taskLearningRefsFixture) ClaimTaskEmployeeLearning(context.Context, int, time.Duration) ([]remotetask.TaskEmployeeLearningRef, error) {
	f.claims++
	if f.blocked {
		return nil, nil
	}
	return []remotetask.TaskEmployeeLearningRef{f.ref}, nil
}

func (f *taskLearningRefsFixture) BlockTaskEmployeeLearning(context.Context, remotetask.TaskEmployeeLearningRef) error {
	f.blocked = true
	return nil
}
func (f *taskLearningRefsFixture) BlockedTaskEmployeeLearning(context.Context) ([]remotetask.TaskEmployeeLearningRef, error) {
	if f.blocked {
		return []remotetask.TaskEmployeeLearningRef{f.ref}, nil
	}
	return nil, nil
}
func (f *taskLearningRefsFixture) ResumeTaskEmployeeLearning(context.Context, remotetask.TaskEmployeeLearningRef) error {
	f.blocked, f.resumed = false, true
	return nil
}
func (f *taskLearningRefsFixture) CompleteTaskEmployeeLearning(_ context.Context, _ remotetask.TaskEmployeeLearningRef) error {
	f.completed = true
	return nil
}
func (f *taskLearningRefsFixture) RetryTaskEmployeeLearning(_ context.Context, _ remotetask.TaskEmployeeLearningRef, _ time.Duration) error {
	f.retried = true
	return nil
}

type taskLearningSnapshotFixture struct{ snapshot taskcontract.Snapshot }

func (f taskLearningSnapshotFixture) LearningSnapshot(_ context.Context, _, _ string, _ int) (taskcontract.Snapshot, error) {
	return f.snapshot, nil
}

type taskLearningPrincipalFixture struct{ principal iam.Principal }

func (f taskLearningPrincipalFixture) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return f.principal, nil
}

type taskLearningProcessorFixture struct {
	sources    []employeelearning.Source
	fail       bool
	distillErr error
}

func (f *taskLearningProcessorFixture) Capture(_ context.Context, _ iam.Principal, _ string, source employeelearning.Source) (employeelearning.Evidence, error) {
	f.sources = append(f.sources, source)
	if f.fail {
		return employeelearning.Evidence{}, errors.New("temporary capture failure")
	}
	return employeelearning.Evidence{Source: source}, nil
}
func (f *taskLearningProcessorFixture) ReconcileAdoptions(context.Context, iam.Principal, string, employeelearning.Source) ([]employeelearning.AdoptionResult, error) {
	return nil, nil
}
func (f *taskLearningProcessorFixture) Distill(context.Context, iam.Principal, string, employeelearning.Evidence) error {
	return f.distillErr
}

func TestTaskLearningRuntimeProcessesFrozenAttemptsAndRetries(t *testing.T) {
	t.Parallel()
	ref := remotetask.TaskEmployeeLearningRef{TaskID: "task", WorkspaceID: "ws", UserID: "owner", ExecutionGeneration: 2, LeaseToken: "lease"}
	refs := &taskLearningRefsFixture{ref: ref}
	processor := &taskLearningProcessorFixture{fail: true}
	snapshot := taskcontract.Snapshot{TaskID: "task", WorkspaceID: "ws", CreatedByUserID: "owner", ExecutionGeneration: 2, Status: taskcontract.TaskCompleted,
		WorkNodes: []taskcontract.StageSnapshot{{ID: "verify", Title: "验证", Status: taskcontract.StageCompleted, Attempt: 2, Generation: 2, Result: "success", Attempts: []taskcontract.StageAttemptSnapshot{{Attempt: 1, Generation: 1, Status: taskcontract.StageFailed, Failure: "failed"}}}}}
	runtime := taskLearningRuntime{refs: refs, tasks: taskLearningSnapshotFixture{snapshot}, principals: taskLearningPrincipalFixture{iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}}, employees: rootLearningFixture{employee.Instance{EmployeeID: "root", OwnerUserID: "owner", Kind: employee.Root}}, learning: processor}
	if err := runtime.reconcile(t.Context()); err == nil || !refs.retried || refs.completed {
		t.Fatalf("capture failure must retry: err=%v refs=%+v", err, refs)
	}
	processor.fail = false
	refs.retried = false
	processor.sources = nil
	if err := runtime.reconcile(t.Context()); err != nil || !refs.completed || refs.retried || len(processor.sources) != 2 {
		t.Fatalf("terminal attempts not captured: err=%v refs=%+v sources=%+v", err, refs, processor.sources)
	}
	for _, source := range processor.sources {
		if source.TaskID != "task" || source.TaskSnapshotGeneration != 2 || source.ConversationID != "task:task" {
			t.Fatalf("source lacks immutable Task locator: %+v", source)
		}
	}
	refs.completed = false
	snapshot.CreatedByUserID = "other"
	runtime.tasks = taskLearningSnapshotFixture{snapshot}
	if err := runtime.reconcile(t.Context()); err != nil || !refs.completed {
		t.Fatalf("foreign reference not quarantined: %v", err)
	}
}
