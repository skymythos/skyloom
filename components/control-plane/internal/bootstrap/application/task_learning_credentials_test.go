package application

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type taskLearningCredentialsFixture struct{ ready bool }

func (f *taskLearningCredentialsFixture) CheckPersonalCredential(context.Context, iam.Principal) error {
	if !f.ready {
		return employee.ErrPersonalCredentialRequired
	}
	return nil
}

func TestTaskLearningWaitsForPersonalKeyWithoutLosingOrCompletingReference(t *testing.T) {
	t.Parallel()
	refs := &taskLearningRefsFixture{ref: remotetask.TaskEmployeeLearningRef{TaskID: "task", WorkspaceID: "ws", UserID: "owner", ExecutionGeneration: 2, LeaseToken: "lease"}}
	processor := &taskLearningProcessorFixture{distillErr: employee.ErrPersonalCredentialRequired}
	credentials := &taskLearningCredentialsFixture{}
	snapshot := taskcontract.Snapshot{TaskID: "task", WorkspaceID: "ws", CreatedByUserID: "owner", ExecutionGeneration: 2, Status: taskcontract.TaskCompleted, WorkNodes: []taskcontract.StageSnapshot{{ID: "verify", Status: taskcontract.StageCompleted, Attempt: 1, Generation: 2}}}
	runtime := taskLearningRuntime{refs: refs, tasks: taskLearningSnapshotFixture{snapshot}, credentials: credentials,
		principals: taskLearningPrincipalFixture{iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}},
		employees:  rootLearningFixture{employee.Instance{EmployeeID: "root", OwnerUserID: "owner", Kind: employee.Root}}, learning: processor}
	if err := runtime.reconcile(t.Context()); !errors.Is(err, employee.ErrPersonalCredentialRequired) || !refs.blocked || refs.completed || refs.retried {
		t.Fatalf("credential failure lost pending reference: %v %+v", err, refs)
	}
	if err := runtime.reconcile(t.Context()); err != nil || len(processor.sources) != 1 || refs.resumed || refs.retried {
		t.Fatalf("missing key automatically retried: %v %+v sources=%d", err, refs, len(processor.sources))
	}
	credentials.ready, processor.distillErr = true, nil
	if err := runtime.reconcile(t.Context()); err != nil || !refs.resumed || !refs.completed || refs.retried || len(processor.sources) != 2 {
		t.Fatalf("configured key did not resume original reference: %v %+v", err, refs)
	}
}
