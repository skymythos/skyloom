package workspaceagent_test

import (
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
)

func runnerReceiptFixture(t *testing.T) (*chattest.MemoryProjectDispatchRepository, native.ProjectDispatchAuthority, api.ProjectDispatchOperation, api.ProjectDispatchDecision) {
	t.Helper()
	repo := chattest.NewMemoryProjectDispatchRepository()
	scope := native.ProjectDispatchAuthority{OrganizationID: "org", UserID: "user", WorkspaceID: "ws", ProjectID: "project", ParentConversationID: "main"}
	owner, err := repo.ClaimRunnerDispatchAuthority(t.Context(), scope)
	if err != nil {
		t.Fatal(err)
	}
	scope = *owner
	q := api.ProjectDispatchRequest{WorkspaceID: "ws", ProjectID: "project", ParentConversationID: "main", WorkItemID: "work", OperationRevision: 1}
	o := api.ProjectDispatchOperation{ProjectDispatchRequest: q, ID: projectdispatch.ID(scope, q), RequestSHA256: "frozen", OrganizationID: "org", UserID: "user"}
	d := api.ProjectDispatchDecision{WorkspaceID: "ws", ProjectID: "project", ParentConversationID: "main", WorkItemID: "work", OperationRevision: 1, ExpectedRevision: 1, RequestSHA256: o.RequestSHA256, Decision: "approve", RequestID: "approve"}
	return repo, scope, o, d
}

// 两个用户命令同时看到旧版本时，失败的 Runner CAS 不能撤销已经生效的批准。
func TestRunnerDispatchFailedDecisionDoesNotPoisonAppliedApproval(t *testing.T) {
	repo, scope, o, approve := runnerReceiptFixture(t)
	if err := repo.RecordRunnerDispatchDecision(t.Context(), scope, approve); err != nil {
		t.Fatal(err)
	}
	if allowed, err := repo.RunnerDispatchApproved(t.Context(), scope, o); err != nil || allowed {
		t.Fatalf("pending command granted execution: %v %v", allowed, err)
	}
	if err := repo.ApplyRunnerDispatchDecision(t.Context(), scope, approve); err != nil {
		t.Fatal(err)
	}
	reject := approve
	reject.RequestID, reject.Decision = "failed-reject", "reject"
	if err := repo.RecordRunnerDispatchDecision(t.Context(), scope, reject); err != nil {
		t.Fatal(err)
	}
	if allowed, err := repo.RunnerDispatchApproved(t.Context(), scope, o); err != nil || !allowed {
		t.Fatalf("failed CAS changed approval: %v %v", allowed, err)
	}
	next := approve
	next.RequestID, next.ExpectedRevision = "approve-again", 3
	if err := repo.RecordRunnerDispatchDecision(t.Context(), scope, next); err != nil {
		t.Fatalf("unapplied reject permanently blocked approval: %v", err)
	}
	record := api.ProjectDispatchRecord{Authority: scope, Operation: o, Commands: map[string]string{}}
	key, digest := workspaceagent.RunnerDecisionKeyForTest(approve)
	record.Commands[key] = digest
	if err := workspaceagent.RecoverRunnerDispatchDecisions(t.Context(), repo, record); err != nil {
		t.Fatal(err)
	}
	if allowed, err := repo.RunnerDispatchApproved(t.Context(), scope, o); err != nil || !allowed {
		t.Fatalf("pending nonmatching command recovered: %v %v", allowed, err)
	}
}

func TestRunnerDispatchDecisionRecoversLostReplyByExactCommand(t *testing.T) {
	repo, scope, o, approve := runnerReceiptFixture(t)
	if err := repo.RecordRunnerDispatchDecision(t.Context(), scope, approve); err != nil {
		t.Fatal(err)
	}
	key, digest := workspaceagent.RunnerDecisionKeyForTest(approve)
	record := api.ProjectDispatchRecord{Authority: scope, Operation: o, Commands: map[string]string{key: "different"}}
	if err := workspaceagent.RecoverRunnerDispatchDecisions(t.Context(), repo, record); err != nil {
		t.Fatal(err)
	}
	if allowed, _ := repo.RunnerDispatchApproved(t.Context(), scope, o); allowed {
		t.Fatal("forged command digest granted approval")
	}
	record.Commands[key] = digest
	if err := workspaceagent.RecoverRunnerDispatchDecisions(t.Context(), repo, record); err != nil {
		t.Fatal(err)
	}
	if allowed, err := repo.RunnerDispatchApproved(t.Context(), scope, o); err != nil || !allowed {
		t.Fatalf("lost reply not recovered: %v %v", allowed, err)
	}
	cancel := approve
	cancel.Decision, cancel.RequestID, cancel.ExpectedRevision = "cancel", "cancel", 2
	if err := repo.RecordRunnerDispatchDecision(t.Context(), scope, cancel); err != nil {
		t.Fatal(err)
	}
	if err := repo.ApplyRunnerDispatchDecision(t.Context(), scope, cancel); err != nil {
		t.Fatal(err)
	}
	if allowed, _ := repo.RunnerDispatchApproved(t.Context(), scope, o); allowed {
		t.Fatal("applied cancel retained approval")
	}
}
