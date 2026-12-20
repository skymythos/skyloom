package remotetask

import (
	"context"
	"errors"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
)

func TestCompletionApprovalCarriesFreshPublishCredential(t *testing.T) {
	for _, test := range []struct {
		name      string
		decision  taskcontract.CompletionApprovalDecision
		resolve   error
		wantToken string
	}{
		{name: "approve", decision: taskcontract.CompletionApprovalApprove, wantToken: "fresh-git-secret"},
		{name: "request changes", decision: taskcontract.CompletionApprovalRequestChanges, wantToken: "fresh-git-secret"},
		{name: "reject ends the task", decision: taskcontract.CompletionApprovalReject},
		{name: "resolve failure keeps approval", decision: taskcontract.CompletionApprovalApprove, resolve: errors.New("connector unavailable")},
	} {
		t.Run(test.name, func(t *testing.T) {
			runner := &fakeRunner{snapshot: TaskSnapshot{TaskID: "task-approval", WorkspaceID: "payments", ExecutionGeneration: 4}}
			record := persistedRecord{TaskID: "task-approval", WorkspaceID: "payments", ActiveExecutionGeneration: 4, Request: CreateRequest{
				CreatedByUserID: "owner-1", Repository: "TideMind/payments",
				Git: GitSelection{ConnectorID: "github-frozen", ConnectorRevision: 2, Provider: "github", RepositoryAuthority: "github.com:443"},
			}}
			var requested *gitconnector.Selection
			manager := &Manager{
				routes:  map[string]*route{"task-approval": {workspaceID: "payments", runner: runner}},
				records: map[string]persistedRecord{"task-approval": record},
				resolveGit: func(_ context.Context, actor, _ string, selection *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
					requested = selection
					if actor != "owner-1" {
						t.Fatalf("credential resolved for %q", actor)
					}
					return gitconnector.ResolvedCredential{Selection: gitconnector.Selection{Provider: gitconnector.ProviderGitHub}, Secret: "fresh-git-secret"}, test.resolve
				},
			}
			err := manager.DecideCompletionApproval(t.Context(), taskcontract.CompletionApprovalInput{
				WorkspaceID: "payments", TaskID: "task-approval", ApprovalID: "approval-1", RequestedByUserID: "reviewer-1",
				IdempotencyKey: "decision-1", ExpectedExecutionGeneration: 4, Decision: test.decision, Reason: "补充说明",
			})
			if err != nil {
				t.Fatal(err)
			}
			command := runner.applied.Command.(runnerport.ApprovalDecisionCommand)
			if command.Publish.GitToken != test.wantToken {
				t.Fatalf("approval publish token = %q, want %q", command.Publish.GitToken, test.wantToken)
			}
			if test.wantToken != "" && (requested == nil || requested.ConnectorID != "github-frozen" || command.Publish.Provider != "github") {
				t.Fatalf("credential selection = %#v, publish = %#v", requested, command.Publish)
			}
		})
	}
}
