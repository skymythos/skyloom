package application

import (
	"context"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
)

type disabledHostedQueue struct{ claims, retries, completes int }

func (q *disabledHostedQueue) ClaimHostedLearning(context.Context, int, time.Duration) ([]workspaceagent.HostedLearningReference, error) {
	q.claims++
	return nil, nil
}
func (q *disabledHostedQueue) CompleteHostedLearning(context.Context, workspaceagent.HostedLearningReference) error {
	q.completes++
	return nil
}
func (q *disabledHostedQueue) RetryHostedLearning(context.Context, workspaceagent.HostedLearningReference, time.Duration) error {
	q.retries++
	return nil
}

func TestRuntimeDisabledStopsEveryLearningQueueBeforeClaimOrResume(t *testing.T) {
	t.Parallel()
	refs := &taskLearningRefsFixture{blocked: true, ref: remotetask.TaskEmployeeLearningRef{UserID: "owner", WorkspaceID: "ws"}}
	runtime := taskLearningRuntime{runtimeDisabled: true, refs: refs, credentials: &taskLearningCredentialsFixture{ready: true}, principals: taskLearningPrincipalFixture{iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}}, tasks: taskLearningSnapshotFixture{}, employees: rootLearningFixture{}, learning: &taskLearningProcessorFixture{}}
	if err := runtime.reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := runtime.resumeCredentialBlocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	if refs.claims != 0 || refs.completed || refs.retried || refs.resumed {
		t.Fatalf("disabled task queue changed: %+v", refs)
	}
	queue := &disabledHostedQueue{}
	local := &learningLocalFake{}
	learning := conversationLearning{runtimeDisabled: true, hosted: queue, local: local, employees: &employee.Service{}, employeeLearning: &employeelearning.Service{}}
	if err := learning.reconcileHosted(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := learning.reconcile(t.Context(), "u"); err != nil {
		t.Fatal(err)
	}
	if err := learning.reconcileSources(t.Context(), "u", nil); err != nil {
		t.Fatal(err)
	}
	if queue.claims != 0 || queue.retries != 0 || queue.completes != 0 || local.acks != 0 {
		t.Fatalf("disabled conversation queue changed: %+v local=%+v", queue, local)
	}
}
