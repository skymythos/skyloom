package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 取消期间不能提交归属或审批，恢复后同一业务键可安全重试。
func TestRunnerDispatchPostgresCancellationDoesNotCommitAndRecovers(t *testing.T) {
	repo, _, _, _ := newPostgresFixture(t, "runner-outage")
	_, scope, operation, decision := runnerReceiptFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := repo.ClaimRunnerDispatchAuthority(ctx, scope); err == nil {
		t.Fatal("cancelled authority claim succeeded")
	}
	owner, err := repo.RunnerDispatchAuthority(t.Context(), scope)
	if err != nil || owner != nil {
		t.Fatalf("cancelled claim persisted owner: %+v %v", owner, err)
	}
	owner, err = repo.ClaimRunnerDispatchAuthority(t.Context(), scope)
	if err != nil || owner == nil || *owner != scope {
		t.Fatalf("authority recovery: %+v %v", owner, err)
	}
	assertCancelledRunnerDispatchReads(t, repo, scope, operation, decision, ctx, t.Context())
	assertRunnerRegistrationCancellation(t, repo, scope, operation, ctx, t.Context())
	assertRunnerDecisionCancellation(t, repo, scope, operation, decision, ctx, t.Context())
}

func assertCancelledRunnerDispatchReads(t *testing.T, repo *workspaceagent.PostgresRepository, scope native.ProjectDispatchAuthority, operation api.ProjectDispatchOperation, decision api.ProjectDispatchDecision, ctx, recoveryCtx context.Context) {
	t.Helper()
	if _, err := repo.RunnerDispatchAuthority(ctx, scope); err == nil {
		t.Fatal("cancelled owner lookup fell back")
	}
	if _, err := repo.RunnerDispatchAuthorities(ctx); err == nil {
		t.Fatal("cancelled poll succeeded")
	}
	if _, err := repo.RunnerDispatchRegistration(ctx, scope, operation.ID); err == nil {
		t.Fatal("cancelled registration lookup succeeded")
	}
	if _, err := repo.RunnerDispatchDecisionReplay(ctx, scope, decision); err == nil {
		t.Fatal("cancelled decision lookup succeeded")
	}
	if _, err := repo.PendingRunnerDispatchDecisions(ctx, scope, operation.ID); err == nil {
		t.Fatal("cancelled pending lookup succeeded")
	}
	if _, err := repo.RunnerDispatchApproved(ctx, scope, operation); err == nil {
		t.Fatal("cancelled approval lookup succeeded")
	}
	values, err := repo.RunnerDispatchAuthorities(recoveryCtx)
	if err != nil || len(values) != 1 || values[0] != scope {
		t.Fatalf("owner lost after outage: %+v %v", values, err)
	}
}

func assertRunnerRegistrationCancellation(t *testing.T, repo *workspaceagent.PostgresRepository, scope native.ProjectDispatchAuthority, operation api.ProjectDispatchOperation, ctx, recoveryCtx context.Context) {
	t.Helper()
	record := api.ProjectDispatchRecord{Authority: scope, Operation: operation, InputSHA256: "input"}
	if _, err := repo.SaveRunnerDispatchRegistration(ctx, record); err == nil {
		t.Fatal("cancelled registration succeeded")
	}
	if _, err := repo.RunnerDispatchRegistration(recoveryCtx, scope, operation.ID); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("cancelled registration persisted: %v", err)
	}
	stored, err := repo.SaveRunnerDispatchRegistration(recoveryCtx, record)
	if err != nil || stored.Operation.ID != operation.ID {
		t.Fatalf("registration recovery: %+v %v", stored, err)
	}
}

func assertRunnerDecisionCancellation(t *testing.T, repo *workspaceagent.PostgresRepository, scope native.ProjectDispatchAuthority, operation api.ProjectDispatchOperation, decision api.ProjectDispatchDecision, ctx, recoveryCtx context.Context) {
	t.Helper()
	if err := repo.RecordRunnerDispatchDecision(ctx, scope, decision); err == nil {
		t.Fatal("cancelled decision succeeded")
	}
	values, err := repo.PendingRunnerDispatchDecisions(recoveryCtx, scope, operation.ID)
	if err != nil || len(values) != 0 {
		t.Fatalf("cancelled decision persisted: %+v %v", values, err)
	}
	if err = repo.RecordRunnerDispatchDecision(recoveryCtx, scope, decision); err != nil {
		t.Fatal(err)
	}
	if err = repo.ApplyRunnerDispatchDecision(ctx, scope, decision); err == nil {
		t.Fatal("cancelled apply succeeded")
	}
	approved, err := repo.RunnerDispatchApproved(recoveryCtx, scope, operation)
	if err != nil || approved {
		t.Fatalf("cancelled apply granted approval: %v %v", approved, err)
	}
	if err = repo.ApplyRunnerDispatchDecision(recoveryCtx, scope, decision); err != nil {
		t.Fatal(err)
	}
	approved, err = repo.RunnerDispatchApproved(recoveryCtx, scope, operation)
	if err != nil || !approved {
		t.Fatalf("approval recovery: %v %v", approved, err)
	}
}
